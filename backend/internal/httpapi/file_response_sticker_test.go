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

func TestStickerIgnoredByAIButStoredInInbox(t *testing.T) {
	srv, pool, baseGW, _, _ := setupTestServer(t)
	recGW := &recordingTestGateway{WhatsAppGateway: baseGW}
	srv.gw = recGW
	ctx := context.Background()
	brandID := uuid.MustParse("00000000-0000-4000-8000-000000000101")

	dev := "dev-stk-" + uuid.NewString()[:4]
	phone := fmt.Sprintf("628317%07d", time.Now().UnixNano()%10000000)
	jid := phone + "@s.whatsapp.net"
	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, dev, brandID)

	// Make sure auto mode applies for this device test
	var prevAuto bool
	_ = pool.QueryRow(ctx, `SELECT COALESCE(global_auto_ai, FALSE) FROM ai_settings LIMIT 1`).Scan(&prevAuto)
	stickerGWID := "STK-" + uuid.NewString()[:8]
	textGWID := "TXT-" + uuid.NewString()[:8]

	t.Cleanup(func() {
		var cvid uuid.UUID
		if pool.QueryRow(ctx, `SELECT cv.id FROM conversations cv JOIN customers c ON c.id=cv.customer_id WHERE c.wa_jid=$1 LIMIT 1`, jid).Scan(&cvid) == nil {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_debounce_buffers WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM chat_attachments WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM messages WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE id=$1`, cvid)
		}
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE wa_jid=$1`, jid)
		_, _ = pool.Exec(ctx, `DELETE FROM brand_devices WHERE device_id=$1`, dev)
		_ = prevAuto
	})

	stickerPayload, _ := json.Marshal(map[string]any{
		"id":         stickerGWID,
		"chat_id":    jid,
		"from":       jid,
		"is_from_me": false,
		"sticker": map[string]any{
			"mime_type": "image/webp",
			"file_name": "sticker_1.webp",
		},
	})
	if _, code := srv.processNativeGowaWebhook(ctx, "message", dev, stickerPayload); code >= 400 {
		t.Fatalf("sticker webhook http status=%d", code)
	}

	var convID uuid.UUID
	var contentType string
	if err := pool.QueryRow(ctx, `SELECT conversation_id, content_type FROM messages WHERE gateway_message_id=$1`, stickerGWID).Scan(&convID, &contentType); err != nil {
		t.Fatalf("expected sticker message stored in inbox messages table, err=%v", err)
	}
	if contentType != "sticker" {
		t.Fatalf("expected content_type='sticker', got %q", contentType)
	}

	var attCnt, debCnt, outCnt int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM chat_attachments WHERE conversation_id=$1`, convID).Scan(&attCnt)
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM ai_debounce_buffers WHERE conversation_id=$1`, convID).Scan(&debCnt)
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=$1 AND direction='outbound'`, convID).Scan(&outCnt)
	if attCnt != 0 || debCnt != 0 || outCnt != 0 {
		t.Fatalf("expected sticker ignored by AI (att=0, deb=0, out=0), got att=%d deb=%d out=%d", attCnt, debCnt, outCnt)
	}

	// Ensure a normal text message in the same conversation IS enqueued normally.
	_, _ = pool.Exec(ctx, `UPDATE conversations SET ai_mode='auto' WHERE id=$1`, convID)
	textPayload, _ := json.Marshal(map[string]any{
		"id":         textGWID,
		"chat_id":    jid,
		"from":       jid,
		"is_from_me": false,
		"body":       "Halo kak mau tanya makalah",
	})
	if _, code := srv.processNativeGowaWebhook(ctx, "message", dev, textPayload); code >= 400 {
		t.Fatalf("text webhook http status=%d", code)
	}
	var textDebCnt int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=$1 AND gateway_message_id=$2`, convID, textGWID).Scan(&textDebCnt)
	if textDebCnt != 1 {
		t.Fatalf("expected text message stored normally, got %d", textDebCnt)
	}
	// Verify loadAttachmentsForBatch excludes legacy sticker rows too.
	_, _ = pool.Exec(ctx, `
		INSERT INTO chat_attachments (id, brand_id, device_id, conversation_id, customer_id, gateway_message_id, media_type, filename, mime_type, processing_status, received_at)
		SELECT $1, brand_id, $2, id, customer_id, $3, 'sticker', 'old.webp', 'image/webp', 'received', NOW()
		FROM conversations WHERE id=$4
	`, uuid.New(), dev, "OLD-STK-"+uuid.NewString()[:6], convID)
	gotAtts := srv.loadAttachmentsForBatch(ctx, brandID, convID, debouncedBatch{
		ConvID: convID,
		Messages: []debouncedMessage{
			{GatewayMessageID: stickerGWID},
		},
	}, "file")
	if len(gotAtts) != 0 {
		t.Fatalf("expected loadAttachmentsForBatch to exclude sticker rows, got %d", len(gotAtts))
	}
}

func TestPaymentProofBriefAckAndDedup(t *testing.T) {
	srv, pool, baseGW, _, _ := setupTestServer(t)
	recGW := &recordingTestGateway{WhatsAppGateway: baseGW}
	srv.gw = recGW
	ctx := context.Background()
	brandID := uuid.MustParse("00000000-0000-4000-8000-000000000101")

	var prevGlobal []byte
	hadGlobal := pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key='global_settings'`).Scan(&prevGlobal) == nil
	gCfg, _ := json.Marshal(map[string]any{"owner_wa_number": "6281299990066"})
	_, _ = pool.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_at) VALUES ('global_settings', $1::jsonb, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
	`, string(gCfg))

	dev := "dev-pack-" + uuid.NewString()[:4]
	phone := fmt.Sprintf("628316%07d", time.Now().UnixNano()%10000000)
	jid := phone + "@s.whatsapp.net"
	cid, cvid := uuid.New(), uuid.New()
	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, dev, brandID)
	_, _ = pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed) VALUES ($1,$2,$3,$4,'Dedup Proof','dp')`, cid, brandID, jid, phone)
	_, _ = pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode, chat_version) VALUES ($1,$2,$3,$4,'auto',1)`, cvid, brandID, dev, cid)

	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM owner_call_reminders WHERE conversation_id=$1`, cvid)
		_, _ = pool.Exec(ctx, `DELETE FROM dp_verification_requests WHERE conversation_id=$1`, cvid)
		_, _ = pool.Exec(ctx, `DELETE FROM invoices WHERE order_id IN (SELECT id FROM orders WHERE conversation_id=$1)`, cvid)
		_, _ = pool.Exec(ctx, `DELETE FROM messages WHERE conversation_id=$1`, cvid)
		_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE conversation_id=$1`, cvid)
		_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE id=$1`, cvid)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, cid)
		_, _ = pool.Exec(ctx, `DELETE FROM brand_devices WHERE device_id=$1`, dev)
		if hadGlobal {
			_, _ = pool.Exec(ctx, `UPDATE app_settings SET value=$1::jsonb WHERE key='global_settings'`, string(prevGlobal))
		} else {
			_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key='global_settings'`)
		}
	})

	proof1 := &paymentProofAlertPayload{
		AttachmentID: uuid.New(), SourceMsgID: "PP-1", ImageBytes: []byte("fake1"), Filename: "p1.jpg", MimeType: "image/jpeg",
		Analysis: &ai.PaymentProofAnalysis{Analyzed: true, IsPaymentProof: true, Status: "berhasil", Amount: 37000, Channel: "BCA"},
	}
	handled1, reply1, err1 := srv.tryHandleProactivePaymentProof(ctx, brandID, cvid, cid, dev, jid, "Dedup Proof", "", nil, proof1, true)
	if err1 != nil || !handled1 || reply1 != paymentProofCheckAckMessage {
		t.Fatalf("proof1: expected brief check ack, got handled=%v reply=%q err=%v", handled1, reply1, err1)
	}
	proof2 := &paymentProofAlertPayload{
		AttachmentID: uuid.New(), SourceMsgID: "PP-2", ImageBytes: []byte("fake2"), Filename: "p2.jpg", MimeType: "image/jpeg",
		Analysis: &ai.PaymentProofAnalysis{Analyzed: true, IsPaymentProof: true, Status: "berhasil", Amount: 37000, Channel: "BCA"},
	}
	handled2, reply2, err2 := srv.tryHandleProactivePaymentProof(ctx, brandID, cvid, cid, dev, jid, "Dedup Proof", "", nil, proof2, true)
	if err2 != nil || !handled2 || reply2 != "" {
		t.Fatalf("proof2: expected deduped empty reply within 3m, got handled=%v reply=%q err=%v", handled2, reply2, err2)
	}
	var outCnt int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=$1 AND direction='outbound'`, cvid).Scan(&outCnt)
	if outCnt != 1 {
		t.Fatalf("expected exactly 1 outbound check ack after 2 back-to-back proofs, got %d", outCnt)
	}
}

func TestNoFileReadingAckOnDocumentUpload(t *testing.T) {
	srv, pool, baseGW, _, _ := setupTestServer(t)
	recGW := &recordingTestGateway{WhatsAppGateway: baseGW}
	srv.gw = recGW
	ctx := context.Background()
	brandID := uuid.MustParse("00000000-0000-4000-8000-000000000101")

	dev := "dev-noack-" + uuid.NewString()[:4]
	phone := fmt.Sprintf("628315%07d", time.Now().UnixNano()%10000000)
	jid := phone + "@s.whatsapp.net"
	cid, cvid, attID := uuid.New(), uuid.New(), uuid.New()
	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, dev, brandID)
	_, _ = pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed) VALUES ($1,$2,$3,$4,'NoAck Doc','na')`, cid, brandID, jid, phone)
	_, _ = pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode, chat_version) VALUES ($1,$2,$3,$4,'auto',1)`, cvid, brandID, dev, cid)
	_, _ = pool.Exec(ctx, `
		INSERT INTO chat_attachments (id, brand_id, device_id, conversation_id, customer_id, gateway_message_id, media_type, filename, mime_type, processing_status, received_at)
		VALUES ($1,$2,$3,$4,$5,'NOACK-DOC-1','document','tugas.pdf','application/pdf','received',NOW())
	`, attID, brandID, dev, cvid, cid)
	srv.attachmentFetcher = func(ctx context.Context, deviceID, chatJID, gwMsgID, sourcePath string) ([]byte, error) {
		return []byte("%PDF-1.4\n"), nil
	}

	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM ai_live_traces WHERE conversation_id=$1`, cvid)
		_, _ = pool.Exec(ctx, `DELETE FROM chat_attachments WHERE conversation_id=$1`, cvid)
		_, _ = pool.Exec(ctx, `DELETE FROM messages WHERE conversation_id=$1`, cvid)
		_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE id=$1`, cvid)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, cid)
		_, _ = pool.Exec(ctx, `DELETE FROM brand_devices WHERE device_id=$1`, dev)
	})

	srv.processInboundChatAttachment(ctx, attID, brandID, dev, cvid, cid, jid, "NOACK-DOC-1", "", "tugas.pdf", "application/pdf", "document")

	var badCnt int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=$1 AND direction='outbound' AND LOWER(body) LIKE '%kami cek dulu%'`, cvid).Scan(&badCnt)
	if badCnt != 0 {
		t.Fatalf("expected 0 'Kami cek dulu ...' messages on document upload, got %d", badCnt)
	}
	if strings.TrimSpace(paymentProofCheckAckMessage) == "" {
		t.Fatalf("paymentProofCheckAckMessage must not be empty")
	}
}
