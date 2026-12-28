package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/config"
	"github.com/projekgowa/app/internal/gateway"
	"github.com/projekgowa/app/internal/migrate"
	"github.com/projekgowa/app/internal/seed"
	"github.com/projekgowa/app/internal/ws"
)

func TestAIConnectionEndpoint(t *testing.T) {
	mockSumoPod := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer sk-test-ok" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"Unauthorized"}}`))
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/chat/completions":
			_, _ = w.Write([]byte(`{
				"model": "glm-5.3-flash",
				"choices": [{"message": {"content": "OK"}}],
				"usage": {"prompt_tokens": 12, "completion_tokens": 1}
			}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v2/user/info":
			_, _ = w.Write([]byte(`{"max_budget": 3.0, "spend": 0.0}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockSumoPod.Close()

	dbURL := "postgres://postgres@127.0.0.1:5432/gowa_biz_test?sslmode=disable"
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil || pool.Ping(ctx) != nil {
		t.Skip("postgres test db unavailable")
	}
	t.Cleanup(pool.Close)
	_, _ = migrate.Run(ctx, pool, "../../migrations")
	_ = seed.Run(ctx, pool)

	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM app_settings WHERE key IN ('ai_base_url','ai_api_key','ai_model','ai_mode')`)
	})

	cfg := &config.Config{
		AppEnv:          "test",
		Port:            8080,
		Timezone:        "Asia/Jakarta",
		Location:        mustLoc("Asia/Jakarta"),
		SessionSecret:   "test-secret-key-at-least-32-bytes-long",
		SessionTTL:      time.Hour,
		UploadDir:       filepath.Join(t.TempDir(), "uploads"),
		MaxUploadMB:     25,
		SimulationMode:  true,
		GowaMode:        "simulator",
		AIMode:          "simulator",
		AIModel:         "glm-5.3-flash",
		AIGlobalEnabled: true,
	}
	authSvc := auth.NewService(pool, cfg.SessionTTL, false)
	gw := gateway.NewSimulatorGateway("sim-main", "+6281234567890")
	srv := NewServer(cfg, pool, authSvc, gw, ws.NewHub())
	ts := httptest.NewServer(srv)
	defer ts.Close()

	loginRes, err := http.Post(ts.URL+"/api/v1/auth/login", "application/json", strings.NewReader(`{"email":"vera@ping.local","password":"DemoPassword123!"}`))
	if err != nil || loginRes.StatusCode != 200 {
		t.Fatalf("owner login failed: err=%v", err)
	}
	cookies := loginRes.Cookies()
	loginRes.Body.Close()

	doReq := func(method, path, body string) *http.Response {
		req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s failed: %v", method, path, err)
		}
		return res
	}

	// 1. Missing API key -> 400
	r1 := doReq(http.MethodPost, "/api/v1/ai/test-connection", `{}`)
	if r1.StatusCode != http.StatusBadRequest {
		b, _ := io.ReadAll(r1.Body)
		t.Fatalf("expected 400 when API key missing, got %d: %s", r1.StatusCode, string(b))
	}
	r1.Body.Close()

	// 2. Inline API key override -> 200 OK
	r2 := doReq(http.MethodPost, "/api/v1/ai/test-connection", `{"ai_base_url":"`+mockSumoPod.URL+`","ai_api_key":"sk-test-ok","ai_model":"glm-5.3-flash"}`)
	if r2.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(r2.Body)
		t.Fatalf("expected 200 OK for valid test connection, got %d: %s", r2.StatusCode, string(b))
	}
	var out map[string]any
	_ = json.NewDecoder(r2.Body).Decode(&out)
	r2.Body.Close()
	if out["ok"] != true || out["resolved_model"] != "glm-5.3-flash" || out["balance_usd"] != float64(3) {
		t.Fatalf("unexpected test connection response: %+v", out)
	}

	// 3. Saved key + ai_reasoning_effort in app_settings -> 200 OK with empty body
	sres := doReq(http.MethodPut, "/api/v1/ai/settings", `{"ai_base_url":"`+mockSumoPod.URL+`/v1","ai_api_key":"sk-test-ok","ai_model":"glm-5.3-flash","ai_reasoning_effort":"medium"}`)
	if sres.StatusCode != http.StatusOK {
		t.Fatalf("save ai settings failed: %d", sres.StatusCode)
	}
	var saved map[string]any
	_ = json.NewDecoder(sres.Body).Decode(&saved)
	sres.Body.Close()
	if saved["ai_reasoning_effort"] != "medium" {
		t.Fatalf("expected ai_reasoning_effort='medium' round-trip, got %+v", saved["ai_reasoning_effort"])
	}
	_, _ = pool.Exec(context.Background(), `DELETE FROM app_settings WHERE key='ai_reasoning_effort'`)

	r3 := doReq(http.MethodPost, "/api/v1/ai/test-connection", `{}`)
	if r3.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(r3.Body)
		t.Fatalf("expected 200 OK using saved settings, got %d: %s", r3.StatusCode, string(b))
	}
	r3.Body.Close()
}

func TestInboundWebhookAutoReplyAndTakeoverGuard(t *testing.T) {
	var mu sync.Mutex
	sentReplies := make([]string, 0)
	aiCalls := 0

	mockSumoPod := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		aiCalls++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"model": "glm-5.3-flash",
			"choices": [{"message": {"content": "{\"intent\":\"greeting\",\"draft_reply\":\"Waalaikumsalam Kak Aldi, ada yang bisa kami bantu hari ini?\"}"}}],
			"usage": {"prompt_tokens": 90, "completion_tokens": 20}
		}`))
	}))
	defer mockSumoPod.Close()

	mockGowa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/send/message" {
			var body struct {
				Phone   string `json:"phone"`
				Message string `json:"message"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			sentReplies = append(sentReplies, body.Message)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"code":"SUCCESS","results":{"message_id":"AI-ECHO-1001"}}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer mockGowa.Close()

	dbURL := "postgres://postgres@127.0.0.1:5432/gowa_biz_test?sslmode=disable"
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil || pool.Ping(ctx) != nil {
		t.Skip("postgres test db unavailable")
	}
	t.Cleanup(pool.Close)
	_, _ = migrate.Run(ctx, pool, "../../migrations")
	_ = seed.Run(ctx, pool)

	cfg := &config.Config{
		AppEnv:          "test",
		Port:            8080,
		Timezone:        "Asia/Jakarta",
		Location:        mustLoc("Asia/Jakarta"),
		SessionSecret:   "test-secret-key-at-least-32-bytes-long",
		SessionTTL:      time.Hour,
		UploadDir:       filepath.Join(t.TempDir(), "uploads"),
		MaxUploadMB:     25,
		SimulationMode:  true,
		GowaMode:        "live",
		GowaBaseURL:     mockGowa.URL,
		GowaDeviceID:    "wajoki2",
		GowaWebhookSec:  "test-hook-secret",
		AIMode:          "live",
		AIBaseURL:       mockSumoPod.URL + "/v1",
		AIAPIKey:        "sk-auto-test",
		AIModel:         "glm-5.3-flash",
		AIGlobalEnabled: true,
		AIDebounceSec:   1,
	}
	authSvc := auth.NewService(pool, cfg.SessionTTL, false)
	gw := gateway.NewLiveGOWAGateway(mockGowa.URL, "", "wajoki2", "6283197544429")
	srv := NewServer(cfg, pool, authSvc, gw, ws.NewHub())

	autoJID := "628999000111@s.whatsapp.net"
	manualJID := "628999000222@s.whatsapp.net"
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM customers WHERE wa_jid IN ($1,$2)`, autoJID, manualJID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM chat_last_messages WHERE chat_jid IN ($1,$2)`, autoJID, manualJID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM app_settings WHERE key IN ('ai_base_url','ai_api_key','ai_model','ai_mode','ai_global_enabled','ai_debounce_seconds')`)
	})

	_, autoConvID, err := srv.ensureCustomerForJID(ctx, autoJID, "Aldi Test")
	if err != nil {
		t.Fatalf("ensure auto customer failed: %v", err)
	}
	_, _ = pool.Exec(ctx, `UPDATE conversations SET ai_mode='auto' WHERE id=$1`, autoConvID)
	_, manualConvID, _ := srv.ensureCustomerForJID(ctx, manualJID, "Manual Contact")
	_, _ = pool.Exec(ctx, `UPDATE conversations SET ai_mode='manual' WHERE id=$1`, manualConvID)

	// 1. Trigger native webhook on AUTO conversation
	payload := []byte(`{"id":"IN-AUTO-1","chat_id":"628999000111@s.whatsapp.net","from":"628999000111@s.whatsapp.net","from_name":"Aldi Test","is_from_me":false,"body":"Assalamualaikum kak"}`)
	res, status := srv.processNativeGowaWebhook(ctx, "message", "wajoki2", payload)
	if status != 200 || res["status"] != "native_message_processed" {
		t.Fatalf("unexpected auto webhook response: %d %+v", status, res)
	}

	// 2. Trigger native webhook on MANUAL conversation -> must NOT invoke AI
	manualPayload := []byte(`{"id":"IN-MAN-1","chat_id":"628999000222@s.whatsapp.net","from":"628999000222@s.whatsapp.net","from_name":"Manual Contact","is_from_me":false,"body":"Halo kak"}`)
	_, _ = srv.processNativeGowaWebhook(ctx, "message", "wajoki2", manualPayload)

	// Wait for 1s debounce + mock AI reply
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(sentReplies)
		mu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	mu.Lock()
	gotReplies := len(sentReplies)
	gotAICalls := aiCalls
	mu.Unlock()
	if gotReplies != 1 || gotAICalls != 1 {
		t.Fatalf("expected exactly 1 AI reply and 1 AI call, got replies=%d aiCalls=%d", gotReplies, gotAICalls)
	}

	// 3. Simulate GOWA echo webhook for AI's own outbound message -> must NOT flip ai_mode to manual!
	echoPayload := []byte(`{"id":"AI-ECHO-1001","chat_id":"628999000111@s.whatsapp.net","from":"6283197544429@s.whatsapp.net","is_from_me":true,"body":"Waalaikumsalam Kak Aldi, ada yang bisa kami bantu hari ini?"}`)
	_, _ = srv.processNativeGowaWebhook(ctx, "message", "wajoki2", echoPayload)

	var modeAfterEcho string
	_ = pool.QueryRow(ctx, `SELECT ai_mode FROM conversations WHERE id=$1`, autoConvID).Scan(&modeAfterEcho)
	if modeAfterEcho != "auto" {
		t.Fatalf("expected ai_mode to remain 'auto' after AI echo deduplication, got %q", modeAfterEcho)
	}
	_ = uuid.Nil
}
