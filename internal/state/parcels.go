package state

import (
	"crypto/sha256"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/jamesonstone/outpost/internal/core"
	bolt "go.etcd.io/bbolt"
)

var candidates = []byte("placement_candidates")
var parcels = []byte("inbound_parcels")

const parcelLifetime = 7 * 24 * time.Hour

type parcel struct {
	Pickup     time.Time
	References [][32]byte
	Matched    bool
}

func (s *Store) parcelsEnabled() bool {
	return s.policy.FedExDashboard || s.policy.FedExPostalCode != ""
}

func digest(value string) [32]byte {
	return sha256.Sum256([]byte(strings.ToUpper(strings.TrimSpace(value))))
}

// ObserveParcel acknowledges only committed observations. Never retain raw
// references, which may contain arbitrary free text.
func (s *Store) ObserveParcel(number string, pickup time.Time, refs []string, now time.Time) error {
	if s.policy.FedExPostalCode == "" || pickup.Before(s.policy.Activation) || pickup.After(now) || now.Sub(pickup) > parcelLifetime {
		return nil
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists(parcels)
		if err != nil {
			return err
		}
		var p parcel
		if err = get(b, number, &p); err != nil {
			return err
		}
		if p.Matched || len(p.References) >= 2 {
			return nil
		}
		if p.Pickup.IsZero() || pickup.Before(p.Pickup) {
			p.Pickup = pickup.UTC()
		}
		p.addReferences(refs)
		return put(b, number, p)
	})
}

func (p *parcel) addReferences(refs []string) {
	for _, v := range refs {
		if strings.TrimSpace(v) == "" {
			continue
		}
		h := digest(v)
		if !slices.Contains(p.References, h) {
			p.References = append(p.References, h)
		}
		// Multiple distinct references preclude a unique reference match.
		if len(p.References) >= 2 {
			break
		}
	}
}

type candidate struct {
	delivery core.Delivery
	numbers  []string
}

// Evaluate all eligible placements together. Never resolve contradictory
// evidence by falling back to proximity or picking the closest order.
func (p parcel) match(number string, orders []candidate) (*core.Delivery, bool) {
	var strong, recent *core.Delivery
	count := 0
	for i := range orders {
		o := &orders[i]
		d := &o.delivery
		byNumber := slices.Contains(o.numbers, number)
		byRef := slices.Contains(p.References, digest(d.Event.OrderID))
		if byNumber || byRef {
			if strong != nil || len(p.References) > 1 || (len(p.References) > 0 && !byRef) || (len(o.numbers) > 0 && !byNumber) {
				return nil, false
			}
			strong = d
		}
		age := p.Pickup.Sub(d.Event.PlacedAt)
		if !p.Pickup.IsZero() && age >= 0 && age <= 24*time.Hour {
			if len(o.numbers) == 0 {
				recent = d
			}
			count++
		}
	}
	if strong != nil {
		return strong, false
	}
	if len(p.References) == 0 && count == 1 && recent != nil {
		return recent, true
	}
	return nil, false
}

// Match only at sweep completion. A partial page could hide another order.
func (s *Store) matchParcels(tx *bolt.Tx, now time.Time) error {
	b := tx.Bucket(parcels)
	if b == nil {
		return nil
	}
	if s.policy.FedExDashboard {
		fresh, err := dashboardFresh(tx, now)
		if err != nil || !fresh {
			return err
		}
	}
	var orders []candidate
	if index := tx.Bucket(candidates); index != nil {
		err := index.ForEach(func(k, v []byte) error {
			var o candidate
			if err := get(tx.Bucket([]byte("deliveries")), string(k), &o.delivery); err != nil {
				return err
			}
			if err := json.Unmarshal(v, &o.numbers); err != nil {
				return err
			}
			orders = append(orders, o)
			return nil
		})
		if err != nil {
			return err
		}
	}
	var expired []string
	// Defer writes until after ForEach to avoid invalidating its cursor.
	changes := make(map[string]parcel)
	err := b.ForEach(func(k, v []byte) error {
		var p parcel
		if err := json.Unmarshal(v, &p); err != nil {
			return err
		}
		if !s.policy.FedExDashboard && now.Sub(p.Pickup) > parcelLifetime {
			expired = append(expired, string(k))
			return nil
		}
		if p.Matched && !s.policy.FedExDashboard {
			return nil
		}
		if p.Matched {
			p.Matched = false
			changes[string(k)] = p
		}
		d, timing := p.match(string(k), orders)
		if d == nil || d.Conflicted || d.Status != "delivered" || d.Receipt.Channel != s.policy.Channel || d.Receipt.Timestamp == "" {
			return nil
		}
		event := d.Event
		event.Kind = "fedex_possible"
		event.TrackingNumber = string(k)
		event.ID = "fedex:" + string(k)
		event.TimingInferred = timing
		if !p.Pickup.IsZero() {
			event.PlacedAt = p.Pickup
		}
		key := s.policy.Key(event)
		var old core.Delivery
		if err := get(tx.Bucket([]byte("deliveries")), key, &old); err != nil {
			return err
		}
		if old.Key == "" {
			if err := save(tx, core.Delivery{Key: key, Event: event, Hash: core.PayloadHash(event), Status: "pending", Due: now.UTC()}); err != nil {
				return err
			}
		}
		if old.Key != "" && (old.Event.OrderID != event.OrderID || old.Event.Tenant != event.Tenant ||
			old.Event.TimingInferred != timing || !old.Event.PlacedAt.Equal(event.PlacedAt)) {
			return nil
		}
		p.Matched = true
		if !s.policy.FedExDashboard {
			p.References = nil
		}
		changes[string(k)] = p
		return nil
	})
	if err != nil {
		return err
	}
	for _, key := range expired {
		if err := b.Delete([]byte(key)); err != nil {
			return err
		}
	}
	for key, p := range changes {
		if err := put(b, key, p); err != nil {
			return err
		}
	}
	return nil
}
