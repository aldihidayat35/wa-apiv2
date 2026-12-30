package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/config"
	"github.com/projekgowa/app/internal/gateway"
	"github.com/projekgowa/app/internal/migrate"
	"github.com/projekgowa/app/internal/seed"
	"github.com/projekgowa/app/internal/ws"
)

func TestUnreadableAttachmentEscalation(t *testing.T) {
	// Pure helper checks (Cases D + kind detection)
	if k := detectRealFileKind([]byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'm', 'p', '4', '2'}, "contoh.mp4", "video/mp4"); k != "video" {
		t.Fatalf("expected detected kind 'video', got %q", k)
	}
	if k := detectRealFileKind([]byte{0x00, 0x00, 0x00, 0x01, 'O', 'g', 'g', 'S'}, "vn.ogg", "audio/ogg"); k != "audio" {
		t.Fatalf("expected detected kind 'audio', got %q", k)
	}
	if k := detectRealFileKind([]byte{0x00, 0x01, 0x02, 0x03}, "clip.mp4", ""); k != "video" {
		t.Fatalf("expected detected kind 'video' from ext, got %q", k)
	}
	if k := detectRealFileKind([]byte{0x00, 0x01, 0x02, 0x03}, "voice.opus", ""); k != "audio" {
		t.Fatalf("expected detected kind 'audio' from ext, got %q", k)
	}

	if isAttachmentUnreadableByAI(chatAttachmentRow{MediaType: "sticker", DetectedKind: "image", ProcessingStatus: "failed"}) {
		t.Fatalf("sticker must NOT trigger unreadable attachment escalation")
	}
	if isAttachmentUnreadableByAI(chatAttachmentRow{MediaType: "image", DetectedKind: "image", InferredRole: "documentation_skipped", ProcessingStatus: "complete"}) {
		t.Fatalf("documentation_skipped must NOT trigger unreadable attachment escalation")
	}
	if isAttachmentUnreadableByAI(chatAttachmentRow{MediaType: "image", DetectedKind: "image", InferredRole: "payment_proof", ProcessingStatus: "complete"}) {
		t.Fatalf("payment_proof must NOT trigger unreadable attachment escalation")
	}
	if !isAttachmentUnreadableByAI(chatAttachmentRow{MediaType: "video", DetectedKind: "unsupported", ProcessingStatus: "failed"}) {
		t.Fatalf("video must trigger unreadable attachment escalation")
	}
	if !isAttachmentUnreadableByAI(chatAttachmentRow{MediaType: "audio", DetectedKind: "audio", ProcessingStatus: "failed"}) {
		t.Fatalf("audio must trigger unreadable attachment escalation")
	}
	if !isAttachmentUnreadableByAI(chatAttachmentRow{MediaType: "document", DetectedKind: "pdf_encrypted", ProcessingStatus: "failed"}) {
		t.Fatalf("pdf_encrypted must trigger unreadable attachment escalation")
	}

	type sentRecord struct {
		Path    string
		Phone   string
		Text    string
		Caption string
		HasFile bool
		Field   string
	}
	var (
		mu             sync.Mutex
		sent           []sentRecord
		failVideoOnce  bool
		llmCalls       int
		mockLLMContent string
	)

	devID := "dev-ua-" + uuid.NewString()[:6]
	mockGowa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/devices":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":    "SUCCESS",
				"results": map[string]any{"data": []map[string]any{{"id": devID, "state": "logged_in"}}},
			})
			return
		case r.Method == http.MethodPost && r.URL.Path == "/send/message":
			var body struct {
				Phone   string `json:"phone"`
				Message string `json:"message"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			sent = append(sent, sentRecord{Path: r.URL.Path, Phone: body.Phone, Text: body.Message})
			idx := len(sent)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":    "SUCCESS",
				"results": map[string]any{"message_id": fmt.Sprintf("UA-TXT-%d", idx)},
			})
			return
		case r.Method == http.MethodPost && (r.URL.Path == "/send/video" || r.URL.Path == "/send/audio" || r.URL.Path == "/send/file" || r.URL.Path == "/send/image"):
			mu.Lock()
			doFail := r.URL.Path == "/send/video" && failVideoOnce
			if doFail {
				failVideoOnce = false
			}
			mu.Unlock()
			if doFail {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":"video_rejected"}`))
				return
			}
			_ = r.ParseMultipartForm(10 << 20)
			phone := r.FormValue("phone")
			caption := r.FormValue("caption")
			field := strings.TrimPrefix(r.URL.Path, "/send/")
			f, _, ferr := r.FormFile(field)
			hasFile := ferr == nil
			if f != nil {
				_, _ = io.ReadAll(f)
				f.Close()
			}
			mu.Lock()
			sent = append(sent, sentRecord{Path: r.URL.Path, Phone: phone, Caption: caption, HasFile: hasFile, Field: field})
			idx := len(sent)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":    "SUCCESS",
				"results": map[string]any{"message_id": fmt.Sprintf("UA-MEDIA-%d", idx)},
			})
			return
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not_found"}`))
		}
	}))
	defer mockGowa.Close()

	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		llmCalls++
		content := mockLLMContent
		mu.Unlock()
		if content == "" {
			content = `{"intent":"general","draft_reply":"Siap Kak, bisa banget. Untuk biayanya Rp120.000 ya Kak.","needs_owner_price":false,"needs_escalation":false}`
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":    "chatcmpl-ua-test",
			"model": "glm-5.3-flash",
			"choices": []map[string]any{
				{"index": 0, "message": map[string]any{"role": "assistant", "content": content}, "finish_reason": "stop"},
			},
			"usage": map[string]any{"prompt_tokens": 40, "completion_tokens": 20},
		})
	}))
	defer mockLLM.Close()

	dbURL := "postgres://postgres@127.0.0.1:5432/gowa_biz_test?sslmode=disable"
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil || pool.Ping(ctx) != nil {
		t.Skip("postgres test db unavailable")
	}
	t.Cleanup(func() { pool.Close() })
	if _, err := migrate.Run(ctx, pool, "../../migrations"); err != nil {
		t.Fatalf("migrate failed: %v", err)
	}
	_ = seed.Run(ctx, pool)

	snapKeys := []string{"global_settings", "ai_mode", "ai_base_url", "ai_api_key", "ai_model", "ai_global_enabled"}
	prevVals := make(map[string][]byte)
	for _, k := range snapKeys {
		var v []byte
		if pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key=$1`, k).Scan(&v) == nil {
			prevVals[k] = v
		}
	}
	ownerPhone := "6281277776666"
	ownerJID := ownerPhone + "@s.whatsapp.net"
	upsertSet := func(k string, v any) {
		b, _ := json.Marshal(v)
		_, _ = pool.Exec(ctx, `INSERT INTO app_settings (key, value, updated_at) VALUES ($1,$2,NOW()) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=NOW()`, k, b)
	}
	upsertSet("global_settings", map[string]any{
		"owner_wa_number":        ownerPhone,
		"default_dp_percent":     25,
		"default_working_hours":  "Sen-Sab 08:00-21:00 WIB",
		"escalation_triggers":    []string{"complaint", "refund", "payment_dispute", "out_of_policy", "fallback_owner"},
		"escalation_max_retries": 0,
	})
	upsertSet("ai_mode", "live")
	upsertSet("ai_base_url", mockLLM.URL)
	upsertSet("ai_api_key", "sk-test-ua")
	upsertSet("ai_model", "glm-5.3-flash")
	upsertSet("ai_global_enabled", true)

	cfg := &config.Config{
		AppEnv:            "test",
		Port:              8080,
		PublicURL:         "https://yukajakin.web.id",
		Timezone:          "Asia/Jakarta",
		Location:          mustLoc("Asia/Jakarta"),
		SessionSecret:     "test-secret-key-at-least-32-bytes-long",
		SessionTTL:        time.Hour,
		SimulationMode:    true,
		GowaMode:          "live",
		GowaBaseURL:       mockGowa.URL,
		GowaDeviceID:      devID,
		GowaWebhookSec:    "mock-wh-secret",
		AIMode:            "live",
		AIBaseURL:         mockLLM.URL,
		AIAPIKey:          "sk-test-ua",
		AIModel:           "glm-5.3-flash",
		AIGlobalEnabled:   true,
		PaymentMode:       "simulator",
		PaymentProvider:   "simulator",
		PaymentWebhookSec: "mock-pay-sec",
	}
	gw := gateway.NewLiveGOWAGateway(mockGowa.URL, "", devID, "+62 895-0000-4444")
	srv := NewServer(cfg, pool, auth.NewService(pool, time.Hour, false), gw, ws.NewHub())
	brandID := srv.ensureDefaultBrand(ctx)
	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT (device_id) DO UPDATE SET brand_id=EXCLUDED.brand_id`, devID, brandID)
	_, _ = pool.Exec(ctx, `UPDATE brands SET payment_settings = '{"dp_min_percent":20,"dp_max_percent":30,"dp_rule_configured":true}'::jsonb WHERE id = $1`, brandID)

	fakeBytes := map[string][]byte{
		"vid": {0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'm', 'p', '4', '2'},
		"aud": {'O', 'g', 'g', 'S', 0x00, 0x02, 0x00, 0x00},
		"zip": {'P', 'K', 0x03, 0x04, 0x14, 0x00},
	}
	downloadCalls := 0
	srv.attachmentFetcher = func(ctx context.Context, deviceID, chatJID, gwMsgID, sourcePath string) ([]byte, error) {
		downloadCalls++
		if strings.Contains(gwMsgID, "AUD") {
			return fakeBytes["aud"], nil
		}
		if strings.Contains(gwMsgID, "ZIP") {
			return fakeBytes["zip"], nil
		}
		return fakeBytes["vid"], nil
	}

	var convIDs, custIDs []uuid.UUID
	newChat := func(name string) (uuid.UUID, uuid.UUID, string) {
		jid := fmt.Sprintf("628316%07d@s.whatsapp.net", time.Now().UnixNano()%10000000)
		cid, cvid, _, err := srv.ensureCustomerForJIDWithDevice(ctx, devID, jid, name)
		if err != nil {
			t.Fatalf("seed customer %s: %v", name, err)
		}
		_, _ = pool.Exec(ctx, `UPDATE conversations SET ai_mode='auto' WHERE id=$1`, cvid)
		custIDs = append(custIDs, cid)
		convIDs = append(convIDs, cvid)
		return cid, cvid, jid
	}

	t.Cleanup(func() {
		for _, cvid := range convIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM owner_call_reminders WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM ai_escalations WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM ai_runs WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM chat_attachments WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM invoices WHERE order_id IN (SELECT id FROM orders WHERE conversation_id=$1)`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM messages WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE id=$1`, cvid)
		}
		for _, cid := range custIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, cid)
		}
		_, _ = pool.Exec(ctx, `DELETE FROM brand_devices WHERE device_id=$1`, devID)
		for _, k := range snapKeys {
			if prev, ok := prevVals[k]; ok {
				_, _ = pool.Exec(ctx, `INSERT INTO app_settings (key, value, updated_at) VALUES ($1,$2,NOW()) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=NOW()`, k, prev)
			} else {
				_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key=$1`, k)
			}
		}
	})

	waitEscalation := func(convID uuid.UUID) (uuid.UUID, string, string, string) {
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			var id uuid.UUID
			var status, reason, gwMsgID string
			if pool.QueryRow(ctx, `
				SELECT id, status, reason_category, COALESCE(gateway_message_id,'')
				FROM ai_escalations WHERE conversation_id=$1 ORDER BY created_at DESC LIMIT 1
			`, convID).Scan(&id, &status, &reason, &gwMsgID) == nil && status == "sent" {
				return id, status, reason, gwMsgID
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for sent ai_escalations row on conv %s", convID)
		return uuid.Nil, "", "", ""
	}

	resetState := func() {
		mu.Lock()
		sent = nil
		llmCalls = 0
		failVideoOnce = false
		mu.Unlock()
		downloadCalls = 0
	}

	// Case A: Exact 6283163624271 video repro — silent to client, video forwarded to Owner WA
	var ownerVideoEscMsgID string
	t.Run("CaseA_VideoSilentEscalationAndOwnerForward", func(t *testing.T) {
		resetState()
		cid, cvid, jid := newChat("Klien Video 4271")
		attID := uuid.New()
		_, _ = pool.Exec(ctx, `
			INSERT INTO chat_attachments (id, brand_id, device_id, conversation_id, customer_id, gateway_message_id, media_type, filename, mime_type, caption, processing_status, received_at)
			VALUES ($1,$2,$3,$4,$5,'UA-VID-1','video','video_contoh.mp4','video/mp4','Bisa buat seperti ini ga min','received',NOW())
		`, attID, brandID, devID, cvid, cid)

		srv.processInboundChatAttachment(ctx, attID, brandID, devID, cvid, cid, jid, "UA-VID-1", "", "video_contoh.mp4", "video/mp4", "video")
		var dKind, pStatus string
		_ = pool.QueryRow(ctx, `SELECT detected_kind, processing_status FROM chat_attachments WHERE id=$1`, attID).Scan(&dKind, &pStatus)
		if dKind != "video" || pStatus != "failed" {
			t.Fatalf("expected video/failed from processInboundChatAttachment, got kind=%q status=%q", dKind, pStatus)
		}
		if downloadCalls != 0 {
			t.Fatalf("expected 0 downloads during video extraction, got %d", downloadCalls)
		}
		mu.Lock()
		if len(sent) != 0 {
			t.Fatalf("expected NO reading ack sent for video, got %+v", sent)
		}
		mu.Unlock()

		batch := debouncedBatch{
			BatchID:          uuid.New(),
			BufferKey:        makeDebounceKey(devID, cvid),
			DeviceID:         devID,
			ConvID:           cvid,
			CombinedBody:     "Bisa buat seperti ini ga min",
			LastGatewayMsgID: "UA-VID-1",
			AttachmentRefs:   []string{"UA-VID-1"},
			Messages:         []debouncedMessage{{GatewayMessageID: "UA-VID-1", Body: "Bisa buat seperti ini ga min", ReceivedAt: time.Now()}},
		}
		if err := srv.processDebouncedInboundBatch(ctx, batch); err != nil {
			t.Fatalf("processDebouncedInboundBatch failed: %v", err)
		}

		var intent, draft, runStatus string
		_ = pool.QueryRow(ctx, `SELECT intent, draft_reply, status FROM ai_runs WHERE conversation_id=$1 ORDER BY created_at DESC LIMIT 1`, cvid).Scan(&intent, &draft, &runStatus)
		if intent != "unreadable_attachment_escalated" || runStatus != "escalated_owner" || draft != "" {
			t.Fatalf("unexpected ai_run: intent=%q status=%q draft=%q", intent, runStatus, draft)
		}
		_, _, escReason, gwID := waitEscalation(cvid)
		if escReason != "unreadable_attachment" || gwID == "" {
			t.Fatalf("unexpected escalation: reason=%q gwID=%q", escReason, gwID)
		}
		ownerVideoEscMsgID = gwID

		mu.Lock()
		snapshot := append([]sentRecord(nil), sent...)
		gotLLM := llmCalls
		mu.Unlock()
		if gotLLM != 0 {
			t.Fatalf("expected 0 LLM calls for silent video handoff, got %d", gotLLM)
		}
		foundOwnerVid := false
		for _, s := range snapshot {
			if s.Phone == jid {
				t.Fatalf("client must NOT receive any reply for unreadable video, got %+v", s)
			}
			if s.Path == "/send/video" && s.Phone == ownerJID && s.HasFile &&
				strings.Contains(s.Caption, "LAMPIRAN PERLU CEK OWNER") &&
				strings.Contains(s.Caption, "Bisa buat seperti ini ga min") &&
				strings.Contains(s.Caption, "/inbox?jid=") {
				foundOwnerVid = true
			}
		}
		if !foundOwnerVid {
			t.Fatalf("expected Owner WA to receive /send/video with escalation caption, got %+v", snapshot)
		}

		// Case C: Follow-up text after video MUST NOT pull failed video or re-escalate
		followAtts := srv.loadAttachmentsForBatch(ctx, brandID, cvid, debouncedBatch{
			Messages: []debouncedMessage{{GatewayMessageID: "UA-TXT-FOLLOW", Body: "Pembayaran gimana untuk file tadi?"}},
		}, "Pembayaran gimana untuk file tadi?")
		for _, a := range followAtts {
			if a.ID == attID {
				t.Fatalf("follow-up text must NOT reload old failed video attachment")
			}
		}
		if fresh := findFreshUnreadableAttachments(debouncedBatch{
			Messages: []debouncedMessage{{GatewayMessageID: "UA-TXT-FOLLOW", Body: "Pembayaran gimana"}},
		}, []chatAttachmentRow{{ID: attID, GatewayMessageID: "UA-VID-1", MediaType: "video", DetectedKind: "video", ProcessingStatus: "failed"}}); len(fresh) != 0 {
			t.Fatalf("expected 0 fresh unreadable attachments for pure text follow-up")
		}

		// Case E: Owner replies to unreadable_attachment escalation with price "bisa kak 120k"
		mu.Lock()
		sent = nil
		mockLLMContent = `{"intent":"owner_reply","draft_reply":"Bisa banget Kak, untuk video seperti contohnya biayanya Rp120.000 ya Kak."}`
		mu.Unlock()
		handled, resMap, _ := srv.tryHandleOwnerEscalationReply(ctx, waHookPayload{
			EventType:        "message",
			GatewayAccount:   devID,
			GatewayMessageID: "OWNER-REP-1",
			WAJID:            ownerJID,
			Phone:            ownerPhone,
			Body:             "bisa kak 120k",
			QuotedGatewayID:  ownerVideoEscMsgID,
		})
		if !handled {
			t.Fatalf("expected Owner reply to unreadable_attachment escalation to be handled, got %+v", resMap)
		}
		var ordTotal, ordDP int64
		if err := pool.QueryRow(ctx, `SELECT net_amount, dp_amount FROM orders WHERE conversation_id=$1 ORDER BY created_at DESC LIMIT 1`, cvid).Scan(&ordTotal, &ordDP); err != nil {
			t.Fatalf("expected staged custom order from Owner price reply: %v", err)
		}
		if ordTotal != 120000 || ordDP < 24000 || ordDP > 36000 {
			t.Fatalf("expected total=120000 and DP in 20-30%% range, got total=%d dp=%d", ordTotal, ordDP)
		}
		var aiMode string
		_ = pool.QueryRow(ctx, `SELECT ai_mode FROM conversations WHERE id=$1`, cvid).Scan(&aiMode)
		if aiMode != "auto" {
			t.Fatalf("expected ai_mode to remain 'auto' after Owner reply, got %q", aiMode)
		}
	})

	// Case A2: Fallback to /send/message if /send/video returns 500
	t.Run("CaseA2_VideoForwardFallbackToText", func(t *testing.T) {
		resetState()
		mu.Lock()
		failVideoOnce = true
		mu.Unlock()
		cid, cvid, jid := newChat("Klien Video Fallback")
		attID := uuid.New()
		_, _ = pool.Exec(ctx, `
			INSERT INTO chat_attachments (id, brand_id, device_id, conversation_id, customer_id, gateway_message_id, media_type, detected_kind, filename, mime_type, caption, processing_status, processing_error, received_at)
			VALUES ($1,$2,$3,$4,$5,'UA-VID-FB','video','video','besar.mp4','video/mp4','Cek video ini','failed','File video tidak dapat dibaca oleh AI',NOW())
		`, attID, brandID, devID, cvid, cid)

		batch := debouncedBatch{
			BatchID:          uuid.New(),
			BufferKey:        makeDebounceKey(devID, cvid),
			DeviceID:         devID,
			ConvID:           cvid,
			CombinedBody:     "Cek video ini",
			LastGatewayMsgID: "UA-VID-FB",
			AttachmentRefs:   []string{"UA-VID-FB"},
			Messages:         []debouncedMessage{{GatewayMessageID: "UA-VID-FB", Body: "Cek video ini", ReceivedAt: time.Now()}},
		}
		if err := srv.processDebouncedInboundBatch(ctx, batch); err != nil {
			t.Fatalf("processDebouncedInboundBatch failed: %v", err)
		}
		waitEscalation(cvid)
		mu.Lock()
		snapshot := append([]sentRecord(nil), sent...)
		mu.Unlock()
		foundFallbackText := false
		for _, s := range snapshot {
			if s.Phone == jid {
				t.Fatalf("client must stay silent on fallback escalation")
			}
			if s.Path == "/send/message" && s.Phone == ownerJID && strings.Contains(s.Text, "LAMPIRAN PERLU CEK OWNER") {
				foundFallbackText = true
			}
		}
		if !foundFallbackText {
			t.Fatalf("expected fallback text alert to Owner when /send/video failed, got %+v", snapshot)
		}
	})

	// Case B: Audio/VN forwards via /send/audio + /send/message text card; ZIP forwards via /send/file
	t.Run("CaseB_AudioAndUnsupportedEscalation", func(t *testing.T) {
		resetState()
		cid, cvid, jid := newChat("Klien Voice Note")
		attID := uuid.New()
		_, _ = pool.Exec(ctx, `
			INSERT INTO chat_attachments (id, brand_id, device_id, conversation_id, customer_id, gateway_message_id, media_type, filename, mime_type, processing_status, received_at)
			VALUES ($1,$2,$3,$4,$5,'UA-AUD-1','ptt','vn.ogg','audio/ogg','received',NOW())
		`, attID, brandID, devID, cvid, cid)
		srv.processInboundChatAttachment(ctx, attID, brandID, devID, cvid, cid, jid, "UA-AUD-1", "", "vn.ogg", "audio/ogg", "ptt")

		batch := debouncedBatch{
			BatchID:          uuid.New(),
			BufferKey:        makeDebounceKey(devID, cvid),
			DeviceID:         devID,
			ConvID:           cvid,
			CombinedBody:     "",
			LastGatewayMsgID: "UA-AUD-1",
			AttachmentRefs:   []string{"UA-AUD-1"},
			Messages:         []debouncedMessage{{GatewayMessageID: "UA-AUD-1", Body: "", ReceivedAt: time.Now()}},
		}
		if err := srv.processDebouncedInboundBatch(ctx, batch); err != nil {
			t.Fatalf("processDebouncedInboundBatch audio failed: %v", err)
		}
		waitEscalation(cvid)
		mu.Lock()
		snapshot := append([]sentRecord(nil), sent...)
		mu.Unlock()
		hasAudio, hasCard := false, false
		for _, s := range snapshot {
			if s.Path == "/send/audio" && s.Phone == ownerJID && s.HasFile {
				hasAudio = true
			}
			if s.Path == "/send/message" && s.Phone == ownerJID && strings.Contains(s.Text, "LAMPIRAN PERLU CEK OWNER") {
				hasCard = true
			}
		}
		if !hasAudio || !hasCard {
			t.Fatalf("expected /send/audio + /send/message card to Owner, got %+v", snapshot)
		}

		// Unsupported ZIP
		resetState()
		cid2, cvid2, _ := newChat("Klien ZIP")
		zipID := uuid.New()
		_, _ = pool.Exec(ctx, `
			INSERT INTO chat_attachments (id, brand_id, device_id, conversation_id, customer_id, gateway_message_id, media_type, detected_kind, filename, mime_type, processing_status, processing_error, received_at)
			VALUES ($1,$2,$3,$4,$5,'UA-ZIP-1','document','zip','bahan.zip','application/zip','failed','Format file (zip) belum didukung',NOW())
		`, zipID, brandID, devID, cvid2, cid2)
		if err := srv.processDebouncedInboundBatch(ctx, debouncedBatch{
			BatchID:          uuid.New(),
			BufferKey:        makeDebounceKey(devID, cvid2),
			DeviceID:         devID,
			ConvID:           cvid2,
			CombinedBody:     "ini bahannya kak",
			LastGatewayMsgID: "UA-ZIP-1",
			AttachmentRefs:   []string{"UA-ZIP-1"},
			Messages:         []debouncedMessage{{GatewayMessageID: "UA-ZIP-1", Body: "ini bahannya kak", ReceivedAt: time.Now()}},
		}); err != nil {
			t.Fatalf("processDebouncedInboundBatch zip failed: %v", err)
		}
		waitEscalation(cvid2)
		mu.Lock()
		zipSnap := append([]sentRecord(nil), sent...)
		mu.Unlock()
		hasZip := false
		for _, s := range zipSnap {
			if s.Path == "/send/file" && s.Phone == ownerJID && s.HasFile && strings.Contains(s.Caption, "bahan.zip") {
				hasZip = true
			}
		}
		if !hasZip {
			t.Fatalf("expected /send/file to Owner for zip, got %+v", zipSnap)
		}
	})
}
