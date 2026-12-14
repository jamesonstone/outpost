// Package fedex receives Advanced Integrated Visibility account notifications.
package fedex

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"time"
)

// Parcel contains only evidence needed for correlation. References can include
// arbitrary customer text and must never be logged or included in messages.
type Parcel struct {
	TrackingNumber string
	ShippedAt      time.Time
	References     []string
}

const maxBody = 1 << 20

// Handler authenticates the original bytes before decoding. Return 200 only
// after durable acceptance or for an authenticated, irrelevant notification.
func Handler(secret, postalCode string, accept func(Parcel) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if secret == "" || !zip5.MatchString(postalCode) || accept == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		signature, err := base64.StdEncoding.Strict().DecodeString(r.Header.Get("fdx-signature"))
		if err != nil || len(signature) != sha256.Size || len(r.Header.Values("fdx-signature")) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		if !hmac.Equal(signature, mac.Sum(nil)) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var n notification
		if json.Unmarshal(body, &n) != nil || n.ScanEvent.EventCode == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if p, ok := n.inbound(postalCode); ok {
			if err := accept(p); err != nil {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
		}
		w.WriteHeader(http.StatusOK)
	})
}

var (
	zip5     = regexp.MustCompile(`^[0-9]{5}$`)
	usPostal = regexp.MustCompile(`^[0-9]{5}(-?[0-9]{4})?$`)
	tracking = regexp.MustCompile(`^[0-9]{12,22}$`)
)

type scan struct {
	EventCode       string
	EventCreateTime string
}

type party struct {
	ContactAndAddress struct {
		Address struct{ CountryCode, PostalCode string }
	}
}

// The AIV account feed uses the current piece, not the multi-piece master.
// See the FedEx portal's dl_TrackingID_Schema.json. Ignore all contact fields.
type notification struct {
	ScanEvent struct {
		scan
		PreviousEvents []scan
	}
	TrackResult struct {
		TrackingInfo struct {
			CurrentTrackingInfo struct{ TrackingNumber string }
		}
		ShipperInfo, RecipientInfo party
		ReferenceInfo              []struct {
			PackageIdentifiers []struct {
				Type  string
				Value []string
			}
		}
		DateAndTimes []struct {
			DateAndTime struct {
				Type          string
				DateTimeRange struct{ Begins string }
			}
		}
	}
}

func (n *notification) inbound(postalCode string) (Parcel, bool) {
	switch n.ScanEvent.EventCode {
	case "PU", "IT", "OD", "DP", "AR", "AF":
	default:
		return Parcel{}, false
	}
	// The account feed includes outbound and third-party billing. Require
	// a known, distinct origin and the configured US destination.
	result := &n.TrackResult
	to := result.RecipientInfo.ContactAndAddress.Address
	from := result.ShipperInfo.ContactAndAddress.Address
	if to.CountryCode != "US" || !usPostal.MatchString(to.PostalCode) || to.PostalCode[:5] != postalCode {
		return Parcel{}, false
	}
	if from.CountryCode == "" || from.PostalCode == "" {
		return Parcel{}, false
	}
	if from.CountryCode == "US" && (!usPostal.MatchString(from.PostalCode) || from.PostalCode[:5] == postalCode) {
		return Parcel{}, false
	}
	p := Parcel{TrackingNumber: result.TrackingInfo.CurrentTrackingInfo.TrackingNumber, ShippedAt: n.pickup()}
	if !tracking.MatchString(p.TrackingNumber) || p.ShippedAt.IsZero() {
		return Parcel{}, false
	}
	for _, group := range result.ReferenceInfo {
		for _, id := range group.PackageIdentifiers {
			switch id.Type {
			case "SHIPPER_REFERENCE", "CUSTOMER_REFERENCE", "PURCHASE_ORDER":
				p.References = append(p.References, id.Value...)
			}
		}
	}
	return p, true
}

// Never use a later in-transit scan or an estimated date as pickup time.
func (n *notification) pickup() time.Time {
	var first time.Time
	consider := func(value string) {
		if at, err := time.Parse(time.RFC3339, value); err == nil && (first.IsZero() || at.Before(first)) {
			first = at.UTC()
		}
	}
	if n.ScanEvent.EventCode == "PU" {
		consider(n.ScanEvent.EventCreateTime)
	}
	for _, event := range n.ScanEvent.PreviousEvents {
		if event.EventCode == "PU" {
			consider(event.EventCreateTime)
		}
	}
	if first.IsZero() {
		for _, entry := range n.TrackResult.DateAndTimes {
			if entry.DateAndTime.Type == "ACTUAL_PICKUP" {
				consider(entry.DateAndTime.DateTimeRange.Begins)
			}
		}
	}
	return first
}
