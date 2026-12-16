package fedex

import (
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const routeKey = "synthetic-key-for-inbound-email-fixtures"
const mailFixture = "From: notify@fedex.com\r\nSubject: On the way\r\n\r\nTracking number: 123456789012\r\n"

func TestRouteAuthentication(t *testing.T) {
	stamp := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)
	signature := hex.EncodeToString(routeMAC(routeKey, stamp, []byte(mailFixture)))
	h := EmailHandler(routeKey, func(Parcel, time.Time) error { t.Fatal("accepted unverifiable input"); return nil })
	for _, tc := range []struct{ raw, stamp, sig string }{
		{mailFixture, stamp, ""},
		{mailFixture, stamp + "0", signature},
		{mailFixture + "changed", stamp, signature},
		{strings.Repeat("a", maxBody+1), stamp, signature},
	} {
		req := httptest.NewRequest(http.MethodPost, EmailPath, strings.NewReader(tc.raw))
		req.Header.Set(signatureHeader, tc.sig)
		req.Header.Set(receiptHeader, tc.stamp)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code < 400 || w.Body.Len() != 0 {
			t.Fatalf("unexpected response %d", w.Code)
		}
	}
}

func TestDeliverEmailRetry(t *testing.T) {
	received := time.Now().Add(-time.Minute).UTC()
	calls := 0
	server := httptest.NewServer(EmailHandler(routeKey, func(p Parcel, at time.Time) error {
		calls++
		if !at.Equal(received) || p.TrackingNumber != "123456789012" || !p.ShippedAt.IsZero() {
			t.Error("incorrect routing evidence")
		}
		if calls == 1 {
			return errors.New("private failure")
		}
		return nil
	}))
	defer server.Close()
	send := func(key, raw string) error {
		return DeliverEmail(server.Listener.Addr().String(), key, received, strings.NewReader(raw))
	}
	if send(routeKey+"wrong", mailFixture) == nil {
		t.Fatal("wrong key accepted")
	}
	if send(routeKey, strings.Replace(mailFixture, "fedex.com", "example.org", 1)) != nil {
		t.Fatal("irrelevant mail must not retry")
	}
	if send(routeKey, mailFixture) != errDelivery || send(routeKey, mailFixture) != nil || calls != 2 {
		t.Fatal("unexpected retry behavior")
	}
	if DeliverEmail("example.org:80", routeKey, received, strings.NewReader(mailFixture)) == nil {
		t.Fatal("accepted nonlocal destination")
	}
}
