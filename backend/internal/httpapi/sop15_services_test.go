package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestSOP15VideoAnimationAndUpfrontHelpers(t *testing.T) {
	cases := []struct {
		sec      int
		wantAmt  int64
		wantRate int64
	}{
		{45, 45000, 60000},
		{90, 90000, 60000},
		{95, 95000, 60000},
		{150, 150000, 60000},
		{180, 150000, 50000},
		{210, 175000, 50000},
	}
	for _, tc := range cases {
		amt, rate := computeVideoAnimationPrice(tc.sec)
		if amt != tc.wantAmt || rate != tc.wantRate {
			t.Fatalf("computeVideoAnimationPrice(%d) = (%d, %d), want (%d, %d)", tc.sec, amt, rate, tc.wantAmt, tc.wantRate)
		}
	}

	if !isUpfrontFullPaymentService("CEK-TURNITIN", "Cek Turnitin") ||
		!isUpfrontFullPaymentService("CEK-ITHENTICATE", "Cek iThenticate") ||
		!isUpfrontFullPaymentService("CEK-AI-GPTZERO", "Cek AI (GPTZero)") {
		t.Fatalf("expected CEK-* services to require upfront full payment")
	}
	if isUpfrontFullPaymentService("PRF-20", "Parafrase Turnitin (Target < 20%)") ||
		isUpfrontFullPaymentService("TKT-ARTIKEL", "Artikel") ||
		isUpfrontFullPaymentService("VID-ANIM-S", "Video Animasi (< 3 Menit)") {
		t.Fatalf("non-check services must NOT require upfront full payment")
	}
}

func TestSOP15MigrationCatalogKBAndFullUpfrontFlow(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()
	brandID := uuid.MustParse("00000000-0000-4000-8000-000000000101")

	// Set owner WA number and static QRIS payload for ACC + Dynamic QRIS flow.
	ownerPhone := "6281299990001"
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
		if _, err := pool.Exec(ctx, `INSERT INTO ai_agents (id, brand_id, name, personality, is_active) VALUES ($1,$2,'Test Akademik Agent','Base',TRUE)`, agentID, brandID); err != nil {
			t.Fatalf("insert test agent: %v", err)
		}
		createdAgent = true
	}

	var createdSvcIDs []uuid.UUID
	ensureSvc := func(code, name, cat, skill, unit string, price int64, fixed bool) {
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `SELECT id FROM services WHERE brand_id=$1 AND UPPER(code)=UPPER($2) LIMIT 1`, brandID, code).Scan(&id); err == nil {
			return
		}
		id = uuid.New()
		_, err := pool.Exec(ctx, `
			INSERT INTO services (id, brand_id, code, name, category, skill_required, unit, base_price, duration_days, revision_limit, is_fixed_price, is_active, description)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,2,1,$9,TRUE,'Desc awal')
		`, id, brandID, code, name, cat, skill, unit, price, fixed)
		if err != nil {
			t.Fatalf("insert prerequisite service %s: %v", code, err)
		}
		createdSvcIDs = append(createdSvcIDs, id)
	}
	ensureSvc("PRF-20", "Parafrase Turnitin (Target < 20%)", "Jasa Parafrase (Turnitin)", "parafrase", "dokumen", 65000, true)
	ensureSvc("PRF-200P", "Parafrase Turnitin (> 200 Halaman)", "Jasa Parafrase (Turnitin)", "parafrase", "dokumen", 95000, false)
	ensureSvc("VID-ANIM-S", "Video Animasi (≤ 3 Menit)", "Video Animasi & Editing", "animasi", "menit", 60000, true)
	ensureSvc("VID-ANIM-L", "Video Animasi (> 3 Menit)", "Video Animasi & Editing", "animasi", "menit", 50000, true)
	ensureSvc("CEK-TURNITIN", "Cek Turnitin", "Pengecekan Plagiasi & AI", "turnitin", "dokumen", 10000, true)
	ensureSvc("CEK-AI-GPTZERO", "Cek AI (GPTZero)", "Pengecekan Plagiasi & AI", "turnitin", "dokumen", 12000, true)

	// Setup device + customer + conversation for e2e CEK-ITHENTICATE upfront payment flow.
	dev := "dev-sop15-" + uuid.NewString()[:4]
	custPhone := fmt.Sprintf("62877%07d", time.Now().UnixNano()%10000000)
	custJID := custPhone + "@s.whatsapp.net"
	custID, convID := uuid.New(), uuid.New()
	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, dev, brandID)
	_, _ = pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed) VALUES ($1,$2,$3,$4,'Klien SOP15','s15')`, custID, brandID, custJID, custPhone)
	_, _ = pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode, chat_version) VALUES ($1,$2,$3,$4,'auto',1)`, convID, brandID, dev, custID)

	newKBTitles := []string{
		"SOP Jasa 01–03: Parafrase Turnitin, Cek Plagiasi (Turnitin/iThenticate), & Cek AI (GPTZero)",
		"SOP Jasa 04–05: Pembuatan Proposal & Pembuatan Bab IV",
		"SOP Jasa 06–11: Makalah, PPT, Artikel, Review Jurnal, Review Buku, & Pembuatan Jurnal",
		"SOP Jasa 12–15: Video Animasi, Video Editing, Desain Grafis, & Pemodelan 3D",
	}

	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM dp_verification_requests WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM agent_inbound_events WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM allocations WHERE payment_id IN (SELECT id FROM payments WHERE order_id IN (SELECT id FROM orders WHERE conversation_id=$1))`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM payments WHERE order_id IN (SELECT id FROM orders WHERE conversation_id=$1)`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM invoices WHERE order_id IN (SELECT id FROM orders WHERE conversation_id=$1)`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM messages WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, custID)
		_, _ = pool.Exec(ctx, `DELETE FROM brand_devices WHERE device_id=$1`, dev)
		_, _ = pool.Exec(ctx, `DELETE FROM ai_training_examples WHERE agent_id=$1 AND source='sop_15_services'`, agentID)
		for _, title := range newKBTitles {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_knowledge_items WHERE agent_id=$1 AND title=$2`, agentID, title)
		}
		_, _ = pool.Exec(ctx, `DELETE FROM services WHERE brand_id=$1 AND UPPER(code) IN ('CEK-ITHENTICATE','PRF-200P-15','PRF-200P-10')`, brandID)
		for _, id := range createdSvcIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM services WHERE id=$1`, id)
		}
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

	// Run migration 0023 TWICE for idempotency.
	migSQL, err := os.ReadFile(filepath.Join("..", "..", "migrations", "0023_sop_15_services_catalog_and_kb.sql"))
	if err != nil {
		t.Fatalf("read migration 0023: %v", err)
	}
	for run := 1; run <= 2; run++ {
		if _, err := pool.Exec(ctx, string(migSQL)); err != nil {
			t.Fatalf("execute migration 0023 run %d: %v", run, err)
		}
	}

	// Verify new & updated catalog rows.
	svcChecks := []struct {
		code      string
		wantPrice int64
		wantSub   string
	}{
		{"CEK-ITHENTICATE", 25000, "iThenticate"},
		{"PRF-200P", 95000, "Target < 20%"},
		{"PRF-200P-15", 110000, "Target < 15%"},
		{"PRF-200P-10", 125000, "Target < 10%"},
		{"VID-ANIM-S", 60000, "< 3 Menit"},
		{"VID-ANIM-L", 50000, "≥ 3 Menit"},
	}
	for _, sc := range svcChecks {
		var name string
		var price int64
		if err := pool.QueryRow(ctx, `SELECT name, base_price FROM services WHERE brand_id=$1 AND UPPER(code)=UPPER($2)`, brandID, sc.code).Scan(&name, &price); err != nil {
			t.Fatalf("missing service %s: %v", sc.code, err)
		}
		if price != sc.wantPrice || !strings.Contains(name, sc.wantSub) {
			t.Fatalf("service %s got name=%q price=%d, want sub=%q price=%d", sc.code, name, price, sc.wantSub, sc.wantPrice)
		}
	}

	// Verify matchBrandServiceForMessage.
	matchCases := []struct {
		msg       string
		wantCode  string
		wantPrice int64
	}{
		{"mau cek ithenticate kak", "CEK-ITHENTICATE", 25000},
		{"parafrase 220 halaman target 10%", "PRF-200P-10", 125000},
		{"parafrase 220 halaman target 15%", "PRF-200P-15", 110000},
	}
	for _, tc := range matchCases {
		_, code, _, price, _, ok := srv.matchBrandServiceForMessage(ctx, brandID, tc.msg)
		if !ok || !strings.EqualFold(code, tc.wantCode) || price != tc.wantPrice {
			t.Fatalf("matchBrandServiceForMessage(%q) = (ok=%v, %q, %d), want (%q, %d)", tc.msg, ok, code, price, tc.wantCode, tc.wantPrice)
		}
	}

	// Verify 4 new KB SOP rows & 10 sop_15_services Q&A rows (zero banned/owner/PII).
	for _, title := range newKBTitles {
		var active bool
		if err := pool.QueryRow(ctx, `SELECT is_active FROM ai_knowledge_items WHERE agent_id=$1 AND title=$2`, agentID, title).Scan(&active); err != nil || !active {
			t.Fatalf("expected active KB %q, err=%v active=%v", title, err, active)
		}
	}
	banned := []string{"sepadan", "mencakup", "tersebut", "sederhananya", "dengan senang hati", "jangan ragu", "tentu saja", "semoga membantu", "owner"}
	phoneRe := regexp.MustCompile(`\b(?:\+?62|0)8\d{7,12}\b`)
	rows, err := pool.Query(ctx, `SELECT user_message, ideal_reply, skill_id FROM ai_training_examples WHERE agent_id=$1 AND source='sop_15_services' AND is_active=TRUE`, agentID)
	if err != nil {
		t.Fatalf("query sop_15_services: %v", err)
	}
	qaCnt := 0
	for rows.Next() {
		var usr, reply string
		var skillID *uuid.UUID
		if err := rows.Scan(&usr, &reply, &skillID); err != nil {
			t.Fatalf("scan sop_15_services: %v", err)
		}
		qaCnt++
		if skillID != nil || phoneRe.MatchString(reply) {
			t.Fatalf("bad sop_15_services row usr=%q skillID=%v", usr, skillID)
		}
		low := strings.ToLower(reply)
		for _, bw := range banned {
			if strings.Contains(low, bw) {
				t.Fatalf("banned word %q in sop_15_services reply %q", bw, reply)
			}
		}
	}
	rows.Close()
	if qaCnt != 10 {
		t.Fatalf("expected 10 sop_15_services QA rows, got %d", qaCnt)
	}

	// Verify retrieveAgentContext for 5 real SOP queries.
	retChecks := []struct {
		query   string
		wantKB  string
		wantQA  string
	}{
		{"Kak bisa cek plagiasi pakai iThenticate?", "SOP Jasa 01–03", "25.000"},
		{"Bisa cek AI pakai DrillBit nggak kak?", "SOP Jasa 01–03", "gptzero"},
		{"Saya mau buat proposal skripsi langkah awalnya gimana?", "SOP Jasa 04–05", "di-acc dosen"},
		{"Mau pesan Bab 4 penelitian R&D bisa kak?", "SOP Jasa 04–05", "produk penelitian"},
		{"Video animasi tepat 3 menit kena berapa kak?", "SOP Jasa 12–15", "150.000"},
	}
	for _, rc := range retChecks {
		ret := srv.retrieveAgentContext(ctx, agentID, custJID, rc.query, nil)
		foundKB, foundQA := false, false
		for _, kb := range ret.MatchedKnowledge {
			if strings.Contains(kb.Title, rc.wantKB) {
				foundKB = true
				break
			}
		}
		for _, ex := range ret.MatchedExamples {
			if strings.Contains(strings.ToLower(ex.IdealReply), strings.ToLower(rc.wantQA)) {
				foundQA = true
				break
			}
		}
		if !foundKB || !foundQA {
			t.Fatalf("retrieveAgentContext(%q) foundKB=%v foundQA=%v; kb=%+v qa=%+v", rc.query, foundKB, foundQA, ret.MatchedKnowledge, ret.MatchedExamples)
		}
	}

	// End-to-end Stage 1 Upfront Full Payment Flow for CEK-ITHENTICATE (Rp25.000, NO DP!)
	var ithSvcID uuid.UUID
	_ = pool.QueryRow(ctx, `SELECT id FROM services WHERE brand_id=$1 AND UPPER(code)='CEK-ITHENTICATE'`, brandID).Scan(&ithSvcID)
	ordID := uuid.New()
	ordCode := "ORD-S15-" + strings.ToUpper(ordID.String()[:4])
	_, err = pool.Exec(ctx, `
		INSERT INTO orders (
			id, brand_id, customer_id, conversation_id, service_id, order_code, title,
			status, payment_status, total_amount, discount_amount, net_amount,
			dp_percent, dp_amount, paid_amount, remaining_amount,
			agent_stage, missing_fields, open_questions, summary_version, client_confirmed_summary_version
		) VALUES (
			$1,$2,$3,$4,$5,$6,'Cek iThenticate Uji',
			'draft','unpaid',25000,0,25000,
			30,0,0,25000,
			'GALI_KEBUTUHAN','[]'::jsonb,'[]'::jsonb,1,1
		)
	`, ordID, brandID, custID, convID, ithSvcID, ordCode)
	if err != nil {
		t.Fatalf("insert test order: %v", err)
	}

	// 1. Offer payment -> MUST set dp_percent=100, dp_amount=25000 (full upfront, no DP!)
	rOffer, err := srv.attemptAtomicDPOffer(ctx, brandID, convID, ordID, ordCode, dev, custJID, "Klien SOP15", "S15-OFFER", nil, 25000, true)
	if err != nil || rOffer.Stage != StageMenungguSetujuDP {
		t.Fatalf("attemptAtomicDPOffer failed: res=%+v err=%v", rOffer, err)
	}
	var gotPct int
	var gotDPAmt int64
	_ = pool.QueryRow(ctx, `SELECT dp_percent, dp_amount FROM orders WHERE id=$1`, ordID).Scan(&gotPct, &gotDPAmt)
	if gotPct != 100 || gotDPAmt != 25000 {
		t.Fatalf("expected upfront 100%% (25000), got %d%% (%d)", gotPct, gotDPAmt)
	}
	if !strings.Contains(strings.ToLower(rOffer.ReplyText), "pembayarannya di awal") {
		t.Fatalf("expected reply to mention 'pembayarannya di awal', got %q", rOffer.ReplyText)
	}

	// 2. Client approves -> MUST create invoice_type='full' (INV-FULL-*) and emit QRIS Rp25.000
	rApprove, err := srv.runStage1Turn(ctx, brandID, convID, custID, dev, custJID, "Klien SOP15", "S15-OK", "oke kak kirim qris", nil, true)
	if err != nil || !rApprove.QRISSent || rApprove.QRISAmount != 25000 {
		t.Fatalf("client approve failed: res=%+v err=%v", rApprove, err)
	}
	var invType, invCode string
	if err := pool.QueryRow(ctx, `SELECT invoice_type, invoice_code FROM invoices WHERE order_id=$1 ORDER BY created_at DESC LIMIT 1`, ordID).Scan(&invType, &invCode); err != nil {
		t.Fatalf("query full invoice: %v", err)
	}
	if invType != "full" || !strings.HasPrefix(invCode, "INV-FULL-") {
		t.Fatalf("expected invoice_type=full INV-FULL-*, got %s %s", invType, invCode)
	}

	// 3. Client reports paid -> MUST find full invoice & notify owner
	rPaid, err := srv.runStage1Turn(ctx, brandID, convID, custID, dev, custJID, "Klien SOP15", "S15-PAID", "sudah bayar kak", nil, true)
	if err != nil || rPaid.Stage != StageMenungguVerifikasiOwner || rPaid.OwnerMsgID == "" {
		t.Fatalf("payment report failed: res=%+v err=%v", rPaid, err)
	}

	// 4. Owner replies ACC -> order becomes paid_full, remaining=0, status=active, stage=DIPROSES
	accRes, _, err := srv.processWhatsAppEvent(ctx, waHookPayload{
		EventType: "message", GatewayAccount: dev, GatewayMessageID: "S15-ACC-" + uuid.NewString()[:6],
		WAJID: ownerPhone + "@s.whatsapp.net", Phone: ownerPhone, Body: "ACC", QuotedGatewayID: rPaid.OwnerMsgID,
	})
	if err != nil || accRes["status"] != "owner_acc_verified" || accRes["changed"] != true {
		t.Fatalf("owner ACC failed: %+v err=%v", accRes, err)
	}
	var ordStatus, payStatus, stage string
	var remaining int64
	_ = pool.QueryRow(ctx, `SELECT status, payment_status, agent_stage, remaining_amount FROM orders WHERE id=$1`, ordID).Scan(&ordStatus, &payStatus, &stage, &remaining)
	if ordStatus != "active" || payStatus != "paid_full" || stage != StageDiproses || remaining != 0 {
		t.Fatalf("expected active/paid_full/DIPROSES/0, got %s/%s/%s/%d", ordStatus, payStatus, stage, remaining)
	}
}
