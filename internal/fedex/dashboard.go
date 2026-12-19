package fedex

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jamesonstone/outpost/internal/core"
)

const DashboardPath = "/internal/fedex/dashboard"

type snapshot struct {
	ObservedAt time.Time              `json:"observed_at"`
	Parcels    []core.DashboardParcel `json:"parcels"`
}

// DashboardHandler authenticates a complete snapshot from the local watcher.
// An explicit empty list clears the snapshot. Never acknowledge a partial write.
func DashboardHandler(key string, replace func([]core.DashboardParcel, time.Time) error, reserve func(time.Time) (time.Duration, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if len(key) < 32 || replace == nil || reserve == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		const header = "X-Outpost-Signature"
		signature := r.Header.Get(header)
		if len(signature) != 2*sha256.Size || len(r.Header.Values(header)) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mac := hmac.New(sha256.New, []byte(key))
		mac.Write(body)
		if !hmac.Equal([]byte(signature), []byte(hex.EncodeToString(mac.Sum(nil)))) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		// A distinct signed payload cannot be mistaken for a snapshot.
		if bytes.HasPrefix(body, []byte("reserve:")) {
			at, err := time.Parse(time.RFC3339Nano, string(body[len("reserve:"):]))
			now := time.Now().UTC()
			if err != nil || at.After(now) || now.Sub(at) > time.Minute {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			wait, err := reserve(now)
			if err != nil {
				w.WriteHeader(http.StatusServiceUnavailable)
			} else if wait > 0 {
				w.Header().Set("Retry-After", strconv.FormatInt(int64((wait-1)/time.Second)+1, 10))
				w.WriteHeader(http.StatusTooManyRequests)
			} else {
				w.WriteHeader(http.StatusNoContent)
			}
			return
		}
		var s snapshot
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.DisallowUnknownFields()
		if dec.Decode(&s) != nil || dec.Decode(new(any)) != io.EOF || !s.valid(time.Now()) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if replace(s.Parcels, s.ObservedAt) != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func (s snapshot) valid(now time.Time) bool {
	if s.Parcels == nil || len(s.Parcels) > 500 || s.ObservedAt.After(now) || now.Sub(s.ObservedAt) > 5*time.Minute {
		return false
	}
	seen := make(map[string]bool, len(s.Parcels))
	for _, p := range s.Parcels {
		if !tracking.MatchString(p.TrackingNumber) || seen[p.TrackingNumber] || p.Pickup.After(s.ObservedAt) || len(p.References) > 4 {
			return false
		}
		seen[p.TrackingNumber] = true
		for _, ref := range p.References {
			if len(ref) > 256 || strings.TrimSpace(ref) == "" {
				return false
			}
		}
	}
	return true
}
