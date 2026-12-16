package state

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"

	"github.com/jamesonstone/outpost/internal/core"
	bolt "go.etcd.io/bbolt"
)

func TestEmailEvidence(t *testing.T) {
	const number = "001234567890"
	now := epoch.Add(3 * time.Hour)
	pickup := now.Add(-time.Hour)
	type notice struct {
		at  time.Time
		ref string
	}
	for _, tt := range []struct {
		name     string
		tracking []string
		notices  []notice
		want     bool
	}{
		{"receipt alone", nil, []notice{{}}, false},
		{"known tracking", []string{number}, []notice{{}}, true},
		{"exact reference", nil, []notice{{ref: " oRDeR "}}, true},
		{"pickup only", nil, []notice{{at: pickup}}, true},
		{"missing then pickup", nil, []notice{{}, {at: pickup}}, true},
		{"pickup then missing", nil, []notice{{at: pickup}, {}}, true},
		{"pickup conflict", nil, []notice{{at: pickup}, {at: pickup.Add(time.Minute)}}, false},
		{"reference conflict", nil, []notice{{ref: "order"}, {ref: "other"}}, false},
		{"tracking conflict", []string{"999999999999"}, []notice{{ref: "order"}}, false},
		{"unknown reference blocks timing", nil, []notice{{at: pickup, ref: "untrusted text"}}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := policy()
			p.FedExEmail = true
			path := filepath.Join(t.TempDir(), "state.db")
			openStore := func() *Store {
				s, err := Open(path, p)
				if err != nil {
					t.Fatal(err)
				}
				return s
			}
			s := openStore()
			defer func() { s.Close() }()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			placement := event()
			placement.TrackingNumbers = tt.tracking
			sweep := func() {
				_, err := s.BeginSweep(now)
				must(err)
				must(s.ApplyPage([]core.Event{placement}, core.Scan{LastCompleted: now}, now))
			}
			sweep()
			d, ok, err := s.Claim(now, time.Minute)
			if err != nil || !ok {
				t.Fatal("missing placement")
			}
			must(s.Finish(d.Key, d.Token, core.Receipt{Channel: p.Channel, Timestamp: "123.456"}, nil, now, 0))
			for range 2 {
				for _, n := range tt.notices {
					must(s.ObserveEmail(number, n.at, []string{n.ref}, now, now))
				}
				must(s.Close())
				s = openStore()
				sweep()
			}
			d, ok, err = s.Claim(now, time.Minute)
			if err != nil || ok != tt.want {
				t.Fatalf("claimed=%v error=%v", ok, err)
			}
			if !ok {
				return
			}
			if d.Event.TrackingNumber != number || d.Event.ThreadTS != "123.456" || d.Event.PlacedAt.Equal(now) {
				t.Fatal("incorrect evidence or parent")
			}
			must(s.Finish(d.Key, d.Token, core.Receipt{}, &core.SendError{Category: "transport_error"}, now, time.Minute))
			must(s.Close())
			s = openStore()
			retry, ok, err := s.Claim(now.Add(time.Minute), time.Minute)
			if err != nil || !ok || retry.Key != d.Key || retry.Attempts != 2 || retry.Event.ThreadTS != "123.456" {
				t.Fatal("retry lost original threaded delivery")
			}
			must(s.Finish(retry.Key, retry.Token, core.Receipt{Channel: p.Channel, Timestamp: "123.457"}, nil, now.Add(time.Minute), 0))
			sweep()
			if _, ok, err = s.Claim(now.Add(2*time.Minute), time.Minute); ok || err != nil {
				t.Fatal("duplicate delivery")
			}
		})
	}
}

func TestEmailRetention(t *testing.T) {
	p := policy()
	p.FedExEmail = true
	s, err := Open(filepath.Join(t.TempDir(), "state.db"), p)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := epoch.Add(10 * 24 * time.Hour)
	const number = "001234567890"
	const ref = "arbitrary private reference"
	observe := func(received, at time.Time) {
		t.Helper()
		if err := s.ObserveEmail(number, at, []string{ref}, received, now); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want bool) {
		t.Helper()
		if err := s.db.View(func(tx *bolt.Tx) error {
			var v []byte
			if b := tx.Bucket(parcels); b != nil {
				v = b.Get([]byte(number))
			}
			if (v != nil) != want || bytes.Contains(v, []byte(ref)) {
				t.Error("unexpected retention or unredacted reference")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	observe(now.Add(-parcelLifetime-time.Minute), time.Time{})
	observe(now.Add(time.Minute), time.Time{})
	observe(now, now.Add(time.Hour))
	observe(now, now.Add(-parcelLifetime-time.Minute))
	check(false)
	observe(now.Add(-parcelLifetime), time.Time{})
	observe(now, time.Time{})
	check(true)
	now = now.Add(time.Minute)
	if err := s.ApplyPage(nil, core.Scan{LastCompleted: now}, now); err != nil {
		t.Fatal(err)
	}
	check(false)
}

func TestEmailDeliveryIdentity(t *testing.T) {
	p := policy()
	p.FedExEmail = true
	e := core.Event{Kind: "fedex_possible", OrderID: "first", TrackingNumber: "001234567890"}
	key := p.Key(e)
	e.OrderID = "later"
	if p.Key(e) != key {
		t.Fatal("a later inference must not create a second delivery")
	}
	e.TrackingNumber = "001234567891"
	if p.Key(e) == key {
		t.Fatal("different parcels must have separate deliveries")
	}
}
