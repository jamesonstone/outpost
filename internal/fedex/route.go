package fedex

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"time"
)

const EmailPath = "/internal/fedex/email"
const receiptHeader = "Outpost-Received-At"
const signatureHeader = "Outpost-Route-Signature"

var errDelivery = errors.New("email delivery failed")

// The dedicated route signs the original receipt time and message. Never
// trust an Authentication-Results header supplied inside an email.
func routeMAC(key, stamp string, body []byte) []byte {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte("outpost-fedex-email-v1\n" + stamp + "\n"))
	mac.Write(body)
	return mac.Sum(nil)
}

// DeliverEmail runs under the trusted mail router. Its only destination is
// the local Outpost process. The router owns retry and preserves received.
func DeliverEmail(listen, key string, received time.Time, r io.Reader) error {
	host, _, err := net.SplitHostPort(listen)
	if err != nil || !net.ParseIP(host).IsLoopback() || len(key) < 32 || received.IsZero() {
		return errDelivery
	}
	data, err := io.ReadAll(io.LimitReader(r, maxBody+1))
	if err != nil || len(data) > maxBody || len(data) == 0 {
		return errDelivery
	}
	req, err := http.NewRequest(http.MethodPost, "http://"+listen+EmailPath, bytes.NewReader(data))
	if err != nil {
		return errDelivery
	}
	stamp := received.UTC().Format(time.RFC3339Nano)
	req.Header.Set(receiptHeader, stamp)
	req.Header.Set(signatureHeader, hex.EncodeToString(routeMAC(key, stamp, data)))
	req.Header.Set("Content-Type", "message/rfc822")
	client := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return errDelivery
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		return errDelivery
	}
	return nil
}

// EmailHandler accepts only a trusted inbound mail route on loopback. A 204
// acknowledges an irrelevant notice or a committed observation.
func EmailHandler(key string, accept func(Parcel, time.Time) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if len(key) < 32 || accept == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		signature, err := hex.DecodeString(r.Header.Get(signatureHeader))
		if err != nil || len(signature) != sha256.Size || len(r.Header.Values(signatureHeader)) != 1 || len(r.Header.Values(receiptHeader)) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		stamp := r.Header.Get(receiptHeader)
		if !hmac.Equal(signature, routeMAC(key, stamp, body)) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		received, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil || received.After(time.Now()) || received.IsZero() {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if p, ok := ParseEmail(body); ok {
			if err := accept(p, received); err != nil {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
