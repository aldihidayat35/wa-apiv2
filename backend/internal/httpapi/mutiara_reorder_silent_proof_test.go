package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
)

func TestLooksLikeQRISPromiseWithMinorQuestion(t *testing.T) {
	exact := "Siap Kak, file tugas akhirnya sudah kami terima ya 😊 Dapusnya di-exclude juga kan seperti sebelumnya? Untuk ceknya Rp10.000, silakan payment di sini ya Kak, nanti langsung masuk antrean."
	if !looksLikeQRISPromiseText(exact) {
		t.Fatalf("expected looksLikeQRISPromiseText=true for exact Mutiara message")
	}
	if got := extractPaymentDirectiveAmount(exact); got != 10000 {
		t.Fatalf("expected extracted amount 10000, got %d", got)
	}

	neg := []string{
		"Berarti Kakak pesan 2 Cek Turnitin ya (total Rp20.000)?",
		"File skripsinya sudah kami terima ya Kak 😊 Maksud 'on dapus' itu daftar pustakanya di-exclude atau ikut dicek ya Kak? Pembayarannya di awal dulu ya biar langsung masuk antrean",
		"Bisa Kak, Cek Turnitin Rp10.000/dokumen. Mau langsung cek, Kak? 😊",
		"Terima kasih Kak, kami cek dulu pembayarannya ya.",
	}
	for _, s := range neg {
		if looksLikeQRISPromiseText(s) {
			t.Errorf("expected looksLikeQRISPromiseText=false for %q", s)
		}
	}
}

func TestFormatFileReadingAckMessage(t *testing.T) {
	cases := []struct {
		mediaType, filename, mimeType, want string
	}{
		{"image", "foto.jpg", "image/jpeg", "Kami cek dulu gambarnya ya, Kak"},
		{"document", "skripsi.pdf", "application/pdf", "Kami cek dulu PDF-nya ya, Kak"},
		{"document", "revisi.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "Kami cek dulu dokumennya ya, Kak"},
		{"document", "data.xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "Kami cek dulu dokumennya ya, Kak"},
		{"document", "lampiran.zip", "application/zip", "Kami cek dulu filenya ya, Kak"},
	}
	for _, tc := range cases {
		if got := formatFileReadingAckMessage(tc.mediaType, tc.filename, tc.mimeType); got != tc.want {
			t.Errorf("formatFileReadingAckMessage(%q,%q,%q)=%q, want %q", tc.mediaType, tc.filename, tc.mimeType, got, tc.want)
		}
	}
}

func TestMutiaraReorderMultiFileAndSilentPaymentProof(t *testing.T) {
	srv, pool, baseGW, _, _ := setupTestServer(t)
	recGW := &recordingTestGateway{WhatsAppGateway: baseGW}
	srv.gw = recGW
	ctx := context.Background()
	brandID := uuid.MustParse("00000000-0000-4000-8000-000000000101")

	var prevQRIS, prevGlobal []byte
	hadQRIS := pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key='payment_qris'`).Scan(&prevQRIS) == nil
	hadGlobal := pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key='global_settings'`).Scan(&prevGlobal) == nil
	qCfg, _ := json.Marshal(map[string]any{
		"enabled":        true,
		"provider_label": "Test QRIS",
		"static_payload": testValidStaticQRISPayload(),
	})
	_, _ = pool.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_at) VALUES ('payment_qris', $1::jsonb, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
	`, string(qCfg))
	ownerPhone := "6281299990077"
	gCfg, _ := json.Marshal(map[string]any{"owner_wa_number": ownerPhone})
	_, _ = pool.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_at) VALUES ('global_settings', $1::jsonb, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
	`, string(gCfg))

	var cekSvcID, paketSvcID uuid.UUID
	var createdCek, createdPaket bool
	if pool.QueryRow(ctx, `SELECT id FROM services WHERE brand_id=$1 AND UPPER(code)='CEK-TURNITIN' LIMIT 1`, brandID).Scan(&cekSvcID) != nil {
		cekSvcID = uuid.New()
		_, _ = pool.Exec(ctx, `
			INSERT INTO services (id, brand_id, code, name, category, skill_required, unit, base_price, duration_days, revision_limit, is_fixed_price, is_active)
			VALUES ($1,$2,'CEK-TURNITIN','Cek Turnitin','Pengecekan Plagiasi & AI','turnitin','dokumen',10000,1,0,TRUE,TRUE)
		`, cekSvcID, brandID)
		createdCek = true
	}
	if pool.QueryRow(ctx, `SELECT id FROM services WHERE brand_id=$1 AND base_price=20000 AND is_active=TRUE LIMIT 1`, brandID).Scan(&paketSvcID) != nil {
		paketSvcID = uuid.New()
		_, _ = pool.Exec(ctx, `
			INSERT INTO services (id, brand_id, code, name, category, skill_required, unit, base_price, duration_days, revision_limit, is_fixed_price, is_active)
			VALUES ($1,$2,'PAKET-CEK-TUR-AI-TEST','Paket Cek Turnitin + Cek AI','Pengecekan Plagiasi & AI','turnitin','dokumen',20000,1,0,TRUE,TRUE)
		`, paketSvcID, brandID)
		createdPaket = true
	}

	dev := "dev-mut-" + uuid.NewString()[:4]
	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, dev, brandID)

	var custIDs, convIDs []uuid.UUID
	newChat := func(name string) (uuid.UUID, uuid.UUID, string) {
		phone := fmt.Sprintf("628319%07d", time.Now().UnixNano()%10000000)
		jid := phone + "@s.whatsapp.net"
		cid, cvid := uuid.New(), uuid.New()
		_, _ = pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed) VALUES ($1,$2,$3,$4,$5,'mt')`, cid, brandID, jid, phone, name)
		_, _ = pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode, chat_version) VALUES ($1,$2,$3,$4,'auto',1)`, cvid, brandID, dev, cid)
		custIDs = append(custIDs, cid)
		convIDs = append(convIDs, cvid)
		return cid, cvid, jid
	}

	t.Cleanup(func() {
		for _, cvid := range convIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM owner_call_reminders WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM dp_verification_requests WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM chat_attachments WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM ai_runs WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM agent_inbound_events WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM invoices WHERE order_id IN (SELECT id FROM orders WHERE conversation_id=$1)`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM messages WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE id=$1`, cvid)
		}
		for _, cid := range custIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, cid)
		}
		_, _ = pool.Exec(ctx, `DELETE FROM brand_devices WHERE device_id=$1`, dev)
		if createdCek {
			_, _ = pool.Exec(ctx, `DELETE FROM services WHERE id=$1`, cekSvcID)
		}
		if createdPaket {
			_, _ = pool.Exec(ctx, `DELETE FROM services WHERE id=$1`, paketSvcID)
		}
		if hadQRIS {
			_, _ = pool.Exec(ctx, `UPDATE app_settings SET value=$1::jsonb WHERE key='payment_qris'`, string(prevQRIS))
		} else {
			_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key='payment_qris'`)
		}
		if hadGlobal {
			_, _ = pool.Exec(ctx, `UPDATE app_settings SET value=$1::jsonb WHERE key='global_settings'`, string(prevGlobal))
		} else {
			_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key='global_settings'`)
		}
	})

	// --- Scenario A: Post-closed reorder -> 1 file QRIS -> add 2nd file confirm -> "Iya" -> QRIS Rp20.000 -> silent proof ---
	c1, cv1, j1 := newChat("Mutiara Reorder")
	_, _ = pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, customer_id, conversation_id, service_id, order_code, title, status, payment_status, total_amount, net_amount, dp_amount, paid_amount, remaining_amount, agent_stage, dp_qris_sent_at, is_recorded, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,'Cek Turnitin','closed','paid_full',10000,10000,10000,10000,0,'DIPROSES',NOW()-interval '10 minutes',TRUE,NOW()-interval '5 minutes')
	`, uuid.New(), brandID, c1, cv1, cekSvcID, "MT-CLS-"+uuid.NewString()[:4])

	// A1: emitQRISIfPaymentDirective is NOT blocked by closed order's 10m-old dp_qris_sent_at!
	rA1, err := srv.runStage1Turn(ctx, brandID, cv1, c1, dev, j1, "Mutiara Reorder", "MT-1", "Mau yg ini juga ka", nil, true)
	if err != nil || !rA1.QRISSent || rA1.QRISAmount != 10000 {
		t.Fatalf("A1: expected immediate 1-bubble QRIS 10000 on post-closed reorder, got res=%+v err=%v", rA1, err)
	}

	// A2: Client adds 2nd file / says "2 file ka" -> MUST confirm count WITHOUT sending QRIS!
	rA2, err := srv.runStage1Turn(ctx, brandID, cv1, c1, dev, j1, "Mutiara Reorder", "MT-2", "Sama ini 2 file ka", nil, true)
	if err != nil || rA2.QRISSent || rA2.Intent != "confirm_multi_qty" {
		t.Fatalf("A2: expected multi-qty confirmation WITHOUT QRIS, got res=%+v err=%v", rA2, err)
	}

	// A3: Client replies "Iya" -> MUST emit 1-bubble QRIS for Rp20.000!
	rA3, err := srv.runStage1Turn(ctx, brandID, cv1, c1, dev, j1, "Mutiara Reorder", "MT-3", "Iya", nil, true)
	if err != nil || !rA3.QRISSent || rA3.QRISAmount != 20000 {
		t.Fatalf("A3: expected 1-bubble QRIS 20000 after client confirmed 2 files, got res=%+v err=%v", rA3, err)
	}

	// A4: Client sends payment proof screenshot Rp20.000 -> brief check ack (1 msg) to client & notify Owner!
	var beforeOut int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=$1 AND direction='outbound'`, cv1).Scan(&beforeOut)
	proof := &paymentProofAlertPayload{
		AttachmentID: uuid.New(),
		SourceMsgID:  "MT-PROOF-MSG",
		ImageBytes:   []byte("fake-jpg"),
		Filename:     "bukti20k.jpg",
		MimeType:     "image/jpeg",
		Analysis: &ai.PaymentProofAnalysis{
			Analyzed:       true,
			IsPaymentProof: true,
			Status:         "berhasil",
			Amount:         20000,
			Channel:        "QRIS (DANA)",
		},
	}
	rA4, err := srv.runStage1Turn(ctx, brandID, cv1, c1, dev, j1, "Mutiara Reorder", "MT-4", "Ditunggu segera ka", &stageInboundAttachment{PaymentProof: proof}, true)
	if err != nil || !rA4.OwnerNotified || rA4.ReplyText != paymentProofCheckAckMessage {
		t.Fatalf("A4: expected brief payment check ack to client + owner notified, got res=%+v err=%v", rA4, err)
	}
	var afterOut int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=$1 AND direction='outbound'`, cv1).Scan(&afterOut)
	if afterOut != beforeOut+1 {
		t.Fatalf("A4: expected exactly 1 outbound check ack message to client on payment proof, before=%d after=%d", beforeOut, afterOut)
	}

	// --- Scenario B: Proactive Rp20.000 proof with NO draft & closed Cek Turnitin (10k) -> reconciles to Cek Turnitin (2 file) NOT Paket Cek Turnitin + Cek AI ---
	c2, cv2, j2 := newChat("Mutiara Proactive 2x")
	_, _ = pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, customer_id, conversation_id, service_id, order_code, title, status, payment_status, total_amount, net_amount, dp_amount, paid_amount, remaining_amount, agent_stage, is_recorded, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,'Cek Turnitin','closed','paid_full',10000,10000,10000,10000,0,'DIPROSES',TRUE,NOW()-interval '10 minutes')
	`, uuid.New(), brandID, c2, cv2, cekSvcID, "MT-CLS2-"+uuid.NewString()[:4])
	handledB, replyB, errB := srv.tryHandleProactivePaymentProof(ctx, brandID, cv2, c2, dev, j2, "Mutiara Proactive 2x", "Ditunggu segera ka", nil, proof, true)
	if errB != nil || !handledB || replyB != paymentProofCheckAckMessage {
		t.Fatalf("B: expected handled=true and brief check ack, got handled=%v reply=%q err=%v", handledB, replyB, errB)
	}
	var bTitle string
	var bNet int64
	if err := pool.QueryRow(ctx, `SELECT title, net_amount FROM orders WHERE conversation_id=$1 AND status='draft' ORDER BY created_at DESC LIMIT 1`, cv2).Scan(&bTitle, &bNet); err != nil {
		t.Fatalf("B: expected draft order created for 2x Cek Turnitin, err=%v", err)
	}
	if bTitle != "Cek Turnitin (2 file)" || bNet != 20000 {
		t.Fatalf("B: expected 'Cek Turnitin (2 file)' 20000 (NOT Paket Cek Turnitin + Cek AI), got title=%q net=%d", bTitle, bNet)
	}
	var bOut int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=$1 AND direction='outbound'`, cv2).Scan(&bOut)
	if bOut != 1 {
		t.Fatalf("B: expected 1 brief check ack outbound message to client, got %d", bOut)
	}

	// --- Scenario C: Unmatched Rp37.000 proof with NO draft/closed order -> NO bogus draft, 1 brief check ack to client, forwarded to Owner ---
	c3, cv3, j3 := newChat("Unknown Proof")
	oddProof := &paymentProofAlertPayload{
		AttachmentID: uuid.New(),
		SourceMsgID:  "ODD-PROOF",
		ImageBytes:   []byte("fake-odd"),
		Filename:     "odd37k.jpg",
		MimeType:     "image/jpeg",
		Analysis: &ai.PaymentProofAnalysis{
			Analyzed:       true,
			IsPaymentProof: true,
			Status:         "berhasil",
			Amount:         37000,
			Channel:        "BCA",
		},
	}
	handledC, replyC, errC := srv.tryHandleProactivePaymentProof(ctx, brandID, cv3, c3, dev, j3, "Unknown Proof", "", nil, oddProof, true)
	if errC != nil || !handledC || replyC != paymentProofCheckAckMessage {
		t.Fatalf("C: expected handled=true and brief check ack, got handled=%v reply=%q err=%v", handledC, replyC, errC)
	}
	var cDrafts, cOut int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM orders WHERE conversation_id=$1`, cv3).Scan(&cDrafts)
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=$1 AND direction='outbound'`, cv3).Scan(&cOut)
	if cDrafts != 0 || cOut != 1 {
		t.Fatalf("C: expected 0 bogus drafts & 1 brief check ack to client, got drafts=%d out=%d", cDrafts, cOut)
	}
}
