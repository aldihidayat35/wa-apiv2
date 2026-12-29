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

func TestDPQRISOneBubbleAndOneTimeLock(t *testing.T) {
	// 1. Unit checks for "qr" detection & explicit resend vs routine follow-up
	for _, m := range []string{"ada qr kak?", "ada qr?", "minta qr", "kirim qr", "mana qr nya kak"} {
		if !isPaymentDestinationRequest(m) {
			t.Errorf("expected isPaymentDestinationRequest(%q) = true", m)
		}
	}
	for _, m := range []string{"kirim ulang qr kak", "kirim ulang qris nya", "minta qris lagi", "qris nya hilang"} {
		if !isExplicitQRISResendRequest(m) {
			t.Errorf("expected isExplicitQRISResendRequest(%q) = true", m)
		}
	}
	for _, m := range []string{"ada qr kak?", "kesini langsung kk?", "oke kak", "siap kak"} {
		if isExplicitQRISResendRequest(m) {
			t.Errorf("expected isExplicitQRISResendRequest(%q) = false", m)
		}
	}
	if !looksLikeQRISPromiseText("Bisa Kak, DP-nya Rp15.000 ya. QRIS-nya langsung kami kirim, sisanya nanti ya 😊") {
		t.Fatalf("expected looksLikeQRISPromiseText = true")
	}

	// 2. DB Integration test reproducing exact Kiya (6283188342057) escalation + 1-bubble + 1x lock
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

	ownerPhone := "6289900011199"
	var prevOwnerCfg []byte
	hadOwnerCfg := pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key='global_settings'`).Scan(&prevOwnerCfg) == nil
	gCfg, _ := json.Marshal(map[string]any{
		"owner_wa_number": ownerPhone,
	})
	_, _ = pool.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_at) VALUES ('global_settings', $1::jsonb, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
	`, string(gCfg))

	dev := "dev-kya-" + uuid.NewString()[:4]
	phone := fmt.Sprintf("62831%08d", time.Now().UnixNano()%100000000)
	waJID := phone + "@s.whatsapp.net"
	custID, convID, escID := uuid.New(), uuid.New(), uuid.New()
	escMsgID := "ESC-KIYA-" + uuid.NewString()[:6]

	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM owner_unanswered_call_reminders WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM ai_escalations WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM ai_runs WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM agent_inbound_events WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM invoices WHERE order_id IN (SELECT id FROM orders WHERE conversation_id=$1)`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM messages WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, custID)
		_, _ = pool.Exec(ctx, `DELETE FROM brand_devices WHERE device_id=$1`, dev)
		if hadQRIS {
			_, _ = pool.Exec(ctx, `UPDATE app_settings SET value=$1::jsonb WHERE key='payment_qris'`, string(prevQRIS))
		} else {
			_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key='payment_qris'`)
		}
		if hadOwnerCfg {
			_, _ = pool.Exec(ctx, `UPDATE app_settings SET value=$1::jsonb WHERE key='global_settings'`, string(prevOwnerCfg))
		} else {
			_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key='global_settings'`)
		}
	})

	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, dev, brandID)
	_, _ = pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed) VALUES ($1,$2,$3,$4,'Kiya Test','ky')`, custID, brandID, waJID, phone)
	_, _ = pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode, chat_version) VALUES ($1,$2,$3,$4,'auto',1)`, convID, brandID, dev, custID)
	_, _ = pool.Exec(ctx, `
		INSERT INTO ai_escalations (id, brand_id, conversation_id, idempotency_key, reason_category, summary, question, owner_phone_snapshot, status, gateway_message_id, sent_at)
		VALUES ($1,$2,$3,$4,'unknown_info','Cek harga laporan','Mohon cek harga laporan studi kasus 12 halaman deadline hari ini',$5,'sent',$6,NOW())
	`, escID, brandID, convID, "esc-kiya-"+uuid.NewString()[:6], ownerPhone, escMsgID)

	// Case A: Owner replies "45k, siap sebelum jam 9 malam" to an unknown_info escalation -> 1 single QRIS image bubble!
	handled, resp, code := srv.tryHandleOwnerEscalationReply(ctx, waHookPayload{
		EventType:        "message",
		GatewayAccount:   dev,
		GatewayMessageID: "OWN-KIYA-1",
		WAJID:            ownerPhone + "@s.whatsapp.net",
		Phone:            ownerPhone,
		Body:             "45k, siap sebelum jam 9 malam",
		QuotedGatewayID:  escMsgID,
	})
	if !handled || code != 200 {
		t.Fatalf("Case A: expected owner escalation reply handled 200, got handled=%v code=%d resp=%+v", handled, code, resp)
	}
	var ordID uuid.UUID
	var ordStage string
	var ordNet, ordDP int64
	var qrisSentAt *time.Time
	if err := pool.QueryRow(ctx, `
		SELECT id, agent_stage, net_amount, dp_offered_amount, dp_qris_sent_at
		FROM orders WHERE conversation_id=$1 ORDER BY created_at DESC LIMIT 1
	`, convID).Scan(&ordID, &ordStage, &ordNet, &ordDP, &qrisSentAt); err != nil {
		t.Fatalf("Case A: expected staged order created, err=%v", err)
	}
	if ordNet != 45000 || ordDP < 9000 || ordDP > 15000 || ordStage != StageMenungguBayarDP || qrisSentAt == nil {
		t.Fatalf("Case A: unexpected order state net=%d dp=%d stage=%q qrisSentAt=%v", ordNet, ordDP, ordStage, qrisSentAt)
	}
	var imgCount, txtCount int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=$1 AND direction='outbound' AND content_type='image'`, convID).Scan(&imgCount)
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=$1 AND direction='outbound' AND content_type='text'`, convID).Scan(&txtCount)
	if imgCount != 1 || txtCount != 0 {
		t.Fatalf("Case A: expected EXACTLY 1 bubble (image QRIS with caption, 0 separate text bubbles), got img=%d txt=%d", imgCount, txtCount)
	}

	// Case B: 1x-only anti-duplicate lock — "ada qr kak?" and "kesini langsung kk?" must NOT resend QRIS!
	rB1, err := srv.runStage1Turn(ctx, brandID, convID, custID, dev, waJID, "Kiya Test", "KY-B1", "ada qr kak?", nil, true)
	if err != nil || rB1.QRISSent {
		t.Fatalf("Case B1: expected NO duplicate QRIS on 'ada qr kak?' after QRIS already sent, got res=%+v err=%v", rB1, err)
	}
	rB2, err := srv.runStage1Turn(ctx, brandID, convID, custID, dev, waJID, "Kiya Test", "KY-B2", "kesini langsung kk?", nil, true)
	if err != nil || rB2.QRISSent {
		t.Fatalf("Case B2: expected NO duplicate QRIS on 'kesini langsung kk?', got res=%+v err=%v", rB2, err)
	}

	// Case C: Explicit resend request "kirim ulang qr kak" DOES resend once!
	rC, err := srv.runStage1Turn(ctx, brandID, convID, custID, dev, waJID, "Kiya Test", "KY-C", "kirim ulang qr kak", nil, true)
	if err != nil || !rC.QRISSent || rC.QRISAmount != ordDP {
		t.Fatalf("Case C: expected explicit QRIS resend on 'kirim ulang qr kak', got res=%+v err=%v", rC, err)
	}

	// Case D: emitDPQRISWithCaptionOnce returns alreadySent=true without emitting when already stamped
	_, _, alreadySent, qerr := srv.emitDPQRISWithCaptionOnce(ctx, brandID, convID, ordID, "DRAFT-TEST", dev, waJID, ordDP, false, "test", false)
	if qerr != nil || !alreadySent {
		t.Fatalf("Case D: expected alreadySent=true on second call with forceResend=false, got alreadySent=%v err=%v", alreadySent, qerr)
	}
	_ = strings.ToLower
}
