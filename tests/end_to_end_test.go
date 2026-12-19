package tests

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jamesonstone/outpost/internal/core"
	"github.com/jamesonstone/outpost/internal/fedex"
	"github.com/jamesonstone/outpost/internal/service"
	"github.com/jamesonstone/outpost/internal/slack"
	"github.com/jamesonstone/outpost/internal/source"
	"github.com/jamesonstone/outpost/internal/state"
)

func TestSyntheticEndToEnd(t *testing.T) {
	t.Run("webhook", func(t *testing.T) { syntheticEndToEnd(t, false) })
	t.Run("dashboard", func(t *testing.T) {
		if os.Getenv("OUTPOST_TEST_BROWSER") != "1" {
			t.Skip("set OUTPOST_TEST_BROWSER=1 to run the Chromium fixture")
		}
		syntheticEndToEnd(t, true)
	})
}

func syntheticEndToEnd(t *testing.T, dashboard bool) {
	dsn := os.Getenv("OUTPOST_TEST_DSN")
	if dsn == "" {
		t.Skip("OUTPOST_TEST_DSN unset; end-to-end integration not run")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid synthetic database configuration")
	}
	ip := net.ParseIP(config.Host)
	if config.Host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		t.Fatal("integration database must be loopback")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		t.Fatal("synthetic database unavailable")
	}
	defer db.Close(ctx)
	schema := "outpost_e2e_" + time.Now().UTC().Format("20060102150405_000000000")
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err = db.Exec(ctx, "CREATE SCHEMA "+quoted); err != nil {
		t.Fatal("scratch schema setup failed")
	}
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := db.Exec(cleanupCtx, "DROP SCHEMA "+quoted+" CASCADE"); err != nil {
			t.Error("scratch schema cleanup failed")
		}
	}()
	if _, err = db.Exec(ctx, "SET search_path TO "+quoted); err != nil {
		t.Fatal("scratch search path failed")
	}
	fixture, err := os.ReadFile("../examples/events.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, string(fixture)); err != nil {
		t.Fatal("synthetic event fixture setup failed")
	}
	pg, err := source.New(ctx, dsn, "SELECT * FROM "+quoted+".outpost_test_events")
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	activation := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	if dashboard {
		activation = time.Now().UTC().Truncate(time.Minute).Add(-time.Hour)
		if _, err = db.Exec(ctx, "UPDATE "+quoted+".outpost_test_events SET placed_at=$1", activation); err != nil {
			t.Fatal(err)
		}
	}
	now := activation.Add(time.Minute)
	policy := core.Policy{FedExPostalCode: "12345", Source: "synthetic-postgres", Channel: "CSYNTHETIC", Partner: "synthetic-partner", Activation: activation}
	if dashboard {
		policy.FedExPostalCode = ""
		policy.FedExDashboard = true
	}
	path := filepath.Join(t.TempDir(), "state.db")
	store, err := state.Open(path, policy)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if store != nil {
			store.Close()
		}
	}()
	var posts atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer synthetic-token" {
			t.Error("unexpected synthetic request metadata")
		}
		var payload struct {
			Thread      string `json:"thread_ts"`
			Channel     string `json:"channel"`
			Text        string `json:"text"`
			Parse       string `json:"parse"`
			LinkNames   bool   `json:"link_names"`
			UnfurlLinks bool   `json:"unfurl_links"`
			UnfurlMedia bool   `json:"unfurl_media"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error("invalid synthetic Slack payload")
		}
		if payload.Channel != policy.Channel || payload.Parse != "none" || payload.LinkNames || payload.UnfurlLinks || payload.UnfurlMedia {
			t.Error("unexpected destination or formatting")
		}
		expected := "Order ID: synthetic-order-a\nPartner: synthetic-partner\nPlaced at: " + activation.Format(time.RFC3339) + "\n<https://example.test/orders/synthetic-order-a|View order>"
		if strings.Contains(payload.Text, "trknbr=") && (strings.Contains(payload.Text, "inferred from timing") != dashboard || !strings.Contains(payload.Text, "unconfirmed")) {
			t.Error("wrong match basis")
		}
		if payload.Thread != "" {
			if payload.Thread != "123.456" || (!strings.HasPrefix(payload.Text, "Comparator added to order synthetic-order-a.") && !strings.Contains(payload.Text, "trknbr=123456789012")) {
				t.Error("unexpected order follow-up")
			}
		} else if payload.Text != expected || strings.Contains(payload.Text, "synthetic-tenant") {
			t.Error("payload violated approved minimal fields")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"channel":"CSYNTHETIC","ts":"123.456"}`))
	}))
	defer server.Close()
	destination := &slack.Client{Token: "synthetic-token", Channel: policy.Channel, HTTP: server.Client(), Endpoint: server.URL}
	engine := &service.Engine{Store: store, Source: pg, Destination: destination, Activation: activation, PageSize: 1, Lease: time.Minute, RequestTimeout: time.Second, Now: func() time.Time { return now }}
	sweep := func() {
		t.Helper()
		for page := 0; page < 10; page++ {
			complete, err := engine.ScanPage(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if complete {
				return
			}
		}
		t.Fatal("synthetic reconciliation did not finish")
	}
	sweep()
	deliveries, err := store.List(10)
	if err != nil || len(deliveries) != 1 || deliveries[0].Event.ID != "synthetic-a" || deliveries[0].Status != "pending" {
		t.Fatal("normalized PostgreSQL event did not reach durable pending state")
	}
	if sent, err := engine.DispatchOne(ctx); err != nil || sent || posts.Load() != 0 {
		t.Fatal("disabled dispatch posted a message")
	}
	engine.Enabled = true
	if sent, err := engine.DispatchOne(ctx); err != nil || !sent || posts.Load() != 1 {
		t.Fatal("enabled dispatch did not send exactly once to HTTP fixture")
	}
	deliveries, err = store.List(10)
	if err != nil || len(deliveries) != 1 || deliveries[0].Status != "delivered" || deliveries[0].Receipt.Channel != policy.Channel || deliveries[0].Receipt.Timestamp != "123.456" {
		t.Fatal("confirmed receipt missing from durable state")
	}
	key := deliveries[0].Key
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store = nil
	store, err = state.Open(path, policy)
	if err != nil {
		t.Fatal(err)
	}
	engine.Store = store
	deliveries, err = store.List(10)
	if err != nil || len(deliveries) != 1 || deliveries[0].Key != key || deliveries[0].Status != "delivered" || deliveries[0].Receipt.Timestamp != "123.456" {
		t.Fatal("receipt did not persist across reopen")
	}
	for iteration := 0; iteration < 3; iteration++ {
		now = now.Add(time.Minute)
		sweep()
		if sent, err := engine.DispatchOne(ctx); err != nil || sent {
			t.Fatal("reconciliation redelivered confirmed event")
		}
	}
	if posts.Load() != 1 {
		t.Fatal("duplicate Slack fixture posts")
	}
	attempts, err := store.Attempts(key)
	if err != nil || len(attempts) != 1 || attempts[0].Outcome != "delivered" {
		t.Fatal("durable attempt evidence missing")
	}

	// Two additions share an occurrence time. Neither removal nor a replay
	// should generate another alert. The pickup is outside the time-only window.
	if dashboard {
		now = activation.Add(time.Hour)
	} else {
		now = now.Add(48 * time.Hour)
	}
	_, err = db.Exec(ctx, "ALTER TABLE "+quoted+".outpost_test_events ADD COLUMN tracking_numbers text[] DEFAULT ARRAY['123456789012']")
	if err != nil {
		t.Fatal(err)
	}
	if dashboard {
		if _, err = db.Exec(ctx, "UPDATE "+quoted+".outpost_test_events SET tracking_numbers=ARRAY[]::text[]"); err != nil {
			t.Fatal(err)
		}
	}
	for _, row := range []struct{ id, kind string }{{"add-a", "comparator_added"}, {"add-b", "comparator_added"}, {"remove", "comparator_removed"}} {
		_, err = db.Exec(ctx, "INSERT INTO "+quoted+".outpost_test_events SELECT $1,environment,tenant,order_id,partner,$2,link,$3,traffic,origin,tenant_class,ARRAY[]::text[] FROM "+quoted+".outpost_test_events WHERE id='synthetic-a'", row.id, now, row.kind)
		if err != nil {
			t.Fatal(err)
		}
	}
	var send func()
	if dashboard {
		srv := httptest.NewServer(fedex.DashboardHandler("synthetic-dashboard-integration-key", store.ReplaceDashboard, store.ReserveDashboardScan))
		defer srv.Close()
		_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		send = func() {
			cmd := exec.CommandContext(ctx, "node", "../watcher/integration.mjs", port, now.Format(time.RFC3339))
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("synthetic watcher: %v %s", err, out)
			}
		}
	} else {
		const secret = "synthetic-fedex-webhook-test-token"
		handler := fedex.Handler(secret, policy.FedExPostalCode, func(p fedex.Parcel) error {
			return store.ObserveParcel(p.TrackingNumber, p.ShippedAt, p.References, now)
		})
		body := `{"scanEvent":{"eventCode":"PU","eventCreateTime":"` + now.Format(time.RFC3339) + `"},
 "trackResult":{"trackingInfo":{"currentTrackingInfo":{"trackingNumber":"123456789012"}},
 "shipperInfo":{"contactAndAddress":{"address":{"countryCode":"US","postalCode":"54321"}}},
 "recipientInfo":{"contactAndAddress":{"address":{"countryCode":"US","postalCode":"12345"}}}}}`
		sig := hmac.New(sha256.New, []byte(secret))
		sig.Write([]byte(body))
		send = func() {
			req := httptest.NewRequest(http.MethodPost, "/fedex/inbound", strings.NewReader(body))
			req.Header.Set("fdx-signature", base64.StdEncoding.EncodeToString(sig.Sum(nil)))
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, req)
			if recorder.Code != http.StatusOK {
				t.Fatal("signed FedEx fixture rejected")
			}
		}
	}
	for range 2 {
		send()
		if dashboard {
			now = time.Now().UTC()
		}
		sweep()
		for range 4 {
			if _, err = engine.DispatchOne(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	if posts.Load() != 4 {
		t.Fatalf("expected placement, two additions and one inferred match, got %d", posts.Load())
	}
}
