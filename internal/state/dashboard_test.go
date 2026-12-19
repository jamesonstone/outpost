package state

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"

	"github.com/jamesonstone/outpost/internal/core"
	bolt "go.etcd.io/bbolt"
)

const dashboardTracking = "001234567890"

func dashboardStore(t *testing.T) *Store {
	t.Helper()
	p := policy()
	p.FedExDashboard = true
	s, err := Open(filepath.Join(t.TempDir(), "ledger"), p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	enqueue(t, s)
	d, found, err := s.Claim(epoch, time.Minute)
	if err != nil || !found {
		t.Fatal("expected placement")
	}
	if err := s.Finish(d.Key, d.Token, core.Receipt{Channel: p.Channel, Timestamp: "123.456"}, nil, epoch, 0); err != nil {
		t.Fatal(err)
	}
	return s
}

func dashboardSweep(t *testing.T, s *Store, now time.Time, events ...core.Event) {
	t.Helper()
	if _, err := s.BeginSweep(now); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyPage(events, core.Scan{LastCompleted: now}, now); err != nil {
		t.Fatal(err)
	}
}

func TestDashboardEvidence(t *testing.T) {
	now := epoch.Add(time.Hour)
	for _, tt := range []struct {
		name          string
		pickup        time.Time
		ref, tracking string
		want, timing  bool
	}{
		{"receipt alone", time.Time{}, "", "", false, false},
		{"timing", now, "", "", true, true},
		{"order reference", time.Time{}, " Order ", "", true, false},
		{"tracking number", time.Time{}, "", dashboardTracking, true, false},
		{"reference before timing", now, "Order", "", true, false},
		{"reference mismatch", now, "OTHER", "", false, false},
		{"tracking mismatch", now, "Order", "999999999999", false, false},
		{"preactivation", epoch.Add(-time.Second), "Order", "", false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := dashboardStore(t)
			e := event()
			if tt.tracking != "" {
				e.TrackingNumbers = []string{tt.tracking}
			}
			row := core.DashboardParcel{TrackingNumber: dashboardTracking, Pickup: tt.pickup, References: []string{tt.ref}}
			if err := s.ReplaceDashboard([]core.DashboardParcel{row}, now); err != nil {
				t.Fatal(err)
			}
			dashboardSweep(t, s, now, e)
			d, ok, err := s.Claim(now, time.Minute)
			if err != nil || ok != tt.want || d.Event.TimingInferred != tt.timing {
				t.Fatal("unexpected suggestion or match basis")
			}
			if !ok {
				return
			}
			if d.Event.ThreadTS != "123.456" || d.Event.TrackingNumber != dashboardTracking {
				t.Fatal("wrong parcel or thread")
			}
			if err := s.Finish(d.Key, d.Token, core.Receipt{Channel: s.policy.Channel, Timestamp: "123.457"}, nil, now, 0); err != nil {
				t.Fatal(err)
			}
			if err := s.ReplaceDashboard([]core.DashboardParcel{row}, now.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
			dashboardSweep(t, s, now.Add(time.Minute), e)
			if _, ok, err := s.Claim(now.Add(time.Minute), time.Minute); ok || err != nil {
				t.Fatal("duplicate")
			}
			d.Event.OrderID = "second"
			if s.policy.Key(d.Event) != d.Key {
				t.Fatal("tracking number can be reassigned")
			}
		})
	}
}

func TestDashboardRefresh(t *testing.T) {
	now := epoch.Add(time.Hour)
	rows := []core.DashboardParcel{{TrackingNumber: dashboardTracking, Pickup: now}}
	for _, mode := range []string{"removed", "expired", "changed", "rollback", "out of order", "other tracking", "identical"} {
		t.Run(mode, func(t *testing.T) {
			s := dashboardStore(t)
			if err := s.ReplaceDashboard(rows, now); err != nil {
				t.Fatal(err)
			}
			dashboardSweep(t, s, now, event())
			at := now.Add(time.Minute)
			var err error
			switch mode {
			case "removed":
				err = s.ReplaceDashboard(nil, at)
			case "expired":
				at = now.Add(dashboardLifetime)
			case "changed":
				err = s.ReplaceDashboard([]core.DashboardParcel{{TrackingNumber: dashboardTracking, References: []string{"private reference"}}}, at)
				dashboardSweep(t, s, at, event())
				if err := s.db.View(func(tx *bolt.Tx) error {
					if bytes.Contains(tx.Bucket(parcels).Get([]byte(dashboardTracking)), []byte("private reference")) {
						t.Error("stored raw reference")
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			case "rollback":
				if err := s.ReplaceDashboard(append(rows, rows[0]), at); err == nil {
					t.Fatal("accepted duplicate rows")
				}
			case "out of order":
				err = s.ReplaceDashboard(nil, now.Add(-time.Minute))
			case "identical":
				err = s.ReplaceDashboard(rows, at)
			case "other tracking":
				e := event()
				e.TrackingNumbers = []string{"999999999999"}
				dashboardSweep(t, s, at, e)
			}
			if err != nil {
				t.Fatal(err)
			}
			want := mode == "rollback" || mode == "out of order" || mode == "identical"
			if _, ok, err := s.Claim(at, time.Minute); ok != want || err != nil {
				t.Fatal("incorrect approval after change")
			}
			if mode == "expired" {
				at = at.Add(2 * time.Minute)
				if err := s.ReplaceDashboard(rows, at); err != nil {
					t.Fatal(err)
				}
				dashboardSweep(t, s, at, event())
				if _, ok, err := s.Claim(at, time.Minute); !ok || err != nil {
					t.Fatal("no recovery after fresh scan")
				}
			}
		})
	}
}

func TestDashboardHourlyLimitSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger")
	p := policy()
	p.FedExDashboard = true
	open := func() *Store {
		s, err := Open(path, p)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	check := func(at time.Time, want time.Duration) {
		t.Helper()
		got, err := s.ReserveDashboardScan(at)
		if err != nil || got != want {
			t.Fatalf("wait %v, want %v, err %v", got, want, err)
		}
	}
	check(epoch, 0)
	check(epoch, time.Hour)
	// Even an attempt that died before delivering a snapshot counts.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	defer s.Close()
	check(epoch.Add(59*time.Minute), time.Minute)
	check(epoch.Add(time.Hour-time.Nanosecond), time.Nanosecond)
	check(epoch.Add(time.Hour), 0)
	check(epoch.Add(4*time.Hour), 0)
	check(epoch.Add(4*time.Hour), time.Hour)
}

func TestDashboardFailedCycleStopsPriorDelivery(t *testing.T) {
	s := dashboardStore(t)
	now := epoch.Add(time.Hour)
	if delay, err := s.ReserveDashboardScan(now); delay != 0 || err != nil {
		t.Fatal(delay, err)
	}
	if err := s.ReplaceDashboard([]core.DashboardParcel{{TrackingNumber: dashboardTracking, Pickup: now}}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	dashboardSweep(t, s, now.Add(55*time.Minute), event())
	if deliveries, err := s.List(10); err != nil || len(deliveries) != 2 {
		t.Fatal("expected valid evidence through the hour")
	}
	if delay, err := s.ReserveDashboardScan(now.Add(time.Hour)); delay != 0 || err != nil {
		t.Fatal(delay, err)
	}
	if _, ok, err := s.Claim(now.Add(time.Hour), time.Minute); ok || err != nil {
		t.Fatal("prior cycle still active")
	}
}
