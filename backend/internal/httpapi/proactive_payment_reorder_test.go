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

func TestProactivePaymentProofAndImmediateUpfrontQRIS(t *testing.T) {
	// 1. Unit checks for upfront check order intent vs pure price inquiry
	if !isUpfrontCheckOrderIntent("Apa bisa di cek lagi kah kak? Saya mau parafrase dlu") {
		t.Fatalf("expected reorder check-again message to match isUpfrontCheckOrderIntent")
	}
	if !isUpfrontCheckOrderIntent("Mau cek turnitin kak") {
		t.Fatalf("expected 'Mau cek turnitin kak' to match isUpfrontCheckOrderIntent")
	}
	if isUpfrontCheckOrderIntent("Halo kak, cek turnitin berapa ya harganya?") {
		t.Fatalf("expected pure price inquiry NOT to match isUpfrontCheckOrderIntent")
	}
	if isUpfrontCheckOrderIntent("Bisa cek turnitin dan cek ai? Harganya berapa ya kak?") {
		t.Fatalf("expected capability+price inquiry NOT to match isUpfrontCheckOrderIntent")
	}

	// 2. DB Integration tests reproducing Nita Dewi (17:05 & 17:11)
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()
	brandID := uuid.MustParse("00000000-0000-4000-8000-000000000101")

	var prevQRIS []byte
	hadQRIS := pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key='payment_qris'`).Scan(&prevQRIS) == nil
	qCfg, _ := json.Marshal(map[string]any{
		"enabled":        true,
		"provider_label": "Test QRIS",
		"static_payload": testValidStaticQRISPayload(),
	})
	_, _ = pool.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_at) VALUES ('payment_qris', $1::jsonb, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
	`, string(qCfg))

	var createdSvcIDs []uuid.UUID
	ensureSvc := func(code, name, cat, skill string, price int64, fixed bool) uuid.UUID {
		var sid uuid.UUID
		if pool.QueryRow(ctx, `SELECT id FROM services WHERE brand_id=$1 AND UPPER(code)=UPPER($2) LIMIT 1`, brandID, code).Scan(&sid) == nil {
			return sid
		}
		sid = uuid.New()
		_, err := pool.Exec(ctx, `
			INSERT INTO services (id, brand_id, code, name, category, skill_required, unit, base_price, duration_days, revision_limit, is_fixed_price, is_active)
			VALUES ($1,$2,$3,$4,$5,$6,'dokumen',$7,1,0,$8,TRUE)
		`, sid, brandID, code, name, cat, skill, price, fixed)
		if err != nil {
			t.Fatalf("insert service %s: %v", code, err)
		}
		createdSvcIDs = append(createdSvcIDs, sid)
		return sid
	}
	cekSvcID := ensureSvc("CEK-TURNITIN", "Cek Turnitin", "Pengecekan Plagiasi & AI", "turnitin", 10000, true)
	prfSvcID := ensureSvc("PRF-20", "Parafrase Turnitin (Target < 20%)", "Jasa Parafrase (Turnitin)", "parafrase", 65000, true)

	dev := "dev-ppr-" + uuid.NewString()[:4]
	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, dev, brandID)

	var custIDs, convIDs []uuid.UUID
	newChat := func(name string) (uuid.UUID, uuid.UUID, string) {
		phone := fmt.Sprintf("62813%08d", time.Now().UnixNano()%100000000)
		jid := phone + "@s.whatsapp.net"
		cid, cvid := uuid.New(), uuid.New()
		_, _ = pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed) VALUES ($1,$2,$3,$4,$5,'nd')`, cid, brandID, jid, phone, name)
		_, _ = pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode, chat_version) VALUES ($1,$2,$3,$4,'auto',1)`, cvid, brandID, dev, cid)
		custIDs = append(custIDs, cid)
		convIDs = append(convIDs, cvid)
		return cid, cvid, jid
	}

	t.Cleanup(func() {
		for _, cvid := range convIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_runs WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM chat_attachments WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM agent_inbound_events WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM dp_verification_requests WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM invoices WHERE order_id IN (SELECT id FROM orders WHERE conversation_id=$1)`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM messages WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE id=$1`, cvid)
		}
		for _, cid := range custIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, cid)
		}
		_, _ = pool.Exec(ctx, `DELETE FROM brand_devices WHERE device_id=$1`, dev)
		for _, sid := range createdSvcIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM services WHERE id=$1`, sid)
		}
		if hadQRIS {
			_, _ = pool.Exec(ctx, `UPDATE app_settings SET value=$1::jsonb WHERE key='payment_qris'`, string(prevQRIS))
		} else {
			_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key='payment_qris'`)
		}
	})

	// Case A: Exact Nita Dewi 17:05 repro — self-paraphrase + recheck -> CEK-TURNITIN Rp10.000 (NOT PRF-20 Rp65.000) + immediate QRIS without file!
	c1, cv1, j1 := newChat("Nita Reorder 1705")
	prevClosedID := uuid.New()
	_, _ = pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, customer_id, conversation_id, order_code, service_id, title, status, payment_status, total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount, agent_stage, is_recorded)
		VALUES ($1,$2,$3,$4,'ORD-NITA-CLOSED',$5,'Cek Turnitin','closed','paid_full',10000,0,10000,100,10000,10000,0,'DIPROSES',TRUE)
	`, prevClosedID, brandID, c1, cv1, cekSvcID)

	r1, err := srv.runStage1Turn(ctx, brandID, cv1, c1, dev, j1, "Nita Reorder 1705", "PPR-1", "Apa bisa di cek lagi kah kak? Saya mau parafrase dlu", nil, true)
	if err != nil || !r1.QRISSent || r1.QRISAmount != 10000 || r1.Stage != StageMenungguBayarDP {
		t.Fatalf("Case A: expected immediate Cek Turnitin QRIS Rp10.000, got res=%+v err=%v", r1, err)
	}
	var gotTitle string
	_ = pool.QueryRow(ctx, `SELECT title FROM orders WHERE id=$1`, r1.OrderID).Scan(&gotTitle)
	if !strings.Contains(strings.ToLower(gotTitle), "turnitin") || strings.Contains(strings.ToLower(gotTitle), "parafrase") {
		t.Fatalf("Case A: expected Cek Turnitin service, got %q", gotTitle)
	}

	// Case B: Pure price inquiry does NOT send QRIS
	c2, cv2, j2 := newChat("Price Inquiry Only")
	r2, err := srv.runStage1Turn(ctx, brandID, cv2, c2, dev, j2, "Price Inquiry Only", "PPR-2", "Halo kak, cek turnitin berapa ya harganya?", nil, true)
	if err != nil || r2.QRISSent {
		t.Fatalf("Case B: expected NO QRIS for pure price inquiry, got res=%+v err=%v", r2, err)
	}

	// Case C: Brand-new client "Mau cek turnitin kak" (NO file) -> immediate QRIS Rp10.000
	c3, cv3, j3 := newChat("New Check No File")
	r3, err := srv.runStage1Turn(ctx, brandID, cv3, c3, dev, j3, "New Check No File", "PPR-3", "Mau cek turnitin kak", nil, true)
	if err != nil || !r3.QRISSent || r3.QRISAmount != 10000 || r3.Stage != StageMenungguBayarDP {
		t.Fatalf("Case C: expected immediate QRIS Rp10.000 without file, got res=%+v err=%v", r3, err)
	}

	// Case D: Exact Nita Dewi 17:11 repro — closed Cek Turnitin + WRONG Parafrase Rp65k draft + captionless Rp10k proof + esay5.pdf
	c4, cv4, j4 := newChat("Nita Proof 1711")
	_, _ = pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, customer_id, conversation_id, order_code, service_id, title, status, payment_status, total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount, agent_stage, is_recorded)
		VALUES ($1,$2,$3,$4,'ORD-NITA-PREV',$5,'Cek Turnitin','closed','paid_full',10000,0,10000,100,10000,10000,0,'DIPROSES',TRUE)
	`, uuid.New(), brandID, c4, cv4, cekSvcID)
	wrongDraftID := uuid.New()
	_, _ = pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, customer_id, conversation_id, order_code, service_id, title, status, payment_status, total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount, agent_stage, is_recorded)
		VALUES ($1,$2,$3,$4,'DRAFT-WRONG',$5,'Parafrase Turnitin (Target < 20%)','draft','unpaid',65000,0,65000,0,0,0,65000,'SAPAAN_AWAL',FALSE)
	`, wrongDraftID, brandID, c4, cv4, prfSvcID)
	proofAttID := uuid.New()
	docAttID := uuid.New()
	_, _ = pool.Exec(ctx, `
		INSERT INTO chat_attachments (id, brand_id, device_id, conversation_id, customer_id, gateway_message_id, media_type, detected_kind, filename, mime_type, processing_status, inferred_role, page_count, word_count, received_at)
		VALUES ($1,$2,$3,$4,$5,'GW-PPR-IMG','image','image','proof.jfif','image/jpeg','complete','payment_proof',1,10,NOW())
	`, proofAttID, brandID, dev, cv4, c4)
	_, _ = pool.Exec(ctx, `
		INSERT INTO chat_attachments (id, brand_id, device_id, conversation_id, customer_id, gateway_message_id, media_type, detected_kind, filename, mime_type, processing_status, inferred_role, page_count, word_count, received_at)
		VALUES ($1,$2,$3,$4,$5,'GW-PPR-DOC','document','pdf','esay5.pdf','application/pdf','complete','unclear',5,1000,NOW())
	`, docAttID, brandID, dev, cv4, c4)

	waited := []chatAttachmentRow{
		{ID: proofAttID, GatewayMessageID: "GW-PPR-IMG", MediaType: "image", DetectedKind: "image", Filename: "proof.jfif", MimeType: "image/jpeg", InferredRole: "payment_proof"},
		{ID: docAttID, GatewayMessageID: "GW-PPR-DOC", MediaType: "document", DetectedKind: "pdf", Filename: "esay5.pdf", MimeType: "application/pdf", InferredRole: "unclear"},
	}
	handled, reply, perr := srv.tryHandleProactivePaymentProof(
		ctx, brandID, cv4, c4, dev, j4, "Nita Proof 1711",
		"Sudah kak\nIni yah kak file baru nya",
		waited,
		&paymentProofAlertPayload{
			AttachmentID: proofAttID,
			SourceMsgID:  "GW-PPR-IMG",
			Filename:     "proof.jfif",
			MimeType:     "image/jpeg",
			Analysis:     &ai.PaymentProofAnalysis{Analyzed: true, Status: "berhasil", Amount: 10000, Channel: "QRIS DANA"},
		},
		false,
	)
	if perr != nil || !handled {
		t.Fatalf("Case D: expected tryHandleProactivePaymentProof handled=true, got handled=%v err=%v", handled, perr)
	}
	var dTitle, dStage string
	var dNet, dVerAmt int64
	var dVerStatus string
	_ = pool.QueryRow(ctx, `SELECT title, agent_stage, net_amount FROM orders WHERE id=$1`, wrongDraftID).Scan(&dTitle, &dStage, &dNet)
	_ = pool.QueryRow(ctx, `SELECT status, expected_amount FROM dp_verification_requests WHERE order_id=$1 ORDER BY created_at DESC LIMIT 1`, wrongDraftID).Scan(&dVerStatus, &dVerAmt)
	if dTitle != "Cek Turnitin" || dStage != StageMenungguVerifikasiOwner || dNet != 10000 {
		t.Fatalf("Case D: expected reconciled Cek Turnitin Rp10.000 in MENUNGGU_VERIFIKASI_OWNER, got title=%q stage=%q net=%d", dTitle, dStage, dNet)
	}
	if dVerStatus != "pending" || dVerAmt != 10000 {
		t.Fatalf("Case D: expected pending dp_verification_requests Rp10.000, got status=%q amt=%d", dVerStatus, dVerAmt)
	}
	var linkedDoc *uuid.UUID
	_ = pool.QueryRow(ctx, `SELECT linked_order_id FROM chat_attachments WHERE id=$1`, docAttID).Scan(&linkedDoc)
	if linkedDoc == nil || *linkedDoc != wrongDraftID {
		t.Fatalf("Case D: expected esay5.pdf linked to order %s, got %v", wrongDraftID, linkedDoc)
	}
	if !strings.Contains(strings.ToLower(reply), "bukti pembayaran dan filenya") || strings.Contains(strings.ToLower(reply), "terkonfirmasi") {
		t.Fatalf("Case D: unexpected reply %q", reply)
	}

	// Case E: Layer 2 Vision promotion of captionless image when awaitingPayment == false
	imgCalls := 0
	proofCalls := 0
	srv.attachmentFetcher = func(ctx context.Context, deviceID, chatJID, gwMsgID, sourcePath string) ([]byte, error) {
		return []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10}, nil
	}
	srv.visionImageAnalyzer = func(ctx context.Context, imgBytes []byte, mimeType, caption, contextHint string) ai.VisionImageResult {
		imgCalls++
		return ai.VisionImageResult{
			Category:      "payment_proof",
			Summary:       "Bukti transfer QRIS",
			ExtractedText: "Rp10.000 berhasil",
			Analyzed:      true,
			Supported:     true,
			ModelID:       "test-vision",
		}
	}
	srv.visionProofAnalyzer = func(ctx context.Context, imgBytes []byte, mimeType string, expectedAmt int64, caption string) ai.PaymentProofAnalysis {
		proofCalls++
		return ai.PaymentProofAnalysis{
			IsPaymentProof: true,
			Status:         "berhasil",
			Amount:         10000,
			Channel:        "QRIS DANA",
			SenderName:     "Nita",
			Timestamp:      "29 Des 2026",
			ReferenceID:    "TX-1",
			Analyzed:       true,
			Supported:      true,
			ModelID:        "test-vision",
		}
	}

	c5, cv5, j5 := newChat("Layer2 Promote")
	att5ID := uuid.New()
	_, _ = pool.Exec(ctx, `
		INSERT INTO chat_attachments (id, brand_id, device_id, conversation_id, customer_id, gateway_message_id, media_type, detected_kind, filename, mime_type, processing_status, inferred_role, page_count, word_count, received_at)
		VALUES ($1,$2,$3,$4,$5,'GW-L2-1','image','image','capless.jpg','image/jpeg','complete','unclear',1,0,NOW())
	`, att5ID, brandID, dev, cv5, c5)
	_, promoted := srv.applySmartImageGateAndVision(ctx, brandID, cv5, c5, dev, j5, "", []chatAttachmentRow{{
		ID:               att5ID,
		DeviceID:         dev,
		GatewayMessageID: "GW-L2-1",
		MediaType:        "image",
		DetectedKind:     "image",
		Filename:         "capless.jpg",
		MimeType:         "image/jpeg",
		InferredRole:     "unclear",
	}}, false, 0)
	if promoted == nil || promoted.Analysis == nil || !promoted.Analysis.Analyzed || promoted.Analysis.Amount != 10000 || imgCalls != 1 || proofCalls != 1 {
		t.Fatalf("Case E: expected Layer 2 Vision (img=1 proof=1) to promote captionless proof with amount 10000, got %+v (imgCalls=%d proofCalls=%d)", promoted, imgCalls, proofCalls)
	}

	// Case F: Migration 0038 idempotency
	migPath := filepath.Join("..", "..", "migrations", "0038_upfront_qris_without_file_and_proactive_reorder_kb.sql")
	sqlBytes, err := os.ReadFile(migPath)
	if err != nil {
		t.Fatalf("read migration 0038: %v", err)
	}
	for i := 0; i < 2; i++ {
		if _, err := pool.Exec(ctx, string(sqlBytes)); err != nil {
			t.Fatalf("apply migration 0038 run %d failed: %v", i+1, err)
		}
	}
}
