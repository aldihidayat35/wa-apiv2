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

func TestStage1DPAmountRangeAndRounding(t *testing.T) {
	// Default 20-30% auto-round in range
	amt, pct, needsDecision, errReason := selectDPAmountInRange(100000, json.RawMessage(`{"dp_min_percent":20,"dp_max_percent":30,"dp_rounding_strategy":"auto_round_in_range","dp_rounding_step":0,"dp_rule_configured":true}`))
	if needsDecision || errReason != "" {
		t.Fatalf("unexpected needsDecision=%v reason=%s", needsDecision, errReason)
	}
	if amt < 20000 || amt > 30000 || pct < 20 || pct > 30 {
		t.Fatalf("expected DP in [20000,30000], got %d (%d%%)", amt, pct)
	}
	if amt%5000 != 0 {
		t.Fatalf("expected rounded DP multiple of 5000, got %d", amt)
	}

	// Out-of-policy range must require owner decision
	_, _, needsDecision, _ = selectDPAmountInRange(100000, json.RawMessage(`{"dp_min_percent":10,"dp_max_percent":40,"dp_rule_configured":true}`))
	if !needsDecision {
		t.Fatal("expected out-of-range DP config to require owner decision")
	}

	// Explicitly unconfigured rule must require owner decision
	_, _, needsDecision, _ = selectDPAmountInRange(100000, json.RawMessage(`{"dp_rule_configured":false}`))
	if !needsDecision {
		t.Fatal("expected unconfigured DP rule to require owner decision")
	}

	// Odd total Rp85.000 -> range [17000, 25500] -> rounded cleanly inside range
	amt2, _, needs2, _ := selectDPAmountInRange(85000, json.RawMessage(`{"dp_min_percent":20,"dp_max_percent":30,"dp_rule_configured":true}`))
	if needs2 || amt2 < 17000 || amt2 > 25500 {
		t.Fatalf("expected DP in [17000,25500], got %d (needs=%v)", amt2, needs2)
	}
}

func TestStage1SanitizeNoProfileName(t *testing.T) {
	got := sanitizeNoProfileName("Halo Kak Aldi Hidayat, ada detail tugasnya Kak Aldi?", "Aldi Hidayat")
	if strings.Contains(strings.ToLower(got), "aldi") {
		t.Fatalf("expected profile name stripped, got %q", got)
	}
	if !strings.Contains(got, "Kak") {
		t.Fatalf("expected 'Kak' preserved, got %q", got)
	}
	multi := "Boleh dilengkapi ya, Kak Aldi:\n\n1. Mata kuliah:\n2. Deadline:\n\nKalau nama dosennya sama, nggak perlu diisi lagi."
	gotMulti := sanitizeNoProfileName(multi, "Aldi Hidayat")
	wantMulti := "Boleh dilengkapi ya, Kak:\n\n1. Mata kuliah:\n2. Deadline:\n\nKalau nama dosennya sama, nggak perlu diisi lagi."
	if gotMulti != wantMulti {
		t.Fatalf("sanitizeNoProfileName MUST preserve newlines and blank lines:\n got: %q\nwant: %q", gotMulti, wantMulti)
	}
}

// Covers ALL 8 acceptance scenarios from "Ping! • Instruksi implementasi agen tahap 1" using GOWA & QRIS simulators.
func TestStage1AcceptanceScenarios1To8(t *testing.T) {
	srv, pool, gw, _, _ := setupTestServer(t)
	ctx := context.Background()

	// Snapshot existing test DB global_settings, payment_qris, and brandA payment_settings so tests never pollute each other
	var prevGlobal, prevQRIS, prevBrandAPS []byte
	hadGlobal := pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key='global_settings'`).Scan(&prevGlobal) == nil
	hadQRIS := pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key='payment_qris'`).Scan(&prevQRIS) == nil
	_ = pool.QueryRow(ctx, `SELECT payment_settings FROM brands WHERE id='00000000-0000-4000-8000-000000000101'`).Scan(&prevBrandAPS)

	// Configure global owner WhatsApp number (internal only!)
	ownerPhone := "081299998888"
	ownerNorm := normalizeOwnerWAPhone(ownerPhone)
	gBytes, _ := json.Marshal(map[string]any{
		"owner_wa_number":              ownerPhone,
		"default_dp_percent":           25,
		"default_working_hours":        "Sen-Sab 08:00-21:00 WIB",
		"default_commission_first_bps": 1000,
		"default_commission_repeat_bps": 500,
		"escalation_triggers":          []string{"nego", "complaint", "refund", "payment_dispute", "out_of_policy", "fallback_owner"},
		"escalation_max_retries":       1,
	})
	_, _ = pool.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_at) VALUES ('global_settings', $1, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
	`, gBytes)

	// Enable static QRIS for Brand A & Brand B (using existing valid static payload from qris_test or synthetic CRC payload)
	staticQRIS := testValidStaticQRISPayload()
	qCfgBytes, _ := json.Marshal(map[string]any{
		"enabled":         true,
		"provider_label":  "Test QRIS",
		"static_payload":  staticQRIS,
		"merchant_name":   "TEST MERCHANT",
		"merchant_city":   "JAKARTA",
		"nmid":            "ID1020000000001",
		"acquirer":        "COM.GO-JEK.WWW",
		"default_caption": "QRIS {{amount}}",
	})
	brandA := uuid.MustParse("00000000-0000-4000-8000-000000000101")
	brandB := uuid.New()
	_, err := pool.Exec(ctx, `
		INSERT INTO brands (id, slug, name, tagline, color_token, payment_settings, is_default, is_active)
		VALUES ($1, $2, 'Brand Uji B', 'Brand uji isolasi', 'lilac', '{"dp_min_percent":20,"dp_max_percent":30,"dp_rule_configured":true}'::jsonb, FALSE, TRUE)
	`, brandB, "brand-uji-b-"+brandB.String()[:6])
	if err != nil {
		t.Fatalf("create brandB: %v", err)
	}
	_, _ = pool.Exec(ctx, `
		UPDATE brands SET payment_settings = '{"dp_min_percent":20,"dp_max_percent":30,"dp_rule_configured":true}'::jsonb WHERE id = $1
	`, brandA)
	_, _ = pool.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_at) VALUES ('payment_qris', $1, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
	`, qCfgBytes)
	_, _ = pool.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_at) VALUES ($1, $2, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
	`, "payment_qris:"+brandB.String(), qCfgBytes)

	// Ensure Brand A Artikel service with form_config exists in gowa_biz_test
	svcA := uuid.New()
	_, err = pool.Exec(ctx, `
		INSERT INTO services (id, brand_id, code, name, category, skill_required, unit, base_price, duration_days, revision_limit, is_fixed_price, is_active, form_config)
		VALUES ($1,$2,$3,'Artikel Jurnal','Tugas & Karya Tulis','artikel','paket',100000,2,1,TRUE,TRUE,$4)
	`, svcA, brandA, "S1-ART-"+svcA.String()[:5], `{
		"template_code": "",
		"form_text": "FORMAT ORDER ARTIKEL\n- Judul Artikel:\n- Nama Penulis:\n- Email:",
		"required_fields": [
			{"key":"judul","label":"Judul Artikel","aliases":["judul","judul artikel"],"required":true},
			{"key":"nama_penulis","label":"Nama Penulis","aliases":["nama penulis","penulis"],"required":true},
			{"key":"email","label":"Email","aliases":["email"],"required":true}
		]
	}`)
	if err != nil {
		t.Fatalf("insert svcA: %v", err)
	}

	svcB := uuid.New()
	_, err = pool.Exec(ctx, `
		INSERT INTO services (id, brand_id, code, name, category, skill_required, unit, base_price, duration_days, revision_limit, is_fixed_price, is_active, form_config)
		VALUES ($1,$2,$3,'Artikel Brand B','Undangan','artikel','paket',200000,2,1,TRUE,TRUE,$4)
	`, svcB, brandB, "S1-ARTB-"+svcB.String()[:5], `{
		"form_text": "FORMAT ORDER ARTIKEL B\n- Judul Artikel:\n- Nama Penulis:\n- Email:",
		"required_fields": [
			{"key":"judul","label":"Judul Artikel","aliases":["judul","judul artikel"],"required":true},
			{"key":"nama_penulis","label":"Nama Penulis","aliases":["nama penulis","penulis"],"required":true},
			{"key":"email","label":"Email","aliases":["email"],"required":true}
		]
	}`)
	if err != nil {
		t.Fatalf("insert svcB: %v", err)
	}

	devA := "dev-s1-a-" + uuid.NewString()[:4]
	devB := "dev-s1-b-" + uuid.NewString()[:4]
	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2),($3,$4)`, devA, brandA, devB, brandB)

	custPhone := fmt.Sprintf("62877%08d", time.Now().UnixNano()%100000000)
	custJID := custPhone + "@s.whatsapp.net"
	custA := uuid.New()
	convA := uuid.New()
	custB := uuid.New()
	convB := uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed) VALUES ($1,$2,$3,$4,'Budi Profil','budi')`, custA, brandA, custJID, custPhone); err != nil {
		t.Fatalf("insert custA: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode, chat_version) VALUES ($1,$2,$3,$4,'auto',1)`, convA, brandA, devA, custA); err != nil {
		t.Fatalf("insert convA: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed) VALUES ($1,$2,$3,$4,'Budi Profil','budi')`, custB, brandB, custJID, custPhone); err != nil {
		t.Fatalf("insert custB: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode, chat_version) VALUES ($1,$2,$3,$4,'auto',1)`, convB, brandB, devB, custB); err != nil {
		t.Fatalf("insert convB: %v", err)
	}

	// Record an existing legacy order to assert non-mutation
	var legacyOrderID uuid.UUID
	var legacyStage *string
	_ = pool.QueryRow(ctx, `SELECT id, agent_stage FROM orders WHERE agent_stage IS NULL LIMIT 1`).Scan(&legacyOrderID, &legacyStage)

	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM allocations WHERE order_id IN (SELECT id FROM orders WHERE conversation_id IN ($1,$2))`, convA, convB)
		_, _ = pool.Exec(ctx, `DELETE FROM payments WHERE order_id IN (SELECT id FROM orders WHERE conversation_id IN ($1,$2))`, convA, convB)
		_, _ = pool.Exec(ctx, `DELETE FROM dp_verification_requests WHERE brand_id IN ($1,$2) AND order_id IN (SELECT id FROM orders WHERE conversation_id IN ($3,$4))`, brandA, brandB, convA, convB)
		_, _ = pool.Exec(ctx, `DELETE FROM agent_inbound_events WHERE conversation_id IN ($1,$2)`, convA, convB)
		_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE conversation_id IN ($1,$2)`, convA, convB)
		_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE id IN ($1,$2)`, convA, convB)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id IN ($1,$2)`, custA, custB)
		_, _ = pool.Exec(ctx, `DELETE FROM brand_devices WHERE device_id IN ($1,$2)`, devA, devB)
		_, _ = pool.Exec(ctx, `DELETE FROM services WHERE id IN ($1,$2)`, svcA, svcB)
		_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key = $1`, "payment_qris:"+brandB.String())
		_, _ = pool.Exec(ctx, `DELETE FROM brands WHERE id = $1`, brandB)
		if hadGlobal {
			_, _ = pool.Exec(ctx, `INSERT INTO app_settings (key, value, updated_at) VALUES ('global_settings', $1, NOW()) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value`, prevGlobal)
		} else {
			_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key='global_settings'`)
		}
		if hadQRIS {
			_, _ = pool.Exec(ctx, `INSERT INTO app_settings (key, value, updated_at) VALUES ('payment_qris', $1, NOW()) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value`, prevQRIS)
		} else {
			_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key='payment_qris'`)
		}
		if len(prevBrandAPS) > 0 {
			_, _ = pool.Exec(ctx, `UPDATE brands SET payment_settings=$2 WHERE id=$1`, brandA, prevBrandAPS)
		}
	})

	// Turn 0: Greeting mentioning service -> NEVER sends form on first greeting, NEVER says profile name "Budi"!
	r0, err := srv.runStage1Turn(ctx, brandA, convA, custA, devA, custJID, "Budi Profil", "S1-M0", "Halo admin, saya mau joki artikel.", nil, true)
	if err != nil || !r0.Handled {
		t.Fatalf("turn0 err=%v res=%+v", err, r0)
	}
	if strings.Contains(strings.ToLower(r0.ReplyText), "budi") {
		t.Fatalf("must NOT use GOWA profile name, got %q", r0.ReplyText)
	}
	if strings.Contains(strings.ToUpper(r0.ReplyText), "FORMAT ORDER") {
		t.Fatalf("must NOT send form on first greeting, got %q", r0.ReplyText)
	}
	orderA := r0.OrderID

	// Turn 1: Client expresses order intent -> form is sent
	r1, err := srv.runStage1Turn(ctx, brandA, convA, custA, devA, custJID, "Budi Profil", "S1-M1", "Oke, saya mau pesan.", nil, true)
	if err != nil || r1.Stage != StageMenungguForm || !strings.Contains(strings.ToUpper(r1.ReplyText), "FORMAT ORDER") {
		t.Fatalf("turn1 expected form sent, got stage=%s reply=%q err=%v", r1.Stage, r1.ReplyText, err)
	}

	// Turn 2: Partial form -> asks ONLY missing fields, NO DP offer
	r2, err := srv.runStage1Turn(ctx, brandA, convA, custA, devA, custJID, "Budi Profil", "S1-M2", "Judul Artikel: Analisis AI Pendidikan", nil, true)
	if err != nil || r2.Stage != StageValidasiForm || strings.Contains(strings.ToUpper(r2.ReplyText), "DP") {
		t.Fatalf("turn2 expected VALIDASI_FORM without DP, got stage=%s reply=%q err=%v", r2.Stage, r2.ReplyText, err)
	}
	if !strings.Contains(strings.ToLower(r2.ReplyText), "nama penulis") || !strings.Contains(strings.ToLower(r2.ReplyText), "email") {
		t.Fatalf("turn2 must ask only missing nama penulis & email, got %q", r2.ReplyText)
	}

	// SCENARIO 1: All fields complete + "ikut contoh dosen" -> asks which part applies, NO DP offer!
	r3, err := srv.runStage1Turn(ctx, brandA, convA, custA, devA, custJID, "Budi Profil", "S1-M3", "Nama Penulis: Andi Saputra\nEmail: andi@kampus.ac.id\nFormatnya ikut contoh dosen aja.", nil, true)
	if err != nil || r3.Stage != StageGaliKebutuhan {
		t.Fatalf("scenario1 expected GALI_KEBUTUHAN, got stage=%s reply=%q err=%v", r3.Stage, r3.ReplyText, err)
	}
	if strings.Contains(strings.ToUpper(r3.ReplyText), "DP-NYA") || strings.Contains(strings.ToLower(r3.ReplyText), "qris") {
		t.Fatalf("scenario1 must NOT offer DP or QRIS, got %q", r3.ReplyText)
	}

	// SCENARIO 2: Client attaches file & specifies "hanya daftar pustaka" -> linked to order brief & visible to worker!
	r4, err := srv.runStage1Turn(ctx, brandA, convA, custA, devA, custJID, "Budi Profil", "S1-M4", "Ada, ini filenya. Yang diikuti cuma format daftar pustakanya.", &stageInboundAttachment{
		Filename: "contoh-dosen.pdf", MimeType: "application/pdf", SizeBytes: 1200,
	}, true)
	if err != nil || r4.Stage != StageGaliKebutuhan {
		t.Fatalf("scenario2 expected GALI_KEBUTUHAN summary, got stage=%s reply=%q err=%v", r4.Stage, r4.ReplyText, err)
	}
	var workerSum string
	if err := pool.QueryRow(ctx, `SELECT worker_visible_summary FROM order_briefs WHERE order_id=$1 ORDER BY version DESC LIMIT 1`, orderA).Scan(&workerSum); err != nil {
		t.Fatalf("scenario2 expected order_brief saved: %v", err)
	}
	if !strings.Contains(strings.ToLower(workerSum), "daftar pustaka") {
		t.Fatalf("scenario2 worker summary must contain 'daftar pustaka', got %q", workerSum)
	}

	// SCENARIO 3: Reload state before client answers -> stage stays GALI_KEBUTUHAN, NO QRIS created!
	var checkStage string
	var checkQRIS *time.Time
	var checkDP *int64
	_ = pool.QueryRow(ctx, `SELECT agent_stage, dp_qris_sent_at, dp_offered_amount FROM orders WHERE id=$1`, orderA).Scan(&checkStage, &checkQRIS, &checkDP)
	if checkStage != StageGaliKebutuhan || checkQRIS != nil || checkDP != nil {
		t.Fatalf("scenario3 expected GALI_KEBUTUHAN with nil DP & QRIS, got stage=%s dp=%v qris=%v", checkStage, checkDP, checkQRIS)
	}

	// SCENARIO 5 (test change before DP offer): Client adds a new requirement instead of closing!
	var oldSumVer int
	_ = pool.QueryRow(ctx, `SELECT summary_version FROM orders WHERE id=$1`, orderA).Scan(&oldSumVer)
	r5, err := srv.runStage1Turn(ctx, brandA, convA, custA, devA, custJID, "Budi Profil", "S1-M5", "Oh iya, wajib minimal 12 halaman dan pakai sitasi APA ya.", nil, true)
	if err != nil || r5.Stage != StageGaliKebutuhan {
		t.Fatalf("scenario5 expected GALI_KEBUTUHAN after new requirement, got stage=%s reply=%q err=%v", r5.Stage, r5.ReplyText, err)
	}
	var newSumVer int
	var confVer *int
	_ = pool.QueryRow(ctx, `SELECT summary_version, client_confirmed_summary_version FROM orders WHERE id=$1`, orderA).Scan(&newSumVer, &confVer)
	if newSumVer <= oldSumVer || confVer != nil {
		t.Fatalf("scenario5 expected summary_version bumped (%d->%d) and confirmation cleared (%v)", oldSumVer, newSumVer, confVer)
	}

	// SCENARIO 4: Client explicitly says enough ("Nggak, itu aja.") -> EXACTLY ONE DP offer in [20%,30%], duplicate event ignored!
	r6, err := srv.runStage1Turn(ctx, brandA, convA, custA, devA, custJID, "Budi Profil", "S1-M6", "Nggak, itu aja.", nil, true)
	if err != nil || r6.Stage != StageMenungguSetujuDP {
		t.Fatalf("scenario4 expected MENUNGGU_SETUJU_DP, got stage=%s reply=%q err=%v", r6.Stage, r6.ReplyText, err)
	}
	var dpOffered int64
	_ = pool.QueryRow(ctx, `SELECT dp_offered_amount FROM orders WHERE id=$1`, orderA).Scan(&dpOffered)
	if dpOffered < 20000 || dpOffered > 30000 {
		t.Fatalf("scenario4 expected DP in [20000,30000], got %d", dpOffered)
	}
	// Duplicate webhook delivery of same message ID must NOT duplicate offer
	r6Dup, _ := srv.runStage1Turn(ctx, brandA, convA, custA, devA, custJID, "Budi Profil", "S1-M6", "Nggak, itu aja.", nil, true)
	if r6Dup.Intent != "duplicate_event_ignored" {
		t.Fatalf("scenario4 duplicate event should be ignored, got %+v", r6Dup)
	}

	// SCENARIO 6: Client approves DP -> Dynamic QRIS sent with EXACT dpOffered; client "sudah bayar" ONLY triggers manual verification!
	r7, err := srv.runStage1Turn(ctx, brandA, convA, custA, devA, custJID, "Budi Profil", "S1-M7", "Oke, Kak.", nil, true)
	if err != nil || !r7.QRISSent || r7.QRISAmount != dpOffered || r7.Stage != StageMenungguBayarDP {
		t.Fatalf("scenario6 expected QRIS sent with %d, got %+v err=%v", dpOffered, r7, err)
	}
	r8, err := srv.runStage1Turn(ctx, brandA, convA, custA, devA, custJID, "Budi Profil", "S1-M8", "Sudah bayar ya Kak!", nil, true)
	if err != nil || r8.Stage != StageMenungguVerifikasiOwner || !r8.OwnerNotified || r8.OwnerMsgID == "" {
		t.Fatalf("scenario6 expected MENUNGGU_VERIFIKASI_OWNER + owner notified, got %+v err=%v", r8, err)
	}
	if strings.Contains(r8.ReplyText, ownerNorm) || strings.Contains(r8.ReplyText, ownerPhone) {
		t.Fatalf("must NEVER leak owner number to customer reply: %q", r8.ReplyText)
	}
	var payStatusBeforeACC string
	_ = pool.QueryRow(ctx, `SELECT payment_status FROM orders WHERE id=$1`, orderA).Scan(&payStatusBeforeACC)
	if payStatusBeforeACC != "unpaid" {
		t.Fatalf("scenario6 payment_status MUST remain unpaid before owner ACC, got %s", payStatusBeforeACC)
	}

	// SCENARIO 7: Invalid ACCs must NOT change status; ONLY direct Reply ACC from owner changes orderA -> DIPROSES; duplicate ACC sends NO 2nd msg!
	// 7a. Client typing "ACC"
	_, _, _ = srv.processWhatsAppEvent(ctx, waHookPayload{
		EventType: "message", GatewayAccount: devA, GatewayMessageID: "ACC-CLI",
		WAJID: custJID, Phone: custPhone, Body: "ACC", QuotedGatewayID: r8.OwnerMsgID,
	})
	// 7b. Owner typing "ACC" WITHOUT reply reference
	accNoRef, _, _ := srv.processWhatsAppEvent(ctx, waHookPayload{
		EventType: "message", GatewayAccount: devA, GatewayMessageID: "ACC-NOREF",
		WAJID: ownerNorm + "@s.whatsapp.net", Phone: ownerNorm, Body: "ACC", QuotedGatewayID: "",
	})
	if accNoRef["changed"] != false {
		t.Fatalf("scenario7b ACC without reply must NOT change status, got %+v", accNoRef)
	}
	// 7c. Wrong sender replying "ACC" to exact notification ID
	_, _, _ = srv.processWhatsAppEvent(ctx, waHookPayload{
		EventType: "message", GatewayAccount: devA, GatewayMessageID: "ACC-STRANGER",
		WAJID: "6285500001111@s.whatsapp.net", Phone: "6285500001111", Body: "ACC", QuotedGatewayID: r8.OwnerMsgID,
	})
	_ = pool.QueryRow(ctx, `SELECT agent_stage FROM orders WHERE id=$1`, orderA).Scan(&checkStage)
	if checkStage != StageMenungguVerifikasiOwner {
		t.Fatalf("scenario7 invalid ACCs must NOT advance order, got %s", checkStage)
	}

	// Count outbound messages to customer before valid ACC
	var outboundBefore int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=$1 AND direction='outbound'`, convA).Scan(&outboundBefore)

	// 7d. Valid direct Reply ACC from owner
	accValidMsgID1 := "ACC-VALID-1-" + uuid.NewString()[:6]
	accValidMsgID2 := "ACC-VALID-2-" + uuid.NewString()[:6]
	accOK, _, err := srv.processWhatsAppEvent(ctx, waHookPayload{
		EventType: "message", GatewayAccount: devA, GatewayMessageID: accValidMsgID1,
		WAJID: ownerNorm + "@s.whatsapp.net", Phone: ownerNorm, Body: "ACC", QuotedGatewayID: r8.OwnerMsgID,
	})
	if err != nil || accOK["status"] != "owner_acc_verified" || accOK["changed"] != true {
		t.Fatalf("scenario7d valid ACC failed: %+v err=%v", accOK, err)
	}
	var finalOrderStatus, finalPayStatus, finalStage string
	_ = pool.QueryRow(ctx, `SELECT status, payment_status, agent_stage FROM orders WHERE id=$1`, orderA).Scan(&finalOrderStatus, &finalPayStatus, &finalStage)
	if finalOrderStatus != "active" || finalPayStatus != "dp_paid" || finalStage != StageDiproses {
		t.Fatalf("scenario7d expected active/dp_paid/DIPROSES, got %s/%s/%s", finalOrderStatus, finalPayStatus, finalStage)
	}
	// Duplicate valid ACC reply -> MUST NOT send second confirmation!
	accDup, _, _ := srv.processWhatsAppEvent(ctx, waHookPayload{
		EventType: "message", GatewayAccount: devA, GatewayMessageID: accValidMsgID2,
		WAJID: ownerNorm + "@s.whatsapp.net", Phone: ownerNorm, Body: "ACC", QuotedGatewayID: r8.OwnerMsgID,
	})
	if accDup["status"] != "owner_acc_duplicate_ignored" {
		t.Fatalf("scenario7d duplicate ACC should be ignored, got %+v", accDup)
	}
	var outboundAfter int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=$1 AND direction='outbound'`, convA).Scan(&outboundAfter)
	if outboundAfter-outboundBefore != 1 {
		t.Fatalf("scenario7d expected EXACTLY 1 confirmation message to client, got %d", outboundAfter-outboundBefore)
	}

	// SCENARIO 8: Same customer phone orders in Brand B -> notes, confirmations & payments completely isolated!
	rb0, err := srv.runStage1Turn(ctx, brandB, convB, custB, devB, custJID, "Budi Profil", "S1B-M0", "Oke, saya mau pesan artikel brand b.", nil, true)
	if err != nil || rb0.OrderID == uuid.Nil || rb0.OrderID == orderA {
		t.Fatalf("scenario8 expected isolated Brand B order, got %+v err=%v", rb0, err)
	}
	var notesB []byte
	var payB string
	_ = pool.QueryRow(ctx, `SELECT brief_notes, payment_status FROM orders WHERE id=$1`, rb0.OrderID).Scan(&notesB, &payB)
	if strings.Contains(string(notesB), "daftar pustaka") || payB != "unpaid" {
		t.Fatalf("scenario8 Brand B leaked Brand A data! notes=%s pay=%s", string(notesB), payB)
	}

	// Confirm legacy order was untouched
	if legacyOrderID != uuid.Nil {
		var afterLegacy *string
		_ = pool.QueryRow(ctx, `SELECT agent_stage FROM orders WHERE id=$1`, legacyOrderID).Scan(&afterLegacy)
		if afterLegacy != nil {
			t.Fatalf("legacy order %s must remain agent_stage=NULL, got %s", legacyOrderID, *afterLegacy)
		}
	}
	_ = gw
	_ = fmt.Sprintf("all 8 scenarios passed")
}

func testValidStaticQRISPayload() string {
	// Valid EMVCo static QRIS payload (with correct CRC16-CCITT)
	return "00020101021126610014COM.GO-JEK.WWW01189360091432424777700210G2424777700303UMI51440014ID.CO.QRIS.WWW0215ID10254109022700303UMI5204899953033605802ID5925Payment  Digital & Kreati6010SIMALUNGUN61052117462070703A016304B481"
}
