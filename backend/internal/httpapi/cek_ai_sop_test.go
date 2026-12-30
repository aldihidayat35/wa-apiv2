package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
)

func TestMatchBrandServiceCekAIPriorityOverArticleAndMakalah(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()
	brandID := uuid.MustParse("00000000-0000-4000-8000-000000000101")

	ensure := func(code, name, cat, skill string, price int64) (uuid.UUID, bool) {
		var id uuid.UUID
		if pool.QueryRow(ctx, `SELECT id FROM services WHERE brand_id=$1 AND UPPER(code)=UPPER($2) LIMIT 1`, brandID, code).Scan(&id) == nil {
			return id, false
		}
		id = uuid.New()
		_, err := pool.Exec(ctx, `
			INSERT INTO services (id, brand_id, code, name, category, skill_required, unit, base_price, duration_days, revision_limit, is_fixed_price, is_active)
			VALUES ($1,$2,$3,$4,$5,$6,'dokumen',$7,1,0,TRUE,TRUE)
		`, id, brandID, code, name, cat, skill, price)
		if err != nil {
			t.Fatalf("insert service %s failed: %v", code, err)
		}
		return id, true
	}

	var created []uuid.UUID
	for _, s := range []struct {
		code, name, cat, skill string
		price                  int64
	}{
		{"CEK-AI-GPTZERO", "Cek AI (GPTZero)", "Pengecekan Plagiasi & AI", "turnitin", 12000},
		{"CEK-TURNITIN", "Cek Turnitin", "Pengecekan Plagiasi & AI", "turnitin", 10000},
		{"CEK-PAKET-TA", "Paket Cek Turnitin + Cek AI", "Pengecekan Plagiasi & AI", "turnitin", 20000},
		{"PRF-AI-20", "Parafrase AI (Target < 20%)", "Jasa Parafrase (Turnitin)", "parafrase", 75000},
		{"TKT-ARTIKEL", "Artikel", "Tugas & Karya Tulis", "artikel", 50000},
		{"TKT-MAKALAH", "Makalah", "Tugas & Karya Tulis", "makalah", 30000},
		{"TKT-JURNAL", "Jurnal", "Tugas & Karya Tulis", "jurnal", 75000},
	} {
		if id, ins := ensure(s.code, s.name, s.cat, s.skill, s.price); ins {
			created = append(created, id)
		}
	}
	t.Cleanup(func() {
		for _, id := range created {
			_, _ = pool.Exec(ctx, `DELETE FROM services WHERE id=$1`, id)
		}
	})

	cases := []struct {
		msg  string
		want string
	}{
		{"Mau cek AI artikel ini kak", "CEK-AI-GPTZERO"},
		{"Tolong cek AI makalah saya", "CEK-AI-GPTZERO"},
		{"Mau cek AI jurnal ini", "CEK-AI-GPTZERO"},
		{"Mau deteksi AI kak", "CEK-AI-GPTZERO"},
		{"Mau cek Turnitin dan cek AI", "CEK-PAKET-TA"},
		{"Mau parafrase AI", "PRF-AI-20"},
	}
	for _, tc := range cases {
		_, code, _, _, _, ok := srv.matchBrandServiceForMessage(ctx, brandID, tc.msg)
		if !ok || !strings.EqualFold(code, tc.want) {
			t.Errorf("matchBrandServiceForMessage(%q) = ok:%v code:%q, want %q", tc.msg, ok, code, tc.want)
		}
	}

	if !isCekAIOnlyService("CEK-AI-GPTZERO", "Cek AI (GPTZero)") {
		t.Errorf("expected isCekAIOnlyService(CEK-AI-GPTZERO)=true")
	}
	if isCekAIOnlyService("CEK-PAKET-TA", "Paket Cek Turnitin + Cek AI") {
		t.Errorf("expected isCekAIOnlyService(CEK-PAKET-TA)=false")
	}
	if isCekAIOnlyService("CEK-TURNITIN", "Cek Turnitin") {
		t.Errorf("expected isCekAIOnlyService(CEK-TURNITIN)=false")
	}
}

func TestCekAISOPDirectQRISNoFormNoFilterAndFlexibleReorder(t *testing.T) {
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
	gCfg, _ := json.Marshal(map[string]any{"owner_wa_number": "6281299990088"})
	_, _ = pool.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_at) VALUES ('global_settings', $1::jsonb, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
	`, string(gCfg))

	var cekAISvcID uuid.UUID
	var createdSvc bool
	if pool.QueryRow(ctx, `SELECT id FROM services WHERE brand_id=$1 AND UPPER(code)='CEK-AI-GPTZERO' LIMIT 1`, brandID).Scan(&cekAISvcID) != nil {
		cekAISvcID = uuid.New()
		_, err := pool.Exec(ctx, `
			INSERT INTO services (id, brand_id, code, name, category, skill_required, unit, base_price, duration_days, revision_limit, is_fixed_price, is_active, form_config)
			VALUES ($1,$2,'CEK-AI-GPTZERO','Cek AI (GPTZero)','Pengecekan Plagiasi & AI','turnitin','dokumen',12000,1,0,TRUE,TRUE,'{"required_fields":[],"optional_fields":[]}'::jsonb)
		`, cekAISvcID, brandID)
		if err != nil {
			t.Fatalf("insert CEK-AI-GPTZERO failed: %v", err)
		}
		createdSvc = true
	}

	dev := "dev-cekai-" + uuid.NewString()[:4]
	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, dev, brandID)

	var custIDs, convIDs []uuid.UUID
	newChat := func(name string) (uuid.UUID, uuid.UUID, string) {
		phone := fmt.Sprintf("628318%07d", time.Now().UnixNano()%10000000)
		jid := phone + "@s.whatsapp.net"
		cid, cvid := uuid.New(), uuid.New()
		_, _ = pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed) VALUES ($1,$2,$3,$4,$5,'ai')`, cid, brandID, jid, phone, name)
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
		if createdSvc {
			_, _ = pool.Exec(ctx, `DELETE FROM services WHERE id=$1`, cekAISvcID)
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

	assertCleanCekAIReply := func(label, reply string) {
		low := strings.ToLower(reply)
		for _, banned := range []string{"filter", "dapus", "daftar pustaka", "form pemesanan", "isi form"} {
			if strings.Contains(low, banned) {
				t.Errorf("%s: Cek AI reply must NOT mention %q, got %q", label, banned, reply)
			}
		}
	}

	// Case 1: Intent without file -> immediate 1-bubble QRIS Rp12.000 asking for file, NO form, NO filter.
	c1, cv1, j1 := newChat("CekAI NoFile")
	r1, err := srv.runStage1Turn(ctx, brandID, cv1, c1, dev, j1, "CekAI NoFile", "CAI-1", "Mau cek AI kak", nil, true)
	if err != nil || !r1.QRISSent || r1.QRISAmount != 12000 || r1.Stage == StageMenungguForm {
		t.Fatalf("Case 1: expected immediate QRIS 12000 without form, got res=%+v err=%v", r1, err)
	}
	if !strings.Contains(strings.ToLower(r1.ReplyText), "kirim file") {
		t.Errorf("Case 1: expected caption to ask client to send file, got %q", r1.ReplyText)
	}
	assertCleanCekAIReply("Case 1", r1.ReplyText)

	// Case 2: File first with "cek ai kak" -> immediate 1-bubble QRIS Rp12.000, NO form, NO filter.
	c2, cv2, j2 := newChat("CekAI WithFile")
	docAtt := &stageInboundAttachment{
		Filename: "artikel_final.docx",
		MimeType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		AIContexts: []ai.AttachmentContext{
			{Filename: "artikel_final.docx", DetectedKind: "docx", Role: "main_material"},
		},
	}
	r2, err := srv.runStage1Turn(ctx, brandID, cv2, c2, dev, j2, "CekAI WithFile", "CAI-2", "cek ai kak", docAtt, true)
	if err != nil || !r2.QRISSent || r2.QRISAmount != 12000 || r2.Stage == StageMenungguForm {
		t.Fatalf("Case 2: expected immediate QRIS 12000 with doc without form, got res=%+v err=%v", r2, err)
	}
	assertCleanCekAIReply("Case 2", r2.ReplyText)

	// Case 3: Pure price inquiry -> NO QRIS, NO form; then "oke kak" -> immediate 1-bubble QRIS Rp12.000 (NEVER form!).
	c3, cv3, j3 := newChat("CekAI PriceThenOK")
	r3a, err := srv.runStage1Turn(ctx, brandID, cv3, c3, dev, j3, "CekAI PriceThenOK", "CAI-3A", "Cek AI berapa kak?", nil, true)
	if err != nil || r3a.QRISSent || r3a.Stage != StageSapaanAwal {
		t.Fatalf("Case 3a: expected StageSapaanAwal without QRIS, got res=%+v err=%v", r3a, err)
	}
	assertCleanCekAIReply("Case 3a", r3a.ReplyText)
	var lastQType string
	_ = pool.QueryRow(ctx, `SELECT COALESCE(last_question_type,'') FROM orders WHERE id=$1`, r3a.OrderID).Scan(&lastQType)
	if lastQType != "offer_upfront_check" {
		t.Fatalf("Case 3a: expected last_question_type='offer_upfront_check', got %q", lastQType)
	}
	r3b, err := srv.runStage1Turn(ctx, brandID, cv3, c3, dev, j3, "CekAI PriceThenOK", "CAI-3B", "oke kak", nil, true)
	if err != nil || !r3b.QRISSent || r3b.QRISAmount != 12000 || r3b.Stage == StageMenungguForm {
		t.Fatalf("Case 3b: expected immediate QRIS 12000 after 'oke kak' (never form), got res=%+v err=%v", r3b, err)
	}
	assertCleanCekAIReply("Case 3b", r3b.ReplyText)

	// Case 4: Turn 1 double order -> confirm 2 files Rp24.000 without QRIS -> "Iya" -> 1-bubble QRIS Rp24.000 asking for file.
	c4, cv4, j4 := newChat("CekAI DoubleTurn1")
	r4a, err := srv.runStage1Turn(ctx, brandID, cv4, c4, dev, j4, "CekAI DoubleTurn1", "CAI-4A", "Mau cek AI 2 file kak", nil, true)
	if err != nil || r4a.QRISSent || r4a.Intent != "confirm_multi_qty" {
		t.Fatalf("Case 4a: expected confirm_multi_qty without QRIS, got res=%+v err=%v", r4a, err)
	}
	if !strings.Contains(r4a.ReplyText, "2") || !strings.Contains(r4a.ReplyText, "24.000") {
		t.Errorf("Case 4a: expected confirmation with 2 and 24.000, got %q", r4a.ReplyText)
	}
	assertCleanCekAIReply("Case 4a", r4a.ReplyText)
	r4b, err := srv.runStage1Turn(ctx, brandID, cv4, c4, dev, j4, "CekAI DoubleTurn1", "CAI-4B", "Iya", nil, true)
	if err != nil || !r4b.QRISSent || r4b.QRISAmount != 24000 {
		t.Fatalf("Case 4b: expected 1-bubble QRIS 24000 after 'Iya', got res=%+v err=%v", r4b, err)
	}
	if !strings.Contains(strings.ToLower(r4b.ReplyText), "kirim file") {
		t.Errorf("Case 4b: expected caption to ask for files, got %q", r4b.ReplyText)
	}
	assertCleanCekAIReply("Case 4b", r4b.ReplyText)

	// Case 5a: Post-closed reorder 1 file -> add 2nd file confirm -> "Iya" -> QRIS Rp24.000.
	c5, cv5, j5 := newChat("CekAI Reorder")
	_, _ = pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, customer_id, conversation_id, service_id, order_code, title, status, payment_status, total_amount, net_amount, dp_amount, paid_amount, remaining_amount, agent_stage, dp_qris_sent_at, is_recorded, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,'Cek AI (GPTZero)','closed','paid_full',12000,12000,12000,12000,0,'DIPROSES',NOW()-interval '10 minutes',TRUE,NOW()-interval '5 minutes')
	`, uuid.New(), brandID, c5, cv5, cekAISvcID, "CAI-CLS-"+uuid.NewString()[:4])
	r5a, err := srv.runStage1Turn(ctx, brandID, cv5, c5, dev, j5, "CekAI Reorder", "CAI-5A", "Mau yg ini juga ka", nil, true)
	if err != nil || !r5a.QRISSent || r5a.QRISAmount != 12000 {
		t.Fatalf("Case 5a: expected immediate QRIS 12000 on post-closed reorder, got res=%+v err=%v", r5a, err)
	}
	assertCleanCekAIReply("Case 5a", r5a.ReplyText)
	r5b, err := srv.runStage1Turn(ctx, brandID, cv5, c5, dev, j5, "CekAI Reorder", "CAI-5B", "Sama ini 2 file ka", nil, true)
	if err != nil || r5b.QRISSent || r5b.Intent != "confirm_multi_qty" {
		t.Fatalf("Case 5b: expected confirm_multi_qty without QRIS, got res=%+v err=%v", r5b, err)
	}
	r5c, err := srv.runStage1Turn(ctx, brandID, cv5, c5, dev, j5, "CekAI Reorder", "CAI-5C", "Iya", nil, true)
	if err != nil || !r5c.QRISSent || r5c.QRISAmount != 24000 {
		t.Fatalf("Case 5c: expected 1-bubble QRIS 24000 after 'Iya', got res=%+v err=%v", r5c, err)
	}

	// Case 5b: Separate chat with closed Cek AI (GPTZero) Rp12.000 + proactive Rp24.000 proof -> draft "Cek AI (GPTZero) (2 file)" Rp24.000 + 1 brief check ack.
	c6, cv6, j6 := newChat("CekAI Proactive2x")
	_, _ = pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, customer_id, conversation_id, service_id, order_code, title, status, payment_status, total_amount, net_amount, dp_amount, paid_amount, remaining_amount, agent_stage, is_recorded, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,'Cek AI (GPTZero)','closed','paid_full',12000,12000,12000,12000,0,'DIPROSES',TRUE,NOW()-interval '10 minutes')
	`, uuid.New(), brandID, c6, cv6, cekAISvcID, "CAI-CLS2-"+uuid.NewString()[:4])
	proof24k := &paymentProofAlertPayload{
		AttachmentID: uuid.New(),
		SourceMsgID:  "CAI-PROOF-24K",
		ImageBytes:   []byte("fake-jpg"),
		Filename:     "bukti24k.jpg",
		MimeType:     "image/jpeg",
		Analysis: &ai.PaymentProofAnalysis{
			Analyzed:       true,
			IsPaymentProof: true,
			Status:         "berhasil",
			Amount:         24000,
			Channel:        "QRIS (DANA)",
		},
	}
	handled, reply, perr := srv.tryHandleProactivePaymentProof(ctx, brandID, cv6, c6, dev, j6, "CekAI Proactive2x", "Sudah bayar ya kak", nil, proof24k, true)
	if perr != nil || !handled || reply != paymentProofCheckAckMessage {
		t.Fatalf("Case 5b: expected handled=true brief check ack, got handled=%v reply=%q err=%v", handled, reply, perr)
	}
	var gotTitle string
	var gotNet int64
	if err := pool.QueryRow(ctx, `SELECT title, net_amount FROM orders WHERE conversation_id=$1 AND status='draft' ORDER BY created_at DESC LIMIT 1`, cv6).Scan(&gotTitle, &gotNet); err != nil {
		t.Fatalf("Case 5b: expected draft order created for 2x Cek AI, err=%v", err)
	}
	if gotTitle != "Cek AI (GPTZero) (2 file)" || gotNet != 24000 {
		t.Fatalf("Case 5b: expected 'Cek AI (GPTZero) (2 file)' 24000, got title=%q net=%d", gotTitle, gotNet)
	}
	var c6Out int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=$1 AND direction='outbound'`, cv6).Scan(&c6Out)
	if c6Out != 1 {
		t.Fatalf("Case 5b: expected 1 brief check ack outbound message to client, got %d", c6Out)
	}
}
