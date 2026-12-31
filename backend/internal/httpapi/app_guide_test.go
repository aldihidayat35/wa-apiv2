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

func ensureTestGuideOwner(t *testing.T, pool interface {
	QueryRow(context.Context, string, ...any) interface{ Scan(...any) error }
}) *auth.Principal {
	t.Helper()
	var uid uuid.UUID
	var email, fullName string
	if err := pool.QueryRow(context.Background(), `SELECT id, email, full_name FROM users WHERE role='owner' ORDER BY created_at ASC LIMIT 1`).Scan(&uid, &email, &fullName); err != nil {
		t.Fatalf("expected seeded owner user in test DB: %v", err)
	}
	return &auth.Principal{UserID: uid, Role: "owner", Email: email, FullName: fullName}
}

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

	rawMD := "Buka [Halaman Katalog](/catalog), cek [Pengaturan](/settings), atau [Phish](https://evil.example) dan [Bad](/unknown)."
	ownerClean := sanitizeInlineMarkdownLinks(rawMD, "owner")
	if !strings.Contains(ownerClean, "[Halaman Katalog](/catalog)") || !strings.Contains(ownerClean, "[Pengaturan](/settings)") {
		t.Fatalf("owner should keep valid internal links, got %q", ownerClean)
	}
	if strings.Contains(ownerClean, "https://evil.example") || strings.Contains(ownerClean, "/unknown") {
		t.Fatalf("external/invalid links must be stripped, got %q", ownerClean)
	}
	workerClean := sanitizeInlineMarkdownLinks(rawMD, "worker")
	if strings.Contains(workerClean, "/catalog") || strings.Contains(workerClean, "/settings") {
		t.Fatalf("worker must NOT keep owner-only inline links, got %q", workerClean)
	}
}

func TestAppGuideMetaFallbackPersistenceAndEffects(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()
	srv.ensureAppGuideMessagesTable(ctx)

	var ownerID uuid.UUID
	var ownerEmail, ownerName string
	if err := pool.QueryRow(ctx, `SELECT id, email, full_name FROM users WHERE role='owner' ORDER BY created_at ASC LIMIT 1`).Scan(&ownerID, &ownerEmail, &ownerName); err != nil {
		t.Fatalf("load seeded owner: %v", err)
	}
	owner := &auth.Principal{UserID: ownerID, Role: "owner", Email: ownerEmail, FullName: ownerName}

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
	_, _ = pool.Exec(ctx, `DELETE FROM app_guide_messages WHERE user_id=$1`, ownerID)
	t.Cleanup(func() {
		srv.cfg.AIAPIKey = prevKey
		_, _ = pool.Exec(ctx, `DELETE FROM app_guide_messages WHERE user_id=$1`, ownerID)
		for k, raw := range saved {
			_, _ = pool.Exec(ctx, `
				INSERT INTO app_settings (key, value, updated_at) VALUES ($1, $2::jsonb, NOW())
				ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
			`, k, raw)
		}
	})

	// 1. Meta endpoint on /inbox returns contextual quick questions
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

	// 2. Ask exact user scenario: "bagaimana untuk menambahkan katalog"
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

	catAns, catSrc, catRoutes := ask("bagaimana untuk menambahkan katalog", "/dashboard")
	if catSrc != "manual_fallback" {
		t.Fatalf("expected manual_fallback, got %q", catSrc)
	}
	if !strings.Contains(catAns, "[Halaman Katalog](/catalog)") {
		t.Fatalf("expected inline link [Halaman Katalog](/catalog), got %q", catAns)
	}
	if !strings.Contains(catAns, "Efek / Dampak di Aplikasi") {
		t.Fatalf("expected Effects section in answer, got %q", catAns)
	}
	if len(catRoutes) == 0 || catRoutes[0].Path != "/catalog" {
		t.Fatalf("expected /catalog suggested route, got %+v", catRoutes)
	}

	// 3. Verify chat history persists across drawer close/reopen via GET /api/v1/ai/guide/messages
	listReq := httptest.NewRequest(http.MethodGet, "/api/v1/ai/guide/messages", nil)
	listReq = listReq.WithContext(auth.WithPrincipal(listReq.Context(), owner))
	listRec := httptest.NewRecorder()
	srv.handleListAppGuideMessages(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", listRec.Code, listRec.Body.String())
	}
	var listOut struct {
		Items []appGuideMessageDTO `json:"items"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listOut); err != nil {
		t.Fatalf("unmarshal list: %v", err)
	}
	if len(listOut.Items) != 2 || listOut.Items[0].Role != "user" || listOut.Items[1].Role != "assistant" {
		t.Fatalf("expected 2 persisted messages (user + assistant), got %+v", listOut.Items)
	}
	if !strings.Contains(listOut.Items[1].Content, "[Halaman Katalog](/catalog)") {
		t.Fatalf("expected persisted assistant message to retain inline link, got %q", listOut.Items[1].Content)
	}

	// 4. Verify DELETE /api/v1/ai/guide/messages clears persisted history cleanly
	delReq := httptest.NewRequest(http.MethodDelete, "/api/v1/ai/guide/messages", nil)
	delReq = delReq.WithContext(auth.WithPrincipal(delReq.Context(), owner))
	delRec := httptest.NewRecorder()
	srv.handleClearAppGuideMessages(delRec, delReq)
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete status=%d body=%s", delRec.Code, delRec.Body.String())
	}
	listRec2 := httptest.NewRecorder()
	srv.handleListAppGuideMessages(listRec2, listReq)
	_ = json.Unmarshal(listRec2.Body.Bytes(), &listOut)
	if len(listOut.Items) != 0 {
		t.Fatalf("expected 0 messages after reset, got %d", len(listOut.Items))
	}
}

func TestAppGuideLiveLLMAndUsageLogging(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()
	srv.ensureAppGuideMessagesTable(ctx)

	var ownerID uuid.UUID
	var ownerEmail, ownerName string
	if err := pool.QueryRow(ctx, `SELECT id, email, full_name FROM users WHERE role='owner' ORDER BY created_at ASC LIMIT 1`).Scan(&ownerID, &ownerEmail, &ownerName); err != nil {
		t.Fatalf("load seeded owner: %v", err)
	}
	owner := &auth.Principal{UserID: ownerID, Role: "owner", Email: ownerEmail, FullName: ownerName}

	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]any{
						"content": `{"answer":"1. Silakan buka [Halaman Katalog](/catalog), lalu klik **+ Tambah Layanan**.\n2. Cek juga [Evil](https://evil.example).\n\n**Efek / Dampak di Aplikasi:**\n• Layanan langsung dibaca AI.","suggested_routes":[{"path":"/catalog","label":"Katalog"},{"path":"/illegal-route","label":"Bad"}],"follow_up_questions":["Bagaimana SOP Cek AI?"]}`,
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
	_, _ = pool.Exec(ctx, `DELETE FROM app_guide_messages WHERE user_id=$1`, ownerID)

	t.Cleanup(func() {
		srv.cfg.AIBaseURL, srv.cfg.AIAPIKey, srv.cfg.AIModel = prevURL, prevKey, prevModel
		srv.cfg.AIGlobalEnabled, srv.cfg.AIMode = prevEnabled, prevMode
		_, _ = pool.Exec(ctx, `DELETE FROM app_guide_messages WHERE user_id=$1`, ownerID)
		_, _ = pool.Exec(ctx, `DELETE FROM ai_runs WHERE usage_purpose='app_guide'`)
		for k, raw := range saved {
			_, _ = pool.Exec(ctx, `
				INSERT INTO app_settings (key, value, updated_at) VALUES ($1, $2::jsonb, NOW())
				ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
			`, k, raw)
		}
	})

	b, _ := json.Marshal(map[string]any{
		"question":     "Cara menambahkan katalog layanan?",
		"current_path": "/catalog",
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
	if !strings.Contains(out.Answer, "[Halaman Katalog](/catalog)") || strings.Contains(out.Answer, "https://evil.example") {
		t.Fatalf("expected inline link kept & evil link stripped, got %q", out.Answer)
	}
	if len(out.SuggestedRoutes) != 1 || out.SuggestedRoutes[0].Path != "/catalog" {
		t.Fatalf("expected only /catalog after whitelist sanitization, got %+v", out.SuggestedRoutes)
	}
	var cnt int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM ai_runs WHERE usage_purpose='app_guide' AND tokens_in=320 AND tokens_out=90`).Scan(&cnt); err != nil || cnt != 1 {
		t.Fatalf("expected 1 ai_runs usage row for app_guide, got cnt=%d err=%v", cnt, err)
	}
	var msgCnt int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM app_guide_messages WHERE user_id=$1`, ownerID).Scan(&msgCnt); err != nil || msgCnt != 2 {
		t.Fatalf("expected 2 persisted messages in app_guide_messages, got %d err=%v", msgCnt, err)
	}
}
