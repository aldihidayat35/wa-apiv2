package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
	"github.com/projekgowa/app/internal/auth"
)

func TestAppGuideRoleIsolationAndRouteWhitelist(t *testing.T) {
	ownerTopics := appGuideTopicsForRole("owner")
	workerTopics := appGuideTopicsForRole("worker")
	affTopics := appGuideTopicsForRole("affiliate")

	if len(ownerTopics) < 15 {
		t.Fatalf("expected rich owner manual (>=15 topics), got %d", len(ownerTopics))
	}
	for _, wt := range workerTopics {
		if wt.Route == "/settings" || wt.Route == "/storage" || wt.Route == "/automation" {
			t.Errorf("worker must NOT see owner config topic %q (%s)", wt.Title, wt.Route)
		}
	}
	for _, at := range affTopics {
		if at.Route == "/inbox" || at.Route == "/settings" || at.Route == "/catalog" {
			t.Errorf("affiliate must NOT see owner/worker topic %q (%s)", at.Title, at.Route)
		}
	}

	dirtyRoutes := []ai.AppGuideRouteSuggestion{
		{Path: "/settings", Label: "Pengaturan"},
		{Path: "/automation", Label: "AI & Otomasi"},
		{Path: "https://evil.example/phish", Label: "Evil"},
		{Path: "/nonexistent-page", Label: "Invalid"},
		{Path: "/inbox", Label: "Inbox"},
	}
	if got := sanitizeAppGuideRoutes(dirtyRoutes, "worker"); len(got) != 1 || got[0].Path != "/inbox" {
		t.Fatalf("expected worker allowed routes=[/inbox], got %+v", got)
	}
	if got := sanitizeAppGuideRoutes(dirtyRoutes, "affiliate"); len(got) != 0 {
		t.Fatalf("expected affiliate allowed routes=[], got %+v", got)
	}
	if got := sanitizeAppGuideRoutes(dirtyRoutes, "owner"); len(got) != 3 {
		t.Fatalf("expected owner allowed 3 valid whitelisted routes, got %+v", got)
	}
}

func TestAppGuideMetaAndFallbackAsk(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()

	// Temporarily clear AI settings so fallback runs deterministically.
	saved := make(map[string]string)
	for _, k := range []string{"ai_global_enabled", "ai_mode", "ai_base_url", "ai_api_key", "ai_model"} {
		var raw []byte
		if pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key=$1`, k).Scan(&raw) == nil {
			saved[k] = string(raw)
		}
		_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key=$1`, k)
	}
	prevKey := srv.cfg.AIAPIKey
	srv.cfg.AIAPIKey = ""
	t.Cleanup(func() {
		srv.cfg.AIAPIKey = prevKey
		for k, raw := range saved {
			_, _ = pool.Exec(ctx, `
				INSERT INTO app_settings (key, value, updated_at) VALUES ($1, $2::jsonb, NOW())
				ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
			`, k, raw)
		}
	})

	owner := &auth.Principal{UserID: uuid.New(), Role: "owner", Email: "owner@test.local", FullName: "Owner"}

	// 1. Meta endpoint on /inbox returns contextual quick questions & live_state
	mReq := httptest.NewRequest(http.MethodGet, "/api/v1/ai/guide/meta?path=/inbox", nil)
	mReq = mReq.WithContext(auth.WithPrincipal(mReq.Context(), owner))
	mRec := httptest.NewRecorder()
	srv.handleGetAppGuideMeta(mRec, mReq)
	if mRec.Code != http.StatusOK {
		t.Fatalf("meta status=%d body=%s", mRec.Code, mRec.Body.String())
	}
	var meta struct {
		CurrentPageTitle string   `json:"current_page_title"`
		QuickQuestions   []string `json:"quick_questions"`
		Topics           []any    `json:"topics"`
	}
	if err := json.Unmarshal(mRec.Body.Bytes(), &meta); err != nil {
		t.Fatalf("unmarshal meta: %v", err)
	}
	if meta.CurrentPageTitle != "Chat / Inbox WhatsApp" || len(meta.QuickQuestions) == 0 || len(meta.Topics) < 15 {
		t.Fatalf("unexpected meta: %+v", meta)
	}

	// 2. Ask fallback questions
	ask := func(q, path string) (string, string, []ai.AppGuideRouteSuggestion) {
		b, _ := json.Marshal(map[string]any{"question": q, "current_path": path})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/ai/guide/ask", bytes.NewReader(b))
		req = req.WithContext(auth.WithPrincipal(req.Context(), owner))
		rec := httptest.NewRecorder()
		srv.handleAskAppGuide(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("ask(%q) status=%d body=%s", q, rec.Code, rec.Body.String())
		}
		var out struct {
			Answer          string                       `json:"answer"`
			Source          string                       `json:"source"`
			SuggestedRoutes []ai.AppGuideRouteSuggestion `json:"suggested_routes"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal ask: %v", err)
		}
		return out.Answer, out.Source, out.SuggestedRoutes
	}

	ans1, src1, rts1 := ask("cara kirim qris manual dari hp", "/inbox")
	if src1 != "manual_fallback" || !strings.Contains(ans1, "#pay") || len(rts1) == 0 {
		t.Fatalf("expected #pay guidance & route, got src=%q routes=%+v ans=%q", src1, rts1, ans1)
	}
	ans2, _, _ := ask("cara aktifkan mode dnd", "/dashboard")
	if !strings.Contains(strings.ToLower(ans2), "masa kerja") && !strings.Contains(strings.ToLower(ans2), "dnd") {
		t.Fatalf("expected DND guidance, got %q", ans2)
	}
	ans3, _, rts3 := ask("cara hapus media storage", "/storage")
	if !strings.Contains(strings.ToLower(ans3), "storage") || len(rts3) == 0 || rts3[0].Path != "/storage" {
		t.Fatalf("expected storage guidance & /storage route, got routes=%+v ans=%q", rts3, ans3)
	}
}

func TestAppGuideLiveLLMAndUsageLogging(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()

	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]any{
						"content": `{"answer":"1. Buka menu Katalog.\n2. Matikan toggle aktif pada layanan yang kosong.","suggested_routes":[{"path":"/catalog","label":"Katalog"},{"path":"/illegal-route","label":"Bad"}],"follow_up_questions":["Bagaimana SOP Cek AI?"]}`,
					},
				},
			},
			"usage": map[string]any{
				"prompt_tokens":     320,
				"completion_tokens": 90,
			},
		})
	}))
	defer mockAI.Close()

	saved := make(map[string]string)
	for _, k := range []string{"ai_global_enabled", "ai_mode", "ai_base_url", "ai_api_key", "ai_model"} {
		var raw []byte
		if pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key=$1`, k).Scan(&raw) == nil {
			saved[k] = string(raw)
		}
		_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key=$1`, k)
	}
	prevURL, prevKey, prevModel := srv.cfg.AIBaseURL, srv.cfg.AIAPIKey, srv.cfg.AIModel
	prevEnabled, prevMode := srv.cfg.AIGlobalEnabled, srv.cfg.AIMode
	srv.cfg.AIGlobalEnabled = true
	srv.cfg.AIMode = "live"
	srv.cfg.AIBaseURL = mockAI.URL
	srv.cfg.AIAPIKey = "test-guide-key"
	srv.cfg.AIModel = "glm-5.3-flash"

	t.Cleanup(func() {
		srv.cfg.AIBaseURL, srv.cfg.AIAPIKey, srv.cfg.AIModel = prevURL, prevKey, prevModel
		srv.cfg.AIGlobalEnabled, srv.cfg.AIMode = prevEnabled, prevMode
		_, _ = pool.Exec(ctx, `DELETE FROM ai_runs WHERE usage_purpose='app_guide'`)
		for k, raw := range saved {
			_, _ = pool.Exec(ctx, `
				INSERT INTO app_settings (key, value, updated_at) VALUES ($1, $2::jsonb, NOW())
				ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
			`, k, raw)
		}
	})

	owner := &auth.Principal{UserID: uuid.New(), Role: "owner", Email: "owner@test.local", FullName: "Owner"}
	b, _ := json.Marshal(map[string]any{
		"question":     "Cara menonaktifkan layanan yang stoknya kosong?",
		"current_path": "/catalog",
		"history":      []map[string]string{{"role": "user", "content": "halo"}, {"role": "assistant", "content": "hai"}},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/ai/guide/ask", bytes.NewReader(b))
	req = req.WithContext(auth.WithPrincipal(req.Context(), owner))
	rec := httptest.NewRecorder()
	srv.handleAskAppGuide(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var out struct {
		Answer            string                       `json:"answer"`
		Source            string                       `json:"source"`
		SuggestedRoutes   []ai.AppGuideRouteSuggestion `json:"suggested_routes"`
		FollowUpQuestions []string                     `json:"follow_up_questions"`
		TokensIn          int                          `json:"tokens_in"`
		TokensOut         int                          `json:"tokens_out"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if out.Source != "ai_live" || out.TokensIn != 320 || out.TokensOut != 90 {
		t.Fatalf("unexpected live response: %+v", out)
	}
	if len(out.SuggestedRoutes) != 1 || out.SuggestedRoutes[0].Path != "/catalog" {
		t.Fatalf("expected only /catalog after whitelist sanitization, got %+v", out.SuggestedRoutes)
	}
	var cnt int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM ai_runs WHERE usage_purpose='app_guide' AND tokens_in=320 AND tokens_out=90`).Scan(&cnt); err != nil || cnt != 1 {
		t.Fatalf("expected 1 ai_runs usage row for app_guide, got cnt=%d err=%v", cnt, err)
	}
}
