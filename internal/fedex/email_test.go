package fedex

import (
	"encoding/base64"
	"reflect"
	"strings"
	"testing"
	"time"
)

const noticeFrom = "From: FedEx <alerts@notify.fedex.com>\r\nDate: Wed, 16 Dec 2026 08:00:00 -0500\r\n"
const noticeLink = "https://www.fedex.com/apps/fedextrack?trknbr=001234567890&intcmp=notifType:1029%7CCTA:TRKS"
const noticeLabel = "Tracking number: 001234567890"
const noticeHTML = "<html><head><style>p {color: green}</style></head><body><a href=\"https://www.fedex.com/fedextrack/?trknbr=001234567890&amp;other=1\">Track</a><table><tr><td>Order reference:</td><td>SYN-13</td></tr></table><p>Picked up: 2026-12-16T06:00:00-05:00</p></body></html>"

func TestParseEmail(t *testing.T) {
	pickup := time.Date(2026, 12, 16, 11, 0, 0, 0, time.UTC)
	number := Parcel{TrackingNumber: "001234567890"}
	full := Parcel{TrackingNumber: number.TrackingNumber, References: []string{"SYN-13"}, ShippedAt: pickup}
	htmlEncoded := "Content-Type: text/html; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n" + base64.StdEncoding.EncodeToString([]byte(noticeHTML))
	for _, tt := range []struct {
		name, content string
		want          Parcel
	}{
		{"delivery estimate only", "\r\n" + noticeLink + "\r\nEstimated delivery: 2026-12-16T09:00:00-05:00", number},
		{"unknown zone", "\r\n" + noticeLabel + "\r\nPickup: 2026-12-16T09:00:00-00:00", number},
		{"invalid zone", "\r\n" + noticeLabel + "\r\nPickup: 2026-12-16T09:00:00+24:00", number},
		{"no zone", "\r\n" + noticeLabel + "\r\nPickup: 2026-12-16 12:00", number},
		{"manual reference", "\r\n" + noticeLabel + "\r\nOrder ID: SYN-13", Parcel{TrackingNumber: number.TrackingNumber, References: full.References}},
		{"plain", "\r\nFedEx Tracking ID:\r\n0012 3456 7890\r\nPickup time: Dec 16, 2026 6:00 AM -0500\r\nOrder reference: SYN-13", full},
		{"html", htmlEncoded, full},
		{"alternative", "Content-Type: multipart/alternative; boundary=mix\r\n\r\n--mix\r\nContent-Type: text/plain\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\nhttps://www.fedex.com/apps/fedextrack?trknbr=3D001234=\r\n567890\r\n--mix\r\n" + htmlEncoded + "\r\n--mix--\r\n", full},
		{"attachment ignored", "Content-Type: multipart/mixed; boundary=mix\r\n\r\n--mix\r\nContent-Type: text/plain\r\n\r\n" + noticeLabel + "\r\n--mix\r\nContent-Disposition: attachment; filename=foo.txt\r\n\r\nTracking number: 999999999999\r\n--mix--\r\n", number},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := ParseEmail([]byte(noticeFrom + tt.content))
			if !ok || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %#v, ok=%t", got, ok)
			}
		})
	}
}

func TestRejectEmail(t *testing.T) {
	for name, raw := range map[string]string{
		"missing sender":      "\r\n" + noticeLabel,
		"wrong sender":        "From: alerts@fedex.com.example\r\n\r\n" + noticeLabel,
		"ambiguous sender":    noticeFrom + noticeFrom + "\r\n" + noticeLabel,
		"quoted":              noticeFrom + "\r\n> " + noticeLink,
		"forward":             noticeFrom + "Subject: =?UTF-8?Q?Fwd=3A?= notice\r\n\r\n" + noticeLink,
		"reply":               noticeFrom + "In-Reply-To: <x>\r\n\r\n" + noticeLink,
		"quoted html":         noticeFrom + "Content-Type: text/html\r\n\r\n<blockquote>" + noticeHTML + "</blockquote>",
		"unrelated":           noticeFrom + "\r\nYour account number: 001234567890",
		"scheme":              noticeFrom + "\r\n" + strings.Replace(noticeLink, "https", "http", 1),
		"host":                noticeFrom + "\r\n" + strings.Replace(noticeLink, "fedex.com", "fedex.com.example", 1),
		"credential":          noticeFrom + "\r\n" + strings.Replace(noticeLink, "www.", "example@", 1),
		"path":                noticeFrom + "\r\n" + strings.Replace(noticeLink, "fedextrack", "redirect", 1),
		"query":               noticeFrom + "\r\n" + noticeLink + "&trknbr=999999999999",
		"invalid tracking":    noticeFrom + "\r\n" + noticeLabel + "XYZ",
		"ambiguous tracking":  noticeFrom + "\r\n" + noticeLabel + "\r\nTracking #: 999999999999",
		"ambiguous reference": noticeFrom + "\r\n" + noticeLabel + "\r\nOrder reference: X\r\nOrder reference: Y",
		"ambiguous pickup":    noticeFrom + "\r\n" + noticeLabel + "\r\nPicked up: 2026-12-16T06:00:00Z\r\nPickup: 2026-12-16T09:00:00Z",
		"ambiguous parts":     noticeFrom + "Content-Type: multipart/alternative; boundary=mix\r\n\r\n--mix\r\nContent-Type: text/plain\r\n\r\nTracking ID: 999999999999\r\n--mix\r\nContent-Type: text/html\r\n\r\n" + noticeHTML + "\r\n--mix--\r\n",
		"binary":              noticeFrom + "Content-Type: application/octet-stream\r\n\r\n" + noticeLabel,
		"invalid encoding":    noticeFrom + "Content-Transfer-Encoding: base64\r\n\r\n" + noticeLink,
		"oversized":           noticeFrom + "\r\n" + noticeLabel + "\r\n" + strings.Repeat("x", maxBody),
		"too many parts":      noticeFrom + "Content-Type: multipart/mixed; boundary=mix\r\n\r\n" + strings.Repeat("--mix\r\nContent-Type: text/plain\r\n\r\n"+noticeLabel+"\r\n", 33) + "--mix--\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, ok := ParseEmail([]byte(raw)); ok {
				t.Error("accepted invalid message")
			}
		})
	}
}
