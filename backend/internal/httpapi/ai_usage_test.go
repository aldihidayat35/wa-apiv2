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

	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/auth"
)

func TestAIUsageReportAndNullableConversationScan(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()

	migPath := filepath.Join("..", "..", "migrations", "0030_ai_usage_tracking.sql")
	if sqlBytes, err := os.ReadFile(migPath); err == nil {
		if _, err := pool.Exec(ctx, string(sqlBytes)); err != nil {
			t.Fatalf("apply migration 0030 failed: %v", err)
		}
	}

	brandID := uuid.New()
	ownerID := uuid.New()
	custID := uuid.New()
	convID := uuid.New()

	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM ai_runs WHERE brand_id=$1`, brandID)
		_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, custID)
		_, _ = pool.Exec(ctx, `DELETE FROM brands WHERE id=$1`, brandID)
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id=$1`, ownerID)
	})

	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, full_name, role, password_hash) VALUES ($1,$2,'Owner Usage','owner','x')`, ownerID, "usage-"+uuid.NewString()[:6]+"@test.local"); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO brands (id, slug, name, is_active) VALUES ($1,$2,'Brand Usage',TRUE)`, brandID, "bu-"+uuid.NewString()[:6]); err != nil {
		t.Fatalf("insert brand: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO customers (id, brand_id, name, phone, wa_jid) VALUES ($1,$2,'Budi Usage','62811990011',$3)`, custID, brandID, "62811990011"+uuid.NewString()[:4]+"@s.whatsapp.net"); err != nil {
		t.Fatalf("insert customer: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode) VALUES ($1,$2,'dev-usage',$3,'auto')`, convID, brandID, custID); err != nil {
		t.Fatalf("insert conv: %v", err)
	}

	cidPtr := convID
	srv.recordAIUsage(ctx, aiUsageRecord{
		BrandID:        brandID,
		ConversationID: &cidPtr,
		ModelID:        "glm-5.3-flash",
		UsagePurpose:   "vision_payment_proof",
		UsageDetail:    "Baca bukti pembayaran · struk.jpg (status: berhasil, nominal: Rp10.000)",
		Intent:         "vision_payment_proof",
		TokensIn:       1000,
		TokensOut:      200,
		CostIDR:        2,
		LatencyMS:      1450,
		Status:         "sent",
	})
	srv.recordAIUsage(ctx, aiUsageRecord{
		BrandID:        brandID,
		ConversationID: &cidPtr,
		ModelID:        "glm-5.3-flash",
		UsagePurpose:   "chat_auto_reply",
		UsageDetail:    "Balas chat · Budi (payment_reported)",
		Intent:         "payment_reported",
		TokensIn:       11000,
		TokensOut:      400,
		CostIDR:        5,
		LatencyMS:      1900,
		Status:         "sent",
	})
	// Non-conversation call (conversation_id = NULL)
	srv.recordAIUsage(ctx, aiUsageRecord{
		BrandID:       brandID,
		ModelID:       "glm-5.3-flash",
		UsagePurpose:  "connection_test",
		UsageDetail:   "Tes koneksi SumoPod",
		Intent:        "connection_test",
		TokensIn:      50,
		TokensOut:     10,
		CostIDR:       1,
		LatencyMS:     520,
		Status:        "sent",
	})
	// 0-token fastpath
	srv.recordAIUsage(ctx, aiUsageRecord{
		BrandID:        brandID,
		ConversationID: &cidPtr,
		ModelID:        "status-fastpath",
		UsagePurpose:   "fastpath_0token",
		UsageDetail:    "Cek status instan",
		Intent:         "order_status_fastpath",
		Status:         "sent",
	})

	ownerPrincipal := &auth.Principal{UserID: ownerID, Role: "owner"}

	// 1. Default report excludes 0-token fastpath from items/breakdown, but counts saved_fastpath_calls in summary.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/ai/usage?range=7d&brand_id="+brandID.String(), nil)
	req = req.WithContext(auth.WithPrincipal(req.Context(), ownerPrincipal))
	rec := httptest.NewRecorder()
	srv.handleGetAIUsageReport(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /ai/usage failed: %d %s", rec.Code, rec.Body.String())
	}
	var rep struct {
		Summary struct {
			LLMCalls           int64 `json:"llm_calls"`
			VisionCalls        int64 `json:"vision_calls"`
			SavedFastpathCalls int64 `json:"saved_fastpath_calls"`
			TotalTokens        int64 `json:"total_tokens"`
			TotalCostIDR       int64 `json:"total_cost_idr"`
		} `json:"summary"`
		ByPurpose  []map[string]any `json:"by_purpose"`
		ByModel    []map[string]any `json:"by_model"`
		ByDay      []map[string]any `json:"by_day"`
		TotalItems int64            `json:"total_items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
		t.Fatalf("decode report: %v", err)
	}
	if rep.Summary.VisionCalls != 1 || rep.Summary.LLMCalls != 2 || rep.Summary.SavedFastpathCalls != 1 {
		t.Fatalf("unexpected call summary: %+v", rep.Summary)
	}
	if rep.Summary.TotalTokens != 12660 || rep.Summary.TotalCostIDR != 8 {
		t.Fatalf("unexpected token/cost totals: %+v", rep.Summary)
	}
	if rep.TotalItems != 3 {
		t.Fatalf("expected 3 billable items (excluding 0-token), got %d", rep.TotalItems)
	}

	// 2. Filtering by purpose=vision_payment_proof returns 1 item.
	reqV := httptest.NewRequest(http.MethodGet, "/api/v1/ai/usage?range=7d&brand_id="+brandID.String()+"&purpose=vision_payment_proof", nil)
	reqV = reqV.WithContext(auth.WithPrincipal(reqV.Context(), ownerPrincipal))
	recV := httptest.NewRecorder()
	srv.handleGetAIUsageReport(recV, reqV)
	var repV struct {
		TotalItems int64 `json:"total_items"`
	}
	_ = json.Unmarshal(recV.Body.Bytes(), &repV)
	if repV.TotalItems != 1 {
		t.Fatalf("expected 1 vision_payment_proof item, got %d", repV.TotalItems)
	}

	// 3. include_zero=true returns all 4 items.
	reqZ := httptest.NewRequest(http.MethodGet, "/api/v1/ai/usage?range=7d&brand_id="+brandID.String()+"&include_zero=true", nil)
	reqZ = reqZ.WithContext(auth.WithPrincipal(reqZ.Context(), ownerPrincipal))
	recZ := httptest.NewRecorder()
	srv.handleGetAIUsageReport(recZ, reqZ)
	var repZ struct {
		TotalItems int64 `json:"total_items"`
	}
	_ = json.Unmarshal(recZ.Body.Bytes(), &repZ)
	if repZ.TotalItems != 4 {
		t.Fatalf("expected 4 items with include_zero=true, got %d", repZ.TotalItems)
	}

	// 4. CSV Export.
	reqCSV := httptest.NewRequest(http.MethodGet, "/api/v1/ai/usage/export?range=7d&brand_id="+brandID.String(), nil)
	reqCSV = reqCSV.WithContext(auth.WithPrincipal(reqCSV.Context(), ownerPrincipal))
	recCSV := httptest.NewRecorder()
	srv.handleExportAIUsageCSV(recCSV, reqCSV)
	if recCSV.Code != http.StatusOK || !strings.Contains(recCSV.Body.String(), "vision_payment_proof") || !strings.Contains(recCSV.Body.String(), "Tes koneksi SumoPod") {
		t.Fatalf("CSV export invalid: code=%d body=%s", recCSV.Code, recCSV.Body.String())
	}

	// 5. handleListAIRuns must scan NULL conversation_id rows cleanly.
	reqRuns := httptest.NewRequest(http.MethodGet, "/api/v1/ai-runs", nil)
	reqRuns = reqRuns.WithContext(auth.WithPrincipal(reqRuns.Context(), ownerPrincipal))
	recRuns := httptest.NewRecorder()
	srv.handleListAIRuns(recRuns, reqRuns)
	if recRuns.Code != http.StatusOK {
		t.Fatalf("handleListAIRuns failed with NULL conversation_id: code=%d body=%s", recRuns.Code, recRuns.Body.String())
	}
}
