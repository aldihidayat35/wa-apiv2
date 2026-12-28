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

func TestParseClientPaymentOverride(t *testing.T) {
	cases := []struct {
		name     string
		msg      string
		net      int64
		minDP    int64
		wantKind string
		wantAmt  int64
	}{
		{"full_bayar_lunas_aja", "Saya mau bayar lunas aja kak", 80000, 20000, "full", 80000},
		{"full_langsung_lunas", "langsung lunas", 80000, 20000, "full", 80000},
		{"full_mau_lunas", "saya mau langsung lunas aja ya", 80000, 20000, "full", 80000},
		{"full_bayar_semua", "bayar semua aja deh kak", 80000, 20000, "full", 80000},
		{"full_permission_q", "boleh langsung lunas aja kak?", 80000, 20000, "full", 80000},
		{"custom_dp_half_and_explicit", "Saya mau DP setengahnya saja langsung 40k", 80000, 20000, "custom_dp", 40000},
		{"custom_dp_percent", "DP 50% aja kak", 80000, 20000, "custom_dp", 40000},
		{"custom_dp_half_word", "DP setengahnya aja ya kak", 80000, 20000, "custom_dp", 40000},
		{"custom_dp_equals_full", "DP 80k aja kak", 80000, 20000, "full", 80000},
		{"dp_too_low", "DP 10k dulu kak", 80000, 20000, "dp_too_low", 10000},
		{"ignore_past_tense_paid", "Sudah bayar lunas kak", 80000, 20000, "", 0},
		{"ignore_past_tense_tf_dp", "Sudah tf DP 40k ya kak", 80000, 20000, "", 0},
		{"ignore_hypothetical_q", "apakah harus lunas?", 80000, 20000, "", 0},
		{"ignore_negation", "gak langsung lunas dulu ya kak", 80000, 20000, "", 0},
		{"ignore_unrelated_numbers", "Saya mau makalah 20 halaman deadline besok jam 7", 80000, 20000, "", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseClientPaymentOverride(tc.msg, tc.net, tc.minDP)
			if got.Kind != tc.wantKind || got.RequestedAmount != tc.wantAmt {
				t.Fatalf("parseClientPaymentOverride(%q, %d, %d) = (%q, %d), want (%q, %d)",
					tc.msg, tc.net, tc.minDP, got.Kind, got.RequestedAmount, tc.wantKind, tc.wantAmt)
			}
		})
	}
}

func TestOwnerAlertFormattingCleanLayout(t *testing.T) {
	proofOK := &paymentProofAlertPayload{
		ImageBytes: []byte("fakeimg"),
		Filename:   "bukti.jpg",
		Analysis: &ai.PaymentProofAnalysis{
			IsPaymentProof: true,
			Status:         "berhasil",
			Amount:         40000,
			Channel:        "QRIS GoPay",
			SenderName:     "Budi Santoso",
			Timestamp:      "29 Des 2026 05:20",
			ReferenceID:    "TXN-987654",
			Analyzed:       true,
			Supported:      true,
		},
	}
	msgMatch := formatOwnerPaymentVerificationMessage("JOkiin35", "ORD-001", "DP", "INV-DP-123", "Budi (628123)", 40000, "bukti.jpg", proofOK)
	for _, must := range []string{"*VERIFIKASI PEMBAYARAN*", "\n\n", "• Brand: JOkiin35", "• Tagihan: Rp40.000", "COCOK", "QRIS GoPay", "Budi Santoso", "TXN-987654", "ACC"} {
		if !strings.Contains(msgMatch, must) {
			t.Fatalf("expected match report to contain %q, got:\n%s", must, msgMatch)
		}
	}

	proofShort := &paymentProofAlertPayload{
		ImageBytes: []byte("fakeimg"),
		Filename:   "bukti.jpg",
		Analysis: &ai.PaymentProofAnalysis{
			IsPaymentProof: true,
			Status:         "berhasil",
			Amount:         30000,
			Channel:        "DANA",
			Analyzed:       true,
			Supported:      true,
		},
	}
	msgMismatch := formatOwnerPaymentVerificationMessage("JOkiin35", "ORD-001", "DP", "INV-DP-123", "Budi", 40000, "bukti.jpg", proofShort)
	if !strings.Contains(msgMismatch, "SELISIH KURANG Rp10.000") {
		t.Fatalf("expected mismatch warning in owner report, got:\n%s", msgMismatch)
	}

	proofFallback := &paymentProofAlertPayload{
		ImageBytes: []byte("fakeimg"),
		Filename:   "bukti.jpg",
		Analysis: &ai.PaymentProofAnalysis{
			Status:       "tidak_terbaca",
			Analyzed:     false,
			Supported:    false,
			FallbackNote: "Analisis otomatis belum tersedia pada model aktif.",
		},
	}
	msgFB := formatOwnerPaymentVerificationMessage("JOkiin35", "ORD-001", "Pelunasan", "INV-SET-123", "Budi", 40000, "bukti.jpg", proofFallback)
	if !strings.Contains(msgFB, "Analisis otomatis belum tersedia") {
		t.Fatalf("expected fallback note in owner report, got:\n%s", msgFB)
	}
}

func TestPaymentFlexibilityE2EAndProofVisionAndSmartImageGate(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()
	brandID := uuid.MustParse("00000000-0000-4000-8000-000000000101")
	ownerPhone := "6281299990002"

	var prevGlobalVal, prevQRISVal []byte
	hadGlobal := pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key='global_settings'`).Scan(&prevGlobalVal) == nil
	hadQRIS := pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key='payment_qris'`).Scan(&prevQRISVal) == nil
	newGlobal, _ := json.Marshal(map[string]any{"owner_wa_number": ownerPhone})
	_, _ = pool.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_at) VALUES ('global_settings', $1::jsonb, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
	`, string(newGlobal))
	qCfgBytes, _ := json.Marshal(map[string]any{
		"enabled":        true,
		"provider_label": "Test QRIS",
		"static_payload": testValidStaticQRISPayload(),
	})
	_, _ = pool.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_at) VALUES ('payment_qris', $1::jsonb, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
	`, string(qCfgBytes))

	var agentID uuid.UUID
	createdAgent := false
	if err := pool.QueryRow(ctx, `SELECT id FROM ai_agents WHERE brand_id=$1 AND is_active=TRUE ORDER BY created_at ASC LIMIT 1`, brandID).Scan(&agentID); err != nil {
		agentID = uuid.New()
		_, _ = pool.Exec(ctx, `INSERT INTO ai_agents (id, brand_id, name, personality, is_active) VALUES ($1,$2,'Test PayFlex Agent','Base',TRUE)`, agentID, brandID)
		createdAgent = true
	}

	dev := "dev-payflex-" + uuid.NewString()[:4]
	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, dev, brandID)

	var createdCusts []uuid.UUID
	var createdConvs []uuid.UUID
	newChat := func(name string) (uuid.UUID, uuid.UUID, string) {
		p := fmt.Sprintf("62888%07d", time.Now().UnixNano()%10000000)
		j := p + "@s.whatsapp.net"
		cid, cvid := uuid.New(), uuid.New()
		_, _ = pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed) VALUES ($1,$2,$3,$4,$5,'pf')`, cid, brandID, j, p, name)
		_, _ = pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode, chat_version) VALUES ($1,$2,$3,$4,'auto',1)`, cvid, brandID, dev, cid)
		createdCusts = append(createdCusts, cid)
		createdConvs = append(createdConvs, cvid)
		return cid, cvid, j
	}
	newDPOfferOrder := func(cid, cvid uuid.UUID, title string, netAmt, dpAmt int64) (uuid.UUID, string) {
		oid := uuid.New()
		ocode := "ORD-PF-" + strings.ToUpper(oid.String()[:4])
		_, err := pool.Exec(ctx, `
			INSERT INTO orders (
				id, brand_id, customer_id, conversation_id, order_code, title,
				status, payment_status, total_amount, discount_amount, net_amount,
				dp_percent, dp_amount, paid_amount, remaining_amount,
				agent_stage, dp_offered_amount, dp_offered_at,
				missing_fields, open_questions, summary_version, client_confirmed_summary_version
			) VALUES (
				$1,$2,$3,$4,$5,$6,
				'draft','unpaid',$7,0,$7,
				25,$8,0,$7,
				'MENUNGGU_SETUJU_DP',$8,NOW(),
				'[]'::jsonb,'[]'::jsonb,1,1
			)
		`, oid, brandID, cid, cvid, ocode, title, netAmt, dpAmt)
		if err != nil {
			t.Fatalf("insert test order: %v", err)
		}
		_, _ = pool.Exec(ctx, `UPDATE conversations SET active_order_id=$2 WHERE id=$1`, cvid, oid)
		return oid, ocode
	}

	t.Cleanup(func() {
		for _, cvid := range createdConvs {
			_, _ = pool.Exec(ctx, `DELETE FROM chat_attachments WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM dp_verification_requests WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM agent_inbound_events WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM allocations WHERE payment_id IN (SELECT id FROM payments WHERE order_id IN (SELECT id FROM orders WHERE conversation_id=$1))`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM payments WHERE order_id IN (SELECT id FROM orders WHERE conversation_id=$1)`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM invoices WHERE order_id IN (SELECT id FROM orders WHERE conversation_id=$1)`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM messages WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE id=$1`, cvid)
		}
		for _, cid := range createdCusts {
			_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, cid)
		}
		_, _ = pool.Exec(ctx, `DELETE FROM brand_devices WHERE device_id=$1`, dev)
		_, _ = pool.Exec(ctx, `DELETE FROM ai_training_examples WHERE agent_id=$1 AND source='payment_flex_image_gate'`, agentID)
		_, _ = pool.Exec(ctx, `DELETE FROM ai_knowledge_items WHERE agent_id=$1 AND title='SOP Fleksibilitas Pembayaran (DP Lebih Besar & Langsung Lunas)'`, agentID)
		_, _ = pool.Exec(ctx, `DELETE FROM ai_skills WHERE agent_id=$1 AND name='Deteksi & Filter Gambar (Bukti Bayar, Soal vs Dokumentasi)'`, agentID)
		if createdAgent {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_agents WHERE id=$1`, agentID)
		}
		if hadGlobal {
			_, _ = pool.Exec(ctx, `UPDATE app_settings SET value=$1::jsonb WHERE key='global_settings'`, string(prevGlobalVal))
		}
		if hadQRIS {
			_, _ = pool.Exec(ctx, `UPDATE app_settings SET value=$1::jsonb WHERE key='payment_qris'`, string(prevQRISVal))
		} else {
			_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key='payment_qris'`)
		}
	})

	// 1. Test full upfront override in MENUNGGU_SETUJU_DP (80k total, 20k offered DP -> client wants lunas!)
	c1, cv1, j1 := newChat("Klien Lunas")
	o1, _ := newDPOfferOrder(c1, cv1, "Tugas Lunas Awal", 80000, 20000)
	rFull, err := srv.runStage1Turn(ctx, brandID, cv1, c1, dev, j1, "Klien Lunas", "PF-FULL-1", "Saya mau bayar lunas aja langsung kak", nil, true)
	if err != nil || !rFull.QRISSent || rFull.QRISAmount != 80000 {
		t.Fatalf("full upfront override failed: res=%+v err=%v", rFull, err)
	}
	var invType, invCode string
	var invAmt int64
	_ = pool.QueryRow(ctx, `SELECT invoice_type, invoice_code, amount FROM invoices WHERE order_id=$1 AND status='pending' ORDER BY created_at DESC LIMIT 1`, o1).Scan(&invType, &invCode, &invAmt)
	if invType != "full" || !strings.HasPrefix(invCode, "INV-FULL-") || invAmt != 80000 {
		t.Fatalf("expected INV-FULL- 80000, got %s %s %d", invType, invCode, invAmt)
	}

	// 2. Test higher DP override in MENUNGGU_SETUJU_DP + reject DP below min!
	c2, cv2, j2 := newChat("Klien DP Naik")
	o2, _ := newDPOfferOrder(c2, cv2, "Tugas DP Naik", 80000, 20000)
	rLow, err := srv.runStage1Turn(ctx, brandID, cv2, c2, dev, j2, "Klien DP Naik", "PF-LOW-1", "DP 10k dulu ya kak", nil, true)
	if err != nil || rLow.QRISSent || rLow.Stage != StageMenungguSetujuDP || !strings.Contains(strings.ToLower(rLow.ReplyText), "minimal dp") {
		t.Fatalf("expected DP below min rejection, got res=%+v err=%v", rLow, err)
	}
	rUp, err := srv.runStage1Turn(ctx, brandID, cv2, c2, dev, j2, "Klien DP Naik", "PF-UP-1", "Oke saya mau DP setengahnya saja langsung 40k", nil, true)
	if err != nil || !rUp.QRISSent || rUp.QRISAmount != 40000 {
		t.Fatalf("expected custom DP 40k QRIS, got res=%+v err=%v", rUp, err)
	}
	_ = pool.QueryRow(ctx, `SELECT invoice_type, amount FROM invoices WHERE order_id=$1 AND status='pending' ORDER BY created_at DESC LIMIT 1`, o2).Scan(&invType, &invAmt)
	if invType != "dp" || invAmt != 40000 {
		t.Fatalf("expected pending dp invoice 40000, got %s %d", invType, invAmt)
	}

	// 3. Test changing mind AFTER initial QRIS was sent (MENUNGGU_BAYAR_DP: 40k -> lunas 80k)!
	rSwitch, err := srv.runStage1Turn(ctx, brandID, cv2, c2, dev, j2, "Klien DP Naik", "PF-SW-1", "Eh kak saya langsung lunas aja deh", nil, true)
	if err != nil || !rSwitch.QRISSent || rSwitch.QRISAmount != 80000 {
		t.Fatalf("expected upgraded full QRIS 80k in MENUNGGU_BAYAR_DP, got res=%+v err=%v", rSwitch, err)
	}
	var cancelledOld int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM invoices WHERE order_id=$1 AND amount=40000 AND status='cancelled'`, o2).Scan(&cancelledOld)
	if cancelledOld != 1 {
		t.Fatalf("expected previous 40k invoice to be cancelled, got %d", cancelledOld)
	}

	// 4. Test Payment Proof Vision + Owner WA forwarding + Reply ACC!
	proofCalls := 0
	srv.attachmentFetcher = func(ctx context.Context, deviceID, chatJID, gwMsgID, sourcePath string) ([]byte, error) {
		return []byte("fake-image-bytes"), nil
	}
	srv.visionProofAnalyzer = func(ctx context.Context, imgBytes []byte, mimeType string, expectedAmt int64, caption string) ai.PaymentProofAnalysis {
		proofCalls++
		return ai.PaymentProofAnalysis{
			IsPaymentProof: true,
			Status:         "berhasil",
			Amount:         expectedAmt,
			Channel:        "QRIS GoPay",
			SenderName:     "Klien DP Naik",
			Timestamp:      "29 Des 2026 05:30",
			ReferenceID:    "REF-OK-01",
			Analyzed:       true,
			Supported:      true,
		}
	}
	proofAtt := chatAttachmentRow{
		ID: uuid.New(), BrandID: brandID, DeviceID: dev, ConversationID: cv2, CustomerID: c2,
		GatewayMessageID: "GW-PROOF-1", MediaType: "image", DetectedKind: "image", Filename: "bukti-lunas.jpg", MimeType: "image/jpeg",
		Caption: "Ini bukti transfer lunas ya kak", ProcessingStatus: "complete", PageCount: 1,
	}
	_, _ = pool.Exec(ctx, `
		INSERT INTO chat_attachments (id, brand_id, device_id, conversation_id, customer_id, gateway_message_id, media_type, detected_kind, filename, mime_type, caption, processing_status, page_count)
		VALUES ($1,$2,$3,$4,$5,$6,'image','image',$7,'image/jpeg',$8,'complete',1)
	`, proofAtt.ID, brandID, dev, cv2, c2, proofAtt.GatewayMessageID, proofAtt.Filename, proofAtt.Caption)
	_, proofPayload := srv.applySmartImageGateAndVision(ctx, brandID, cv2, c2, dev, j2, "Sudah bayar kak", []chatAttachmentRow{proofAtt}, true, 80000)
	if proofCalls != 1 || proofPayload == nil || proofPayload.Analysis == nil || proofPayload.Analysis.Amount != 80000 {
		t.Fatalf("expected Vision proof analysis for 80000, calls=%d payload=%+v", proofCalls, proofPayload)
	}
	rPaid, err := srv.runStage1Turn(ctx, brandID, cv2, c2, dev, j2, "Klien DP Naik", "PF-PAID-1", "Sudah bayar kak", &stageInboundAttachment{
		Filename: proofAtt.Filename, PaymentProof: proofPayload,
	}, true)
	if err != nil || rPaid.Stage != StageMenungguVerifikasiOwner || rPaid.OwnerMsgID == "" {
		t.Fatalf("payment report with proof failed: res=%+v err=%v", rPaid, err)
	}
	accRes, _, err := srv.processWhatsAppEvent(ctx, waHookPayload{
		EventType: "message", GatewayAccount: dev, GatewayMessageID: "PF-ACC-" + uuid.NewString()[:6],
		WAJID: ownerPhone + "@s.whatsapp.net", Phone: ownerPhone, Body: "ACC", QuotedGatewayID: rPaid.OwnerMsgID,
	})
	if err != nil || accRes["status"] != "owner_acc_verified" || accRes["changed"] != true {
		t.Fatalf("owner ACC failed: res=%+v err=%v", accRes, err)
	}
	var ordSt, paySt, stage string
	_ = pool.QueryRow(ctx, `SELECT status, payment_status, agent_stage FROM orders WHERE id=$1`, o2).Scan(&ordSt, &paySt, &stage)
	if ordSt != "active" || paySt != "paid_full" || stage != StageDiproses {
		t.Fatalf("expected active/paid_full/DIPROSES, got %s/%s/%s", ordSt, paySt, stage)
	}

	// 5. Smart Image Gate: >5 images skipped (0 Vision calls), doc caption skipped (0 calls), <=5 task screenshots READ!
	visionCalls := 0
	srv.visionImageAnalyzer = func(ctx context.Context, imgBytes []byte, mimeType, caption, contextHint string) ai.VisionImageResult {
		visionCalls++
		return ai.VisionImageResult{
			Category:      "task_question",
			Summary:       "Screenshot 3 soal UTS Ekonomi",
			ExtractedText: "1. Jelaskan hukum permintaan. 2. Jelaskan inflasi.",
			Analyzed:      true,
			Supported:     true,
		}
	}

	// 5a. 6 images in one burst -> 0 Vision calls!
	c3, cv3, j3 := newChat("Klien Bulk Foto")
	var bulk []chatAttachmentRow
	for i := 1; i <= 6; i++ {
		aid := uuid.New()
		gw := fmt.Sprintf("GW-BULK-%d", i)
		fn := fmt.Sprintf("foto-%d.jpg", i)
		_, _ = pool.Exec(ctx, `
			INSERT INTO chat_attachments (id, brand_id, device_id, conversation_id, customer_id, gateway_message_id, media_type, detected_kind, filename, mime_type, processing_status, page_count)
			VALUES ($1,$2,$3,$4,$5,$6,'image','image',$7,'image/jpeg','complete',1)
		`, aid, brandID, dev, cv3, c3, gw, fn)
		bulk = append(bulk, chatAttachmentRow{ID: aid, BrandID: brandID, DeviceID: dev, ConversationID: cv3, CustomerID: c3, GatewayMessageID: gw, MediaType: "image", DetectedKind: "image", Filename: fn, MimeType: "image/jpeg", ProcessingStatus: "complete", PageCount: 1})
	}
	bulkOut, bulkProof := srv.applySmartImageGateAndVision(ctx, brandID, cv3, c3, dev, j3, "Ini foto-foto buat laporan kak", bulk, false, 0)
	if visionCalls != 0 || bulkProof != nil {
		t.Fatalf("expected 0 Vision calls for 6 bulk photos, got %d", visionCalls)
	}
	for _, a := range bulkOut {
		if a.InferredRole != "documentation_skipped" {
			t.Fatalf("expected documentation_skipped on bulk photo %s, got %q", a.Filename, a.InferredRole)
		}
	}

	// 5b. 2 images with documentation caption -> 0 Vision calls!
	c4, cv4, j4 := newChat("Klien Doc Caption")
	var docAtts []chatAttachmentRow
	for i := 1; i <= 2; i++ {
		aid := uuid.New()
		gw := fmt.Sprintf("GW-DOC-%d", i)
		fn := fmt.Sprintf("kkn-%d.jpg", i)
		_, _ = pool.Exec(ctx, `
			INSERT INTO chat_attachments (id, brand_id, device_id, conversation_id, customer_id, gateway_message_id, media_type, detected_kind, filename, mime_type, caption, processing_status, page_count)
			VALUES ($1,$2,$3,$4,$5,$6,'image','image',$7,'image/jpeg','foto dokumentasi kegiatan KKN','complete',1)
		`, aid, brandID, dev, cv4, c4, gw, fn)
		docAtts = append(docAtts, chatAttachmentRow{ID: aid, BrandID: brandID, DeviceID: dev, ConversationID: cv4, CustomerID: c4, GatewayMessageID: gw, MediaType: "image", DetectedKind: "image", Filename: fn, MimeType: "image/jpeg", Caption: "foto dokumentasi kegiatan KKN", ProcessingStatus: "complete", PageCount: 1})
	}
	docOut, _ := srv.applySmartImageGateAndVision(ctx, brandID, cv4, c4, dev, j4, "Ini foto dokumentasi kegiatan KKN ya kak", docAtts, false, 0)
	if visionCalls != 0 {
		t.Fatalf("expected 0 Vision calls for doc caption images, got %d", visionCalls)
	}
	if docOut[0].InferredRole != "documentation_skipped" {
		t.Fatalf("expected documentation_skipped, got %q", docOut[0].InferredRole)
	}

	// 5c. 2 task/question screenshots -> 2 Vision calls & extracted text saved!
	c5, cv5, j5 := newChat("Klien Soal SS")
	var soalAtts []chatAttachmentRow
	for i := 1; i <= 2; i++ {
		aid := uuid.New()
		gw := fmt.Sprintf("GW-SOAL-%d", i)
		fn := fmt.Sprintf("soal-%d.png", i)
		_, _ = pool.Exec(ctx, `
			INSERT INTO chat_attachments (id, brand_id, device_id, conversation_id, customer_id, gateway_message_id, media_type, detected_kind, filename, mime_type, caption, processing_status, page_count)
			VALUES ($1,$2,$3,$4,$5,$6,'image','image',$7,'image/png','ini screenshot soal UTS','complete',1)
		`, aid, brandID, dev, cv5, c5, gw, fn)
		soalAtts = append(soalAtts, chatAttachmentRow{ID: aid, BrandID: brandID, DeviceID: dev, ConversationID: cv5, CustomerID: c5, GatewayMessageID: gw, MediaType: "image", DetectedKind: "image", Filename: fn, MimeType: "image/png", Caption: "ini screenshot soal UTS", ProcessingStatus: "complete", PageCount: 1})
	}
	soalOut, _ := srv.applySmartImageGateAndVision(ctx, brandID, cv5, c5, dev, j5, "Ini screenshot soal UTS nya kak", soalAtts, false, 0)
	if visionCalls != 2 {
		t.Fatalf("expected 2 Vision calls for 2 task screenshots, got %d", visionCalls)
	}
	fa := srv.analyzeBatchAttachments(ctx, brandID, cv5, c5, "Ini screenshot soal UTS nya kak", soalOut)
	if len(fa.AIContexts) != 2 || len(fa.AIContexts[0].Excerpts) == 0 || !strings.Contains(fa.AIContexts[0].Excerpts[0], "hukum permintaan") {
		t.Fatalf("expected Vision excerpts surfaced in AttachmentContext, got %+v", fa.AIContexts)
	}

	// 6. Test Migration 0027 idempotency (Skill + KB + 4 Q&A)
	migSQL, err := os.ReadFile(filepath.Join("..", "..", "migrations", "0027_payment_flexibility_and_smart_image_skill.sql"))
	if err != nil {
		t.Fatalf("read migration 0027: %v", err)
	}
	for run := 1; run <= 2; run++ {
		if _, err := pool.Exec(ctx, string(migSQL)); err != nil {
			t.Fatalf("execute migration 0027 run %d: %v", run, err)
		}
	}
	var skCnt, kbCnt, qaCnt int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM ai_skills WHERE agent_id=$1 AND name='Deteksi & Filter Gambar (Bukti Bayar, Soal vs Dokumentasi)'`, agentID).Scan(&skCnt)
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM ai_knowledge_items WHERE agent_id=$1 AND title='SOP Fleksibilitas Pembayaran (DP Lebih Besar & Langsung Lunas)'`, agentID).Scan(&kbCnt)
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM ai_training_examples WHERE agent_id=$1 AND source='payment_flex_image_gate'`, agentID).Scan(&qaCnt)
	if skCnt != 1 || kbCnt != 1 || qaCnt != 4 {
		t.Fatalf("migration 0027 counts unexpected: skill=%d kb=%d qa=%d", skCnt, kbCnt, qaCnt)
	}

	// Also verify clean Owner escalation layout (both needs_owner_price and unknown_info).
	dtoPrice, err := srv.triggerAIEscalation(ctx, escalationParams{
		BrandID: brandID, DeviceID: dev, CustomerName: "Budi", CustomerPhone: "628123456",
		ClientMessage: "Bisa edit video 2 menit?", IdempotencyKey: "PF-ESC-P-" + uuid.NewString()[:6],
		ReasonCategory: "needs_owner_price", Summary: "Video editing 2 menit",
	})
	if err != nil || dtoPrice.Status != "sent" {
		t.Fatalf("triggerAIEscalation needs_owner_price failed: %+v err=%v", dtoPrice, err)
	}
	dtoUnk, err := srv.triggerAIEscalation(ctx, escalationParams{
		BrandID: brandID, DeviceID: dev, CustomerName: "Sari", CustomerPhone: "628123457",
		ClientMessage: "Tugas saya sudah sampai mana?", IdempotencyKey: "PF-ESC-U-" + uuid.NewString()[:6],
		ReasonCategory: "unknown_info", Summary: "Pesanan belum tercatat",
	})
	if err != nil || dtoUnk.Status != "sent" {
		t.Fatalf("triggerAIEscalation unknown_info failed: %+v err=%v", dtoUnk, err)
	}
}
