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
		return put(b, number, p)
	})
}

type candidate struct {
	delivery core.Delivery
	numbers  []string
}

// Evaluate all eligible placements together. Never resolve contradictory
// evidence by falling back to proximity or picking the closest order.
func (p parcel) match(number string, orders []candidate) *core.Delivery {
	var strong, recent *core.Delivery
	count := 0
	for i := range orders {
		o := &orders[i]
		d := &o.delivery
		byNumber := slices.Contains(o.numbers, number)
		byRef := slices.Contains(p.References, digest(d.Event.OrderID))
		if byNumber || byRef {
			if strong != nil || len(p.References) > 1 || (len(p.References) > 0 && !byRef) || (len(o.numbers) > 0 && !byNumber) {
				return nil
			}
			strong = d
		}
		age := p.Pickup.Sub(d.Event.PlacedAt)
		if age >= 0 && age <= 24*time.Hour {
			if len(o.numbers) == 0 {
				recent = d
			}
			count++
		}
	}
	if strong != nil {
		return strong
	}
	if len(p.References) == 0 && count == 1 {
		return recent
	}
	return nil
}

// Match only at sweep completion. A partial page could hide another order.
func (s *Store) matchParcels(tx *bolt.Tx, now time.Time) error {
	b := tx.Bucket(parcels)
	if b == nil {
		return nil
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
	var expired, matched []string
	err := b.ForEach(func(k, v []byte) error {
		var p parcel
		if err := json.Unmarshal(v, &p); err != nil {
			return err
		}
		if now.Sub(p.Pickup) > parcelLifetime {
			expired = append(expired, string(k))
			return nil
		}
		if p.Matched {
			return nil
		}
		d := p.match(string(k), orders)
		if d == nil || d.Conflicted || d.Status != "delivered" {
			return nil
		}
		event := d.Event
		event.Kind = "fedex_possible"
		event.TrackingNumber = string(k)
		event.ID = "fedex:" + string(k)
		event.PlacedAt = p.Pickup
		key := s.policy.Key(event)
		if tx.Bucket([]byte("deliveries")).Get([]byte(key)) == nil {
			if err := save(tx, core.Delivery{Key: key, Event: event, Hash: core.PayloadHash(event), Status: "pending", Due: now.UTC()}); err != nil {
				return err
			}
		}
		matched = append(matched, string(k))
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
	for _, key := range matched {
		var p parcel
		if err := get(b, key, &p); err != nil {
			return err
		}
		if err := put(b, key, parcel{Pickup: p.Pickup, Matched: true}); err != nil {
			return err
		}
	}
	return nil
}
