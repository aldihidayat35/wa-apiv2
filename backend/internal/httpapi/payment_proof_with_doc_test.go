package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
	"github.com/projekgowa/app/internal/gateway"
)

type recordingTestGateway struct {
	gateway.WhatsAppGateway
	mu        sync.Mutex
	sentTexts []gateway.SendTextRequest
	sentFiles []gateway.SendFileRequest
}

func (g *recordingTestGateway) SendText(ctx context.Context, req gateway.SendTextRequest) (gateway.SendTextResponse, error) {
	g.mu.Lock()
	g.sentTexts = append(g.sentTexts, req)
	g.mu.Unlock()
	return g.WhatsAppGateway.SendText(ctx, req)
}

func (g *recordingTestGateway) SendFile(ctx context.Context, req gateway.SendFileRequest) (gateway.SendTextResponse, error) {
	g.mu.Lock()
	g.sentFiles = append(g.sentFiles, req)
	g.mu.Unlock()
	return g.WhatsAppGateway.SendFile(ctx, req)
}

func (g *recordingTestGateway) reset() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.sentTexts = nil
	g.sentFiles = nil
}

func (g *recordingTestGateway) snapshot() ([]gateway.SendTextRequest, []gateway.SendFileRequest) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t := append([]gateway.SendTextRequest(nil), g.sentTexts...)
	f := append([]gateway.SendFileRequest(nil), g.sentFiles...)
	return t, f
}

func TestPaymentProofWithDocument(t *testing.T) {
	srv, pool, baseGW, _, _ := setupTestServer(t)
	recGW := &recordingTestGateway{WhatsAppGateway: baseGW}
	srv.gw = recGW
	ctx := context.Background()
	brandID := uuid.MustParse("00000000-0000-4000-8000-000000000101")

	var prevGlobal, prevAIConfig []byte
	hadGlobal := pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key='global_settings'`).Scan(&prevGlobal) == nil
	hadAIConfig := pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key='ai_config'`).Scan(&prevAIConfig) == nil

	ownerPhone := "081288887777"
	ownerNorm := normalizeOwnerWAPhone(ownerPhone)
	gBytes, _ := json.Marshal(map[string]any{
		"owner_wa_number":               ownerPhone,
		"default_dp_percent":            25,
		"default_working_hours":         "Sen-Sab 08:00-21:00 WIB",
		"default_commission_first_bps":  1000,
		"default_commission_repeat_bps": 500,
		"escalation_triggers":           []string{"nego", "complaint", "refund", "payment_dispute", "out_of_policy", "fallback_owner"},
		"escalation_max_retries":        1,
	})
	_, _ = pool.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_at) VALUES ('global_settings', $1::jsonb, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
	`, string(gBytes))
	aiBytes, _ := json.Marshal(map[string]any{
		"global_enabled": true,
		"mode":           "simulator",
	})
	_, _ = pool.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_at) VALUES ('ai_config', $1::jsonb, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
	`, string(aiBytes))

	var cekSvcID uuid.UUID
	createdSvc := false
	if pool.QueryRow(ctx, `SELECT id FROM services WHERE brand_id=$1 AND UPPER(code)='CEK-TURNITIN' LIMIT 1`, brandID).Scan(&cekSvcID) != nil {
		cekSvcID = uuid.New()
		createdSvc = true
		if _, err := pool.Exec(ctx, `
			INSERT INTO services (id, brand_id, code, name, category, skill_required, unit, base_price, duration_days, revision_limit, is_fixed_price, is_active)
			VALUES ($1,$2,'CEK-TURNITIN','Cek Turnitin','Pengecekan Plagiasi & AI','turnitin','dokumen',10000,1,0,TRUE,TRUE)
		`, cekSvcID, brandID); err != nil {
			t.Fatalf("insert service CEK-TURNITIN: %v", err)
		}
	}

	dev := "dev-pwd-" + uuid.NewString()[:4]
	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, dev, brandID)

	var custIDs, convIDs []uuid.UUID
	newChat := func(name string) (uuid.UUID, uuid.UUID, string) {
		phone := fmt.Sprintf("62813%08d", time.Now().UnixNano()%100000000)
		jid := phone + "@s.whatsapp.net"
		cid, cvid := uuid.New(), uuid.New()
		_, _ = pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed) VALUES ($1,$2,$3,$4,$5,'pw')`, cid, brandID, jid, phone, name)
		_, _ = pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode, chat_version) VALUES ($1,$2,$3,$4,'auto',1)`, cvid, brandID, dev, cid)
		custIDs = append(custIDs, cid)
		convIDs = append(convIDs, cvid)
		return cid, cvid, jid
	}

	t.Cleanup(func() {
		for _, cvid := range convIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM owner_call_reminders WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM ai_runs WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM ai_batch_action_plans WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM chat_attachments WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM agent_inbound_events WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM dp_verification_requests WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM order_assets WHERE order_id IN (SELECT id FROM orders WHERE conversation_id=$1)`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM order_events WHERE order_id IN (SELECT id FROM orders WHERE conversation_id=$1)`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM invoices WHERE order_id IN (SELECT id FROM orders WHERE conversation_id=$1)`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM messages WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE id=$1`, cvid)
		}
		for _, cid := range custIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, cid)
		}
		_, _ = pool.Exec(ctx, `DELETE FROM brand_devices WHERE device_id=$1`, dev)
		if createdSvc {
			_, _ = pool.Exec(ctx, `DELETE FROM services WHERE id=$1`, cekSvcID)
		}
		if hadGlobal {
			_, _ = pool.Exec(ctx, `UPDATE app_settings SET value=$1::jsonb WHERE key='global_settings'`, string(prevGlobal))
		} else {
			_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key='global_settings'`)
		}
		if hadAIConfig {
			_, _ = pool.Exec(ctx, `UPDATE app_settings SET value=$1::jsonb WHERE key='ai_config'`, string(prevAIConfig))
		} else {
			_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key='ai_config'`)
		}
	})

	fakeJPEG := []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 0x4a, 0x46, 0x49, 0x46}
	srv.attachmentFetcher = func(ctx context.Context, deviceID, chatJID, gwMsgID, sourcePath string) ([]byte, error) {
		return fakeJPEG, nil
	}
	srv.visionProofAnalyzer = func(ctx context.Context, imgBytes []byte, mimeType string, expectedAmt int64, caption string) ai.PaymentProofAnalysis {
		return ai.PaymentProofAnalysis{
			IsPaymentProof: true,
			Status:         "berhasil",
			Amount:         10000,
			AmountRaw:      "Rp 10.000",
			Channel:        "QRIS DANA",
			SenderName:     "Budi",
			Timestamp:      "29 Des 2026 22:46",
			ReferenceID:    "TX-6281391",
			Analyzed:       true,
			Supported:      true,
			ModelID:        "test-vision",
		}
	}

	makeOrderAndInv := func(cid, cvid uuid.UUID, code, invPrefix, invType string, amount int64, status, payStatus, stage string) (uuid.UUID, uuid.UUID) {
		oid := uuid.New()
		invID := uuid.New()
		invCode := fmt.Sprintf("%s-%s", invPrefix, strings.ToUpper(invID.String()[:6]))
		_, err := pool.Exec(ctx, `
			INSERT INTO orders (id, brand_id, customer_id, conversation_id, order_code, service_id, title, status, payment_status,
				total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount, agent_stage, dp_offered_amount, dp_offered_at, dp_qris_sent_at, is_recorded)
			VALUES ($1,$2,$3,$4,$5,$6,'Cek Turnitin',$7,$8,$9,0,$9,100,$9,0,$9,$10,$9,NOW(),NOW(),TRUE)
		`, oid, brandID, cid, cvid, code, cekSvcID, status, payStatus, amount, stage)
		if err != nil {
			t.Fatalf("insert order %s: %v", code, err)
		}
		_, err = pool.Exec(ctx, `
			INSERT INTO invoices (id, brand_id, order_id, invoice_code, invoice_type, amount, currency, status, provider, payment_url, expires_at)
			VALUES ($1,$2,$3,$4,$5,$6,'IDR','pending','qris_manual_acc','http://127.0.0.1/pay',NOW()+interval '24 hours')
		`, invID, brandID, oid, invCode, invType, amount)
		if err != nil {
			t.Fatalf("insert invoice %s: %v", invCode, err)
		}
		return oid, invID
	}

	insertProofAndDoc := func(cid, cvid uuid.UUID, imgGW, docGW string) (uuid.UUID, uuid.UUID) {
		proofID, docID := uuid.New(), uuid.New()
		_, err := pool.Exec(ctx, `
			INSERT INTO chat_attachments (id, brand_id, device_id, conversation_id, customer_id, gateway_message_id, media_type, detected_kind, filename, mime_type, processing_status, inferred_role, page_count, word_count, received_at)
			VALUES ($1,$2,$3,$4,$5,$6,'image','image','payment_proof.jpg','image/jpeg','complete','unclear',1,0,NOW())
		`, proofID, brandID, dev, cvid, cid, imgGW)
		if err != nil {
			t.Fatalf("insert proof att: %v", err)
		}
		pagesJSON := `[{"page":1,"heading":"Bab 1","text":"Ini adalah isi naskah skripsi lengkap untuk pengecekan Turnitin.","method":"pdf_text"}]`
		_, err = pool.Exec(ctx, `
			INSERT INTO chat_attachments (id, brand_id, device_id, conversation_id, customer_id, gateway_message_id, media_type, detected_kind, filename, mime_type, processing_status, extracted_pages, inferred_role, page_count, word_count, received_at)
			VALUES ($1,$2,$3,$4,$5,$6,'document','pdf','naskah.pdf','application/pdf','complete',$7::jsonb,'main_material',12,2197,NOW())
		`, docID, brandID, dev, cvid, cid, docGW, pagesJSON)
		if err != nil {
			t.Fatalf("insert doc att: %v", err)
		}
		return proofID, docID
	}

	// Case A: Exact 6281391553537 repro — MENUNGGU_BAYAR_DP + proof image + PDF + non-payment text
	t.Run("CaseA_ProofWithDocAndNonPaymentText", func(t *testing.T) {
		recGW.reset()
		cid, cvid, _ := newChat("Client Repro 3537")
		oid, invID := makeOrderAndInv(cid, cvid, "ORD-PWD-A", "INV-FULL", "full", 10000, "draft", "unpaid", StageMenungguBayarDP)
		proofID, docID := insertProofAndDoc(cid, cvid, "PWD-A-IMG", "PWD-A-DOC")

		batch := debouncedBatch{
			BatchID:          uuid.New(),
			BufferKey:        makeDebounceKey(dev, cvid),
			DeviceID:         dev,
			ConvID:           cvid,
			CombinedBody:     "ini filenya kak, tolong dicek turnitin no repository ya",
			LastGatewayMsgID: "PWD-A-TXT",
			AttachmentRefs:   []string{"PWD-A-IMG", "PWD-A-DOC"},
			Messages: []debouncedMessage{
				{GatewayMessageID: "PWD-A-IMG", Body: "", ReceivedAt: time.Now().Add(-3 * time.Second)},
				{GatewayMessageID: "PWD-A-DOC", Body: "", ReceivedAt: time.Now().Add(-2 * time.Second)},
				{GatewayMessageID: "PWD-A-TXT", Body: "ini filenya kak, tolong dicek turnitin no repository ya", ReceivedAt: time.Now().Add(-1 * time.Second)},
			},
		}
		if err := srv.processDebouncedInboundBatch(ctx, batch); err != nil {
			t.Fatalf("processDebouncedInboundBatch failed: %v", err)
		}

		var stage string
		_ = pool.QueryRow(ctx, `SELECT agent_stage FROM orders WHERE id=$1`, oid).Scan(&stage)
		if stage != StageMenungguVerifikasiOwner {
			t.Fatalf("expected agent_stage=%s, got %s", StageMenungguVerifikasiOwner, stage)
		}
		var verStatus, notifyMsgID string
		var verAmt int64
		if err := pool.QueryRow(ctx, `
			SELECT status, expected_amount, COALESCE(notify_gateway_message_id,'')
			FROM dp_verification_requests WHERE invoice_id=$1 ORDER BY created_at DESC LIMIT 1
		`, invID).Scan(&verStatus, &verAmt, &notifyMsgID); err != nil {
			t.Fatalf("expected dp_verification_requests row: %v", err)
		}
		if verStatus != "pending" || verAmt != 10000 || notifyMsgID == "" {
			t.Fatalf("unexpected verification row: status=%q amt=%d notifyMsgID=%q", verStatus, verAmt, notifyMsgID)
		}
		_, sentFiles := recGW.snapshot()
		foundOwnerAlert := false
		for _, f := range sentFiles {
			if strings.Contains(f.To, ownerNorm) && strings.Contains(f.Caption, "Rp10.000") && strings.Contains(f.Caption, "ACC") {
				foundOwnerAlert = true
				break
			}
		}
		if !foundOwnerAlert {
			t.Fatalf("expected Owner WA (%s) to receive proof image with Rp10.000 & ACC caption, got %+v", ownerNorm, sentFiles)
		}
		var proofLinked, docLinked *uuid.UUID
		_ = pool.QueryRow(ctx, `SELECT linked_order_id FROM chat_attachments WHERE id=$1`, proofID).Scan(&proofLinked)
		_ = pool.QueryRow(ctx, `SELECT linked_order_id FROM chat_attachments WHERE id=$1`, docID).Scan(&docLinked)
		if proofLinked == nil || *proofLinked != oid {
			t.Fatalf("expected proof attachment linked to %s, got %v", oid, proofLinked)
		}
		if docLinked == nil || *docLinked != oid {
			t.Fatalf("expected doc attachment linked to %s, got %v", oid, docLinked)
		}
	})

	// Case B: Proof + file + consultation question ("kira-kira berapa lama kak?")
	t.Run("CaseB_ProofWithConsultationQuestion", func(t *testing.T) {
		recGW.reset()
		cid, cvid, _ := newChat("Client Consult 3537")
		oid, invID := makeOrderAndInv(cid, cvid, "ORD-PWD-B", "INV-FULL", "full", 10000, "draft", "unpaid", StageMenungguBayarDP)
		_, _ = insertProofAndDoc(cid, cvid, "PWD-B-IMG", "PWD-B-DOC")

		batch := debouncedBatch{
			BatchID:          uuid.New(),
			BufferKey:        makeDebounceKey(dev, cvid),
			DeviceID:         dev,
			ConvID:           cvid,
			CombinedBody:     "kira-kira berapa lama kak?",
			LastGatewayMsgID: "PWD-B-TXT",
			AttachmentRefs:   []string{"PWD-B-IMG", "PWD-B-DOC"},
			Messages: []debouncedMessage{
				{GatewayMessageID: "PWD-B-IMG", Body: "", ReceivedAt: time.Now().Add(-3 * time.Second)},
				{GatewayMessageID: "PWD-B-DOC", Body: "", ReceivedAt: time.Now().Add(-2 * time.Second)},
				{GatewayMessageID: "PWD-B-TXT", Body: "kira-kira berapa lama kak?", ReceivedAt: time.Now().Add(-1 * time.Second)},
			},
		}
		if !isPureConsultationNoOrderIntent(batch.CombinedBody) {
			t.Fatalf("test setup sanity check: expected %q to trigger isPureConsultationNoOrderIntent", batch.CombinedBody)
		}
		if err := srv.processDebouncedInboundBatch(ctx, batch); err != nil {
			t.Fatalf("processDebouncedInboundBatch failed: %v", err)
		}
		var stage string
		_ = pool.QueryRow(ctx, `SELECT agent_stage FROM orders WHERE id=$1`, oid).Scan(&stage)
		if stage != StageMenungguVerifikasiOwner {
			t.Fatalf("expected agent_stage=%s even with consultation text, got %s", StageMenungguVerifikasiOwner, stage)
		}
		var verCount int
		_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM dp_verification_requests WHERE invoice_id=$1 AND status='pending'`, invID).Scan(&verCount)
		if verCount != 1 {
			t.Fatalf("expected 1 pending dp_verification_requests row, got %d", verCount)
		}
	})

	// Case C: Settlement proof + non-payment text ("kirim hasilnya ke sini ya kak")
	t.Run("CaseC_SettlementProofWithNonPaymentText", func(t *testing.T) {
		recGW.reset()
		cid, cvid, jid := newChat("Client Settlement 3537")
		oid, invID := makeOrderAndInv(cid, cvid, "ORD-PWD-C", "INV-SET", "settlement", 25000, "active", "dp_paid", StageDiproses)
		proof := &paymentProofAlertPayload{
			AttachmentID: uuid.New(),
			SourceMsgID:  "PWD-C-IMG",
			ImageBytes:   fakeJPEG,
			Filename:     "pelunasan.jpg",
			MimeType:     "image/jpeg",
			Analysis: &ai.PaymentProofAnalysis{
				IsPaymentProof: true,
				Status:         "berhasil",
				Amount:         25000,
				Channel:        "QRIS BCA",
				Analyzed:       true,
			},
		}
		res, handled := srv.tryHandleClientSettlementPaymentReport(ctx, brandID, cvid, cid, dev, jid, "Client Settlement 3537", "kirim hasilnya ke sini ya kak", true, proof)
		if !handled || !res.OwnerNotified || res.OrderID != oid {
			t.Fatalf("expected settlement proof handled & owner notified, got handled=%v res=%+v", handled, res)
		}
		var verCount int
		_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM dp_verification_requests WHERE invoice_id=$1 AND status='pending'`, invID).Scan(&verCount)
		if verCount != 1 {
			t.Fatalf("expected 1 pending settlement dp_verification_requests row, got %d", verCount)
		}
		_, sentFiles := recGW.snapshot()
		found := false
		for _, f := range sentFiles {
			if strings.Contains(f.To, ownerNorm) && strings.Contains(f.Caption, "Pelunasan") && strings.Contains(f.Caption, "Rp25.000") {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected owner settlement alert with image, got %+v", sentFiles)
		}
	})

	// Case D: Non-payment image while awaitingPay=true -> returns nil proof payload & does NOT alert owner
	t.Run("CaseD_NonReceiptImageWhileAwaitingPayment", func(t *testing.T) {
		origProof := srv.visionProofAnalyzer
		origImg := srv.visionImageAnalyzer
		t.Cleanup(func() {
			srv.visionProofAnalyzer = origProof
			srv.visionImageAnalyzer = origImg
		})
		srv.visionProofAnalyzer = func(ctx context.Context, imgBytes []byte, mimeType string, expectedAmt int64, caption string) ai.PaymentProofAnalysis {
			return ai.PaymentProofAnalysis{
				IsPaymentProof: false,
				Status:         "tidak_terbaca",
				Amount:         0,
				Analyzed:       true,
				Supported:      true,
				ModelID:        "test-vision",
			}
		}
		srv.visionImageAnalyzer = func(ctx context.Context, imgBytes []byte, mimeType, caption, contextHint string) ai.VisionImageResult {
			return ai.VisionImageResult{
				Category:      "task_question",
				Summary:       "Screenshot soal tugas kuliah",
				ExtractedText: "1. Jelaskan konsep...",
				Analyzed:      true,
				Supported:     true,
				ModelID:       "test-vision",
			}
		}
		cid, cvid, jid := newChat("Client NonReceipt")
		attID := uuid.New()
		_, _ = pool.Exec(ctx, `
			INSERT INTO chat_attachments (id, brand_id, device_id, conversation_id, customer_id, gateway_message_id, media_type, detected_kind, filename, mime_type, processing_status, inferred_role, page_count, word_count, received_at)
			VALUES ($1,$2,$3,$4,$5,'PWD-D-IMG','image','image','soal.jpg','image/jpeg','complete','unclear',1,0,NOW())
		`, attID, brandID, dev, cvid, cid)
		atts, proof := srv.applySmartImageGateAndVision(ctx, brandID, cvid, cid, dev, jid, "ini soalnya kak", []chatAttachmentRow{{
			ID: attID, DeviceID: dev, GatewayMessageID: "PWD-D-IMG", MediaType: "image", DetectedKind: "image",
			Filename: "soal.jpg", MimeType: "image/jpeg", InferredRole: "unclear",
		}}, true, 10000)
		if proof != nil {
			t.Fatalf("expected nil proof payload for non-receipt image, got %+v", proof)
		}
		if atts[0].InferredRole == "payment_proof" {
			t.Fatalf("expected non-receipt image NOT to be marked payment_proof, got %+v", atts[0])
		}
	})

	// Case E: Smart Debounce context.Canceled during Vision -> exits cleanly without mutating chat_attachments
	t.Run("CaseE_CanceledContextDoesNotPoisonAttachment", func(t *testing.T) {
		origProof := srv.visionProofAnalyzer
		t.Cleanup(func() { srv.visionProofAnalyzer = origProof })
		cancelCtx, cancel := context.WithCancel(ctx)
		srv.visionProofAnalyzer = func(c context.Context, imgBytes []byte, mimeType string, expectedAmt int64, caption string) ai.PaymentProofAnalysis {
			cancel()
			return ai.PaymentProofAnalysis{
				Status:    "tidak_terbaca",
				Analyzed:  false,
				Supported: false,
				ModelID:   "test-vision",
			}
		}
		cid, cvid, jid := newChat("Client Canceled Vision")
		attID := uuid.New()
		_, _ = pool.Exec(ctx, `
			INSERT INTO chat_attachments (id, brand_id, device_id, conversation_id, customer_id, gateway_message_id, media_type, detected_kind, filename, mime_type, processing_status, inferred_role, extracted_pages, page_count, word_count, received_at)
			VALUES ($1,$2,$3,$4,$5,'PWD-E-IMG','image','image','proof.jpg','image/jpeg','complete','unclear','[]'::jsonb,1,0,NOW())
		`, attID, brandID, dev, cvid, cid)
		_, proof := srv.applySmartImageGateAndVision(cancelCtx, brandID, cvid, cid, dev, jid, "", []chatAttachmentRow{{
			ID: attID, DeviceID: dev, GatewayMessageID: "PWD-E-IMG", MediaType: "image", DetectedKind: "image",
			Filename: "proof.jpg", MimeType: "image/jpeg", InferredRole: "unclear",
		}}, true, 10000)
		if proof != nil {
			t.Fatalf("expected nil proof on canceled context, got %+v", proof)
		}
		var role, pages string
		_ = pool.QueryRow(ctx, `SELECT inferred_role, extracted_pages::text FROM chat_attachments WHERE id=$1`, attID).Scan(&role, &pages)
		if role == "payment_proof" || strings.Contains(pages, `"vision"`) {
			t.Fatalf("canceled Vision call must not mutate chat_attachments: role=%q pages=%s", role, pages)
		}
	})
}
