package state

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/jamesonstone/outpost/internal/core"
)

func TestPossibleMatches(t *testing.T) {
	const num = "123456789012"
	order := func(id string, age time.Duration, tracking ...string) candidate {
		e := event()
		e.OrderID = id
		e.PlacedAt = epoch.Add(-age)
		return candidate{delivery: core.Delivery{Event: e}, numbers: tracking}
	}
	a, b := order("A", time.Hour), order("B", 24*time.Hour)
	exact := order("C", 48*time.Hour, num)
	other := order("D", time.Hour, "999999999999")
	for _, tt := range []struct {
		name   string
		refs   []string
		orders []candidate
		want   string
	}{
		{"inclusive", nil, []candidate{b}, "B"},
		{"outside", nil, []candidate{order("B", 24*time.Hour+1)}, ""},
		{"future", nil, []candidate{order("B", -1)}, ""},
		{"ambiguous", nil, []candidate{a, b}, ""},
		{"two recent", nil, []candidate{a, other}, ""},
		{"other shipment", nil, []candidate{other}, ""},
		{"reference", []string{" b "}, []candidate{a, b}, "B"},
		{"unknown reference", []string{"x"}, []candidate{a}, ""},
		{"conflicting", []string{"A"}, []candidate{a, exact}, ""},
		{"tracking", nil, []candidate{a, b, exact}, "C"},
		{"duplicate tracking", nil, []candidate{exact, order("A", time.Hour, num)}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := parcel{Pickup: epoch}
			for _, r := range tt.refs {
				p.References = append(p.References, digest(r))
			}
			got := ""
			d, timing := p.match(num, tt.orders)
			if timing != (tt.name == "inclusive") {
				t.Fatal("unexpected timing inference")
			}
			if d != nil {
				got = d.Event.OrderID
			}
			if got != tt.want {
				t.Fatalf("got %q want %q", got, tt.want)
			}
		})
	}
}

func TestParcelAcrossPagesAndRestart(t *testing.T) {
	p := policy()
	p.FedExPostalCode = "12345"
	path := filepath.Join(t.TempDir(), "state.db")
	s, err := Open(path, p)
	if err != nil {
		t.Fatal(err)
	}
	now := epoch.Add(time.Hour)
	const number = "123456789012"
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.ObserveParcel(number, now, nil, now))
	must(s.Close())
	s, err = Open(path, p)
	must(err)
	defer s.Close()
	_, err = s.BeginSweep(now)
	must(err)
	enqueue(t, s)
	d, ok, err := s.Claim(now, time.Minute)
	if err != nil || !ok {
		t.Fatal("missing placement")
	}
	must(s.Finish(d.Key, d.Token, core.Receipt{Channel: p.Channel, Timestamp: "123.456"}, nil, now, 0))
	must(s.ApplyPage([]core.Event{event()}, core.Scan{Upper: now}, now))
	if _, ok, err = s.Claim(now, time.Minute); ok || err != nil {
		t.Fatal("matched on partial page")
	}
	second := event()
	second.ID = "b"
	second.OrderID = "second"
	must(s.ApplyPage([]core.Event{second}, core.Scan{LastCompleted: now}, now))
	rows, err := s.List(10)
	if err != nil || len(rows) != 2 {
		t.Fatal("ambiguous parcel sent")
	}
	// A later feed update resolves the ambiguity. Repeat observations
	// cannot reassign the parcel to another order.
	for _, ref := range []string{"order", "second"} {
		must(s.ObserveParcel(number, now, []string{ref}, now))
		_, err = s.BeginSweep(now)
		must(err)
		must(s.ApplyPage([]core.Event{event(), second}, core.Scan{LastCompleted: now}, now))
	}
	rows, err = s.List(10)
	if err != nil || len(rows) != 3 {
		t.Fatalf("deliveries=%d, err=%v", len(rows), err)
	}
	for _, row := range rows {
		if row.Event.Kind == "fedex_possible" && row.Event.OrderID != "order" {
			t.Fatal("wrong order")
		}
	}
}
