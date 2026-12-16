package fedex

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/net/html"
)

var (
	replySubject   = regexp.MustCompile("(?i)^(re|fw|fwd):")
	quotedBody     = regexp.MustCompile("(?im)^[ \\t]*(>|-* *(forwarded message|original message)|begin forwarded message:|on .+ wrote:)")
	webURL         = regexp.MustCompile("(?i)https?://[^\\s<>\"']+")
	trackingLabel  = regexp.MustCompile("(?i)^(?:fedex )?tracking *(?:number|id|no\\.?|#) *:? *")
	referenceLabel = regexp.MustCompile("(?i)^(?:(?:order|customer|shipper|purchase order) )?(?:reference|ref\\.?|order id|order number|order #) *(?:number|#|id)? *: *")
	referenceValue = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._/-]{0,127}$")
	pickupZone     = regexp.MustCompile("(?:Z|[+-](?:0[0-9]|1[0-3]):?[0-5][0-9]|[+]14:?00)$")
	pickupLabel    = regexp.MustCompile("(?i)^(?:actual pickup|picked up|pickup time|pickup date and time|pickup) *: *")
)

// ParseEmail accepts an original message from an authenticated inbound-only
// route. The From address is a consistency check and cannot establish trust.
func ParseEmail(raw []byte) (Parcel, bool) {
	if len(raw) > maxBody {
		return Parcel{}, false
	}
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil || len(msg.Header["From"]) != 1 || len(msg.Header["Subject"]) > 1 || msg.Header.Get("In-Reply-To") != "" || msg.Header.Get("References") != "" {
		return Parcel{}, false
	}
	from, err := mail.ParseAddress(msg.Header.Get("From"))
	if err != nil {
		return Parcel{}, false
	}
	domain := strings.ToLower(from.Address[strings.LastIndexByte(from.Address, '@')+1:])
	if domain != "fedex.com" && !strings.HasSuffix(domain, ".fedex.com") {
		return Parcel{}, false
	}
	subject, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if err != nil || replySubject.MatchString(strings.TrimSpace(subject)) {
		return Parcel{}, false
	}
	var n notice
	if !n.part(textproto.MIMEHeader(msg.Header), msg.Body, 0) || n.parcel.TrackingNumber == "" {
		return Parcel{}, false
	}
	return n.parcel, true
}

type notice struct {
	parts  int
	parcel Parcel
}

// Reconcile every alternative so conflicting HTML and plain text cannot
// silently produce different order suggestions.
func (n *notice) part(h textproto.MIMEHeader, r io.Reader, depth int) bool {
	n.parts++
	if depth > 4 || n.parts > 32 || len(h["Content-Type"]) > 1 || len(h["Content-Transfer-Encoding"]) > 1 {
		return false
	}
	kind, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if h.Get("Content-Type") == "" {
		kind = "text/plain"
	} else if err != nil {
		return false
	}
	if kind == "message/rfc822" {
		return false
	}
	if disp := h.Get("Content-Disposition"); disp != "" {
		d, opts, err := mime.ParseMediaType(disp)
		if err != nil {
			return false
		}
		if d == "attachment" || opts["filename"] != "" {
			return true
		}
	}
	if strings.HasPrefix(kind, "multipart/") {
		if params["boundary"] == "" {
			return false
		}
		parts := multipart.NewReader(r, params["boundary"])
		for {
			part, err := parts.NextRawPart()
			if err == io.EOF {
				return true
			}
			if err != nil || !n.part(part.Header, part, depth+1) {
				return false
			}
		}
	}
	if kind != "text/plain" && kind != "text/html" {
		return true
	}
	switch strings.ToLower(params["charset"]) {
	case "", "utf-8", "us-ascii":
	default:
		return false
	}
	switch strings.ToLower(h.Get("Content-Transfer-Encoding")) {
	case "base64":
		r = base64.NewDecoder(base64.StdEncoding, r)
	case "quoted-printable":
		r = quotedprintable.NewReader(r)
	case "", "7bit", "8bit":
	default:
		return false
	}
	data, err := io.ReadAll(r)
	if err != nil || !utf8.Valid(data) {
		return false
	}
	if kind == "text/html" {
		return n.html(data)
	}
	return n.text(string(data))
}

func (n *notice) html(data []byte) bool {
	z := html.NewTokenizer(bytes.NewReader(data))
	var body strings.Builder
	for {
		switch z.Next() {
		case html.ErrorToken:
			return z.Err() == io.EOF && n.text(body.String())
		case html.TextToken:
			body.Write(z.Text())
		case html.StartTagToken, html.SelfClosingTagToken:
			t := z.Token()
			switch t.Data {
			case "blockquote":
				return false
			case "p", "div", "tr", "td", "th", "br", "li":
				body.WriteByte('\n')
			case "script", "style", "title":
				if z.Next() == html.ErrorToken {
					return false
				}
			case "a":
				for _, a := range t.Attr {
					if a.Key == "href" && !n.link(a.Val) {
						return false
					}
				}
			}
		}
	}
}

func (n *notice) number(value string) bool {
	if !tracking.MatchString(value) || n.parcel.TrackingNumber != "" && n.parcel.TrackingNumber != value {
		return false
	}
	n.parcel.TrackingNumber = strings.Clone(value)
	return true
}

// Never follow links. Accept only a direct tracking URL with one number.
func (n *notice) link(raw string) bool {
	if !strings.Contains(strings.ToLower(raw), "trknbr") {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || (!strings.EqualFold(u.Host, "www.fedex.com") && !strings.EqualFold(u.Host, "fedex.com")) {
		return false
	}
	switch strings.TrimSuffix(u.Path, "/") {
	case "/apps/fedextrack", "/fedextrack":
	default:
		return false
	}
	q, err := url.ParseQuery(u.RawQuery)
	return err == nil && len(q["trknbr"]) == 1 && n.number(q.Get("trknbr"))
}

func (n *notice) text(body string) bool {
	if quotedBody.MatchString(body) {
		return false
	}
	for _, link := range webURL.FindAllString(body, -1) {
		if !n.link(link) {
			return false
		}
	}
	var pending *regexp.Regexp
	for _, line := range strings.Split(body, "\n") {
		value := strings.Join(strings.Fields(line), " ")
		if value == "" {
			continue
		}
		label := pending
		pending = nil
		if label == nil {
			for _, pattern := range []*regexp.Regexp{trackingLabel, referenceLabel, pickupLabel} {
				if match := pattern.FindString(value); match != "" {
					label = pattern
					value = strings.TrimPrefix(value, match)
					break
				}
			}
			if label == nil {
				continue
			}
			if value == "" {
				pending = label
				continue
			}
		}
		switch label {
		case trackingLabel:
			if !n.number(strings.ReplaceAll(value, " ", "")) {
				return false
			}
		case referenceLabel:
			if !referenceValue.MatchString(value) {
				return false
			}
			if len(n.parcel.References) > 0 && !strings.EqualFold(n.parcel.References[0], value) {
				return false
			}
			n.parcel.References = []string{strings.Clone(value)}
		case pickupLabel:
			// Do not interpret an estimate, a date alone or local time as pickup.
			if !pickupZone.MatchString(value) || strings.HasSuffix(value, "-0000") || strings.HasSuffix(value, "-00:00") {
				continue
			}
			for _, layout := range []string{time.RFC3339, time.RFC1123Z, "Jan 2, 2006 3:04 PM -0700", "January 2, 2006 3:04 PM -0700"} {
				if at, err := time.Parse(layout, value); err == nil {
					if !n.parcel.ShippedAt.IsZero() && !n.parcel.ShippedAt.Equal(at) {
						return false
					}
					n.parcel.ShippedAt = at.UTC()
					break
				}
			}
		}
	}
	return pending == nil
}
