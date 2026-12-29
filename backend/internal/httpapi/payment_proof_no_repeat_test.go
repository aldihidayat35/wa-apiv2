package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
)

func TestPaymentProofNoRepeatAndActiveOrderInstruction(t *testing.T) {
	// 1. Unit checks for batch attachment guard & active order instruction detection
	bText := debouncedBatch{
		Messages: []debouncedMessage{{ID: uuid.New(), GatewayMessageID: "MSG-TEXT-1", Body: "Pakai filter exclude bibliography"}},
	}
	if batchContainsGatewayMessageID(bText, "MSG-PROOF-OLD") {
		t.Fatalf("expected batchContainsGatewayMessageID to be false for pure text message")
	}
	if !batchContainsGatewayMessageID(bText, "MSG-TEXT-1") {
		t.Fatalf("expected batchContainsGatewayMessageID to be true for matching message ID")
	}
	if !isActiveOrderAdditionalInstruction("Pakai Filter ini ya kak semuanya di aktifin\n1.Exclude Quotes (Kutipan), 2.Exclude Bibliography (Daftar Pustaka), dan 3.Exclude Small Matches (Kecocokan Kecil)") {
		t.Fatalf("expected Turnitin filter instruction to be detected as additional instruction")
	}
	if isActiveOrderAdditionalInstruction("Apakah sudah ya kak?") {
		t.Fatalf("expected progress inquiry NOT to be classified as additional instruction")
	}
	if isActiveOrderAdditionalInstruction("Ok makasih kak") {
		t.Fatalf("expected short thanks NOT to be classified as additional instruction")
	}

	// 2. DB Integration tests reproducing exact chat 6283838812694
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()
	brandID := uuid.MustParse("00000000-0000-4000-8000-000000000101")

	dev := "dev-ppnr-" + uuid.NewString()[:4]
	phone := fmt.Sprintf("62838%08d", time.Now().UnixNano()%100000000)
	waJID := phone + "@s.whatsapp.net"
	custID := uuid.New()
	convID := uuid.New()
	ordID := uuid.New()
	invID := uuid.New()
	verID := uuid.New()
	proofAttID := uuid.New()
	docAttID := uuid.New()

	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM ai_runs WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM chat_attachments WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM order_briefs WHERE order_id=$1`, ordID)
		_, _ = pool.Exec(ctx, `DELETE FROM dp_verification_requests WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM invoices WHERE order_id=$1`, ordID)
		_, _ = pool.Exec(ctx, `DELETE FROM messages WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE id=$1`, ordID)
		_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, custID)
		_, _ = pool.Exec(ctx, `DELETE FROM brand_devices WHERE device_id=$1`, dev)
	})

	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, dev, brandID)
	if _, err := pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed) VALUES ($1,$2,$3,$4,'QQ Test','qq')`, custID, brandID, waJID, phone); err != nil {
		t.Fatalf("insert customer: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode, chat_version) VALUES ($1,$2,$3,$4,'auto',1)`, convID, brandID, dev, custID); err != nil {
		t.Fatalf("insert conversation: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, customer_id, conversation_id, order_code, title, status, payment_status, total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount, agent_stage, is_recorded, summary_text)
		VALUES ($1,$2,$3,$4,'ORD-TEST-PPNR','Cek Turnitin','active','paid_full',10000,0,10000,100,10000,10000,0,'DIPROSES',TRUE,'Layanan: Cek Turnitin')
	`, ordID, brandID, custID, convID); err != nil {
		t.Fatalf("insert order: %v", err)
	}
	_, _ = pool.Exec(ctx, `
		INSERT INTO invoices (id, brand_id, order_id, invoice_code, invoice_type, amount, currency, status, provider, payment_url, expires_at)
		VALUES ($1,$2,$3,'INV-FULL-PPNR','full',10000,'IDR','paid','qris_manual_acc','http://x',NOW()+interval '1 day')
	`, invID, brandID, ordID)
	_, _ = pool.Exec(ctx, `
		INSERT INTO dp_verification_requests (id, brand_id, order_id, conversation_id, invoice_id, expected_amount, status, notify_device_id, notify_gateway_message_id, verified_at)
		VALUES ($1,$2,$3,$4,$5,10000,'verified',$6,'notif-ppnr',NOW() - interval '2 minutes')
	`, verID, brandID, ordID, convID, invID, dev)

	pagesJSON, _ := json.Marshal([]AttachmentPage{{Page: 1, Heading: "Bukti Pembayaran", Text: "Bukti pembayaran terdeteksi (status: berhasil, nominal: Rp10.000, kanal: ShopeePay)", Method: "vision"}})
	_, _ = pool.Exec(ctx, `
		INSERT INTO chat_attachments (id, brand_id, device_id, conversation_id, customer_id, gateway_message_id, media_type, detected_kind, filename, mime_type, caption, processing_status, inferred_role, role_reason, extracted_pages, page_count, word_count, received_at)
		VALUES ($1,$2,$3,$4,$5,'GW-PROOF-1','image','image','bukti.jpg','image/jpeg','Ini yg kak untuk bukti tfnya','complete','payment_proof','bukti pembayaran terdeteksi',$6,1,10,NOW() - interval '3 minutes')
	`, proofAttID, brandID, dev, convID, custID, pagesJSON)
	_, _ = pool.Exec(ctx, `
		INSERT INTO chat_attachments (id, brand_id, device_id, conversation_id, customer_id, gateway_message_id, media_type, detected_kind, filename, mime_type, processing_status, inferred_role, role_reason, page_count, word_count, received_at)
		VALUES ($1,$2,$3,$4,$5,'GW-DOC-1','document','docx','skripsi.docx','application/vnd.openxmlformats-officedocument.wordprocessingml.document','complete','main_material','dokumen tugas',5,1000,NOW() - interval '3 minutes')
	`, docAttID, brandID, dev, convID, custID)

	filterMsg := "Pakai Filter ini ya kak semuanya di aktifin\n1.Exclude Quotes (Kutipan), 2.Exclude Bibliography (Daftar Pustaka), dan 3.Exclude Small Matches (Kecocokan Kecil)"

	// A. loadAttachmentsForBatch MUST exclude old payment_proof when text mentions "Daftar Pustaka"
	loaded := srv.loadAttachmentsForBatch(ctx, brandID, convID, debouncedBatch{
		Messages: []debouncedMessage{{ID: uuid.New(), GatewayMessageID: "GW-FILTER-1", Body: filterMsg}},
	}, filterMsg)
	for _, a := range loaded {
		if a.ID == proofAttID || a.InferredRole == "payment_proof" {
			t.Fatalf("loadAttachmentsForBatch leaked historical payment_proof attachment %s", a.ID)
		}
	}

	// B. applySmartImageGateAndVision MUST return nil proof payload when given an already-analyzed payment_proof row
	_, proofOut := srv.applySmartImageGateAndVision(ctx, brandID, convID, custID, dev, waJID, filterMsg, []chatAttachmentRow{{
		ID:               proofAttID,
		DeviceID:         dev,
		GatewayMessageID: "GW-PROOF-1",
		MediaType:        "image",
		DetectedKind:     "image",
		Caption:          "Ini yg kak untuk bukti tfnya",
		InferredRole:     "payment_proof",
		Pages:            []AttachmentPage{{Page: 1, Heading: "Bukti Pembayaran", Text: "status: berhasil", Method: "vision"}},
	}}, false, 0)
	if proofOut != nil {
		t.Fatalf("expected nil proof payload for already-analyzed payment_proof image, got %+v", proofOut)
	}

	// C. Additional instruction on DIPROSES order MUST record to orders.summary_text + order_briefs and NOT mention payment
	handled, reply := srv.tryHandleActiveOrderAdditionalInstruction(ctx, brandID, convID, custID, dev, waJID, "QQ Test", filterMsg, "GW-FILTER-1", false)
	if !handled {
		t.Fatalf("expected tryHandleActiveOrderAdditionalInstruction to handle Turnitin filter message")
	}
	lowReply := strings.ToLower(reply)
	if strings.Contains(lowReply, "bukti") || strings.Contains(lowReply, "pembayaran") || strings.Contains(lowReply, "terkonfirmasi") {
		t.Fatalf("additional instruction reply must NOT mention payment/proof: %q", reply)
	}
	var updatedSum string
	_ = pool.QueryRow(ctx, `SELECT summary_text FROM orders WHERE id=$1`, ordID).Scan(&updatedSum)
	if !strings.Contains(updatedSum, "Exclude Bibliography") {
		t.Fatalf("expected orders.summary_text to include Turnitin filter instruction, got %q", updatedSum)
	}
	var briefSum string
	_ = pool.QueryRow(ctx, `SELECT worker_visible_summary FROM order_briefs WHERE order_id=$1 ORDER BY version DESC LIMIT 1`, ordID).Scan(&briefSum)
	if !strings.Contains(briefSum, "Exclude Small Matches") {
		t.Fatalf("expected order_briefs.worker_visible_summary to include Turnitin filter instruction, got %q", briefSum)
	}

	// D. Duplicate tryHandleLatePaymentProofAfterACC guard: only reply ONCE per verified payment
	h1, r1, _ := srv.tryHandleLatePaymentProofAfterACC(ctx, brandID, convID, dev, waJID, &paymentProofAlertPayload{
		Analysis: &ai.PaymentProofAnalysis{Status: "berhasil", Amount: 10000},
	}, false)
	if !h1 || !strings.Contains(strings.ToLower(r1), "sudah terkonfirmasi") {
		t.Fatalf("expected first late payment proof ack to succeed, got handled=%v reply=%q", h1, r1)
	}
	_, _ = pool.Exec(ctx, `
		INSERT INTO ai_runs (id, brand_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, status)
		VALUES ($1,$2,$3,1,'payment-proof-late-ack','v1','late_payment_proof_ack',$4,'{}'::jsonb,'sent')
	`, uuid.New(), brandID, convID, r1)

	h2, r2, _ := srv.tryHandleLatePaymentProofAfterACC(ctx, brandID, convID, dev, waJID, &paymentProofAlertPayload{
		Analysis: &ai.PaymentProofAnalysis{Status: "berhasil", Amount: 10000},
	}, false)
	if h2 || r2 != "" {
		t.Fatalf("expected second late payment proof ack to be suppressed, got handled=%v reply=%q", h2, r2)
	}

	// E. Migration 0037 idempotency check
	migPath := filepath.Join("..", "..", "migrations", "0037_no_payment_repetition_and_active_instructions_kb.sql")
	sqlBytes, err := os.ReadFile(migPath)
	if err != nil {
		t.Fatalf("read migration 0037: %v", err)
	}
	for i := 0; i < 2; i++ {
		if _, err := pool.Exec(ctx, string(sqlBytes)); err != nil {
			t.Fatalf("apply migration 0037 run %d failed: %v", i+1, err)
		}
	}
}
