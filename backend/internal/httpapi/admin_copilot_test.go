package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/projekgowa/app/internal/ai"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/config"
	"github.com/projekgowa/app/internal/gateway"
	"github.com/projekgowa/app/internal/ws"
)

func setupAdminCopilotTestEnv(t *testing.T) (*Server, *pgxpool.Pool, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID, func()) {
	t.Helper()
	cfg, err := config.Load("../../../.env.dev", "../../.env.dev", ".env.dev")
	if err != nil {
		t.Fatalf("config load: %v", err)
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		t.Fatalf("pg connect: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Skipf("postgres unavailable: %v", err)
	}

	brandID := uuid.New()
	userID := uuid.New()
	custID := uuid.New()
	convID := uuid.New()
	svcID := uuid.New()
	devID := "sim-copilot-" + brandID.String()[:6]

	_, err = pool.Exec(ctx, `INSERT INTO brands (id, slug, name, tagline, color_token, is_default, is_active) VALUES ($1,$2,'TestCopilot','test','mint',FALSE,TRUE)`,
		brandID, "copilot-"+brandID.String()[:8])
	if err != nil {
		t.Fatalf("insert brand: %v", err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO users (id, email, full_name, password_hash, role, is_active) VALUES ($1,$2,'Owner Copilot','x','owner',TRUE)`,
		userID, "copilot-"+userID.String()[:8]+"@test.local")
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name) VALUES ($1,$2,$3,$4,'Budi Santoso')`,
		custID, brandID, "6287799991111@s.whatsapp.net", "6287799991111")
	if err != nil {
		t.Fatalf("insert customer: %v", err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, customer_id, gateway_device_id, ai_mode, chat_version) VALUES ($1,$2,$3,$4,'manual',1)`,
		convID, brandID, custID, devID)
	if err != nil {
		t.Fatalf("insert conversation: %v", err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO services (id, brand_id, code, name, category, base_price, duration_days, revision_limit, is_fixed_price, is_active) VALUES ($1,$2,$3,'Makalah Akademik','akademik',40000,3,1,TRUE,TRUE)`,
		svcID, brandID, "MKL-"+svcID.String()[:6])
	if err != nil {
		t.Fatalf("insert service: %v", err)
	}
	_, _ = pool.Exec(ctx, `INSERT INTO messages (id, conversation_id, gateway_account, gateway_message_id, direction, origin, body) VALUES ($1,$2,$3,$4,'inbound','customer','Kak revisi artikel: istilah asing selain Inggris di-italic ya, deadline besok siang.')`,
		uuid.New(), convID, devID, "CP-IN-"+uuid.NewString()[:6])

	authSvc := auth.NewService(pool, time.Hour, false)
	gw := gateway.NewSimulatorGateway(devID, "+628111222333")
	srv := NewServer(cfg, pool, authSvc, gw, ws.NewHub())

	cleanup := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM admin_copilot_messages WHERE brand_id=$1`, brandID)
		_, _ = pool.Exec(ctx, `DELETE FROM ai_runs WHERE brand_id=$1`, brandID)
		_, _ = pool.Exec(ctx, `DELETE FROM revision_approval_requests WHERE brand_id=$1`, brandID)
		_, _ = pool.Exec(ctx, `DELETE FROM order_briefs WHERE order_id IN (SELECT id FROM orders WHERE brand_id=$1)`, brandID)
		_, _ = pool.Exec(ctx, `DELETE FROM quote_versions WHERE order_id IN (SELECT id FROM orders WHERE brand_id=$1)`, brandID)
		_, _ = pool.Exec(ctx, `DELETE FROM invoices WHERE order_id IN (SELECT id FROM orders WHERE brand_id=$1)`, brandID)
		_, _ = pool.Exec(ctx, `DELETE FROM assignments WHERE order_id IN (SELECT id FROM orders WHERE brand_id=$1)`, brandID)
		_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE brand_id=$1`, brandID)
		_, _ = pool.Exec(ctx, `DELETE FROM services WHERE brand_id=$1`, brandID)
		_, _ = pool.Exec(ctx, `DELETE FROM messages WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, custID)
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id=$1`, userID)
		_, _ = pool.Exec(ctx, `DELETE FROM brands WHERE id=$1`, brandID)
		pool.Close()
	}
	return srv, pool, brandID, userID, custID, convID, svcID, cleanup
}

func doCopilotActionReq(srv *Server, userID, msgID uuid.UUID, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/inbox/admin-copilot/messages/"+msgID.String()+"/action", bytes.NewReader(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", msgID.String())
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
	req = req.WithContext(auth.WithPrincipal(req.Context(), &auth.Principal{UserID: userID, Role: "owner"}))
	rec := httptest.NewRecorder()
	srv.handleAdminCopilotAction(rec, req)
	return rec
}

func TestAdminCopilot_GeneralQuestionNoActionAndUsageTracked(t *testing.T) {
	srv, pool, brandID, userID, _, convID, _, cleanup := setupAdminCopilotTestEnv(t)
	defer cleanup()

	srv.adminCopilotFn = func(_ context.Context, req ai.AdminCopilotRequest) (ai.AdminCopilotResponse, error) {
		if len(req.ChatMessages) == 0 {
			t.Fatalf("expected chat messages in copilot context")
		}
		return ai.AdminCopilotResponse{
			Answer:    "Klien meminta revisi italic untuk istilah asing selain Inggris dengan deadline besok siang.",
			ModelID:   "mock-glm",
			TokensIn:  120,
			TokensOut: 35,
			CostIDR:   5,
		}, nil
	}

	b, _ := json.Marshal(map[string]any{"conversation_id": convID.String(), "question": "Ringkas chat ini"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/inbox/admin-copilot/ask", bytes.NewReader(b))
	req = req.WithContext(auth.WithPrincipal(req.Context(), &auth.Principal{UserID: userID, Role: "owner"}))
	rec := httptest.NewRecorder()
	srv.handleAskAdminCopilot(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("ask failed status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		AssistantMessage adminCopilotMsgDTO `json:"assistant_message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.AssistantMessage.ActionStatus != "none" || resp.AssistantMessage.ProposedAction != nil {
		t.Fatalf("expected no action on general question, got %+v", resp.AssistantMessage)
	}

	var usageCount int
	_ = pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM ai_runs WHERE brand_id=$1 AND usage_purpose='admin_copilot'`, brandID).Scan(&usageCount)
	if usageCount != 1 {
		t.Fatalf("expected 1 ai_runs row with usage_purpose=admin_copilot, got %d", usageCount)
	}
}

func TestAdminCopilot_RecordRevisionOrderlessAndZeroWA(t *testing.T) {
	srv, pool, _, userID, _, convID, _, cleanup := setupAdminCopilotTestEnv(t)
	defer cleanup()
	ctx := context.Background()

	var beforeOut int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=$1 AND direction='outbound'`, convID).Scan(&beforeOut)

	srv.adminCopilotFn = func(_ context.Context, _ ai.AdminCopilotRequest) (ai.AdminCopilotResponse, error) {
		return ai.AdminCopilotResponse{
			Answer: "Ditemukan 1 poin revisi italic untuk istilah asing.",
			ProposedAction: &ai.AdminCopilotProposedAction{
				Type:            "record_revision",
				Title:           "Revisi Artikel Jurnal",
				RevisionSummary: "1. Italic-kan seluruh istilah asing selain bahasa Inggris (klien Budi Santoso 6287799991111).",
				DeadlineNote:    "Besok siang",
			},
			ModelID:   "mock-glm",
			TokensIn:  100,
			TokensOut: 50,
		}, nil
	}

	b, _ := json.Marshal(map[string]any{"conversation_id": convID.String(), "question": "Tolong analisis revisinya"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/inbox/admin-copilot/ask", bytes.NewReader(b))
	req = req.WithContext(auth.WithPrincipal(req.Context(), &auth.Principal{UserID: userID, Role: "owner"}))
	rec := httptest.NewRecorder()
	srv.handleAskAdminCopilot(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("ask failed status=%d body=%s", rec.Code, rec.Body.String())
	}
	var askResp struct {
		AssistantMessage adminCopilotMsgDTO `json:"assistant_message"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &askResp)
	if askResp.AssistantMessage.ActionStatus != "pending" || askResp.AssistantMessage.ProposedAction == nil {
		t.Fatalf("expected pending record_revision action, got %+v", askResp.AssistantMessage)
	}

	actBody, _ := json.Marshal(map[string]any{"decision": "apply"})
	actRec := doCopilotActionReq(srv, userID, askResp.AssistantMessage.ID, actBody)
	if actRec.Code != http.StatusOK {
		t.Fatalf("apply revision failed status=%d body=%s", actRec.Code, actRec.Body.String())
	}

	var status, summary string
	var ordID *uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT status, order_id, revision_summary FROM revision_approval_requests WHERE conversation_id=$1 LIMIT 1`, convID).Scan(&status, &ordID, &summary); err != nil {
		t.Fatalf("expected approved revision row, err=%v", err)
	}
	if status != "approved" || ordID != nil {
		t.Fatalf("expected orderless approved revision, got status=%s order_id=%v", status, ordID)
	}
	if strings.Contains(summary, "Budi Santoso") || strings.Contains(summary, "6287799991111") {
		t.Fatalf("expected PII stripped from revision summary, got %q", summary)
	}

	var afterOut int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=$1 AND direction='outbound'`, convID).Scan(&afterOut)
	if afterOut != beforeOut {
		t.Fatalf("must send ZERO outbound WA messages, before=%d after=%d", beforeOut, afterOut)
	}
}

func TestAdminCopilot_RecordOrderWithEditOverrideAndZeroWA(t *testing.T) {
	srv, pool, _, userID, _, convID, svcID, cleanup := setupAdminCopilotTestEnv(t)
	defer cleanup()
	ctx := context.Background()

	var beforeOut int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=$1 AND direction='outbound'`, convID).Scan(&beforeOut)

	srv.adminCopilotFn = func(_ context.Context, _ ai.AdminCopilotRequest) (ai.AdminCopilotResponse, error) {
		return ai.AdminCopilotResponse{
			Answer: "Ada order Makalah Akademik yang belum tercatat.",
			ProposedAction: &ai.AdminCopilotProposedAction{
				Type:          "record_order",
				ServiceID:     svcID.String(),
				ServiceName:   "Makalah Akademik",
				Title:         "Makalah Etika Digital",
				Notes:         "- Minimal 10 halaman\n- Daftar pustaka APA 7\n- Klien Budi Santoso",
				PriceTotal:    40000,
				DPAmount:      12000,
				PaymentStatus: "unpaid",
				DeadlineNote:  "Jumat malam",
			},
			ModelID: "mock-glm",
		}, nil
	}

	b, _ := json.Marshal(map[string]any{"conversation_id": convID.String(), "question": "Analisis order"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/inbox/admin-copilot/ask", bytes.NewReader(b))
	req = req.WithContext(auth.WithPrincipal(req.Context(), &auth.Principal{UserID: userID, Role: "owner"}))
	rec := httptest.NewRecorder()
	srv.handleAskAdminCopilot(rec, req)
	var askResp struct {
		AssistantMessage adminCopilotMsgDTO `json:"assistant_message"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &askResp)

	// Override price & payment status (inline edit)
	actBody, _ := json.Marshal(map[string]any{
		"decision": "apply",
		"override": map[string]any{
			"service_id":     svcID.String(),
			"title":          "Makalah Etika Digital Final",
			"price_total":    45000,
			"dp_amount":      15000,
			"payment_status": "dp_paid",
			"notes":          "- Minimal 12 halaman\n- APA 7 (Budi Santoso)",
			"deadline_note":  "Sabtu pagi",
		},
	})
	actRec := doCopilotActionReq(srv, userID, askResp.AssistantMessage.ID, actBody)
	if actRec.Code != http.StatusOK {
		t.Fatalf("apply order failed status=%d body=%s", actRec.Code, actRec.Body.String())
	}

	var status, payStatus, summary string
	var netAmt, paidAmt, remAmt int64
	var isRecorded bool
	if err := pool.QueryRow(ctx, `
		SELECT status, payment_status, net_amount, paid_amount, remaining_amount, is_recorded, summary_text
		FROM orders WHERE conversation_id=$1 LIMIT 1
	`, convID).Scan(&status, &payStatus, &netAmt, &paidAmt, &remAmt, &isRecorded, &summary); err != nil {
		t.Fatalf("expected recorded order, err=%v", err)
	}
	if !isRecorded || status != "active" || payStatus != "dp_paid" || netAmt != 45000 || paidAmt != 15000 || remAmt != 30000 {
		t.Fatalf("unexpected order fields recorded=%v status=%s pay=%s net=%d paid=%d rem=%d", isRecorded, status, payStatus, netAmt, paidAmt, remAmt)
	}
	if strings.Contains(summary, "Budi Santoso") {
		t.Fatalf("expected PII stripped from order summary, got %q", summary)
	}

	var afterOut int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=$1 AND direction='outbound'`, convID).Scan(&afterOut)
	if afterOut != beforeOut {
		t.Fatalf("must send ZERO outbound WA messages, before=%d after=%d", beforeOut, afterOut)
	}
}

func TestAdminCopilot_DismissAndPreventDoubleApply(t *testing.T) {
	srv, pool, _, userID, _, convID, _, cleanup := setupAdminCopilotTestEnv(t)
	defer cleanup()
	ctx := context.Background()

	srv.adminCopilotFn = func(_ context.Context, _ ai.AdminCopilotRequest) (ai.AdminCopilotResponse, error) {
		return ai.AdminCopilotResponse{
			Answer: "Ada usulan revisi minor.",
			ProposedAction: &ai.AdminCopilotProposedAction{
				Type:            "record_revision",
				Title:           "Revisi Minor",
				RevisionSummary: "1. Perbaiki spasi paragraf.",
			},
			ModelID: "mock-glm",
		}, nil
	}

	b, _ := json.Marshal(map[string]any{"conversation_id": convID.String(), "question": "Cek revisi"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/inbox/admin-copilot/ask", bytes.NewReader(b))
	req = req.WithContext(auth.WithPrincipal(req.Context(), &auth.Principal{UserID: userID, Role: "owner"}))
	rec := httptest.NewRecorder()
	srv.handleAskAdminCopilot(rec, req)
	var askResp struct {
		AssistantMessage adminCopilotMsgDTO `json:"assistant_message"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &askResp)

	disRec := doCopilotActionReq(srv, userID, askResp.AssistantMessage.ID, []byte(`{"decision":"dismiss"}`))
	if disRec.Code != http.StatusOK {
		t.Fatalf("dismiss failed status=%d body=%s", disRec.Code, disRec.Body.String())
	}
	var revCount int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM revision_approval_requests WHERE conversation_id=$1`, convID).Scan(&revCount)
	if revCount != 0 {
		t.Fatalf("expected 0 revisions after dismiss, got %d", revCount)
	}

	// Second apply MUST return 409 Conflict
	reRec := doCopilotActionReq(srv, userID, askResp.AssistantMessage.ID, []byte(`{"decision":"apply"}`))
	if reRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on double apply after dismiss, got %d body=%s", reRec.Code, reRec.Body.String())
	}
}

func TestAdminCopilot_PersistClearAndOnDemandVisionDetection(t *testing.T) {
	if questionRequestsImageAnalysis("tolong ringkas revisi klien") {
		t.Fatalf("expected false for text-only revision question")
	}
	if !questionRequestsImageAnalysis("cek screenshot bukti transfer terakhir") {
		t.Fatalf("expected true for screenshot question")
	}
	if !questionRequestsImageAnalysis("apa isi gambar yang dikirim klien?") {
		t.Fatalf("expected true for gambar question")
	}

	srv, pool, _, userID, _, convID, _, cleanup := setupAdminCopilotTestEnv(t)
	defer cleanup()

	srv.adminCopilotFn = func(_ context.Context, _ ai.AdminCopilotRequest) (ai.AdminCopilotResponse, error) {
		return ai.AdminCopilotResponse{Answer: "Ringkasan siap.", ModelID: "mock-glm"}, nil
	}
	b, _ := json.Marshal(map[string]any{"conversation_id": convID.String(), "question": "Ringkas dong"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/inbox/admin-copilot/ask", bytes.NewReader(b))
	req = req.WithContext(auth.WithPrincipal(req.Context(), &auth.Principal{UserID: userID, Role: "owner"}))
	rec := httptest.NewRecorder()
	srv.handleAskAdminCopilot(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("ask failed: %d", rec.Code)
	}

	// GET returns 2 persisted turns
	greq := httptest.NewRequest(http.MethodGet, "/api/v1/inbox/admin-copilot/messages?conversation_id="+convID.String(), nil)
	grec := httptest.NewRecorder()
	srv.handleListAdminCopilotMessages(grec, greq)
	if grec.Code != http.StatusOK {
		t.Fatalf("GET failed: %d", grec.Code)
	}
	var listResp struct {
		Messages []adminCopilotMsgDTO `json:"messages"`
	}
	_ = json.Unmarshal(grec.Body.Bytes(), &listResp)
	if len(listResp.Messages) != 2 {
		t.Fatalf("expected 2 persisted messages, got %d", len(listResp.Messages))
	}

	// DELETE clears only copilot history
	dreq := httptest.NewRequest(http.MethodDelete, "/api/v1/inbox/admin-copilot/messages?conversation_id="+convID.String(), nil)
	drec := httptest.NewRecorder()
	srv.handleClearAdminCopilotMessages(drec, dreq)
	if drec.Code != http.StatusOK {
		t.Fatalf("DELETE failed: %d", drec.Code)
	}
	var left int
	_ = pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM admin_copilot_messages WHERE conversation_id=$1`, convID).Scan(&left)
	if left != 0 {
		t.Fatalf("expected 0 copilot messages after delete, got %d", left)
	}
	var waMsgs int
	_ = pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM messages WHERE conversation_id=$1`, convID).Scan(&waMsgs)
	if waMsgs == 0 {
		t.Fatalf("clearing copilot history must NEVER delete WA messages!")
	}
}
