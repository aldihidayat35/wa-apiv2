package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestQRISFastTrackAndStaleSwitchAndResend(t *testing.T) {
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
	createdCek := false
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

	dev := "dev-qft-" + uuid.NewString()[:4]
	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, dev, brandID)

	var custIDs, convIDs []uuid.UUID
	newChat := func(name string) (uuid.UUID, uuid.UUID, string) {
		phone := fmt.Sprintf("62866%07d", time.Now().UnixNano()%10000000)
		jid := phone + "@s.whatsapp.net"
		cid, cvid := uuid.New(), uuid.New()
		_, _ = pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed) VALUES ($1,$2,$3,$4,$5,'qf')`, cid, brandID, jid, phone, name)
		_, _ = pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode, chat_version) VALUES ($1,$2,$3,$4,'auto',1)`, cvid, brandID, dev, cid)
		custIDs = append(custIDs, cid)
		convIDs = append(convIDs, cvid)
		return cid, cvid, jid
	}
	attachPDF := func(cid, cvid uuid.UUID) {
		_, _ = pool.Exec(ctx, `
			INSERT INTO chat_attachments (id, brand_id, device_id, conversation_id, customer_id, gateway_message_id, media_type, detected_kind, filename, mime_type, processing_status, page_count, received_at)
			VALUES ($1,$2,$3,$4,$5,$6,'document','pdf','skripsi.pdf','application/pdf','complete',10,NOW())
		`, uuid.New(), brandID, dev, cvid, cid, "GW-PDF-"+uuid.NewString()[:6])
	}

	t.Cleanup(func() {
		for _, cvid := range convIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM chat_attachments WHERE conversation_id=$1`, cvid)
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

	// 1. Exact Joki 35 repro: stale unpaid Tugas Custom in MENUNGGU_BAYAR_DP + recent PDF -> "ini untuk cek tuerntin yang baru kak" -> instant QRIS Rp10.000!
	c1, cv1, j1 := newChat("Joki35 Repro")
	staleOrdID := uuid.New()
	_, _ = pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, customer_id, conversation_id, order_code, title, status, payment_status, total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount, agent_stage, dp_offered_amount, dp_offered_at, dp_qris_sent_at)
		VALUES ($1,$2,$3,$4,'ORD-STALE-1','Tugas Custom','draft','unpaid',50000,0,50000,20,10000,0,50000,'MENUNGGU_BAYAR_DP',10000,NOW(),NOW())
	`, staleOrdID, brandID, c1, cv1)
	_, _ = pool.Exec(ctx, `
		INSERT INTO invoices (id, brand_id, order_id, invoice_code, invoice_type, amount, currency, status, provider, payment_url, expires_at)
		VALUES ($1,$2,$3,'INV-DP-STALE','dp',10000,'IDR','pending','qris_manual_acc','http://x',NOW()+interval '1 day')
	`, uuid.New(), brandID, staleOrdID)
	attachPDF(c1, cv1)

	r1, err := srv.runStage1Turn(ctx, brandID, cv1, c1, dev, j1, "Joki35 Repro", "QFT-1", "ini untuk cek tuerntin yang baru kak", nil, true)
	if err != nil || !r1.QRISSent || r1.QRISAmount != 10000 || r1.Stage != StageMenungguBayarDP {
		t.Fatalf("expected 1-shot Turnitin QRIS Rp10.000 on stale switch, got res=%+v err=%v", r1, err)
	}
	var cancelledOld, activeFull int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM invoices WHERE order_id=$1 AND invoice_code='INV-DP-STALE' AND status='cancelled'`, staleOrdID).Scan(&cancelledOld)
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM invoices WHERE order_id=$1 AND invoice_type='full' AND amount=10000 AND status='pending'`, staleOrdID).Scan(&activeFull)
	if cancelledOld != 1 || activeFull != 1 {
		t.Fatalf("expected old DP cancelled & new INV-FULL pending, got cancelledOld=%d activeFull=%d", cancelledOld, activeFull)
	}

	// 2. 1x-only anti-duplicate lock: after QRIS is already emitted, routine asks must NOT resend duplicates;
	// explicit "kirim ulang qris nya kak" DOES resend once!
	r2a, err := srv.runStage1Turn(ctx, brandID, cv1, c1, dev, j1, "Joki35 Repro", "QFT-2A", "bayarnya ke mana kak?", nil, true)
	if err != nil || r2a.QRISSent {
		t.Fatalf("expected NO duplicate QRIS on 'bayarnya ke mana kak?' after QRIS already sent, got res=%+v err=%v", r2a, err)
	}
	r2b, err := srv.runStage1Turn(ctx, brandID, cv1, c1, dev, j1, "Joki35 Repro", "QFT-2B", "kirim ulang qris nya kak", nil, true)
	if err != nil || !r2b.QRISSent || r2b.QRISAmount != 10000 {
		t.Fatalf("expected immediate QRIS re-send on explicit 'kirim ulang qris nya kak', got res=%+v err=%v", r2b, err)
	}

	// 3. Brand-new CEK-TURNITIN order with PDF attached -> instant QRIS Rp10.000 on Turn 1!
	c2, cv2, j2 := newChat("Klien Cek Baru")
	attachPDF(c2, cv2)
	r3, err := srv.runStage1Turn(ctx, brandID, cv2, c2, dev, j2, "Klien Cek Baru", "QFT-3", "mau cek turnitin file ini kak", nil, true)
	if err != nil || !r3.QRISSent || r3.QRISAmount != 10000 || !strings.Contains(strings.ToLower(r3.ReplyText), "pembayarannya di awal") {
		t.Fatalf("expected Turn-1 Turnitin QRIS Rp10.000, got res=%+v err=%v", r3, err)
	}

	// 4. Regression: after QRIS is already sent, casual acknowledgements must NOT resend a duplicate QRIS!
	if isDPApprovalAnswer("oke sebentar kak") {
		t.Fatalf("expected isDPApprovalAnswer('oke sebentar kak') = false")
	}
	if isDPApprovalAnswer("siap bentar ya kak") {
		t.Fatalf("expected isDPApprovalAnswer('siap bentar ya kak') = false")
	}
	if isDPApprovalAnswer("otw transfer kak") {
		t.Fatalf("expected isDPApprovalAnswer('otw transfer kak') = false")
	}
	if !isDPApprovalAnswer("boleh kak") {
		t.Fatalf("expected isDPApprovalAnswer('boleh kak') = true")
	}
	r4a, err := srv.runStage1Turn(ctx, brandID, cv2, c2, dev, j2, "Klien Cek Baru", "QFT-4A", "oke sebentar kak", nil, true)
	if err != nil || r4a.QRISSent || r4a.Intent == "stage1_qris_resent" {
		t.Fatalf("expected NO duplicate QRIS on 'oke sebentar kak', got res=%+v err=%v", r4a, err)
	}
	r4b, err := srv.runStage1Turn(ctx, brandID, cv2, c2, dev, j2, "Klien Cek Baru", "QFT-4B", "siap kak", nil, true)
	if err != nil || r4b.QRISSent || r4b.Intent == "stage1_qris_resent" {
		t.Fatalf("expected NO duplicate QRIS on 'siap kak', got res=%+v err=%v", r4b, err)
	}
	r4c, err := srv.runStage1Turn(ctx, brandID, cv2, c2, dev, j2, "Klien Cek Baru", "QFT-4C", "kirim ulang qris nya kak", nil, true)
	if err != nil || !r4c.QRISSent || r4c.QRISAmount != 10000 {
		t.Fatalf("expected QRIS re-send on explicit 'kirim ulang qris nya kak', got res=%+v err=%v", r4c, err)
	}
}

func TestImmediateQRISOnExplicitRequestWithoutFile(t *testing.T) {
	// 1. Unit tests for QRIS typo normalization & request detection
	shouldMatch := []string{
		"Bisa make qiris kak?",
		"Bisa make qiris kak?\nJdinya cek turnitin aja kak",
		"bisa pake qris kak?",
		"bayar qris aja",
		"kirim qirisnya",
		"minta barcode qris",
		"qris kak",
	}
	for _, msg := range shouldMatch {
		if !isPaymentDestinationRequest(msg) {
			t.Errorf("expected isPaymentDestinationRequest(%q) = true", msg)
		}
	}
	shouldNotMatch := []string{
		"selain qris bisa transfer bank?",
		"qris gagal scan kak",
		"oke sebentar kak",
		"terima kasih kak",
	}
	for _, msg := range shouldNotMatch {
		if isPaymentDestinationRequest(msg) {
			t.Errorf("expected isPaymentDestinationRequest(%q) = false", msg)
		}
	}

	// 2. Integration tests against test DB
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
			if fixed {
				return sid
			}
		}
		sid = uuid.New()
		uniqCode := code
		if !fixed {
			uniqCode = code + "-" + uuid.NewString()[:4]
		}
		_, err := pool.Exec(ctx, `
			INSERT INTO services (id, brand_id, code, name, category, skill_required, unit, base_price, duration_days, revision_limit, is_fixed_price, is_active)
			VALUES ($1,$2,$3,$4,$5,$6,'paket',$7,1,1,$8,TRUE)
		`, sid, brandID, uniqCode, name, cat, skill, price, fixed)
		if err != nil {
			t.Fatalf("insert service %s: %v", uniqCode, err)
		}
		createdSvcIDs = append(createdSvcIDs, sid)
		return sid
	}

	cekSvcID := ensureSvc("CEK-TURNITIN", "Cek Turnitin", "Pengecekan Plagiasi & AI", "turnitin", 10000, true)
	makalahSvcID := ensureSvc("MAKALAH", "Makalah", "Tugas & Karya Tulis", "makalah", 25000, true)
	flexSvcID := ensureSvc("FLEX-VIDEO", "Video Animasi Custom", "Video Animasi & Editing", "video", 150000, false)

	dev := "dev-qim-" + uuid.NewString()[:4]
	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, dev, brandID)

	var custIDs, convIDs []uuid.UUID
	newChat := func(name string) (uuid.UUID, uuid.UUID, string) {
		phone := fmt.Sprintf("62877%07d", time.Now().UnixNano()%10000000)
		jid := phone + "@s.whatsapp.net"
		cid, cvid := uuid.New(), uuid.New()
		_, _ = pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed) VALUES ($1,$2,$3,$4,$5,'qi')`, cid, brandID, jid, phone, name)
		_, _ = pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode, chat_version) VALUES ($1,$2,$3,$4,'auto',1)`, cvid, brandID, dev, cid)
		custIDs = append(custIDs, cid)
		convIDs = append(convIDs, cvid)
		return cid, cvid, jid
	}

	t.Cleanup(func() {
		for _, cvid := range convIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM chat_attachments WHERE conversation_id=$1`, cvid)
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
		for _, sid := range createdSvcIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM services WHERE id=$1`, sid)
		}
		if hadQRIS {
			_, _ = pool.Exec(ctx, `UPDATE app_settings SET value=$1::jsonb WHERE key='payment_qris'`, string(prevQRIS))
		} else {
			_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key='payment_qris'`)
		}
	})

	// Case A: Exact Nita Dewi repro — existing Cek Turnitin draft in SAPAAN_AWAL, NO file yet
	c1, cv1, j1 := newChat("Nita Dewi Repro")
	nitaOrdID := uuid.New()
	_, _ = pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, customer_id, conversation_id, order_code, service_id, title, status, payment_status, total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount, agent_stage, is_recorded)
		VALUES ($1,$2,$3,$4,'DRAFT-NITA',$5,'Cek Turnitin','draft','unpaid',10000,0,10000,0,0,0,10000,'SAPAAN_AWAL',FALSE)
	`, nitaOrdID, brandID, c1, cv1, cekSvcID)
	_, _ = pool.Exec(ctx, `UPDATE conversations SET active_order_id=$2 WHERE id=$1`, cv1, nitaOrdID)

	rNita, err := srv.runStage1Turn(ctx, brandID, cv1, c1, dev, j1, "Nita Dewi Repro", "QIM-NITA", "Bisa make qiris kak?\nJdinya cek turnitin aja kak", nil, true)
	if err != nil || !rNita.QRISSent || rNita.QRISAmount != 10000 || rNita.Stage != StageMenungguBayarDP {
		t.Fatalf("Nita repro: expected immediate QRIS Rp10.000, got res=%+v err=%v", rNita, err)
	}
	lowReply := strings.ToLower(rNita.ReplyText)
	if strings.Contains(lowReply, "file-nya sudah kami terima") {
		t.Fatalf("Nita repro: caption must NOT claim file received when no file exists: %q", rNita.ReplyText)
	}
	if strings.Contains(lowReply, "lunas di awal") {
		t.Fatalf("Nita repro: caption must NOT use 'lunas di awal': %q", rNita.ReplyText)
	}

	// Case B: Brand-new upfront CEK-TURNITIN Turn 1 asking for QRIS without file
	c2, cv2, j2 := newChat("Cek Turn 1 QRIS")
	rNew, err := srv.runStage1Turn(ctx, brandID, cv2, c2, dev, j2, "Cek Turn 1 QRIS", "QIM-NEW", "mau cek turnitin kak, bisa pake qiris?", nil, true)
	if err != nil || !rNew.QRISSent || rNew.QRISAmount != 10000 || rNew.Stage != StageMenungguBayarDP {
		t.Fatalf("Turn-1 CEK-TURNITIN QRIS request: expected immediate QRIS Rp10.000, got res=%+v err=%v", rNew, err)
	}

	// Case C: Fixed-price non-upfront service (Makalah Rp25.000) in GALI_KEBUTUHAN asking "kirim qris nya kak?" -> immediate DP QRIS (20-30%)
	c3, cv3, j3 := newChat("Makalah QRIS")
	makOrdID := uuid.New()
	_, _ = pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, customer_id, conversation_id, order_code, service_id, title, status, payment_status, total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount, agent_stage, is_recorded)
		VALUES ($1,$2,$3,$4,'DRAFT-MAK',$5,'Makalah','draft','unpaid',25000,0,25000,0,0,0,25000,'GALI_KEBUTUHAN',FALSE)
	`, makOrdID, brandID, c3, cv3, makalahSvcID)
	_, _ = pool.Exec(ctx, `UPDATE conversations SET active_order_id=$2 WHERE id=$1`, cv3, makOrdID)

	rMak, err := srv.runStage1Turn(ctx, brandID, cv3, c3, dev, j3, "Makalah QRIS", "QIM-MAK", "kirim qris nya kak?", nil, true)
	if err != nil || !rMak.QRISSent || rMak.QRISAmount < 5000 || rMak.QRISAmount > 7500 || rMak.Stage != StageMenungguBayarDP {
		t.Fatalf("Makalah explicit QRIS: expected immediate DP QRIS (5000..7500), got res=%+v err=%v", rMak, err)
	}

	// Case D: Flexible-price service (is_fixed_price = FALSE) asking "bisa pake qris?" -> MUST NOT emit QRIS yet
	c4, cv4, j4 := newChat("Flex QRIS")
	flexOrdID := uuid.New()
	_, _ = pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, customer_id, conversation_id, order_code, service_id, title, status, payment_status, total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount, agent_stage, is_recorded)
		VALUES ($1,$2,$3,$4,'DRAFT-FLX',$5,'Video Animasi Custom','draft','unpaid',150000,0,150000,0,0,0,150000,'SAPAAN_AWAL',FALSE)
	`, flexOrdID, brandID, c4, cv4, flexSvcID)
	_, _ = pool.Exec(ctx, `UPDATE conversations SET active_order_id=$2 WHERE id=$1`, cv4, flexOrdID)

	rFlex, err := srv.runStage1Turn(ctx, brandID, cv4, c4, dev, j4, "Flex QRIS", "QIM-FLX", "bisa pake qris?", nil, true)
	if err != nil || rFlex.QRISSent {
		t.Fatalf("Flexible-price QRIS: expected NO QRIS before owner pricing, got res=%+v err=%v", rFlex, err)
	}
}
