package state

import (
	"errors"
	"regexp"
	"slices"
	"time"

	"github.com/jamesonstone/outpost/internal/core"
	bolt "go.etcd.io/bbolt"
)

const dashboardLifetime = 15 * time.Minute

var dashboardNumber = regexp.MustCompile(`^[0-9]{12,22}$`)

// ReplaceDashboard accepts one complete inbound snapshot. Removing absent
// parcels and recording the capture time are atomic, including empty views.
func (s *Store) ReplaceDashboard(rows []core.DashboardParcel, now time.Time) error {
	if !s.policy.FedExDashboard || now.IsZero() {
		return errors.New("invalid dashboard snapshot")
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		meta := tx.Bucket([]byte("meta"))
		var last time.Time
		if err := get(meta, "dashboard_at", &last); err != nil {
			return err
		}
		if !now.After(last) {
			return nil
		}
		b, err := tx.CreateBucketIfNotExists(parcels)
		if err != nil {
			return err
		}
		seen := make(map[string]bool, len(rows))
		for _, row := range rows {
			number := row.TrackingNumber
			if _, duplicate := seen[number]; duplicate || !dashboardNumber.MatchString(number) || row.Pickup.After(now) {
				return errors.New("invalid dashboard parcel")
			}
			seen[number] = false
			if now.Before(s.policy.Activation) || (!row.Pickup.IsZero() && row.Pickup.Before(s.policy.Activation)) {
				continue
			}
			seen[number] = true
			p := parcel{Pickup: row.Pickup.UTC()}
			p.addReferences(row.References)
			var old parcel
			if err := get(b, number, &old); err != nil {
				return err
			}
			// Polling can coincide with dispatch. Identical evidence keeps
			// the previous complete sweep's approval until the next sweep.
			if old.Matched && now.Sub(last) < dashboardLifetime && old.Pickup.Equal(p.Pickup) && slices.Equal(old.References, p.References) {
				continue
			}
			if err := put(b, number, p); err != nil {
				return err
			}
		}
		var removed []string
		if err := b.ForEach(func(k, v []byte) error {
			if !seen[string(k)] {
				removed = append(removed, string(k))
			}
			return nil
		}); err != nil {
			return err
		}
		for _, key := range removed {
			if err := b.Delete([]byte(key)); err != nil {
				return err
			}
		}
		return put(meta, "dashboard_at", now.UTC())
	})
}

func dashboardFresh(tx *bolt.Tx, now time.Time) (bool, error) {
	var at time.Time
	if err := get(tx.Bucket([]byte("meta")), "dashboard_at", &at); err != nil {
		return false, err
	}
	return !at.IsZero() && !now.Before(at) && now.Sub(at) < dashboardLifetime, nil
}

// Pending alerts need a fresh, complete sweep confirming the same order.
// Wait for a new sweep after a refresh or a temporary feed outage.
func dashboardReady(tx *bolt.Tx, d core.Delivery, now time.Time) (ready, removed bool, err error) {
	b := tx.Bucket(parcels)
	if b == nil || b.Get([]byte(d.Event.TrackingNumber)) == nil {
		return false, true, nil
	}
	var p parcel
	if err := get(b, d.Event.TrackingNumber, &p); err != nil {
		return false, false, err
	}
	fresh, err := dashboardFresh(tx, now)
	return fresh && p.Matched, false, err
}
