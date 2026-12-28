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
)

func TestParseOwnerFlexiblePricing(t *testing.T) {
	// 1. Explicit total + DP
	tot, dp, autoDP, ok := parseOwnerFlexiblePricing("150k dp 50k", "", nil)
	if !ok || autoDP || tot != 150000 || dp != 50000 {
		t.Fatalf("explicit total+dp got (%d, %d, auto=%v, ok=%v), want (150000, 50000, false, true)", tot, dp, autoDP, ok)
	}
	// 2. Full payment ("lunas")
	tot, dp, autoDP, ok = parseOwnerFlexiblePricing("150k lunas", "", nil)
	if !ok || autoDP || tot != 150000 || dp != 150000 {
		t.Fatalf("lunas got (%d, %d, auto=%v, ok=%v), want (150000, 150000, false, true)", tot, dp, autoDP, ok)
	}
	// 3. Total only -> auto rounded 20–30% DP
	tot, dp, autoDP, ok = parseOwnerFlexiblePricing("200k", "", nil)
	if !ok || !autoDP || tot != 200000 || dp < 40000 || dp > 60000 {
		t.Fatalf("total-only got (%d, %d, auto=%v, ok=%v), want (200000, 40000..60000, true, true)", tot, dp, autoDP, ok)
	}
	// 4. Plain Rupiah without DP
	tot, dp, autoDP, ok = parseOwnerFlexiblePricing("Rp150.000", "", nil)
	if !ok || !autoDP || tot != 150000 || dp < 30000 || dp > 45000 {
		t.Fatalf("plain Rp total-only got (%d, %d, auto=%v, ok=%v), want (150000, 30000..45000, true, true)", tot, dp, autoDP, ok)
	}
}

func TestFlexiblePricingOwnerQuoteFlow(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()
	brandID := uuid.MustParse("00000000-0000-4000-8000-000000000101")

	ownerPhone := "6281299990026"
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

	var createdSvcIDs []uuid.UUID
	ensureSvc := func(code, name, skill string, price int64, fixed bool) uuid.UUID {
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `SELECT id FROM services WHERE brand_id=$1 AND UPPER(code)=UPPER($2) LIMIT 1`, brandID, code).Scan(&id); err == nil {
			return id
		}
		id = uuid.New()
		_, err := pool.Exec(ctx, `
			INSERT INTO services (id, brand_id, code, name, category, skill_required, unit, base_price, duration_days, revision_limit, is_fixed_price, is_active)
			VALUES ($1,$2,$3,$4,'Video Animasi & Editing',$5,'proyek',$6,3,1,$7,TRUE)
		`, id, brandID, code, name, skill, price, fixed)
		if err != nil {
			t.Fatalf("insert service %s: %v", code, err)
		}
		createdSvcIDs = append(createdSvcIDs, id)
		return id
	}
	ensureSvc("VID-EDIT", "Video Editing (Adobe Flash, Animate, Canva, dll.)", "video_edit", 50000, false)
	desID := ensureSvc("DES-GRAFIS", "Desain Grafis", "desain_grafis", 50000, false)
	ensureSvc("DES-3D", "3D Modeling (Semua Aplikasi)", "3d_modeling", 50000, false)

	dev := "dev-flx-" + uuid.NewString()[:4]
	custPhone1 := fmt.Sprintf("62878%07d", time.Now().UnixNano()%10000000)
	custJID1 := custPhone1 + "@s.whatsapp.net"
	cust1, conv1 := uuid.New(), uuid.New()
	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, dev, brandID)
	_, _ = pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed) VALUES ($1,$2,$3,$4,'Klien Flex 1','f1')`, cust1, brandID, custJID1, custPhone1)
	_, _ = pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode, chat_version) VALUES ($1,$2,$3,$4,'auto',1)`, conv1, brandID, dev, cust1)

	custPhone2 := fmt.Sprintf("62879%07d", time.Now().UnixNano()%10000000)
	custJID2 := custPhone2 + "@s.whatsapp.net"
	cust2, conv2 := uuid.New(), uuid.New()
	_, _ = pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed) VALUES ($1,$2,$3,$4,'Klien Flex 2','f2')`, cust2, brandID, custJID2, custPhone2)
	_, _ = pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode, chat_version) VALUES ($1,$2,$3,$4,'auto',1)`, conv2, brandID, dev, cust2)

	t.Cleanup(func() {
		for _, cid := range []uuid.UUID{conv1, conv2} {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_runs WHERE conversation_id=$1`, cid)
			_, _ = pool.Exec(ctx, `DELETE FROM ai_escalations WHERE conversation_id=$1`, cid)
			_, _ = pool.Exec(ctx, `DELETE FROM agent_inbound_events WHERE conversation_id=$1`, cid)
			_, _ = pool.Exec(ctx, `DELETE FROM dp_verification_requests WHERE conversation_id=$1`, cid)
			_, _ = pool.Exec(ctx, `DELETE FROM allocations WHERE payment_id IN (SELECT id FROM payments WHERE order_id IN (SELECT id FROM orders WHERE conversation_id=$1))`, cid)
			_, _ = pool.Exec(ctx, `DELETE FROM payments WHERE order_id IN (SELECT id FROM orders WHERE conversation_id=$1)`, cid)
			_, _ = pool.Exec(ctx, `DELETE FROM invoices WHERE order_id IN (SELECT id FROM orders WHERE conversation_id=$1)`, cid)
			_, _ = pool.Exec(ctx, `DELETE FROM messages WHERE conversation_id=$1`, cid)
			_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE conversation_id=$1`, cid)
			_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE id=$1`, cid)
		}
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id IN ($1,$2)`, cust1, cust2)
		_, _ = pool.Exec(ctx, `DELETE FROM brand_devices WHERE device_id=$1`, dev)
		for _, id := range createdSvcIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM services WHERE id=$1`, id)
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

	// Run migration 0026 TWICE for idempotency.
	migSQL, err := os.ReadFile(filepath.Join("..", "..", "migrations", "0026_flexible_pricing_owner_quote.sql"))
	if err != nil {
		t.Fatalf("read migration 0026: %v", err)
	}
	for run := 1; run <= 2; run++ {
		if _, err := pool.Exec(ctx, string(migSQL)); err != nil {
			t.Fatalf("execute migration 0026 run %d: %v", run, err)
		}
	}

	// Verify VID-EDIT, DES-GRAFIS, DES-3D are all is_fixed_price=FALSE.
	for _, code := range []string{"VID-EDIT", "DES-GRAFIS", "DES-3D"} {
		var fixed bool
		if err := pool.QueryRow(ctx, `SELECT is_fixed_price FROM services WHERE brand_id=$1 AND UPPER(code)=$2`, brandID, code).Scan(&fixed); err != nil {
			t.Fatalf("missing service %s: %v", code, err)
		}
		if fixed {
			t.Fatalf("expected %s to have is_fixed_price=FALSE", code)
		}
	}

	// Verify loadAIServiceCatalog marks flexible-price services clearly.
	aiCat := srv.loadAIServiceCatalog(ctx, brandID)
	foundFlexFlag := false
	for _, line := range aiCat {
		if strings.Contains(line, "Desain Grafis") && strings.Contains(line, "HARGA FLEKSIBEL") {
			foundFlexFlag = true
			break
		}
	}
	if !foundFlexFlag {
		t.Fatalf("expected loadAIServiceCatalog to tag Desain Grafis as HARGA FLEKSIBEL, got=%+v", aiCat)
	}

	// --- CASE A: Owner specifies explicit "150k dp 50k" ---
	ord1 := uuid.New()
	code1 := "ORD-FLX1-" + strings.ToUpper(ord1.String()[:4])
	_, err = pool.Exec(ctx, `
		INSERT INTO orders (
			id, brand_id, customer_id, conversation_id, service_id, order_code, title,
			status, payment_status, total_amount, discount_amount, net_amount,
			dp_percent, dp_amount, paid_amount, remaining_amount,
			agent_stage, missing_fields, open_questions, summary_text, summary_version, client_confirmed_summary_version
		) VALUES (
			$1,$2,$3,$4,$5,$6,'Desain Grafis Uji 1',
			'draft','unpaid',50000,0,50000,
			0,0,0,50000,
			'GALI_KEBUTUHAN','[]'::jsonb,'[]'::jsonb,'Poster A3 acara kampus deadline lusa',1,1
		)
	`, ord1, brandID, cust1, conv1, desID, code1)
	if err != nil {
		t.Fatalf("insert ord1: %v", err)
	}

	rOffer1, err := srv.attemptAtomicDPOffer(ctx, brandID, conv1, ord1, code1, dev, custJID1, "Klien Flex 1", "FLX1-OFFER", nil, 50000, true)
	if err != nil || rOffer1.Stage != StageMenungguHargaOwner || !rOffer1.NeedsEscalation {
		t.Fatalf("expected MENUNGGU_HARGA_OWNER escalation, got res=%+v err=%v", rOffer1, err)
	}
	if !strings.Contains(strings.ToLower(rOffer1.ReplyText), "cek biayanya ke tim") {
		t.Fatalf("expected client hold message mentioning cek biayanya ke tim, got %q", rOffer1.ReplyText)
	}

	// Client follow-up while waiting -> still held politely, NO DP/QRIS.
	rWait, err := srv.runStage1Turn(ctx, brandID, conv1, cust1, dev, custJID1, "Klien Flex 1", "FLX1-WAIT", "gimana kak harganya?", nil, true)
	if err != nil || rWait.Stage != StageMenungguHargaOwner || rWait.QRISSent {
		t.Fatalf("expected waiting stage with no QRIS, got res=%+v err=%v", rWait, err)
	}

	// Grab escalation gateway_message_id and reply as Owner with "150k dp 50k"
	var escMsgID1 string
	if err := pool.QueryRow(ctx, `SELECT gateway_message_id FROM ai_escalations WHERE conversation_id=$1 AND reason_category='needs_owner_price' ORDER BY created_at DESC LIMIT 1`, conv1).Scan(&escMsgID1); err != nil || escMsgID1 == "" {
		t.Fatalf("missing needs_owner_price escalation msg id: err=%v id=%q", err, escMsgID1)
	}
	escRes1, _, err := srv.processWhatsAppEvent(ctx, waHookPayload{
		EventType: "message", GatewayAccount: dev, GatewayMessageID: "FLX1-OWN-" + uuid.NewString()[:6],
		WAJID: ownerPhone + "@s.whatsapp.net", Phone: ownerPhone, Body: "150k dp 50k", QuotedGatewayID: escMsgID1,
	})
	if err != nil || escRes1["status"] != "owner_escalation_replied" {
		t.Fatalf("owner flexible quote reply failed: %+v err=%v", escRes1, err)
	}
	var gotNet1, gotDP1 int64
	var gotStage1 string
	_ = pool.QueryRow(ctx, `SELECT net_amount, dp_amount, agent_stage FROM orders WHERE id=$1`, ord1).Scan(&gotNet1, &gotDP1, &gotStage1)
	if gotNet1 != 150000 || gotDP1 != 50000 || gotStage1 != StageMenungguSetujuDP {
		t.Fatalf("expected ord1 150000/50000/MENUNGGU_SETUJU_DP, got %d/%d/%s", gotNet1, gotDP1, gotStage1)
	}

	// Client approves -> Dynamic QRIS Rp50.000 emitted!
	rApp1, err := srv.runStage1Turn(ctx, brandID, conv1, cust1, dev, custJID1, "Klien Flex 1", "FLX1-OK", "oke kak kirim qris", nil, true)
	if err != nil || !rApp1.QRISSent || rApp1.QRISAmount != 50000 {
		t.Fatalf("expected Dynamic QRIS 50000, got res=%+v err=%v", rApp1, err)
	}

	// --- CASE B: Owner specifies ONLY total "200k" -> auto DP 20–30% ---
	ord2 := uuid.New()
	code2 := "ORD-FLX2-" + strings.ToUpper(ord2.String()[:4])
	_, err = pool.Exec(ctx, `
		INSERT INTO orders (
			id, brand_id, customer_id, conversation_id, service_id, order_code, title,
			status, payment_status, total_amount, discount_amount, net_amount,
			dp_percent, dp_amount, paid_amount, remaining_amount,
			agent_stage, missing_fields, open_questions, summary_text, summary_version, client_confirmed_summary_version
		) VALUES (
			$1,$2,$3,$4,$5,$6,'Desain Grafis Uji 2',
			'draft','unpaid',50000,0,50000,
			0,0,0,50000,
			'GALI_KEBUTUHAN','[]'::jsonb,'[]'::jsonb,'Banner acara kampus',1,1
		)
	`, ord2, brandID, cust2, conv2, desID, code2)
	if err != nil {
		t.Fatalf("insert ord2: %v", err)
	}
	_, _ = srv.attemptAtomicDPOffer(ctx, brandID, conv2, ord2, code2, dev, custJID2, "Klien Flex 2", "FLX2-OFFER", nil, 50000, true)
	var escMsgID2 string
	_ = pool.QueryRow(ctx, `SELECT gateway_message_id FROM ai_escalations WHERE conversation_id=$1 AND reason_category='needs_owner_price' ORDER BY created_at DESC LIMIT 1`, conv2).Scan(&escMsgID2)
	escRes2, _, err := srv.processWhatsAppEvent(ctx, waHookPayload{
		EventType: "message", GatewayAccount: dev, GatewayMessageID: "FLX2-OWN-" + uuid.NewString()[:6],
		WAJID: ownerPhone + "@s.whatsapp.net", Phone: ownerPhone, Body: "200k", QuotedGatewayID: escMsgID2,
	})
	if err != nil || escRes2["status"] != "owner_escalation_replied" {
		t.Fatalf("owner total-only reply failed: %+v err=%v", escRes2, err)
	}
	var gotNet2, gotDP2 int64
	var gotStage2 string
	_ = pool.QueryRow(ctx, `SELECT net_amount, dp_amount, agent_stage FROM orders WHERE id=$1`, ord2).Scan(&gotNet2, &gotDP2, &gotStage2)
	if gotNet2 != 200000 || gotDP2 < 40000 || gotDP2 > 60000 || gotStage2 != StageMenungguSetujuDP {
		t.Fatalf("expected ord2 200000/(40000..60000)/MENUNGGU_SETUJU_DP, got %d/%d/%s", gotNet2, gotDP2, gotStage2)
	}
}
