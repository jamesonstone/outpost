package slack

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSendOrderFollowups(t *testing.T) {
	const number = "012345678912"
	for _, tt := range []struct {
		kind, thread, want string
		timing             bool
	}{
		{"comparator_added", "", "Comparator added to order &lt;!here&gt;.", false},
		{"fedex_possible", "123.456", "Possible match for order &lt;!here&gt; · FedEx " +
			"<https://www.fedex.com/fedextrack/?trknbr=" + number + "|" + number + ">\n" +
			"Context suggests this order, but the match is unconfirmed. Please verify before use.", false},
		{"fedex_possible", "123.456", "Possible match for order &lt;!here&gt; · FedEx " +
			"<https://www.fedex.com/fedextrack/?trknbr=" + number + "|" + number + ">\n" +
			"This unconfirmed match was inferred from timing. This was the only eligible order placed in the 24 hours before FedEx pickup. Please verify before use.", true},
	} {
		t.Run(tt.kind, func(t *testing.T) {
			event := fixture()
			event.Kind = tt.kind
			event.OrderID = "<!here>"
			event.TrackingNumber = number
			event.ThreadTS = tt.thread
			event.TimingInferred = tt.timing
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var payload map[string]any
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Error(err)
				}
				if payload["text"] != tt.want+"\n<"+event.Link+"|View order>" {
					t.Errorf("unexpected message %q", payload["text"])
				}
				thread, exists := payload["thread_ts"]
				if payload["reply_broadcast"] == true || exists != (tt.thread != "") || exists && thread != tt.thread {
					t.Error("wrong thread")
				}
				if payload["unfurl_links"] != false || payload["unfurl_media"] != false || payload["link_names"] != false {
					t.Error("unsafe link or mention settings")
				}
				io.WriteString(w, `{"ok":true,"channel":"C123","ts":"123.999"}`)
			}))
			defer server.Close()
			client := Client{Token: "synthetic-token", Channel: "C123", Endpoint: server.URL, HTTP: server.Client()}
			if _, err := client.Send(context.Background(), event); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestFollowupValidation(t *testing.T) {
	event := fixture()
	event.Kind = "fedex_possible"
	event.ThreadTS = "123.456"
	for _, n := range []string{"", strings.Repeat("1", 11), strings.Repeat("1", 23), "123456789012|<!here>", "123456789012\n"} {
		event.TrackingNumber = n
		if _, ok := render(event); ok {
			t.Errorf("accepted tracking number %q", n)
		}
	}
	event.TrackingNumber = strings.Repeat("0", 22)
	if _, ok := render(event); !ok {
		t.Error("rejected 22-digit tracking number")
	}
	event.ThreadTS = "invalid"
	if _, ok := render(event); ok {
		t.Error("accepted invalid thread")
	}
	event.ThreadTS = ""
	event.Kind = "comparator_removed"
	if _, ok := render(event); ok {
		t.Error("accepted comparator removal")
	}
}

func TestParcelRequiresThreadBeforeSend(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("parcel without a valid placement thread reached Slack")
	}))
	defer server.Close()
	client := Client{Token: "synthetic-token", Channel: "C123", Endpoint: server.URL, HTTP: server.Client()}
	event := fixture()
	event.Kind = "fedex_possible"
	event.TrackingNumber = "012345678912"
	for _, ts := range []string{"", "invalid"} {
		event.ThreadTS = ts
		if _, err := client.Send(context.Background(), event); err == nil {
			t.Error("accepted parcel without a valid placement thread")
		}
	}
}
