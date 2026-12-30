package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
	"github.com/projekgowa/app/internal/auth"
)

func TestIsPaymentProofCaptionAndMemoryRecall(t *testing.T) {
	proofYes := []string{
		"ini bukti pembayaran nya kak",
		"Bukti transfer DP",
		"bukti tf ya min",
		"sudah bayar kak ini ss transfernya",
		"struk qris",
	}
	for _, s := range proofYes {
		if !isPaymentProofCaption(s) {
			t.Errorf("expected isPaymentProofCaption(%q) = true", s)
		}
	}
	proofNo := []string{
		"ini soal UAS nya kak",
		"makalah bab 1-3",
		"",
		"revisi halaman 4 ya",
	}
	for _, s := range proofNo {
		if isPaymentProofCaption(s) {
			t.Errorf("expected isPaymentProofCaption(%q) = false", s)
		}
	}

	recallYes := []string{
		"cek chat kemarin dong kak",
		"baca ulang obrolan sebelumnya ya",
		"lihat file kemarin",
		"masih ingat bahasan dulu?",
		"orderan sebelumnya yang makalah itu",
		"sama kayak kemarin ya kak",
	}
	for _, s := range recallYes {
		if !isMemoryRecallRequested(s) {
			t.Errorf("expected isMemoryRecallRequested(%q) = true", s)
		}
	}
	recallNo := []string{
		"halo kak mau order makalah",
		"mana qris nya kak",
		"terima kasih banyak kak",
		"sudah bayar kak",
	}
	for _, s := range recallNo {
		if isMemoryRecallRequested(s) {
			t.Errorf("expected isMemoryRecallRequested(%q) = false", s)
		}
	}
}

func TestDeferredOrderRecordingMemoryResetAndPaymentProof(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()

	// Apply migration 0029 if test DB doesn't have it yet.
	migPath := filepath.Join("..", "..", "migrations", "0029_deferred_order_recording_and_memory_reset.sql")
	if sqlBytes, err := os.ReadFile(migPath); err == nil {
		if _, err := pool.Exec(ctx, string(sqlBytes)); err != nil {
			t.Fatalf("apply migration 0029 failed: %v", err)
		}
	}

	brandID := uuid.New()
	custID := uuid.New()
	convID := uuid.New()
	agentID := uuid.New()
	ownerID := uuid.New()
	deviceID := "dev-test-" + uuid.NewString()[:6]
	waJID := "62899" + uuid.NewString()[:8] + "@s.whatsapp.net"
	ownerPhone := "6281234567000"

	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM dp_verification_requests WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM payments WHERE order_id IN (SELECT id FROM orders WHERE conversation_id=$1)`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM allocations WHERE order_id IN (SELECT id FROM orders WHERE conversation_id=$1)`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM invoices WHERE order_id IN (SELECT id FROM orders WHERE conversation_id=$1)`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM conversation_pending_clarifications WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM order_briefs WHERE order_id IN (SELECT id FROM orders WHERE conversation_id=$1)`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM order_change_history WHERE order_id IN (SELECT id FROM orders WHERE conversation_id=$1)`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM assignments WHERE order_id IN (SELECT id FROM orders WHERE conversation_id=$1)`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM customer_order_counters WHERE brand_id=$1`, brandID)
		_, _ = pool.Exec(ctx, `DELETE FROM messages WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM ai_agent_memories WHERE customer_wa_jid=$1`, waJID)
		_, _ = pool.Exec(ctx, `DELETE FROM ai_agents WHERE id=$1`, agentID)
		_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, custID)
		_, _ = pool.Exec(ctx, `DELETE FROM services WHERE brand_id=$1`, brandID)
		_, _ = pool.Exec(ctx, `DELETE FROM brand_devices WHERE device_id=$1`, deviceID)
		_, _ = pool.Exec(ctx, `DELETE FROM brands WHERE id=$1`, brandID)
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id=$1`, ownerID)
	})

	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatalf("exec failed: %v\nSQL: %s", err, q)
		}
	}
	mustExec(`INSERT INTO users (id, email, full_name, role, password_hash) VALUES ($1,$2,'Owner Test','owner','x')`, ownerID, "owner-"+uuid.NewString()[:6]+"@test.local")
	mustExec(`INSERT INTO brands (id, slug, name, is_active) VALUES ($1,$2,'Brand Test',TRUE)`, brandID, "bt-"+uuid.NewString()[:6])
	mustExec(`INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2)`, deviceID, brandID)
	mustExec(`INSERT INTO ai_agents (id, slug, brand_id, name, is_active) VALUES ($1,$2,$3,'Agent Test',TRUE)`, agentID, "ag-"+uuid.NewString()[:6], brandID)
	mustExec(`INSERT INTO customers (id, brand_id, name, phone, wa_jid) VALUES ($1,$2,'Klien Test',$3,$4)`, custID, brandID, strings.TrimSuffix(waJID, "@s.whatsapp.net"), waJID)
	mustExec(`INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode) VALUES ($1,$2,$3,$4,'auto')`, convID, brandID, deviceID, custID)

	turnitinID := uuid.New()
	if err := pool.QueryRow(ctx, `SELECT id FROM services WHERE UPPER(code)='CEK-TURNITIN' AND brand_id=$1 LIMIT 1`, brandID).Scan(&turnitinID); err != nil {
		// Reuse existing CEK-TURNITIN's brand if global code is unique, otherwise insert CEK-TURNITIN on brandID.
		var existingBrand uuid.UUID
		if gerr := pool.QueryRow(ctx, `SELECT id, brand_id FROM services WHERE UPPER(code)='CEK-TURNITIN' LIMIT 1`).Scan(&turnitinID, &existingBrand); gerr == nil {
			// Match against exact typo-tolerant name via brand-scoped service using unique code CEK-TURNITIN-TEST?
			// Better: use exact name "Cek Turnitin" for matching test, or check typo-tolerant matching directly via default brand.
			_ = existingBrand
			turnitinID = uuid.New()
			mustExec(`
				INSERT INTO services (id, brand_id, code, name, category, base_price, is_active, is_fixed_price)
				VALUES ($1,$2,$3,'Cek Turnitin','plagiasi',10000,TRUE,TRUE)
			`, turnitinID, brandID, "CEK-TURNITIN-"+strings.ToUpper(uuid.NewString()[:4]))
		} else {
			mustExec(`
				INSERT INTO services (id, brand_id, code, name, category, base_price, is_active, is_fixed_price)
				VALUES ($1,$2,'CEK-TURNITIN','Cek Turnitin','plagiasi',10000,TRUE,TRUE)
			`, turnitinID, brandID)
		}
	}

	// 1. Pre-DP staging draft starts unrecorded with DRAFT- code and NULL client_order_number.
	draftID := uuid.New()
	_, err := pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, conversation_id, order_code, customer_id, service_id, title, status, payment_status, total_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount, agent_stage, is_recorded, client_order_number)
		VALUES ($1,$2,$3,$4,$5,NULL,'Tugas Custom','draft','unpaid',50000,50000,20,10000,0,50000,'MENUNGGU_BAYAR_DP',FALSE,NULL)
	`, draftID, brandID, convID, stagingOrderCode(draftID), custID)
	if err != nil {
		t.Fatalf("insert staging draft: %v", err)
	}
	invID := uuid.New()
	invCode := "INV-DP-" + strings.ToUpper(uuid.NewString()[:6])
	_, _ = pool.Exec(ctx, `INSERT INTO invoices (id, brand_id, order_id, invoice_code, invoice_type, amount, currency, status, provider) VALUES ($1,$2,$3,$4,'dp',10000,'IDR','pending','qris_manual_acc')`, invID, brandID, draftID, invCode)

	// Must appear as pending_draft, NOT in GET /api/v1/orders or loadClientHistoryContext!
	if pd := srv.loadConversationPendingDraft(ctx, convID); pd == nil || pd.ID != draftID {
		t.Fatalf("expected pending_draft=%s, got %+v", draftID, pd)
	}
	if hc := srv.loadClientHistoryContextForMessage(ctx, brandID, custID, convID, "halo kak", nil); len(hc.PastOrders) != 0 {
		t.Fatalf("expected 0 recorded past orders before DP ACC, got %d", len(hc.PastOrders))
	}
	reqList := httptest.NewRequest(http.MethodGet, "/api/v1/orders?brand_id="+brandID.String(), nil)
	reqList = reqList.WithContext(auth.WithPrincipal(reqList.Context(), &auth.Principal{UserID: ownerID, Role: "owner"}))
	recList := httptest.NewRecorder()
	srv.handleListOrders(recList, reqList)
	var listResp struct {
		Items []map[string]any `json:"items"`
	}
	_ = json.Unmarshal(recList.Body.Bytes(), &listResp)
	if len(listResp.Items) != 0 {
		t.Fatalf("expected GET /api/v1/orders to exclude unrecorded draft, got %d items", len(listResp.Items))
	}

	// 2. Stale "Tugas Custom" draft reconciles to "Cek Turnitin" when recent inbound mentions "cek turnitin" and client asks "mana qris nya kak".
	mustExec(`INSERT INTO messages (id, conversation_id, gateway_account, gateway_message_id, direction, origin, content_type, body, sent_at) VALUES ($1,$2,$3,$4,'inbound','customer','text','ini untuk cek turnitin ya kak',NOW())`, uuid.New(), convID, deviceID, "gw-tuerntin-"+uuid.NewString()[:6])
	s1Res, s1Err := srv.runStage1Turn(ctx, brandID, convID, custID, deviceID, waJID, "Klien", "msg-qris-1", "mana qris nya kak", nil, false)
	if s1Err != nil {
		t.Fatalf("runStage1Turn failed: %v", s1Err)
	}
	_ = s1Res
	var syncedTitle string
	var syncedSvc *uuid.UUID
	_ = pool.QueryRow(ctx, `SELECT title, service_id FROM orders WHERE id=$1`, draftID).Scan(&syncedTitle, &syncedSvc)
	if syncedTitle != "Cek Turnitin" || syncedSvc == nil || *syncedSvc != turnitinID {
		t.Fatalf("expected stale Tugas Custom draft synced to Cek Turnitin (%s), got title=%q svc=%v", turnitinID, syncedTitle, syncedSvc)
	}

	// 3. Payment callback atomically promotes DRAFT-... -> ORD-YYYY-NNN-XXX with is_recorded=TRUE & client_order_number=1.
	payRes, code, perr := srv.processPaymentCallback(ctx, paymentHookPayload{
		Provider:        "owner_wa_acc",
		ProviderEventID: "EV-" + uuid.NewString(),
		ProviderTxRef:   "TX-" + uuid.NewString(),
		InvoiceCode:     invCode,
		Amount:          10000,
		Currency:        "IDR",
		Status:          "paid",
	}, []byte(`{}`))
	if perr != nil || code != http.StatusOK {
		t.Fatalf("processPaymentCallback failed: code=%d err=%v", code, perr)
	}
	var promotedRec bool
	var promotedCode string
	var promotedNum int
	_ = pool.QueryRow(ctx, `SELECT is_recorded, order_code, COALESCE(client_order_number,0) FROM orders WHERE id=$1`, draftID).Scan(&promotedRec, &promotedCode, &promotedNum)
	if !promotedRec || !strings.HasPrefix(promotedCode, "ORD-") || promotedNum != 1 {
		t.Fatalf("expected promoted order is_recorded=true ORD-... #1, got rec=%v code=%q num=%d (payRes=%+v)", promotedRec, promotedCode, promotedNum, payRes)
	}
	if pd := srv.loadConversationPendingDraft(ctx, convID); pd != nil {
		t.Fatalf("expected pending_draft cleared after promotion, got %+v", pd)
	}

	// 4. Multi-order clarification must be skipped for pure payment_proof attachments.
	secondOrdID := uuid.New()
	_, _ = pool.Exec(ctx, `INSERT INTO orders (id, brand_id, conversation_id, order_code, customer_id, service_id, title, status, payment_status, total_amount, net_amount, paid_amount, remaining_amount, is_recorded, client_order_number) VALUES ($1,$2,$3,$4,$5,$6,'Makalah Kedua','active','dp_paid',25000,25000,15000,10000,TRUE,2)`, secondOrdID, brandID, convID, "ORD-2026-999-TST", custID, turnitinID)
	fa := srv.analyzeBatchAttachments(ctx, brandID, convID, custID, "ini bukti pembayaran nya kak", []chatAttachmentRow{{
		ID:           uuid.New(),
		Filename:     "bukti.jpg",
		MediaType:    "image",
		DetectedKind: "image",
		InferredRole: "payment_proof",
		RoleReason:   "bukti pembayaran terdeteksi",
		Caption:      "ini bukti pembayaran nya kak",
	}})
	if fa.NeedsOrderClarification {
		t.Fatalf("expected NeedsOrderClarification=false for payment_proof image with 2 active orders, got true (%q)", fa.ClarificationReply)
	}

	// 5. Late payment proof arriving within 30m after verified ACC gets warm confirmation reply.
	verID := uuid.New()
	_, _ = pool.Exec(ctx, `
		INSERT INTO dp_verification_requests (id, brand_id, order_id, conversation_id, invoice_id, expected_amount, status, notify_device_id, notify_gateway_message_id, verified_at)
		VALUES ($1,$2,$3,$4,$5,10000,'verified',$6,$7,NOW())
	`, verID, brandID, draftID, convID, invID, deviceID, "notif-"+uuid.NewString()[:6])
	handled, lateReply, _ := srv.tryHandleLatePaymentProofAfterACC(ctx, brandID, convID, deviceID, waJID, &paymentProofAlertPayload{
		Analysis: &ai.PaymentProofAnalysis{Status: "berhasil", Amount: 10000},
	}, false)
	if !handled || !strings.Contains(strings.ToLower(lateReply), "sudah terkonfirmasi") {
		t.Fatalf("expected late payment proof handled warmly, got handled=%v reply=%q", handled, lateReply)
	}
	_ = ownerPhone

	// 6. Flexible Reset Memori AI & Pulihkan Memori.
	mustExec(`INSERT INTO messages (id, conversation_id, gateway_account, gateway_message_id, direction, origin, content_type, body, sent_at) VALUES ($1,$2,$3,$4,'inbound','customer','text','pesan lama sebelum reset',NOW() - interval '2 minutes')`, uuid.New(), convID, deviceID, "gw-old-"+uuid.NewString()[:6])
	mustExec(`INSERT INTO ai_agent_memories (id, agent_id, customer_wa_jid, customer_name, memory_key, memory_value, source) VALUES ($1,$2,$3,'Klien','gaya_bahasa','suka singkat','auto')`, uuid.New(), agentID, waJID)

	bodyReset, _ := json.Marshal(map[string]any{"mode": "reset"})
	reqR := httptest.NewRequest(http.MethodPost, "/api/v1/inbox/conversations/"+convID.String()+"/memory-reset", bytes.NewReader(bodyReset))
	reqR = reqR.WithContext(auth.WithPrincipal(reqR.Context(), &auth.Principal{UserID: ownerID, Role: "owner"}))
	resp, code, aerr := srv.applyConversationMemoryAction(ctx, convID, brandID, waJID, &ownerID, "reset")
	if aerr != nil || code != http.StatusOK || resp["status"] != "reset" {
		t.Fatalf("memory reset failed: code=%d err=%v resp=%+v", code, aerr, resp)
	}
	// Default load hides pre-reset messages, orders, and archived memories.
	hcAfterReset := srv.loadClientHistoryContextForMessage(ctx, brandID, custID, convID, "halo kak mau tanya", nil)
	if hcAfterReset.MemoryRecallActive {
		t.Fatalf("expected MemoryRecallActive=false for normal greeting")
	}
	if len(hcAfterReset.Messages) != 0 {
		t.Fatalf("expected 0 pre-reset messages after reset, got %d", len(hcAfterReset.Messages))
	}
	retAfterReset := srv.retrieveAgentContextWithOptions(ctx, agentID, waJID, "halo", nil, false)
	if len(retAfterReset.CustomerMemories) != 0 {
		t.Fatalf("expected 0 active memories after reset, got %+v", retAfterReset.CustomerMemories)
	}

	// Explicit recall cue automatically opens pre-reset messages, orders, and archived memories!
	hcRecall := srv.loadClientHistoryContextForMessage(ctx, brandID, custID, convID, "cek chat kemarin dong kak", nil)
	if !hcRecall.MemoryRecallActive {
		t.Fatalf("expected MemoryRecallActive=true on recall cue")
	}
	if len(hcRecall.Messages) == 0 || len(hcRecall.PastOrders) == 0 {
		t.Fatalf("expected recall cue to surface pre-reset msgs & orders, got msgs=%d orders=%d", len(hcRecall.Messages), len(hcRecall.PastOrders))
	}
	retRecall := srv.retrieveAgentContextWithOptions(ctx, agentID, waJID, "cek chat kemarin", nil, true)
	if len(retRecall.CustomerMemories) == 0 {
		t.Fatalf("expected archived memories included when recall active")
	}

	// Restore brings full memory back permanently.
	respRest, codeRest, rerr := srv.applyConversationMemoryAction(ctx, convID, brandID, waJID, &ownerID, "restore")
	if rerr != nil || codeRest != http.StatusOK || respRest["status"] != "restored" {
		t.Fatalf("memory restore failed: code=%d err=%v", codeRest, rerr)
	}
	hcRestored := srv.loadClientHistoryContextForMessage(ctx, brandID, custID, convID, "halo kak", nil)
	if len(hcRestored.Messages) == 0 {
		t.Fatalf("expected pre-reset messages visible after restore")
	}
	_ = time.Second
}

func TestDiscardOrderDraftWithPendingDPVerification(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()
	brandID := srv.ensureDefaultBrand(ctx)

	var ownerID uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE role='owner' AND is_active=TRUE ORDER BY created_at ASC LIMIT 1`).Scan(&ownerID); err != nil {
		t.Fatalf("find owner user: %v", err)
	}
	custID, convID, orderID, invID, dvID, remID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	phone := "628319" + strings.ReplaceAll(uuid.NewString(), "-", "")[:7]
	devID := "dev-disc-" + uuid.NewString()[:4]

	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM owner_call_reminders WHERE id=$1`, remID)
		_, _ = pool.Exec(ctx, `DELETE FROM dp_verification_requests WHERE id=$1`, dvID)
		_, _ = pool.Exec(ctx, `DELETE FROM invoices WHERE id=$1`, invID)
		_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE id=$1`, orderID)
		_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, custID)
		_, _ = pool.Exec(ctx, `DELETE FROM brand_devices WHERE device_id=$1`, devID)
	})

	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, devID, brandID)
	if _, err := pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed) VALUES ($1,$2,$3,$4,'Draft Cancel','dc')`, custID, brandID, phone+"@s.whatsapp.net", phone); err != nil {
		t.Fatalf("insert customer: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode, chat_version) VALUES ($1,$2,$3,$4,'auto',1)`, convID, brandID, devID, custID); err != nil {
		t.Fatalf("insert conv: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, conversation_id, order_code, customer_id, title, status, payment_status, total_amount, net_amount, dp_amount, paid_amount, remaining_amount, agent_stage, is_recorded)
		VALUES ($1,$2,$3,$4,$5,'Paket Cek Turnitin + Cek AI','draft','unpaid',20000,20000,20000,0,20000,'MENUNGGU_VERIFIKASI_OWNER',FALSE)
	`, orderID, brandID, convID, stagingOrderCode(orderID), custID); err != nil {
		t.Fatalf("insert draft order: %v", err)
	}
	_, _ = pool.Exec(ctx, `UPDATE conversations SET active_order_id=$2 WHERE id=$1`, convID, orderID)
	if _, err := pool.Exec(ctx, `
		INSERT INTO invoices (id, brand_id, order_id, invoice_code, invoice_type, amount, currency, status, provider, payment_url, expires_at)
		VALUES ($1,$2,$3,$4,'full',20000,'IDR','pending','qris_manual_acc','http://x',NOW()+interval '1 day')
	`, invID, brandID, orderID, "INV-DISC-"+uuid.NewString()[:6]); err != nil {
		t.Fatalf("insert invoice: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO dp_verification_requests (id, brand_id, order_id, conversation_id, invoice_id, expected_amount, status, notify_device_id, notify_gateway_message_id)
		VALUES ($1,$2,$3,$4,$5,20000,'pending',$6,$7)
	`, dvID, brandID, orderID, convID, invID, devID, "notif-disc-"+uuid.NewString()[:6]); err != nil {
		t.Fatalf("insert dp_verification_requests: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO owner_call_reminders (id, source_type, source_id, brand_id, conversation_id, owner_phone, device_id, due_at, status)
		VALUES ($1,'dp_verification',$2,$3,$4,'6281200000000',$5,NOW()+interval '10 minutes','pending')
	`, remID, dvID, brandID, convID, devID); err != nil {
		t.Fatalf("insert owner_call_reminders: %v", err)
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/orders/"+orderID.String()+"/draft", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", orderID.String())
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
	req = req.WithContext(auth.WithPrincipal(req.Context(), &auth.Principal{UserID: ownerID, Role: "owner", FullName: "Owner"}))
	rec := httptest.NewRecorder()

	srv.handleDiscardOrderDraft(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var ordStatus string
	var ordStage *string
	_ = pool.QueryRow(ctx, `SELECT status, agent_stage FROM orders WHERE id=$1`, orderID).Scan(&ordStatus, &ordStage)
	if ordStatus != "cancelled" || ordStage != nil {
		t.Fatalf("expected order cancelled with NULL agent_stage, got status=%q stage=%v", ordStatus, ordStage)
	}
	var invStatus, dvStatus, remStatus string
	_ = pool.QueryRow(ctx, `SELECT status FROM invoices WHERE id=$1`, invID).Scan(&invStatus)
	_ = pool.QueryRow(ctx, `SELECT status FROM dp_verification_requests WHERE id=$1`, dvID).Scan(&dvStatus)
	_ = pool.QueryRow(ctx, `SELECT status FROM owner_call_reminders WHERE id=$1`, remID).Scan(&remStatus)
	if invStatus != "cancelled" || dvStatus != "cancelled" || remStatus != "cancelled" {
		t.Fatalf("expected cancelled statuses, got inv=%q dv=%q rem=%q", invStatus, dvStatus, remStatus)
	}
	var activeOID *uuid.UUID
	_ = pool.QueryRow(ctx, `SELECT active_order_id FROM conversations WHERE id=$1`, convID).Scan(&activeOID)
	if activeOID != nil {
		t.Fatalf("expected conversations.active_order_id NULL, got %v", activeOID)
	}
}
