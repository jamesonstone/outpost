package fedex

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

const testKey = "SyntheticWebhookFixtureToken99"

const example = `{
 "scanEvent":{"eventCode":"IT","eventCreateTime":"2026-12-13T18:00:00Z",
   "previousEvents":[{"eventCode":"PU","eventCreateTime":"2026-12-13T11:00:00-05:00"}]},
 "trackResult":{
  "trackingInfo":{"currentTrackingInfo":{"trackingNumber":"000123456789"},
    "mpsTrackingInfo":{"masterTrackingInfo":{"trackingNumber":"999999999999"}}},
  "shipperInfo":{"contactAndAddress":{"address":{"postalCode":"12345","countryCode":"US"}}},
  "recipientInfo":{"contactAndAddress":{"address":{"postalCode":"54321-4321","countryCode":"US"}}},
  "referenceInfo":[{"packageIdentifiers":[{"type":"SHIPPER_REFERENCE","value":["ORDER-123"]},
     {"type":"OTHER","value":["unrelated"]},{"type":"PURCHASE_ORDER","value":["ORDER-456"]}]}],
  "dateAndTimes":[{"dateAndTime":{"type":"ACTUAL_PICKUP","dateTimeRange":{"begins":"2026-12-13T16:00:00Z"}}}]
 }
}`

func signed(body string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	mac := hmac.New(sha256.New, []byte(testKey))
	mac.Write([]byte(body))
	r.Header.Set("fdx-signature", base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	return r
}

func TestInbound(t *testing.T) {
	want := Parcel{"000123456789", time.Date(2026, 12, 13, 16, 0, 0, 0, time.UTC), []string{"ORDER-123", "ORDER-456"}}
	for _, body := range []string{
		example,
		strings.Replace(example, "PU", "AF", 1),
		strings.NewReplacer(`"IT"`, `"PU"`, "18:00", "16:00", "previousEvents", "ignored", "ACTUAL_PICKUP", "LABEL_CREATION").Replace(example),
	} {
		var got []Parcel
		w := httptest.NewRecorder()
		Handler(testKey, "54321", func(p Parcel) error { got = append(got, p); return nil }).ServeHTTP(w, signed(body))
		if w.Code != 200 || !reflect.DeepEqual(got, []Parcel{want}) {
			t.Fatalf("status %d, got %#v", w.Code, got)
		}
	}
}

func TestIgnoredNotifications(t *testing.T) {
	handler := Handler(testKey, "54321", func(Parcel) error { t.Fatal("accepted unrelated parcel"); return nil })
	for name, body := range map[string]string{
		"outbound":           strings.Replace(example, "54321-4321", "21098", 1),
		"same zip":           strings.Replace(example, `"12345"`, `"54321"`, 1),
		"unknown shipper":    strings.Replace(example, "shipperInfo", "other", 1),
		"foreign recipient":  strings.ReplaceAll(example, "US", "CA"),
		"no pickup":          strings.NewReplacer(`"PU"`, `"AR"`, "ACTUAL_PICKUP", "LABEL_CREATION").Replace(example),
		"delivered":          strings.Replace(example, "IT", "DL", 1),
		"malformed tracking": strings.Replace(example, "000123456789", "<@someone>", 1),
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, signed(body))
		if w.Code != 200 {
			t.Errorf("%s: status %d", name, w.Code)
		}
	}
}

func TestFailures(t *testing.T) {
	requests := map[string]*http.Request{
		"missing":      httptest.NewRequest(http.MethodPost, "/", strings.NewReader(example)),
		"duplicate":    signed(example),
		"modified":     signed(example),
		"malformed":    signed("{"),
		"oversize":     signed(example + strings.Repeat(" ", maxBody)),
		"wrong method": signed(example),
	}
	requests["duplicate"].Header.Add("fdx-signature", "second")
	requests["modified"].Header.Set("fdx-signature", signed(example+" ").Header.Get("fdx-signature"))
	requests["wrong method"].Method = "GET"
	handler := Handler(testKey, "54321", func(Parcel) error { t.Fatal("accepted invalid request"); return nil })
	for name, req := range requests {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code < 400 || w.Code >= 500 || w.Body.Len() != 0 {
			t.Errorf("%s: status %d", name, w.Code)
		}
	}
	w := httptest.NewRecorder()
	Handler(testKey, "54321", func(Parcel) error { return errors.New("private") }).ServeHTTP(w, signed(example))
	if w.Code != 503 || w.Body.Len() != 0 {
		t.Errorf("failed acceptance: status %d", w.Code)
	}
}
