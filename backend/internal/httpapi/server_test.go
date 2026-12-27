package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/config"
	"github.com/projekgowa/app/internal/gateway"
	"github.com/projekgowa/app/internal/migrate"
	"github.com/projekgowa/app/internal/seed"
	"github.com/projekgowa/app/internal/ws"
)

func setupTestServer(t *testing.T) (*Server, *pgxpool.Pool, *gateway.SimulatorGateway, *ws.Hub, *httptest.Server) {
	t.Helper()
	dbURL := os.Getenv("TEST_DATABASE_URL")
	if dbURL == "" {
		dbURL = "postgres://postgres@127.0.0.1:5432/gowa_biz_test?sslmode=disable"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatalf("connect test db: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Skipf("test postgres unavailable: %v", err)
	}

	if _, err := migrate.Run(ctx, pool, "../../migrations"); err != nil {
		pool.Close()
		t.Fatalf("migrate test db: %v", err)
	}
	// Run migrate a second time to verify idempotency
	applied2, err := migrate.Run(ctx, pool, "../../migrations")
	if err != nil {
		pool.Close()
		t.Fatalf("second migrate failed: %v", err)
	}
	if len(applied2) != 0 {
		pool.Close()
		t.Fatalf("expected 0 migrations on second run, got %v", applied2)
	}

	if err := seed.Run(ctx, pool); err != nil {
		pool.Close()
		t.Fatalf("seed test db: %v", err)
	}
	// Run seed a second time to verify idempotency
	if err := seed.Run(ctx, pool); err != nil {
		pool.Close()
		t.Fatalf("second seed failed: %v", err)
	}

	cfg := &config.Config{
		AppEnv:            "test",
		AppName:           "Ping!",
		WorkspaceName:     "Test Workspace",
		Timezone:          "Asia/Jakarta",
		Location:          mustLoc("Asia/Jakarta"),
		SessionSecret:     "test-secret-key-at-least-32-bytes-long",
		SessionTTL:        24 * time.Hour,
		SimulationMode:    true,
		GowaMode:          "simulator",
		AIMode:            "simulator",
		AIModel:           "GLM-5.3-Flash",
		AIGlobalEnabled:   true,
		PaymentMode:       "simulator",
		PaymentProvider:   "simulator",
		PaymentWebhookSec: "test-pay-secret-123",
		GowaWebhookSec:    "test-gowa-secret-123",
		GowaDeviceID:      "sim-test",
		GowaBusinessPhone: "+62 812-3456-7890",
	}
	gw := gateway.NewSimulatorGateway(cfg.GowaDeviceID, cfg.GowaBusinessPhone)
	authSvc := auth.NewService(pool, cfg.SessionTTL, false)
	hub := ws.NewHub()
	srv := NewServer(cfg, pool, authSvc, gw, hub)
	ts := httptest.NewServer(srv)

	t.Cleanup(func() {
		ts.Close()
		pool.Close()
	})
	return srv, pool, gw, hub, ts
}

func mustLoc(name string) *time.Location {
	loc, _ := time.LoadLocation(name)
	return loc
}

func loginAs(t *testing.T, ts *httptest.Server, email, password string) *http.Cookie {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"email": email, "password": password})
	resp, err := http.Post(ts.URL+"/api/v1/auth/login", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("login %s request failed: %v", email, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login %s expected 200, got %d", email, resp.StatusCode)
	}
	for _, c := range resp.Cookies() {
		if c.Name == auth.SessionCookieName {
			return c
		}
	}
	t.Fatalf("login %s did not return session cookie", email)
	return nil
}

func authedReq(t *testing.T, method, url string, cookie *http.Cookie, body any) *http.Response {
	t.Helper()
	var r *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	} else {
		r = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, url, r)
	if err != nil {
		t.Fatalf("new req: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do req %s %s: %v", method, url, err)
	}
	return resp
}

func TestHealthAndGatewaySeparation(t *testing.T) {
	_, _, gw, _, ts := setupTestServer(t)

	// Online
	resp, err := http.Get(ts.URL + "/readyz")
	if err != nil {
		t.Fatalf("readyz failed: %v", err)
	}
	var online map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&online)
	resp.Body.Close()
	if online["app_ready"] != true || online["gateway_connected"] != true {
		t.Fatalf("expected app_ready=true gateway_connected=true, got %v", online)
	}

	// Simulate GOWA outage
	gw.SetOnline(false, "sim outage")
	resp2, err := http.Get(ts.URL + "/readyz")
	if err != nil {
		t.Fatalf("readyz offline failed: %v", err)
	}
	var offline map[string]any
	_ = json.NewDecoder(resp2.Body).Decode(&offline)
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 when only gateway is down, got %d", resp2.StatusCode)
	}
	if offline["app_ready"] != true || offline["gateway_connected"] != false {
		t.Fatalf("expected app_ready=true gateway_connected=false, got %v", offline)
	}
}

func TestRBACAndSessionRevocation_U16_V05(t *testing.T) {
	_, pool, _, hub, ts := setupTestServer(t)
	ctx := context.Background()

	// Ensure seeded counts have no duplicates after double seed
	var userCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE email LIKE '%@ping.local'`).Scan(&userCount); err != nil {
		t.Fatalf("count users: %v", err)
	}
	if userCount != 6 {
		t.Fatalf("expected 6 seeded users (no duplicates), got %d", userCount)
	}

	// 1. Unauthenticated blocked
	r := authedReq(t, http.MethodGet, ts.URL+"/api/v1/dashboard/summary", nil, nil)
	r.Body.Close()
	if r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth dashboard expected 401, got %d", r.StatusCode)
	}

	ownerCookie := loginAs(t, ts, "vera@ping.local", seed.DevPassword)
	workerCookie := loginAs(t, ts, "rani@ping.local", seed.DevPassword)
	affCookie := loginAs(t, ts, "afilia.a@ping.local", seed.DevPassword)

	// 2. Owner accesses owner routes
	for _, path := range []string{"/api/v1/dashboard/summary", "/api/v1/users", "/api/v1/customers", "/api/v1/orders"} {
		resp := authedReq(t, http.MethodGet, ts.URL+path, ownerCookie, nil)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("owner GET %s expected 200, got %d", path, resp.StatusCode)
		}
	}

	// 3. Worker blocked from owner & affiliate routes (U16)
	for _, path := range []string{"/api/v1/dashboard/summary", "/api/v1/users", "/api/v1/customers", "/api/v1/orders", "/api/v1/affiliate/overview", "/api/v1/affiliate/payout-account"} {
		resp := authedReq(t, http.MethodGet, ts.URL+path, workerCookie, nil)
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("worker GET %s expected 403, got %d", path, resp.StatusCode)
		}
	}

	// 4. Affiliate blocked from owner & worker routes (U16)
	for _, path := range []string{"/api/v1/dashboard/summary", "/api/v1/users", "/api/v1/customers", "/api/v1/worker/overview"} {
		resp := authedReq(t, http.MethodGet, ts.URL+path, affCookie, nil)
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("affiliate GET %s expected 403, got %d", path, resp.StatusCode)
		}
	}

	// 5. Worker open job cards contain NO customer PII
	wr := authedReq(t, http.MethodGet, ts.URL+"/api/v1/worker/overview", workerCookie, nil)
	var workerBody map[string]any
	_ = json.NewDecoder(wr.Body).Decode(&workerBody)
	wr.Body.Close()
	wbBytes, _ := json.Marshal(workerBody)
	wbStr := string(wbBytes)
	if strings.Contains(wbStr, "6281234560001") || strings.Contains(wbStr, "Budi Santoso") {
		t.Fatalf("worker overview leaked customer PII: %s", wbStr)
	}

	// 6. Deactivating user immediately revokes session and disconnects WebSocket
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	wsHdr := http.Header{}
	wsHdr.Add("Cookie", workerCookie.String())
	wctx, wcancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer wcancel()
	conn, _, err := websocket.Dial(wctx, wsURL, &websocket.DialOptions{HTTPHeader: wsHdr})
	if err != nil {
		t.Fatalf("worker ws dial failed: %v", err)
	}
	defer conn.CloseNow()

	// Wait briefly for hub registration
	time.Sleep(80 * time.Millisecond)
	if hub.ConnectedCount(seed.WorkerRaniID) != 1 {
		t.Fatalf("expected 1 active ws connection for Rani, got %d", hub.ConnectedCount(seed.WorkerRaniID))
	}

	// Disable Rani via Owner API
	dis := authedReq(t, http.MethodPatch, ts.URL+"/api/v1/users/"+seed.WorkerRaniID.String(), ownerCookie, map[string]any{"is_active": false})
	dis.Body.Close()
	if dis.StatusCode != http.StatusOK {
		t.Fatalf("disable Rani expected 200, got %d", dis.StatusCode)
	}
	// Restore Rani at end of test so repeated runs start clean
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `UPDATE users SET is_active = TRUE WHERE id = $1`, seed.WorkerRaniID)
	})

	// Existing session cookie must now return 401
	after := authedReq(t, http.MethodGet, ts.URL+"/api/v1/worker/overview", workerCookie, nil)
	after.Body.Close()
	if after.StatusCode != http.StatusUnauthorized {
		t.Fatalf("disabled worker session expected 401, got %d", after.StatusCode)
	}
	time.Sleep(80 * time.Millisecond)
	if hub.ConnectedCount(seed.WorkerRaniID) != 0 {
		t.Fatalf("expected 0 active ws connections after disable, got %d", hub.ConnectedCount(seed.WorkerRaniID))
	}
}
