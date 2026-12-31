package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
	"github.com/projekgowa/app/internal/auth"
)

func TestNormalizeOpenAICompatBaseURL(t *testing.T) {
	cases := []struct {
		in       string
		wantBase string
		wantRoot string
	}{
		{"https://ai.sumopod.com", "https://ai.sumopod.com/v1", "https://ai.sumopod.com"},
		{"https://ai.sumopod.com/v1/", "https://ai.sumopod.com/v1", "https://ai.sumopod.com"},
		{"https://ai.sumopod.com/v1/chat/completions", "https://ai.sumopod.com/v1", "https://ai.sumopod.com"},
		{"https://generativelanguage.googleapis.com/v1beta/openai", "https://generativelanguage.googleapis.com/v1beta/openai", "https://generativelanguage.googleapis.com"},
		{"https://generativelanguage.googleapis.com/v1beta/openai/chat/completions", "https://generativelanguage.googleapis.com/v1beta/openai", "https://generativelanguage.googleapis.com"},
		{"https://openrouter.ai/api/v1/chat/completions", "https://openrouter.ai/api/v1", "https://openrouter.ai"},
		{"https://api.groq.com/openai/v1", "https://api.groq.com/openai/v1", "https://api.groq.com"},
		{"https://open.bigmodel.cn/api/paas/v4/", "https://open.bigmodel.cn/api/paas/v4", "https://open.bigmodel.cn"},
		{"", "https://ai.sumopod.com/v1", "https://ai.sumopod.com"},
	}
	for _, tc := range cases {
		gotBase, gotRoot := ai.NormalizeOpenAICompatBaseURL(tc.in)
		if gotBase != tc.wantBase || gotRoot != tc.wantRoot {
			t.Errorf("NormalizeOpenAICompatBaseURL(%q) = (%q, %q), want (%q, %q)", tc.in, gotBase, gotRoot, tc.wantBase, tc.wantRoot)
		}
	}
}

func TestAIModelsCRUDAndMultiProviderRouting(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()
	srv.ensureAIModelsTables(ctx)
	srv.ensureAppGuideMessagesTable(ctx)

	var ownerID uuid.UUID
	var ownerEmail, ownerName string
	if err := pool.QueryRow(ctx, `SELECT id, email, full_name FROM users WHERE role='owner' ORDER BY created_at ASC LIMIT 1`).Scan(&ownerID, &ownerEmail, &ownerName); err != nil {
		t.Fatalf("load seeded owner: %v", err)
	}
	owner := &auth.Principal{UserID: ownerID, Role: "owner", Email: ownerEmail, FullName: ownerName}

	var mu sync.Mutex
	var serverBAuth, serverBModel string
	serverBHits := 0
	mockServerA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "model-a-resolved",
			"choices": []map[string]any{
				{"message": map[string]any{"content": "OK"}},
			},
			"usage": map[string]any{"prompt_tokens": 100, "completion_tokens": 20},
		})
	}))
	defer mockServerA.Close()

	mockServerB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		serverBHits++
		serverBAuth = r.Header.Get("Authorization")
		serverBModel = body.Model
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": body.Model,
			"choices": []map[string]any{
				{
					"message": map[string]any{
						"content": `{"answer":"1. Buka [Halaman Katalog](/catalog).\n\n**Efek / Dampak di Aplikasi:**\n• Langsung terbaca AI.","suggested_routes":[{"path":"/catalog","label":"Katalog"}],"follow_up_questions":["Cara edit harga?"]}`,
					},
				},
			},
			"usage": map[string]any{"prompt_tokens": 200, "completion_tokens": 50},
		})
	}))
	defer mockServerB.Close()

	// Snapshot settings so we restore cleanly.
	savedSettings := make(map[string]string)
	for _, k := range []string{"ai_global_enabled", "ai_mode", "ai_base_url", "ai_api_key", "ai_model"} {
		var raw []byte
		if pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key=$1`, k).Scan(&raw) == nil {
			savedSettings[k] = string(raw)
		}
		_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key=$1`, k)
	}
	prevURL, prevKey, prevModel := srv.cfg.AIBaseURL, srv.cfg.AIAPIKey, srv.cfg.AIModel
	prevMode, prevEnabled := srv.cfg.AIMode, srv.cfg.AIGlobalEnabled
	srv.cfg.AIMode = "live"
	srv.cfg.AIGlobalEnabled = true
	srv.cfg.AIBaseURL = mockServerA.URL
	srv.cfg.AIAPIKey = "sk-global-secret-key"
	srv.cfg.AIModel = "glm-5.3-flash"

	var modelAID, modelBID string
	t.Cleanup(func() {
		if modelAID != "" {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_models WHERE id = $1`, modelAID)
		}
		if modelBID != "" {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_models WHERE id = $1`, modelBID)
		}
		_, _ = pool.Exec(ctx, `DELETE FROM app_guide_messages WHERE user_id = $1`, ownerID)
		_, _ = pool.Exec(ctx, `DELETE FROM ai_runs WHERE usage_purpose IN ('app_guide','connection_test')`)
		srv.cfg.AIBaseURL, srv.cfg.AIAPIKey, srv.cfg.AIModel = prevURL, prevKey, prevModel
		srv.cfg.AIMode, srv.cfg.AIGlobalEnabled = prevMode, prevEnabled
		for k, raw := range savedSettings {
			_, _ = pool.Exec(ctx, `
				INSERT INTO app_settings (key, value, updated_at) VALUES ($1, $2::jsonb, NOW())
				ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
			`, k, raw)
		}
	})

	doReq := func(handler http.HandlerFunc, method, path, chiID string, payload any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if payload != nil {
			_ = json.NewEncoder(&buf).Encode(payload)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Content-Type", "application/json")
		ctx := auth.WithPrincipal(req.Context(), owner)
		if chiID != "" {
			rctx := chi.NewRouteContext()
			rctx.URLParams.Add("id", chiID)
			ctx = context.WithValue(ctx, chi.RouteCtxKey, rctx)
		}
		req = req.WithContext(ctx)
		rr := httptest.NewRecorder()
		handler(rr, req)
		return rr
	}

	// 1. Create Model A (custom key + pricing on Server A)
	rrA := doReq(srv.handleCreateAIModel, http.MethodPost, "/api/v1/ai/models", "", map[string]any{
		"name":                   "Model Chat A",
		"provider":               "openai",
		"base_url":               mockServerA.URL,
		"api_key":                "sk-model-a-secret-999",
		"model_id":               "chat-model-a",
		"reasoning_effort":       "medium",
		"supports_vision":        false,
		"input_price_per_1m_usd": 2.0,
		"output_price_per_1m_usd": 4.0,
	})
	if rrA.Code != http.StatusCreated {
		t.Fatalf("create model A failed: %d %s", rrA.Code, rrA.Body.String())
	}
	var respA struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rrA.Body.Bytes(), &respA)
	modelAID = respA.ID

	// 2. Create Model B (custom key on Server B, supports vision)
	rrB := doReq(srv.handleCreateAIModel, http.MethodPost, "/api/v1/ai/models", "", map[string]any{
		"name":            "Model Guide & Vision B",
		"provider":        "gemini",
		"base_url":        mockServerB.URL + "/v1beta/openai",
		"api_key":         "sk-model-b-secret-777",
		"model_id":        "gemini-2.5-flash",
		"supports_vision": true,
	})
	if rrB.Code != http.StatusCreated {
		t.Fatalf("create model B failed: %d %s", rrB.Code, rrB.Body.String())
	}
	var respB struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rrB.Body.Bytes(), &respB)
	modelBID = respB.ID

	// 3. List must NEVER leak raw API keys
	rrList := doReq(srv.handleListAIModels, http.MethodGet, "/api/v1/ai/models", "", nil)
	if rrList.Code != http.StatusOK {
		t.Fatalf("list models failed: %d %s", rrList.Code, rrList.Body.String())
	}
	bodyStr := rrList.Body.String()
	if strings.Contains(bodyStr, "sk-model-a-secret-999") || strings.Contains(bodyStr, "sk-model-b-secret-777") {
		t.Fatalf("raw API key leaked in GET /api/v1/ai/models: %s", bodyStr)
	}

	// 4. PUT without api_key must preserve existing key on Model A
	rrUpd := doReq(srv.handleUpdateAIModel, http.MethodPut, "/api/v1/ai/models/"+modelAID, modelAID, map[string]any{
		"name": "Model Chat A Updated",
	})
	if rrUpd.Code != http.StatusOK {
		t.Fatalf("update model A failed: %d %s", rrUpd.Code, rrUpd.Body.String())
	}
	gotA, _ := srv.getAIModelByID(ctx, uuid.MustParse(modelAID))
	if gotA.APIKey != "sk-model-a-secret-999" {
		t.Fatalf("expected PUT without api_key to preserve secret key, got %q", gotA.APIKey)
	}

	// 5. Assign app_guide and vision_payment to Model B
	rrMap := doReq(srv.handleUpdateFeatureModels, http.MethodPut, "/api/v1/ai/feature-models", "", map[string]any{
		"mappings": map[string]string{
			"app_guide":      modelBID,
			"vision_payment": modelBID,
		},
	})
	if rrMap.Code != http.StatusOK {
		t.Fatalf("update feature models failed: %d %s", rrMap.Code, rrMap.Body.String())
	}

	// 6. Verify resolver routing precedence
	rGuide := srv.resolveAIModelForFeature(ctx, "app_guide", "")
	if rGuide.Source != "feature_route" || rGuide.ModelID != "gemini-2.5-flash" || rGuide.APIKey != "sk-model-b-secret-777" {
		t.Fatalf("unexpected app_guide resolution: %+v", rGuide)
	}
	rVision := srv.resolveAIModelForFeature(ctx, "vision_payment", "")
	if rVision.Source != "feature_route" || rVision.ModelID != "gemini-2.5-flash" || !rVision.SupportsVision {
		t.Fatalf("unexpected vision_payment resolution: %+v", rVision)
	}
	rCopilot := srv.resolveAIModelForFeature(ctx, "admin_copilot", "")
	if rCopilot.Source != "default_model" && rCopilot.Source != "global_fallback" {
		t.Fatalf("expected unassigned admin_copilot to use default/fallback, got %+v", rCopilot)
	}
	rOverrideUUID := srv.resolveAIModelForFeature(ctx, "chat_reply", modelAID)
	if rOverrideUUID.Source != "agent_override" || rOverrideUUID.ModelID != "chat-model-a" || rOverrideUUID.APIKey != "sk-model-a-secret-999" {
		t.Fatalf("unexpected UUID agent_override resolution: %+v", rOverrideUUID)
	}
	rLegacy := srv.resolveAIModelForFeature(ctx, "chat_reply", "glm-5.2")
	if rLegacy.Source != "agent_override" || rLegacy.ModelID != "glm-5.2" || rLegacy.APIKey != "sk-global-secret-key" {
		t.Fatalf("unexpected legacy agent_override resolution: %+v", rLegacy)
	}

	// 7. Live POST /api/v1/ai/guide/ask must actually hit Server B with key B and model B
	rrGuide := doReq(srv.handleAskAppGuide, http.MethodPost, "/api/v1/ai/guide/ask", "", map[string]any{
		"question":     "bagaimana untuk menambahkan katalog",
		"current_path": "/dashboard",
	})
	if rrGuide.Code != http.StatusOK {
		t.Fatalf("guide ask failed: %d %s", rrGuide.Code, rrGuide.Body.String())
	}
	mu.Lock()
	hits, authHdr, mdl := serverBHits, serverBAuth, serverBModel
	mu.Unlock()
	if hits != 1 || authHdr != "Bearer sk-model-b-secret-777" || mdl != "gemini-2.5-flash" {
		t.Fatalf("expected guide to route to Model B server, got hits=%d auth=%q model=%q", hits, authHdr, mdl)
	}

	// 8. Test saved model A (uses Server A + custom pricing)
	rrTest := doReq(srv.handleTestSavedAIModel, http.MethodPost, "/api/v1/ai/models/"+modelAID+"/test", modelAID, nil)
	if rrTest.Code != http.StatusOK {
		t.Fatalf("test saved model A failed: %d %s", rrTest.Code, rrTest.Body.String())
	}
	var testRes ai.ConnectionTestResult
	_ = json.Unmarshal(rrTest.Body.Bytes(), &testRes)
	if !testRes.OK || testRes.CostIDR != 5 { // (100/1e6*2 + 20/1e6*4)*16500 = 4.62 -> 5
		t.Fatalf("unexpected test result / custom pricing for model A: %+v", testRes)
	}

	// 9. Test draft model reusing existing Model A key
	rrDraft := doReq(srv.handleTestDraftAIModel, http.MethodPost, "/api/v1/ai/models/test-draft", "", map[string]any{
		"existing_model_id": modelAID,
		"model_id":          "chat-model-a",
	})
	if rrDraft.Code != http.StatusOK {
		t.Fatalf("test-draft model A failed: %d %s", rrDraft.Code, rrDraft.Body.String())
	}

	// 10. Deleting Model B resets app_guide assignment back to default cleanly
	rrDel := doReq(srv.handleDeleteAIModel, http.MethodDelete, "/api/v1/ai/models/"+modelBID, modelBID, nil)
	if rrDel.Code != http.StatusOK {
		t.Fatalf("delete model B failed: %d %s", rrDel.Code, rrDel.Body.String())
	}
	modelBID = ""
	rAfterDel := srv.resolveAIModelForFeature(ctx, "app_guide", "")
	if rAfterDel.Source != "default_model" && rAfterDel.Source != "global_fallback" {
		t.Fatalf("expected app_guide to fall back after Model B deleted, got %+v", rAfterDel)
	}
}
