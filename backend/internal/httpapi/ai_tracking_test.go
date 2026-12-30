package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
	"github.com/projekgowa/app/internal/auth"
)

func TestAITrackingLifecycleAndAPI(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()

	migPath := filepath.Join("..", "..", "migrations", "0040_ai_live_traces.sql")
	if sqlBytes, err := os.ReadFile(migPath); err == nil {
		if _, err := pool.Exec(ctx, string(sqlBytes)); err != nil {
			t.Fatalf("apply migration 0040: %v", err)
		}
	}

	brandID := srv.ensureDefaultBrand(ctx)
	var ownerID uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE role='owner' AND is_active=TRUE ORDER BY created_at ASC LIMIT 1`).Scan(&ownerID); err != nil {
		t.Fatalf("find owner: %v", err)
	}
	principal := &auth.Principal{UserID: ownerID, Role: "owner", FullName: "Owner Trace"}

	var ids []uuid.UUID
	t.Cleanup(func() {
		for _, id := range ids {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_live_traces WHERE id=$1`, id)
			srv.aiTraceMu.Lock()
			delete(srv.aiTraces, id)
			srv.aiTraceMu.Unlock()
		}
	})

	// 1. Completed chat trace with thinking/reasoning & analysis
	t1 := srv.startAITrace(ctx, aiTraceStartParams{
		BrandID:      brandID,
		DeviceID:     "dev-trk-1",
		CustomerName: "Budi Trace",
		WAJID:        "628123456789@s.whatsapp.net",
		Kind:         "chat_reply",
		Title:        "Membalas chat Budi Trace · berapa cek turnitin?",
		ModelID:      "glm-5.3-flash",
		InputPreview: "berapa cek turnitin?",
	})
	ids = append(ids, t1)
	srv.traceStepStart(ctx, t1, "thinking", "thinking", "AI Thinking & Reasoning (glm-5.3-flash)", "Menyusun balasan")
	srv.traceSetMeta(ctx, t1, func(d *aiLiveTraceDTO) {
		d.Intent = "ask_price"
		d.TokensIn = 800
		d.TokensOut = 120
		d.CostIDR = 3
		d.ReasoningText = "Klien bertanya harga Cek Turnitin dari katalog aktif."
		d.Analysis = &ai.ResponseAnalysis{
			ClientGoal:    "Menanyakan harga Cek Turnitin",
			VerifiedFacts: []string{"Cek Turnitin Rp10.000/dokumen"},
			Decision:      "Jawab singkat harga katalog",
		}
	})
	srv.traceStepUpdate(ctx, t1, "thinking", "done", "Intent: ask_price")
	srv.finishAITrace(ctx, t1, "completed", "Bisa Kak, Cek Turnitin Rp10.000/dokumen.", "")

	// 2. Failed vision trace with exact error reason
	t2 := srv.startAITrace(ctx, aiTraceStartParams{
		BrandID:      brandID,
		DeviceID:     "dev-trk-1",
		CustomerName: "Sari Vision",
		Kind:         "vision_image",
		Title:        "Analisis Gambar · soal_uas.jpg",
		InputPreview: "ini soalnya kak",
	})
	ids = append(ids, t2)
	srv.traceStepStart(ctx, t2, "vision_1", "vision", "AI Vision · Analisis Gambar", "soal_uas.jpg")
	srv.traceStepUpdate(ctx, t2, "vision_1", "failed", "SumoPod HTTP 429 rate limit")
	srv.finishAITrace(ctx, t2, "failed", "", "SumoPod HTTP 429 rate limit")

	// 3. Running trace (MUST survive DELETE /ai/traces)
	t3 := srv.startAITrace(ctx, aiTraceStartParams{
		BrandID:      brandID,
		DeviceID:     "dev-trk-1",
		CustomerName: "Andi Live",
		Kind:         "chat_reply",
		Title:        "Sedang memproses · halo kak",
	})
	ids = append(ids, t3)

	callHandler := func(method, target string, fn http.HandlerFunc, routeID string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, nil)
		if routeID != "" {
			rctx := chi.NewRouteContext()
			rctx.URLParams.Add("id", routeID)
			req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
		}
		req = req.WithContext(auth.WithPrincipal(req.Context(), principal))
		rec := httptest.NewRecorder()
		fn(rec, req)
		return rec
	}

	// Filter status=failed
	recFail := callHandler(http.MethodGet, "/api/v1/ai/traces?status=failed&kind=vision_image&q=soal_uas", srv.handleListAITraces, "")
	if recFail.Code != http.StatusOK {
		t.Fatalf("list failed traces HTTP %d: %s", recFail.Code, recFail.Body.String())
	}
	var failResp struct {
		Items []aiLiveTraceDTO `json:"items"`
	}
	if err := json.Unmarshal(recFail.Body.Bytes(), &failResp); err != nil {
		t.Fatalf("decode fail list: %v", err)
	}
	if len(failResp.Items) != 1 || failResp.Items[0].ID != t2 || !strings.Contains(failResp.Items[0].ErrorReason, "429") {
		t.Fatalf("unexpected failed trace list: %+v", failResp.Items)
	}

	// Get detail for completed trace (reasoning + analysis preserved)
	recGet := callHandler(http.MethodGet, "/api/v1/ai/traces/"+t1.String(), srv.handleGetAITrace, t1.String())
	if recGet.Code != http.StatusOK {
		t.Fatalf("get trace HTTP %d: %s", recGet.Code, recGet.Body.String())
	}
	var got aiLiveTraceDTO
	_ = json.Unmarshal(recGet.Body.Bytes(), &got)
	if got.ReasoningText == "" || got.Analysis == nil || got.Analysis.ClientGoal == "" || len(got.Steps) != 1 {
		t.Fatalf("expected reasoning + analysis + steps preserved, got %+v", got)
	}

	// Clear finished traces while preserving running trace t3
	recClr := callHandler(http.MethodDelete, "/api/v1/ai/traces", srv.handleClearAITraces, "")
	if recClr.Code != http.StatusOK {
		t.Fatalf("clear traces HTTP %d: %s", recClr.Code, recClr.Body.String())
	}
	var stillRunning int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM ai_live_traces WHERE id=$1 AND status='running'`, t3).Scan(&stillRunning)
	if stillRunning != 1 {
		t.Fatalf("expected running trace t3 preserved after clear, got %d", stillRunning)
	}
	var goneFinished int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM ai_live_traces WHERE id IN ($1,$2)`, t1, t2).Scan(&goneFinished)
	if goneFinished != 0 {
		t.Fatalf("expected finished traces t1,t2 cleared, got %d", goneFinished)
	}
}
