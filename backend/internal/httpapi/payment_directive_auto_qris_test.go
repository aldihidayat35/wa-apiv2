package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPaymentDirectiveDetectionAndAmount(t *testing.T) {
	posCases := []struct {
		name string
		text string
		want int64
	}{
		{
			name: "exact_6283190767928_reply",
			text: "Siap Kak, catatannya kami masukkan: daftar pustaka di-exclude ya. Selanjutnya tinggal bayar Rp10.000-nya lewat QRIS yang dikirim ke sini, nanti langsung masuk antrean ceknya 😊",
			want: 10000,
		},
		{
			name: "dp_explicit_amount",
			text: "Oke Kak, silakan bayar DP Rp15.000 lewat QRIS ya.",
			want: 15000,
		},
		{
			name: "multi_file_total_via_qris",
			text: "Total 2 file Rp20.000, tinggal bayar via QRIS ya Kak.",
			want: 20000,
		},
		{
			name: "lanjut_dp_no_amount",
			text: "Lanjut DP sekarang lewat QRIS ya Kak.",
			want: 0,
		},
		{
			name: "prior_phrase_kept",
			text: "Bisa Kak, DP-nya Rp15.000 ya. QRIS-nya langsung kami kirim, sisanya nanti ya 😊",
			want: 15000,
		},
	}
	for _, tc := range posCases {
		if !looksLikeQRISPromiseText(tc.text) {
			t.Errorf("%s: expected looksLikeQRISPromiseText=true for %q", tc.name, tc.text)
		}
		if got := extractPaymentDirectiveAmount(tc.text); got != tc.want {
			t.Errorf("%s: extractPaymentDirectiveAmount=%d, want %d (text=%q)", tc.name, got, tc.want, tc.text)
		}
	}

	negCases := []struct {
		name string
		text string
	}{
		{
			name: "clarifying_17_34_18",
			text: "File skripsinya sudah kami terima ya Kak 😊 Maksud 'on dapus' itu daftar pustakanya di-exclude atau ikut dicek ya Kak? Pembayarannya di awal dulu ya biar langsung masuk antrean",
		},
		{
			name: "price_inquiry_offer",
			text: "Bisa Kak, Cek Turnitin Rp10.000/dokumen. Mau langsung cek, Kak? 😊",
		},
		{
			name: "range_dp_offer_question",
			text: "Untuk DP-nya 20-30% dulu Kak, di sini Rp5.000-7.500, sisanya setelah selesai. Mau lanjut DP sekarang, Kak?",
		},
		{
			name: "post_payment_check",
			text: "Terima kasih Kak, kami cek dulu pembayarannya ya. Begitu terverifikasi, langsung masuk antrean ceknya 😊",
		},
		{
			name: "post_payment_confirmed",
			text: "Oke Kak, pembayaran lunasnya sudah terkonfirmasi ya. Pesanannya langsung kami proses sesuai antrean.",
		},
	}
	for _, tc := range negCases {
		if looksLikeQRISPromiseText(tc.text) {
			t.Errorf("%s: expected looksLikeQRISPromiseText=false for %q", tc.name, tc.text)
		}
	}

	// Range stripping safeguard: no accidental lower-bound extraction.
	if got := extractPaymentDirectiveAmount("Untuk DP-nya Rp5.000-7.500 ya Kak"); got != 0 {
		t.Errorf("expected range to be ignored (0), got %d", got)
	}
}

func TestPaymentDirectiveAutoQRISFlow6283190767928(t *testing.T) {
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

	var cekSvcID, makSvcID uuid.UUID
	var createdCek, createdMak bool
	if pool.QueryRow(ctx, `SELECT id FROM services WHERE brand_id=$1 AND UPPER(code)='CEK-TURNITIN' LIMIT 1`, brandID).Scan(&cekSvcID) != nil {
		cekSvcID = uuid.New()
		_, err := pool.Exec(ctx, `
			INSERT INTO services (id, brand_id, code, name, category, skill_required, unit, base_price, duration_days, revision_limit, is_fixed_price, is_active)
			VALUES ($1,$2,'CEK-TURNITIN','Cek Turnitin','Pengecekan Plagiasi & AI','turnitin','dokumen',10000,1,0,TRUE,TRUE)
		`, cekSvcID, brandID)
		if err != nil {
			t.Fatalf("insert CEK-TURNITIN: %v", err)
		}
		createdCek = true
	}
	if pool.QueryRow(ctx, `SELECT id FROM services WHERE brand_id=$1 AND LOWER(name) LIKE '%makalah%' LIMIT 1`, brandID).Scan(&makSvcID) != nil {
		makSvcID = uuid.New()
		_, err := pool.Exec(ctx, `
			INSERT INTO services (id, brand_id, code, name, category, skill_required, unit, base_price, duration_days, revision_limit, is_fixed_price, is_active)
			VALUES ($1,$2,'MAKALAH-TEST','Makalah','Tugas & Karya Tulis','penulisan','dokumen',25000,2,1,TRUE,TRUE)
		`, makSvcID, brandID)
		if err != nil {
			t.Fatalf("insert Makalah: %v", err)
		}
		createdMak = true
	}

	dev := "dev-pdir-" + uuid.NewString()[:4]
	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, dev, brandID)

	var custIDs, convIDs []uuid.UUID
	newChat := func(name string) (uuid.UUID, uuid.UUID, string) {
		phone := fmt.Sprintf("628319%07d", time.Now().UnixNano()%10000000)
		jid := phone + "@s.whatsapp.net"
		cid, cvid := uuid.New(), uuid.New()
		_, _ = pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed) VALUES ($1,$2,$3,$4,$5,'pd')`, cid, brandID, jid, phone, name)
		_, _ = pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode, chat_version) VALUES ($1,$2,$3,$4,'auto',1)`, cvid, brandID, dev, cid)
		custIDs = append(custIDs, cid)
		convIDs = append(convIDs, cvid)
		return cid, cvid, jid
	}

	t.Cleanup(func() {
		for _, cvid := range convIDs {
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
		if createdMak {
			_, _ = pool.Exec(ctx, `DELETE FROM services WHERE id=$1`, makSvcID)
		}
		if hadQRIS {
			_, _ = pool.Exec(ctx, `UPDATE app_settings SET value=$1::jsonb WHERE key='payment_qris'`, string(prevQRIS))
		} else {
			_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key='payment_qris'`)
		}
	})

	// Scenario 1: Exact 6283190767928 Turnitin flow
	c1, cv1, j1 := newChat("Mutiara Test")
	ord1 := uuid.New()
	_, err := pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, customer_id, conversation_id, service_id, order_code, title, status, payment_status, total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount, agent_stage, is_recorded)
		VALUES ($1,$2,$3,$4,$5,$6,'Cek Turnitin','draft','unpaid',10000,0,10000,0,0,0,10000,'SAPAAN_AWAL',FALSE)
	`, ord1, brandID, c1, cv1, cekSvcID, "TST-TUR-"+uuid.NewString()[:4])
	if err != nil {
		t.Fatalf("insert ord1: %v", err)
	}

	// 1a. Clarifying reply at 17:34:18 must NOT emit QRIS.
	clarify := "File skripsinya sudah kami terima ya Kak 😊 Maksud 'on dapus' itu daftar pustakanya di-exclude atau ikut dicek ya Kak? Pembayarannya di awal dulu ya biar langsung masuk antrean"
	if _, sent := srv.emitQRISIfPaymentDirective(ctx, brandID, cv1, c1, dev, j1, clarify); sent {
		t.Fatalf("expected NO QRIS on clarifying reply")
	}

	// 1b. Exact 17:34:56 payment directive reply MUST emit 1 QRIS image bubble with reply as caption.
	directive := "Siap Kak, catatannya kami masukkan: daftar pustaka di-exclude ya. Selanjutnya tinggal bayar Rp10.000-nya lewat QRIS yang dikirim ke sini, nanti langsung masuk antrean ceknya 😊"
	qid, sent := srv.emitQRISIfPaymentDirective(ctx, brandID, cv1, c1, dev, j1, directive)
	if !sent || qid == "" {
		t.Fatalf("expected QRIS emitted on exact 6283190767928 directive, got sent=%v qid=%q", sent, qid)
	}

	var imgCount int
	var imgCaption string
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=$1 AND direction='outbound' AND content_type='image'`, cv1).Scan(&imgCount)
	_ = pool.QueryRow(ctx, `SELECT COALESCE(body,'') FROM messages WHERE conversation_id=$1 AND direction='outbound' AND content_type='image' ORDER BY sent_at DESC LIMIT 1`, cv1).Scan(&imgCaption)
	if imgCount != 1 || imgCaption != directive {
		t.Fatalf("expected 1 image bubble with exact directive caption, got count=%d caption=%q", imgCount, imgCaption)
	}

	var st string
	var sentAt *time.Time
	_ = pool.QueryRow(ctx, `SELECT agent_stage, dp_qris_sent_at FROM orders WHERE id=$1`, ord1).Scan(&st, &sentAt)
	if st != StageMenungguBayarDP || sentAt == nil {
		t.Fatalf("expected order moved to MENUNGGU_BAYAR_DP with dp_qris_sent_at set, got stage=%q sentAt=%v", st, sentAt)
	}
	var invType string
	var invAmt int64
	if err := pool.QueryRow(ctx, `SELECT invoice_type, amount FROM invoices WHERE order_id=$1 AND status='pending' ORDER BY created_at DESC LIMIT 1`, ord1).Scan(&invType, &invAmt); err != nil {
		t.Fatalf("expected pending full invoice, err=%v", err)
	}
	if invType != "full" || invAmt != 10000 {
		t.Fatalf("expected INV-FULL 10000, got type=%q amt=%d", invType, invAmt)
	}

	// 1c. Second emit must be blocked by 1x-only lock.
	if _, sent2 := srv.emitQRISIfPaymentDirective(ctx, brandID, cv1, c1, dev, j1, directive); sent2 {
		t.Fatalf("expected 1x-only lock to block duplicate QRIS")
	}

	// 1d. Follow-up question "Antrian keberapa emang?" must NOT send a late/duplicate QRIS.
	followRes, ferr := srv.runStage1Turn(ctx, brandID, cv1, c1, dev, j1, "Mutiara Test", "PD-FOLLOW-1", "Antrian keberapa emang?", nil, true)
	if ferr != nil || followRes.QRISSent {
		t.Fatalf("expected NO QRIS on follow-up queue question, got res=%+v err=%v", followRes, ferr)
	}

	// Scenario 2: Regular DP service with AI-specified nominal -> MUST use AI nominal (10000, NOT 25000).
	c2, cv2, j2 := newChat("Makalah Explicit DP")
	ord2 := uuid.New()
	_, err = pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, customer_id, conversation_id, service_id, order_code, title, status, payment_status, total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount, agent_stage, is_recorded)
		VALUES ($1,$2,$3,$4,$5,$6,'Makalah','draft','unpaid',25000,0,25000,0,0,0,25000,'GALI_KEBUTUHAN',FALSE)
	`, ord2, brandID, c2, cv2, makSvcID, "TST-MK2-"+uuid.NewString()[:4])
	if err != nil {
		t.Fatalf("insert ord2: %v", err)
	}
	if _, sent := srv.emitQRISIfPaymentDirective(ctx, brandID, cv2, c2, dev, j2, "Siap Kak, silakan bayar DP Rp10.000 lewat QRIS ya."); !sent {
		t.Fatalf("expected QRIS emitted for Scenario 2")
	}
	var inv2Type string
	var inv2Amt int64
	if err := pool.QueryRow(ctx, `SELECT invoice_type, amount FROM invoices WHERE order_id=$1 AND status='pending' ORDER BY created_at DESC LIMIT 1`, ord2).Scan(&inv2Type, &inv2Amt); err != nil {
		t.Fatalf("expected pending dp invoice for ord2, err=%v", err)
	}
	if inv2Type != "dp" || inv2Amt != 10000 {
		t.Fatalf("expected DP 10000 matching AI text, got type=%q amt=%d", inv2Type, inv2Amt)
	}

	// Scenario 3: Regular DP service WITHOUT explicit nominal -> MUST resolve via resolveDPForService (10000-15000, NOT 50000).
	c3, cv3, j3 := newChat("Makalah Auto DP")
	ord3 := uuid.New()
	_, err = pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, customer_id, conversation_id, service_id, order_code, title, status, payment_status, total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount, agent_stage, is_recorded)
		VALUES ($1,$2,$3,$4,$5,$6,'Makalah','draft','unpaid',50000,0,50000,0,0,0,50000,'GALI_KEBUTUHAN',FALSE)
	`, ord3, brandID, c3, cv3, makSvcID, "TST-MK3-"+uuid.NewString()[:4])
	if err != nil {
		t.Fatalf("insert ord3: %v", err)
	}
	if _, sent := srv.emitQRISIfPaymentDirective(ctx, brandID, cv3, c3, dev, j3, "Siap Kak, silakan bayar DP-nya lewat QRIS ya."); !sent {
		t.Fatalf("expected QRIS emitted for Scenario 3")
	}
	var inv3Type string
	var inv3Amt int64
	if err := pool.QueryRow(ctx, `SELECT invoice_type, amount FROM invoices WHERE order_id=$1 AND status='pending' ORDER BY created_at DESC LIMIT 1`, ord3).Scan(&inv3Type, &inv3Amt); err != nil {
		t.Fatalf("expected pending dp invoice for ord3, err=%v", err)
	}
	if inv3Type != "dp" || inv3Amt < 10000 || inv3Amt > 15000 {
		t.Fatalf("expected catalog DP between 10000-15000 (not 50000), got type=%q amt=%d", inv3Type, inv3Amt)
	}
}

func TestRafisGagah6281318788459ExactPaymentDirectiveAndServiceAttribution(t *testing.T) {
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

	var cekSvcID uuid.UUID
	var createdCek bool
	if pool.QueryRow(ctx, `SELECT id FROM services WHERE brand_id=$1 AND UPPER(code)='CEK-TURNITIN' LIMIT 1`, brandID).Scan(&cekSvcID) != nil {
		cekSvcID = uuid.New()
		_, err := pool.Exec(ctx, `
			INSERT INTO services (id, brand_id, code, name, category, skill_required, unit, base_price, duration_days, revision_limit, is_fixed_price, is_active)
			VALUES ($1,$2,'CEK-TURNITIN','Cek Turnitin','Pengecekan Plagiasi & AI','turnitin','dokumen',10000,1,0,TRUE,TRUE)
		`, cekSvcID, brandID)
		if err != nil {
			t.Fatalf("insert CEK-TURNITIN: %v", err)
		}
		createdCek = true
	}

	// 1. Exact Trace 3 reply must be detected AND yield Rp10.000 (never 0, never page count 14!).
	trace3Reply := "Siap Kak, file jurnalnya (14 halaman) sudah kami terima ya. Untuk cek Turnitin pembayarannya di awal Rp10.000, silakan payment di sini ya Kak 😊"
	if !looksLikeQRISPromiseText(trace3Reply) {
		t.Fatalf("expected looksLikeQRISPromiseText=true for exact Trace 3 reply")
	}
	if got := extractPaymentDirectiveAmount(trace3Reply); got != 10000 {
		t.Fatalf("expected extractPaymentDirectiveAmount=10000 for exact Trace 3 reply, got %d", got)
	}

	// 2. Plagiarism spelling variants ("plagiatrisme" & "plagiarisme") must match CEK-TURNITIN.
	for _, msg := range []string{"bisa cek plagiatrisme kak?", "mau cek plagiarisme kak"} {
		_, code, _, _, _, ok := srv.matchBrandServiceForMessage(ctx, brandID, msg)
		if !ok || code != "CEK-TURNITIN" {
			t.Fatalf("matchBrandServiceForMessage(%q) = ok:%v code:%q, want CEK-TURNITIN", msg, ok, code)
		}
	}

	// 3. Exact Trace 5 self-healing claim must also trigger looksLikeQRISPromiseText.
	trace5Reply := "QRIS pembayarannya dikirim otomatis di chat ini ya Kak, coba dicek lagi di atasnya ya 😊"
	if !looksLikeQRISPromiseText(trace5Reply) {
		t.Fatalf("expected looksLikeQRISPromiseText=true for exact Trace 5 reply")
	}

	dev := "dev-rafis-" + uuid.NewString()[:4]
	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, dev, brandID)

	var custIDs, convIDs []uuid.UUID
	newChat := func(name string) (uuid.UUID, uuid.UUID, string) {
		phone := fmt.Sprintf("628131%07d", time.Now().UnixNano()%10000000)
		jid := phone + "@s.whatsapp.net"
		cid, cvid := uuid.New(), uuid.New()
		_, _ = pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed) VALUES ($1,$2,$3,$4,$5,'rg')`, cid, brandID, jid, phone, name)
		_, _ = pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode, chat_version) VALUES ($1,$2,$3,$4,'auto',1)`, cvid, brandID, dev, cid)
		custIDs = append(custIDs, cid)
		convIDs = append(convIDs, cvid)
		return cid, cvid, jid
	}

	t.Cleanup(func() {
		for _, cvid := range convIDs {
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
		if hadQRIS {
			_, _ = pool.Exec(ctx, `UPDATE app_settings SET value=$1::jsonb WHERE key='payment_qris'`, string(prevQRIS))
		} else {
			_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key='payment_qris'`)
		}
	})

	// 4. Full DB test: brand-new client (0 prior orders) + uploaded DOCX -> Trace 3 emits 1-bubble QRIS,
	//    creates CEK-TURNITIN draft (NOT "Tugas Custom"), and links the DOCX attachment.
	c1, cv1, j1 := newChat("Rafis Gagah")
	attID := uuid.New()
	_, _ = pool.Exec(ctx, `
		INSERT INTO chat_attachments (id, brand_id, device_id, conversation_id, customer_id, gateway_message_id, media_type, filename, mime_type, detected_kind, processing_status, received_at)
		VALUES ($1,$2,$3,$4,$5,'RG-DOC-1','document','jurnal_hukum_laut.docx','application/vnd.openxmlformats-officedocument.wordprocessingml.document','docx','complete',NOW())
	`, attID, brandID, dev, cv1, c1)

	qid, sent := srv.emitQRISIfPaymentDirective(ctx, brandID, cv1, c1, dev, j1, trace3Reply)
	if !sent || qid == "" {
		t.Fatalf("expected 1-bubble QRIS emitted on exact Trace 3 reply for brand-new client")
	}

	var ordID uuid.UUID
	var svcID *uuid.UUID
	var ordTitle string
	var ordNet int64
	if err := pool.QueryRow(ctx, `
		SELECT id, service_id, title, net_amount FROM orders WHERE conversation_id=$1 ORDER BY created_at DESC LIMIT 1
	`, cv1).Scan(&ordID, &svcID, &ordTitle, &ordNet); err != nil {
		t.Fatalf("expected draft order created, err=%v", err)
	}
	if svcID == nil || *svcID != cekSvcID || ordTitle != "Cek Turnitin" || ordNet != 10000 {
		t.Fatalf("expected CEK-TURNITIN draft 10000, got svcID=%v title=%q net=%d", svcID, ordTitle, ordNet)
	}
	var linkedID *uuid.UUID
	_ = pool.QueryRow(ctx, `SELECT linked_order_id FROM chat_attachments WHERE id=$1`, attID).Scan(&linkedID)
	if linkedID == nil || *linkedID != ordID {
		t.Fatalf("expected DOCX attachment linked to %s, got %v", ordID, linkedID)
	}

	var imgCnt int
	var imgCaption string
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=$1 AND direction='outbound' AND content_type='image'`, cv1).Scan(&imgCnt)
	_ = pool.QueryRow(ctx, `SELECT COALESCE(body,'') FROM messages WHERE conversation_id=$1 AND direction='outbound' AND content_type='image' ORDER BY sent_at DESC LIMIT 1`, cv1).Scan(&imgCaption)
	if imgCnt != 1 || imgCaption != trace3Reply {
		t.Fatalf("expected 1 QRIS image bubble with exact Trace 3 caption, got count=%d caption=%q", imgCnt, imgCaption)
	}

	// Second call (Trace 5) MUST be blocked cleanly (NO duplicate QRIS).
	if _, sentDup := srv.emitQRISIfPaymentDirective(ctx, brandID, cv1, c1, dev, j1, trace5Reply); sentDup {
		t.Fatalf("expected NO duplicate QRIS when Trace 5 runs after QRIS already sent")
	}

	// 5. Self-healing test: brand-new client with NO draft yet and prior outbound Turnitin Rp10.000 message ->
	//    Trace 5 reply MUST emit 1-bubble QRIS Rp10.000 attributed to CEK-TURNITIN.
	c2, cv2, j2 := newChat("Rafis SelfHeal")
	_, _ = pool.Exec(ctx, `
		INSERT INTO messages (id, conversation_id, gateway_account, direction, origin, content_type, body, delivery_status, sent_at)
		VALUES ($1,$2,$3,'outbound','ai','text',$4,'sent',NOW()-interval '1 minute')
	`, uuid.New(), cv2, dev, trace3Reply)

	qid2, sent2 := srv.emitQRISIfPaymentDirective(ctx, brandID, cv2, c2, dev, j2, trace5Reply)
	if !sent2 || qid2 == "" {
		t.Fatalf("expected self-healing QRIS emitted on Trace 5 when QRIS had not been sent yet")
	}
	var ord2Svc *uuid.UUID
	var ord2Net int64
	if err := pool.QueryRow(ctx, `SELECT service_id, net_amount FROM orders WHERE conversation_id=$1 ORDER BY created_at DESC LIMIT 1`, cv2).Scan(&ord2Svc, &ord2Net); err != nil {
		t.Fatalf("expected draft order created on self-heal, err=%v", err)
	}
	if ord2Svc == nil || *ord2Svc != cekSvcID || ord2Net != 10000 {
		t.Fatalf("expected self-healed CEK-TURNITIN 10000, got svc=%v net=%d", ord2Svc, ord2Net)
	}
}
