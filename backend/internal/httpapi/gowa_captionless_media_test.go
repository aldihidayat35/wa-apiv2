package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestExtractGowaWebhookMediaCaptionlessAndFlatShapes(t *testing.T) {
	// 1. Captionless plain string document (exact shape that caused Joki 35 silent drop)
	docStr := json.RawMessage(`{
		"id": "3EB0C819D85E400C3F8A4F",
		"chat_id": "6283121866599@s.whatsapp.net",
		"from": "6283121866599@s.whatsapp.net",
		"is_from_me": false,
		"document": "statics/media/1798499798-9a268791-95dc-403a-a16c-45cfbae9b713-2_Efektivitas_Undang-Undang_1_.pdf"
	}`)
	mt, fn, _, _, mp, _, ok := extractGowaWebhookMedia(docStr)
	if !ok || mt != "document" || mp != "/statics/media/1798499798-9a268791-95dc-403a-a16c-45cfbae9b713-2_Efektivitas_Undang-Undang_1_.pdf" || fn != "2_Efektivitas_Undang-Undang_1_.pdf" {
		t.Fatalf("string document parse failed: ok=%v mt=%q mp=%q fn=%q", ok, mt, mp, fn)
	}

	// 2. Captionless plain string image
	imgStr := json.RawMessage(`{
		"id": "3EB0IMG1",
		"image": "statics/media/1798498368-90c23085-1dd0-49e5-af37-f6ee43ef32c5-image_20261228_225248.jpg"
	}`)
	mt, fn, _, _, mp, _, ok = extractGowaWebhookMedia(imgStr)
	if !ok || mt != "image" || mp != "/statics/media/1798498368-90c23085-1dd0-49e5-af37-f6ee43ef32c5-image_20261228_225248.jpg" || fn != "image_20261228_225248.jpg" {
		t.Fatalf("string image parse failed: ok=%v mt=%q mp=%q fn=%q", ok, mt, mp, fn)
	}

	// 3. Top-level flat media_path / filename / file_length
	flatDoc := json.RawMessage(`{
		"id": "3EB0FLAT1",
		"media_path": "statics/media/1798499798-06199271-26bc-4645-b348-a67acce18cbe-tugas.pdf",
		"filename": "2+Efektivitas+Undang-Undang (1).pdf",
		"file_length": 756636
	}`)
	mt, fn, _, _, mp, sz, ok := extractGowaWebhookMedia(flatDoc)
	if !ok || mt != "document" || fn != "2+Efektivitas+Undang-Undang (1).pdf" || sz != 756636 || !strings.HasPrefix(mp, "/statics/media/") {
		t.Fatalf("flat media parse failed: ok=%v mt=%q fn=%q mp=%q sz=%d", ok, mt, fn, mp, sz)
	}

	// 4. Plain text message must NOT trigger hasMedia
	plain := json.RawMessage(`{"id":"3EB0TXT","body":"Halo kak"}`)
	if _, _, _, _, _, _, ok := extractGowaWebhookMedia(plain); ok {
		t.Fatalf("plain text message must not report hasMedia=true")
	}
}

func TestProcessNativeGowaWebhookCaptionlessStringDocumentCreatesAttachment(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()
	brandID := uuid.MustParse("00000000-0000-4000-8000-000000000101")
	dev := "dev-capless-" + uuid.NewString()[:4]
	jid := "6287711223344@s.whatsapp.net"
	gwMsgID := "GW-CAPLESS-" + uuid.NewString()[:6]

	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, dev, brandID)
	srv.attachmentFetcher = func(ctx context.Context, deviceID, chatJID, msgID, sourcePath string) ([]byte, error) {
		return []byte("Dokumen uji efektivitas undang-undang tanpa caption."), nil
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM chat_attachments WHERE device_id=$1`, dev)
		_, _ = pool.Exec(ctx, `DELETE FROM messages WHERE gateway_account=$1`, dev)
		_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE gateway_device_id=$1`, dev)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE wa_jid=$1`, jid)
		_, _ = pool.Exec(ctx, `DELETE FROM brand_devices WHERE device_id=$1`, dev)
	})

	payload := json.RawMessage(`{
		"id": "` + gwMsgID + `",
		"chat_id": "` + jid + `",
		"from": "` + jid + `",
		"from_name": "Klien Uji",
		"is_from_me": false,
		"document": "statics/media/1798499798-9a268791-95dc-403a-a16c-45cfbae9b713-2_Efektivitas_Undang-Undang_1_.pdf"
	}`)
	res, status := srv.processNativeGowaWebhook(ctx, "message", dev, payload)
	if status != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d (%+v)", status, res)
	}
	var mediaType, filename, sourcePath string
	if err := pool.QueryRow(ctx, `
		SELECT media_type, filename, source_path FROM chat_attachments
		WHERE device_id=$1 AND gateway_message_id=$2
	`, dev, gwMsgID).Scan(&mediaType, &filename, &sourcePath); err != nil {
		t.Fatalf("expected chat_attachments row to be created for captionless document: %v", err)
	}
	if mediaType != "document" || filename != "2_Efektivitas_Undang-Undang_1_.pdf" || !strings.HasPrefix(sourcePath, "/statics/media/") {
		t.Fatalf("unexpected attachment metadata: type=%q fn=%q path=%q", mediaType, filename, sourcePath)
	}
}
