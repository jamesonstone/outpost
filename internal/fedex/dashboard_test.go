package fedex

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jamesonstone/outpost/internal/core"
)

func TestDashboardHandler(t *testing.T) {
	const key = "synthetic-local-dashboard-fixture-key"
	const parcel = `{"tracking_number":"001234567890","references":["sample"]}`
	at := time.Now().UTC().Add(-time.Minute)
	stamp := at.Format(time.RFC3339Nano)
	prefix := `{"observed_at":"` + stamp + `",`
	body := func(p string) string { return prefix + `"parcels":[` + p + `]}` }
	valid := body(parcel)
	sign := func(raw string) string {
		m := hmac.New(sha256.New, []byte(key))
		m.Write([]byte(raw))
		return hex.EncodeToString(m.Sum(nil))
	}
	var many []string
	for i := 0; i < 501; i++ {
		many = append(many, fmt.Sprintf(`{"tracking_number":"%012d"}`, i))
	}
	for _, tc := range []struct {
		name, raw string
		status    int
	}{
		{"valid", valid, 204},
		{"pickup", body(strings.Replace(parcel, "{", `{"pickup":"`+stamp+`",`, 1)), 204},
		{"empty", body(""), 204},
		{"limit", body(strings.Join(many[:500], ",")), 204},
		{"oversized", valid + strings.Repeat(" ", maxBody), 400},
		{"too many", body(strings.Join(many, ",")), 400},
		{"tampered", valid + " ", 401},
		{"duplicate signature", valid, 401},
		{"unsigned", valid, 401},
		{"wrong key", valid, 401},
		{"weak key", valid, 503},
		{"method", valid, 405},
		{"storage failure", valid, 503},
		{"unknown", prefix + `"parcels":[],"address":"private"}`, 400},
		{"trailing", valid + " {}", 400},
		{"absent", `{"observed_at":"` + stamp + `"}`, 400},
		{"null", prefix + `"parcels":null}`, 400},
		{"stale", strings.Replace(valid, stamp, at.Add(-time.Hour).Format(time.RFC3339), 1), 400},
		{"future", strings.Replace(valid, stamp, at.Add(time.Hour).Format(time.RFC3339), 1), 400},
		{"duplicate parcel", body(parcel + "," + parcel), 400},
		{"bad tracking", strings.Replace(valid, "001234567890", "123", 1), 400},
		{"blank reference", strings.Replace(valid, "sample", " ", 1), 400},
		{"long reference", strings.Replace(valid, "sample", strings.Repeat("a", 257), 1), 400},
		{"many references", strings.Replace(valid, "sample", `a","b","c","d","e`, 1), 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, DashboardPath, strings.NewReader(tc.raw))
			const header = "X-Outpost-Signature"
			req.Header.Set(header, sign(tc.raw))
			secret := key
			switch tc.name {
			case "method":
				req.Method = http.MethodGet
			case "tampered":
				req.Header.Set(header, sign(valid))
			case "duplicate signature":
				req.Header.Add(header, sign(valid))
			case "unsigned":
				req.Header.Del(header)
			case "weak key":
				secret = "short"
			case "wrong key":
				secret = key + "x"
			}
			calls := 0
			h := DashboardHandler(secret, func(rows []core.DashboardParcel, when time.Time) error {
				calls++
				if !when.Equal(at) || rows == nil {
					t.Fatal("incorrect snapshot")
				}
				if tc.name == "storage failure" {
					return errors.New("private error")
				}
				if tc.name == "empty" && len(rows) != 0 {
					t.Error("expected empty list")
				}
				if tc.name == "valid" && (len(rows) != 1 || rows[0].TrackingNumber != "001234567890" || !rows[0].Pickup.IsZero() || rows[0].References[0] != "sample") {
					t.Error("lost observation")
				}
				if tc.name == "pickup" && !rows[0].Pickup.Equal(at) {
					t.Error("lost pickup")
				}
				return nil
			}, func(time.Time) (time.Duration, error) { t.Fatal("unexpected reservation"); return 0, nil })
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			want := 0
			if tc.status == 204 || tc.name == "storage failure" {
				want = 1
			}
			if w.Code != tc.status || calls != want || w.Body.Len() != 0 {
				t.Errorf("status=%d calls=%d response length=%d", w.Code, calls, w.Body.Len())
			}
		})
	}
}

func TestSignedDashboardReservation(t *testing.T) {
	const key = "synthetic-dashboard-integration-key"
	calls := 0
	handler := DashboardHandler(key, func([]core.DashboardParcel, time.Time) error { t.Fatal("unexpected snapshot"); return nil }, func(time.Time) (time.Duration, error) {
		calls++
		if calls == 1 {
			return 0, nil
		}
		return time.Hour - time.Millisecond, nil
	})
	for _, test := range []struct {
		age    time.Duration
		status int
		retry  string
	}{
		{2 * time.Minute, 400, ""}, {0, 204, ""}, {0, 429, "3600"},
	} {
		body := "reserve:" + time.Now().UTC().Add(-test.age).Format(time.RFC3339Nano)
		mac := hmac.New(sha256.New, []byte(key))
		mac.Write([]byte(body))
		r := httptest.NewRequest(http.MethodPost, DashboardPath, strings.NewReader(body))
		r.Header.Set("X-Outpost-Signature", hex.EncodeToString(mac.Sum(nil)))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != test.status || w.Header().Get("Retry-After") != test.retry {
			t.Fatal("incorrect reservation response")
		}
	}
}
