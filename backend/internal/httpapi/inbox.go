package httpapi

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/gateway"
	"github.com/projekgowa/app/internal/ws"
)

func verifyHMACSHA256(secret string, body []byte, sigHeader string) bool {
	if secret == "" {
		return false
	}
	sig := strings.TrimSpace(sigHeader)
	sig = strings.TrimPrefix(sig, "sha256=")
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(strings.ToLower(expected)), []byte(strings.ToLower(sig)))
}

func computeHMACSHA256(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

type waHookPayload struct {
	EventType            string `json:"event_type"` // message | ack
	GatewayAccount       string `json:"gateway_account"`
	GatewayMessageID     string `json:"gateway_message_id"`
	WAJID                string `json:"wa_jid"`
	Phone                string `json:"phone"`
	SenderName           string `json:"sender_name"`
	FromMe               bool   `json:"from_me"`
	ContentType          string `json:"content_type"`
	Body                 string `json:"body"`
	QuotedGatewayID      string `json:"quoted_gateway_id"`
	DeliveryStatus       string `json:"delivery_status"` // sent | delivered | read | failed
	Source               string `json:"source"`          // instagram | referral | whatsapp
	AttachmentFilename   string `json:"attachment_filename,omitempty"`
	AttachmentMimeType   string `json:"attachment_mime_type,omitempty"`
	AttachmentSizeBytes  int64  `json:"attachment_size_bytes,omitempty"`
	AttachmentBodyBase64 string `json:"attachment_body_base64,omitempty"`
	AttachmentStorageKey string `json:"attachment_storage_key,omitempty"`
}

func (s *Server) handleWhatsAppWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "read_error"})
		return
	}
	sig := r.Header.Get("X-Hub-Signature-256")
	simBypass := s.cfg.SimulationMode && r.Header.Get("X-Simulator-Internal") == "true"
	if !simBypass && s.cfg.GowaWebhookSec != "" {
		if !verifyHMACSHA256(s.cfg.GowaWebhookSec, body, sig) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid_signature"})
			return
		}
	}

	// Detect GOWA v10.9.0 native webhook envelope ({event, device_id, payload}) vs simulator flat payload
	var probe struct {
		Event    string          `json:"event"`
		DeviceID string          `json:"device_id"`
		Payload  json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(body, &probe) == nil && probe.Event != "" && len(probe.Payload) > 0 {
		res, status := s.processNativeGowaWebhook(r.Context(), probe.Event, probe.DeviceID, probe.Payload)
		writeJSON(w, status, res)
		return
	}

	var p waHookPayload
	if err := json.Unmarshal(body, &p); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_payload"})
		return
	}
	res, status, err := s.processWhatsAppEvent(r.Context(), p)
	if err != nil {
		writeJSON(w, status, map[string]any{"error": "process_failed", "message": err.Error()})
		return
	}
	writeJSON(w, status, res)
}

func (s *Server) processNativeGowaWebhook(ctx context.Context, event, deviceID string, rawPayload json.RawMessage) (map[string]any, int) {
	if deviceID == "" {
		deviceID = s.cfg.GowaDeviceID
	}
	switch {
	case strings.HasPrefix(event, "device."):
		s.hub.BroadcastToRoles(ws.Event{Type: "gateway.status", Payload: s.gw.Status(ctx)}, "owner")
		s.hub.BroadcastToRoles(ws.Event{Type: "gowa.device", Payload: map[string]any{"event": event, "device_id": deviceID}}, "owner")
		return map[string]any{"status": "device_event_broadcast", "event": event}, http.StatusOK

	case event == "message":
		var mp struct {
			ID                string `json:"id"`
			ChatID            string `json:"chat_id"`
			From              string `json:"from"`
			SenderDisplayName string `json:"sender_display_name"`
			FromName          string `json:"from_name"`
			IsFromMe          bool   `json:"is_from_me"`
			Body              string `json:"body"`
			Message           string `json:"message"`
			Text              string `json:"text"`
			Caption           string `json:"caption"`
			RepliedToID       string `json:"replied_to_id"`
			QuotedMessageID   string `json:"quoted_message_id"`
			ContextInfo       struct {
				StanzaID string `json:"stanza_id"`
			} `json:"context_info"`
			MediaType string `json:"media_type"`
			Filename  string `json:"filename"`
			MimeType  string `json:"mime_type"`
			FileSize  int64  `json:"file_size"`
		}
		if err := json.Unmarshal(rawPayload, &mp); err != nil || mp.ID == "" {
			return map[string]any{"status": "ignored"}, http.StatusOK
		}
		// Parse both flat fields AND GOWA v10.9.0 nested media objects (document/image/video/audio/sticker).
		mType, mFilename, mMime, mCaption, mPath, mSize, hasMedia := extractGowaWebhookMedia(rawPayload)
		if mp.MediaType != "" {
			mType = strings.ToLower(strings.TrimSpace(mp.MediaType))
			hasMedia = true
		}
		if mp.Filename != "" && mFilename == "" {
			mFilename = strings.TrimSpace(mp.Filename)
		}
		if mp.MimeType != "" && mMime == "" {
			mMime = strings.TrimSpace(mp.MimeType)
		}
		if mp.FileSize > 0 && mSize == 0 {
			mSize = mp.FileSize
		}

		msgBody := mp.Body
		if strings.TrimSpace(msgBody) == "" {
			if strings.TrimSpace(mp.Message) != "" {
				msgBody = mp.Message
			} else if strings.TrimSpace(mp.Text) != "" {
				msgBody = mp.Text
			} else if strings.TrimSpace(mp.Caption) != "" {
				msgBody = mp.Caption
			} else if strings.TrimSpace(mCaption) != "" {
				msgBody = mCaption
			}
		}
		quotedID := strings.TrimSpace(mp.RepliedToID)
		if quotedID == "" {
			quotedID = strings.TrimSpace(mp.QuotedMessageID)
		}
		if quotedID == "" {
			quotedID = strings.TrimSpace(mp.ContextInfo.StanzaID)
		}
		contentType := "text"
		if hasMedia && mType != "" {
			contentType = mType
		}
		chatJID := mp.ChatID
		if chatJID == "" {
			chatJID = mp.From
		}
		// Self-healing fallback: when an inbound webhook arrives with empty body and no detected media,
		// log payload keys (no PII) and check GOWA's message store for captionless document/image metadata.
		if !mp.IsFromMe && strings.TrimSpace(msgBody) == "" && !hasMedia && mp.ID != "" && chatJID != "" && chatJID != "status@broadcast" && !strings.HasSuffix(chatJID, "@g.us") {
			slog.Warn("gowa.webhook_empty_inbound_probe", "device_id", deviceID, "message_id", mp.ID, "keys", webhookPayloadTopKeys(rawPayload))
			if live, ok := s.liveGOWA(); ok {
				if recType, recFile, recSize, recOK := s.recoverInboundMediaFromGowa(ctx, live, deviceID, chatJID, mp.ID); recOK {
					mType = recType
					if recFile != "" {
						mFilename = recFile
					}
					if recSize > 0 {
						mSize = recSize
					}
					hasMedia = true
					contentType = mType
					slog.Info("gowa.webhook_media_recovered", "device_id", deviceID, "message_id", mp.ID, "media_type", mType, "filename", mFilename)
				}
			}
		}
		senderName := mp.SenderDisplayName
		if senderName == "" {
			senderName = mp.FromName
		}
		if senderName == "" {
			senderName = strings.Split(chatJID, "@")[0]
		}
		// Never store status@broadcast into business inbox
		if chatJID == "status@broadcast" {
			return map[string]any{"status": "status_ignored"}, http.StatusOK
		}
		// Store DM/group event (default ai_mode='manual' in live mode unless session Auto-AI is ON!)
		res, _, _ := s.processWhatsAppEvent(ctx, waHookPayload{
			EventType:           "message",
			GatewayAccount:      deviceID,
			GatewayMessageID:    mp.ID,
			WAJID:               chatJID,
			Phone:               strings.Split(chatJID, "@")[0],
			SenderName:          senderName,
			FromMe:              mp.IsFromMe,
			ContentType:         contentType,
			Body:                msgBody,
			QuotedGatewayID:     quotedID,
			Source:              "whatsapp",
			AttachmentFilename:  mFilename,
			AttachmentMimeType:  mMime,
			AttachmentSizeBytes: mSize,
		})
		upsertChatLastMessage(ctx, s.pool, chatLastMsgRow{
			DeviceID:    deviceID,
			ChatJID:     chatJID,
			MessageID:   mp.ID,
			SenderName:  senderName,
			IsFromMe:    mp.IsFromMe,
			MediaType:   mType,
			Filename:    mFilename,
			Content:     msgBody,
			MessageTime: time.Now(),
		})
		if !mp.IsFromMe && res != nil && res["status"] == "stored" {
			go s.autoUnarchiveChatIfArchived(context.Background(), deviceID, chatJID)
		}
		s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
			"event": event, "device_id": deviceID, "chat_jid": chatJID, "message_id": mp.ID,
		}}, "owner")
		if mp.IsFromMe && contentType == "text" && res != nil && res["status"] == "stored" {
			if qAmt, qLabel, qOK := parseMobilePayTrigger(msgBody); qOK {
				go func(dev, jid, mid, repID string, amt int64, lbl string) {
					qctx, qcancel := context.WithTimeout(context.Background(), 20*time.Second)
					defer qcancel()
					s.handleMobileQRISTrigger(qctx, dev, jid, mid, repID, amt, lbl)
				}(deviceID, chatJID, mp.ID, quotedID, qAmt, qLabel)
			}
		}
		isSticker := strings.EqualFold(strings.TrimSpace(contentType), "sticker") || strings.EqualFold(strings.TrimSpace(mType), "sticker")
		if !mp.IsFromMe && !strings.HasSuffix(chatJID, "@g.us") && !isSticker && res != nil && res["status"] == "stored" {
			if cid, ok := res["conversation_id"].(uuid.UUID); ok {
				attRef := ""
				if hasMedia {
					attRef = strings.TrimSpace(mFilename)
					if attRef == "" {
						attRef = contentType
					}
					var custID uuid.UUID
					convBrandID, _ := s.resolveBrandForDevice(ctx, deviceID)
					if qerr := s.pool.QueryRow(ctx, `SELECT customer_id, brand_id FROM conversations WHERE id=$1`, cid).Scan(&custID, &convBrandID); qerr == nil {
						var msgPtr *uuid.UUID
						if mid, ok2 := res["message_id"].(uuid.UUID); ok2 && mid != uuid.Nil {
							m := mid
							msgPtr = &m
						}
						attID := uuid.New()
						tag, aerr := s.pool.Exec(ctx, `
							INSERT INTO chat_attachments
								(id, brand_id, device_id, conversation_id, customer_id, message_id, gateway_message_id, quoted_gateway_id,
								 media_type, filename, mime_type, size_bytes, source_path, caption, processing_status, received_at)
							VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,'received',NOW())
							ON CONFLICT (device_id, gateway_message_id) DO NOTHING
						`, attID, convBrandID, deviceID, cid, custID, msgPtr, mp.ID, quotedID,
							contentType, mFilename, mMime, mSize, mPath, msgBody)
						if aerr == nil && tag.RowsAffected() > 0 {
							// Asynchronous download & local extraction — intentionally does NOT reset Smart Debounce timer.
							go s.processInboundChatAttachment(context.Background(), attID, convBrandID, deviceID, cid, custID, chatJID, mp.ID, mPath, mFilename, mMime, contentType)
						}
					}
				}
				if strings.TrimSpace(msgBody) != "" || attRef != "" {
					s.enqueueInboundDebounceWithMeta(ctx, cid, deviceID, chatJID, mp.ID, msgBody, quotedID, attRef)
				}
			}
		}
		return map[string]any{"status": "native_message_processed", "event": event}, http.StatusOK

	case event == "message.reaction":
		var rp struct {
			ChatID            string `json:"chat_id"`
			From              string `json:"from"`
			ReactedMessageID  string `json:"reacted_message_id"`
			TargetMessageID   string `json:"target_message_id"`
			MessageID         string `json:"message_id"`
			ID                string `json:"id"`
			Reaction          string `json:"reaction"`
			Emoji             string `json:"emoji"`
			SenderID          string `json:"sender_id"`
			SenderJID         string `json:"sender_jid"`
			SenderDisplayName string `json:"sender_display_name"`
			FromName          string `json:"from_name"`
			IsFromMe          bool   `json:"is_from_me"`
			TargetPreview     string `json:"target_preview"`
		}
		if err := json.Unmarshal(rawPayload, &rp); err != nil {
			return map[string]any{"status": "ignored"}, http.StatusOK
		}
		chatJID := rp.ChatID
		if chatJID == "" {
			chatJID = rp.From
		}
		if chatJID == "status@broadcast" {
			return map[string]any{"status": "status_ignored"}, http.StatusOK
		}
		targetMsgID := rp.ReactedMessageID
		if targetMsgID == "" {
			targetMsgID = rp.TargetMessageID
		}
		if targetMsgID == "" {
			targetMsgID = rp.MessageID
		}
		if targetMsgID == "" {
			targetMsgID = rp.ID
		}
		emoji := rp.Reaction
		if emoji == "" {
			emoji = rp.Emoji
		}
		senderJID := rp.SenderID
		if senderJID == "" {
			senderJID = rp.SenderJID
		}
		if senderJID == "" {
			senderJID = rp.From
		}
		if rp.IsFromMe {
			senderJID = "me"
		}
		senderName := rp.SenderDisplayName
		if senderName == "" {
			senderName = rp.FromName
		}
		if rp.IsFromMe {
			senderName = "Anda"
		} else if senderName == "" && chatJID != "" {
			senderName = strings.Split(chatJID, "@")[0]
		}
		targetPreview := rp.TargetPreview
		if targetPreview == "" && chatJID != "" {
			var mt, fn, cnt string
			if s.pool.QueryRow(ctx, `
				SELECT media_type, filename, content FROM chat_last_messages
				WHERE device_id = $1 AND chat_jid = $2 AND message_id = $3
			`, deviceID, chatJID, targetMsgID).Scan(&mt, &fn, &cnt) == nil {
				targetPreview = formatReactionTargetLabel(mt, fn, cnt)
			}
		}
		if targetMsgID != "" && senderJID != "" {
			_ = upsertChatReaction(ctx, s.pool, deviceID, chatJID, targetMsgID, senderJID, senderName, rp.IsFromMe, emoji, targetPreview, time.Now())
		}
		s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
			"event": event, "device_id": deviceID, "chat_jid": chatJID, "message_id": targetMsgID, "emoji": emoji,
		}}, "owner")
		return map[string]any{"status": "native_reaction_processed", "event": event}, http.StatusOK

	case event == "message.ack":
		var ap struct {
			IDs     []string `json:"ids"`
			Receipt string   `json:"receipt_type"`
		}
		_ = json.Unmarshal(rawPayload, &ap)
		for _, mid := range ap.IDs {
			_, _, _ = s.processWhatsAppEvent(ctx, waHookPayload{
				EventType: "ack", GatewayAccount: deviceID, GatewayMessageID: mid, DeliveryStatus: ap.Receipt,
			})
		}
		s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{"event": event, "device_id": deviceID}}, "owner")
		return map[string]any{"status": "ack_processed"}, http.StatusOK

	default:
		var anyMap map[string]any
		_ = json.Unmarshal(rawPayload, &anyMap)
		s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
			"event": event, "device_id": deviceID, "chat_jid": anyMap["chat_id"],
		}}, "owner")
		return map[string]any{"status": "event_forwarded", "event": event}, http.StatusOK
	}
}

// extractGowaWebhookMedia parses GOWA v10.9.0 nested media objects (document, image, video, audio, sticker).
var gowaMediaPrefixRe = regexp.MustCompile(`^\d+-[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}-`)

func webhookPayloadTopKeys(rawPayload json.RawMessage) []string {
	var m map[string]any
	if json.Unmarshal(rawPayload, &m) != nil {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func inferMediaTypeFromHints(mediaType, mimeType, filename, mediaPath string) string {
	mt := strings.ToLower(strings.TrimSpace(mediaType))
	switch mt {
	case "image", "document", "video", "audio", "sticker":
		return mt
	case "file":
		return "document"
	}
	mm := strings.ToLower(strings.TrimSpace(mimeType))
	switch {
	case strings.HasPrefix(mm, "image/"):
		return "image"
	case strings.HasPrefix(mm, "video/"):
		return "video"
	case strings.HasPrefix(mm, "audio/"):
		return "audio"
	}
	extSource := filename
	if extSource == "" {
		extSource = mediaPath
	}
	ext := strings.ToLower(path.Ext(strings.SplitN(strings.ReplaceAll(extSource, `\`, "/"), "?", 2)[0]))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".jfif":
		return "image"
	case ".mp4", ".mov", ".mkv", ".avi", ".webm":
		return "video"
	case ".mp3", ".ogg", ".opus", ".wav", ".m4a":
		return "audio"
	}
	return "document"
}

func filenameFromMediaPath(mediaPath string) string {
	if mediaPath == "" {
		return ""
	}
	cleanPath := strings.SplitN(strings.ReplaceAll(mediaPath, `\`, "/"), "?", 2)[0]
	base := path.Base(cleanPath)
	if base != "" && base != "." && base != "/" {
		return gowaMediaPrefixRe.ReplaceAllString(base, "")
	}
	return ""
}

func (s *Server) recoverInboundMediaFromGowa(ctx context.Context, live *gateway.LiveGOWAGateway, deviceID, chatJID, msgID string) (mediaType, filename string, fileSize int64, found bool) {
	lctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	endpoint := fmt.Sprintf("/chat/%s/messages?limit=5", url.PathEscape(chatJID))
	code, raw, err := live.ProxyJSON(lctx, http.MethodGet, endpoint, deviceID, nil)
	if err != nil || code < 200 || code >= 300 {
		return "", "", 0, false
	}
	var parsed struct {
		Results struct {
			Data []struct {
				ID         string `json:"id"`
				MediaType  string `json:"media_type"`
				Filename   string `json:"filename"`
				FileLength int64  `json:"file_length"`
			} `json:"data"`
		} `json:"results"`
	}
	if json.Unmarshal(raw, &parsed) != nil {
		return "", "", 0, false
	}
	for _, it := range parsed.Results.Data {
		if it.ID != msgID {
			continue
		}
		if strings.TrimSpace(it.MediaType) == "" && strings.TrimSpace(it.Filename) == "" {
			return "", "", 0, false
		}
		mt := inferMediaTypeFromHints(it.MediaType, "", it.Filename, "")
		return mt, strings.TrimSpace(it.Filename), it.FileLength, true
	}
	return "", "", 0, false
}

func extractGowaWebhookMedia(rawPayload json.RawMessage) (mediaType, filename, mimeType, caption, mediaPath string, fileSize int64, hasMedia bool) {
	var m map[string]any
	if json.Unmarshal(rawPayload, &m) != nil {
		return "", "", "", "", "", 0, false
	}
	strOf := func(obj map[string]any, keys ...string) string {
		for _, k := range keys {
			if v, ok := obj[k].(string); ok && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
		return ""
	}
	intOf := func(obj map[string]any, keys ...string) int64 {
		for _, k := range keys {
			switch v := obj[k].(type) {
			case float64:
				if v > 0 {
					return int64(v)
				}
			case int64:
				if v > 0 {
					return v
				}
			}
		}
		return 0
	}
	for _, key := range []string{"document", "image", "video", "audio", "sticker", "file"} {
		rawObj, exists := m[key]
		if !exists || rawObj == nil {
			continue
		}
		normKey := key
		if normKey == "file" {
			normKey = "document"
		}
		// Shape 1: plain string value (e.g. GOWA captionless webhook: "document": "statics/media/...pdf").
		if sVal, ok := rawObj.(string); ok {
			sVal = strings.TrimSpace(sVal)
			if sVal == "" {
				continue
			}
			mediaType = normKey
			mediaPath = sVal
			if strings.HasPrefix(mediaPath, "statics/") {
				mediaPath = "/" + mediaPath
			}
			filename = strOf(m, "filename", "file_name")
			if filename == "" {
				filename = filenameFromMediaPath(mediaPath)
			}
			mimeType = strOf(m, "mime_type", "mimetype")
			caption = strOf(m, "caption")
			fileSize = intOf(m, "file_size", "size", "file_length")
			hasMedia = true
			return
		}
		// Shape 2: nested object (e.g. "document": {"media_path": "...", "filename": "...", "caption": "..."}).
		obj, ok := rawObj.(map[string]any)
		if !ok {
			continue
		}
		mediaType = normKey
		filename = strOf(obj, "filename", "file_name", "title", "name")
		mimeType = strOf(obj, "mime_type", "mimetype")
		caption = strOf(obj, "caption")
		mediaPath = strOf(obj, "media_path", "file_path", "url", "path")
		if strings.HasPrefix(mediaPath, "statics/") {
			mediaPath = "/" + mediaPath
		}
		if filename == "" && mediaPath != "" {
			filename = filenameFromMediaPath(mediaPath)
		}
		fileSize = intOf(obj, "file_size", "size", "file_length")
		hasMedia = true
		return
	}
	// Shape 3: top-level flat fields ("media_path", "file_path", "media_type", "filename", "file_length").
	flatType := strOf(m, "media_type")
	flatPath := strOf(m, "media_path", "file_path")
	flatName := strOf(m, "filename", "file_name")
	flatMIME := strOf(m, "mime_type", "mimetype")
	flatSize := intOf(m, "file_size", "size", "file_length")
	if flatType != "" || flatPath != "" || flatName != "" {
		if strings.HasPrefix(flatPath, "statics/") {
			flatPath = "/" + flatPath
		}
		if flatName == "" {
			flatName = filenameFromMediaPath(flatPath)
		}
		return inferMediaTypeFromHints(flatType, flatMIME, flatName, flatPath), flatName, flatMIME, strOf(m, "caption"), flatPath, flatSize, true
	}
	return "", "", "", "", "", 0, false
}

func (s *Server) processWhatsAppEvent(ctx context.Context, p waHookPayload) (map[string]any, int, error) {
	if p.GatewayAccount == "" {
		p.GatewayAccount = s.cfg.GowaDeviceID
	}
	if p.EventType == "" {
		p.EventType = "message"
	}
	if p.ContentType == "" {
		p.ContentType = "text"
	}
	if p.GatewayMessageID == "" {
		return nil, http.StatusBadRequest, fmt.Errorf("gateway_message_id wajib diisi")
	}

	// Receipt / ACK event updates delivery_status without creating duplicate messages or triggering takeover
	if p.EventType == "ack" {
		st := p.DeliveryStatus
		if st == "" {
			st = "delivered"
		}
		_, err := s.pool.Exec(ctx, `
			UPDATE messages SET delivery_status = $3
			WHERE gateway_account = $1 AND gateway_message_id = $2
		`, p.GatewayAccount, p.GatewayMessageID, st)
		if err != nil {
			return nil, http.StatusInternalServerError, err
		}
		s.hub.BroadcastToRoles(ws.Event{Type: "inbox.ack", Payload: map[string]any{"gateway_message_id": p.GatewayMessageID, "status": st}}, "owner")
		return map[string]any{"status": "ack_updated", "gateway_message_id": p.GatewayMessageID}, http.StatusOK, nil
	}

	if p.WAJID == "" {
		return nil, http.StatusBadRequest, fmt.Errorf("wa_jid wajib diisi")
	}

	if !p.FromMe {
		if ownerPhone := normalizeOwnerWAPhone(s.loadGlobalSettings(ctx).OwnerWANumber); ownerPhone != "" {
			senderDigits := normalizeOwnerWAPhone(p.Phone)
			if senderDigits == "" && p.WAJID != "" {
				senderDigits = normalizeOwnerWAPhone(strings.Split(p.WAJID, "@")[0])
			}
			if senderDigits == ownerPhone {
				if qid := strings.TrimSpace(p.QuotedGatewayID); qid != "" {
					s.markOwnerCallReminderAnsweredByQuote(ctx, ownerPhone, qid)
				}
				s.markOwnerHoldAlertsAnswered(ctx, ownerPhone)
			}
		}
	}

	// Silent unknown-info escalation: Intercept registered Owner WhatsApp direct Reply to an ai_escalations alert.
	if handled, escRes, escStatus := s.tryHandleOwnerEscalationReply(ctx, p); handled {
		return escRes, escStatus, nil
	}
	// Revision approval: Intercept registered Owner WhatsApp direct Reply "ACC" / "TOLAK" / "TOLAK-<alasan>"
	// BEFORE DP verification, because DP verification intentionally swallows unmatched standalone "ACC" replies.
	if handled, revRes, revStatus := s.tryHandleOwnerRevisionVerificationReply(ctx, p); handled {
		return revRes, revStatus, nil
	}
	// Stage 1 §6: Intercept registered Owner WhatsApp direct Reply "ACC" before creating any customer chat.
	if handled, accRes, accStatus := s.tryHandleOwnerDPVerificationReply(ctx, p); handled {
		return accRes, accStatus, nil
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	defer tx.Rollback(ctx)

	// Deduplication check: if gateway_message_id already exists, return cleanly without takeover!
	var existingID uuid.UUID
	var existingOrigin string
	err = tx.QueryRow(ctx, `
		SELECT id, origin FROM messages
		WHERE gateway_account = $1 AND gateway_message_id = $2
		LIMIT 1
	`, p.GatewayAccount, p.GatewayMessageID).Scan(&existingID, &existingOrigin)
	if err == nil {
		// Echo of our own sent message -> optionally update status, NEVER treat as phone takeover
		if p.FromMe && p.DeliveryStatus != "" {
			_, _ = tx.Exec(ctx, `UPDATE messages SET delivery_status = $2 WHERE id = $1`, existingID, p.DeliveryStatus)
		}
		_ = tx.Commit(ctx)
		return map[string]any{
			"status":     "duplicate_ignored",
			"message_id": existingID,
			"origin":     existingOrigin,
			"takeover":   false,
		}, http.StatusOK, nil
	}

	// Upsert customer
	phone := p.Phone
	if phone == "" {
		phone = strings.TrimSuffix(p.WAJID, "@s.whatsapp.net")
	}
	senderName := strings.TrimSpace(p.SenderName)
	if senderName == "" {
		senderName = phone
	}
	source := p.Source
	if source == "" {
		source = "whatsapp"
	}

	var customerID uuid.UUID
	convBrandID, _ := s.resolveBrandForDevice(ctx, p.GatewayAccount)
	err = tx.QueryRow(ctx, `SELECT id FROM customers WHERE brand_id = $1 AND wa_jid = $2 LIMIT 1`, convBrandID, p.WAJID).Scan(&customerID)
	if err != nil {
		customerID = uuid.New()
		_, err = tx.Exec(ctx, `
			INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed, latest_source)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
		`, customerID, convBrandID, p.WAJID, phone, senderName, strings.ToLower(strings.Split(senderName, " ")[0]), source)
		if err != nil {
			return nil, http.StatusInternalServerError, err
		}
	}

	// Upsert conversation (safe default: 'manual' in LIVE mode unless session Auto-AI is ON; groups ALWAYS 'manual')
	isGroup := strings.HasSuffix(strings.ToLower(strings.TrimSpace(p.WAJID)), "@g.us")
	defaultAIMode := "copilot"
	if isGroup {
		defaultAIMode = "manual"
	} else if s.cfg.GowaMode == "live" {
		if p.GatewayAccount != "" && s.isSessionAutoAIEnabled(ctx, p.GatewayAccount) {
			defaultAIMode = "auto"
		} else {
			defaultAIMode = "manual"
		}
	}
	var convID uuid.UUID
	var curAIMode string
	err = tx.QueryRow(ctx, `SELECT id, ai_mode FROM conversations WHERE customer_id = $1 FOR UPDATE`, customerID).Scan(&convID, &curAIMode)
	if err != nil {
		convID = uuid.New()
		curAIMode = defaultAIMode
		_, err = tx.Exec(ctx, `
			INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode, unread_count, chat_version)
			VALUES ($1, $2, $3, $4, $5, 0, 1)
		`, convID, convBrandID, p.GatewayAccount, customerID, defaultAIMode)
		if err != nil {
			return nil, http.StatusInternalServerError, err
		}
	} else {
		if isGroup && curAIMode != "manual" {
			curAIMode = "manual"
			_, _ = tx.Exec(ctx, `UPDATE conversations SET ai_mode = 'manual', gateway_device_id = CASE WHEN $2 <> '' THEN $2 ELSE gateway_device_id END WHERE id = $1`, convID, p.GatewayAccount)
		} else {
			_, _ = tx.Exec(ctx, `UPDATE conversations SET gateway_device_id = CASE WHEN $2 <> '' THEN $2 ELSE gateway_device_id END WHERE id = $1`, convID, p.GatewayAccount)
		}
	}

	// Lookup quoted message if any
	var quotedID *uuid.UUID
	if p.QuotedGatewayID != "" {
		var qid uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT id FROM messages WHERE gateway_account=$1 AND gateway_message_id=$2 LIMIT 1`, p.GatewayAccount, p.QuotedGatewayID).Scan(&qid); err == nil {
			quotedID = &qid
		}
	}

	direction := "inbound"
	origin := "customer"
	deliveryStatus := "delivered"
	unreadDelta := 1
	takeover := false

	if p.FromMe {
		// New outbound message not matching our own stored gateway_message_id => manual reply from Owner's phone!
		direction = "outbound"
		origin = "owner_phone"
		deliveryStatus = "sent"
		unreadDelta = 0
		takeover = true
	}

	msgID := uuid.New()
	now := time.Now().UTC()
	_, err = tx.Exec(ctx, `
		INSERT INTO messages (id, conversation_id, gateway_account, gateway_message_id, direction, origin, content_type, body, quoted_message_id, delivery_status, sent_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
	`, msgID, convID, p.GatewayAccount, p.GatewayMessageID, direction, origin, p.ContentType, p.Body, quotedID, deliveryStatus, now)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}

	preview := p.Body
	if len(preview) > 120 {
		preview = preview[:120] + "…"
	}
	cancelledDrafts := 0
	if takeover {
		// U10: owner phone reply switches conversation to manual and cancels pending AI drafts
		_, _ = tx.Exec(ctx, `
			UPDATE conversations
			SET ai_mode = 'manual',
			    last_message_at = $2,
			    last_message_preview = $3,
			    chat_version = chat_version + 1,
			    updated_at = NOW()
			WHERE id = $1
		`, convID, now, preview)
		tag, _ := tx.Exec(ctx, `
			UPDATE ai_runs SET status = 'cancelled', error_message = 'Dibatalkan otomatis karena owner membalas dari HP'
			WHERE conversation_id = $1 AND status = 'drafted'
		`, convID)
		cancelledDrafts = int(tag.RowsAffected())
	} else {
		_, _ = tx.Exec(ctx, `
			UPDATE conversations
			SET unread_count = unread_count + $2,
			    last_message_at = $3,
			    last_message_preview = $4,
			    chat_version = chat_version + 1,
			    updated_at = NOW()
			WHERE id = $1
		`, convID, unreadDelta, now, preview)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, http.StatusInternalServerError, err
	}

	evt := map[string]any{
		"conversation_id":  convID,
		"message_id":       msgID,
		"origin":           origin,
		"direction":        direction,
		"body":             p.Body,
		"takeover":         takeover,
		"cancelled_drafts": cancelledDrafts,
	}
	s.hub.BroadcastToRoles(ws.Event{Type: "inbox.message", Payload: evt}, "owner")

	return map[string]any{
		"status":           "stored",
		"conversation_id":  convID,
		"message_id":       msgID,
		"origin":           origin,
		"takeover":         takeover,
		"cancelled_drafts": cancelledDrafts,
	}, http.StatusOK, nil
}

func (s *Server) handleListConversations(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	brandFilter, allowed, st, msg := s.resolveBrandFilter(r.Context(), r, p)
	if st != 0 {
		writeJSON(w, st, map[string]any{"error": "forbidden", "message": msg})
		return
	}
	var allowedCS []uuid.UUID
	if p.Role == "worker" {
		_, _, allowedCS = s.loadUserAssignedBrands(r.Context(), p.UserID)
		if brandFilter != nil && !s.userHasBrandAccess(r.Context(), p, *brandFilter, true) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "cs_forbidden", "message": "Anda tidak memiliki akses CS untuk brand ini"})
			return
		}
		if len(allowedCS) == 0 {
			writeJSON(w, http.StatusOK, map[string]any{"items": []any{}})
			return
		}
		_ = allowed
	}
	q := strings.TrimSpace(strings.ToLower(r.URL.Query().Get("q")))
	filter := strings.TrimSpace(strings.ToLower(r.URL.Query().Get("filter")))

	args := []any{q}
	sql := `
		SELECT cv.id, cv.brand_id, b.name, b.color_token, cv.gateway_device_id,
		       cv.customer_id, c.name, c.phone, c.wa_jid, c.avatar_seed, c.latest_source,
		       cv.ai_mode, cv.is_muted, cv.unread_count, cv.last_message_at, cv.last_message_preview,
		       cv.active_order_id, cv.chat_version,
		       (SELECT COUNT(*)::bigint FROM orders o WHERE o.customer_id = c.id AND o.brand_id = cv.brand_id AND o.is_recorded = TRUE AND o.status IN ('draft','awaiting_initial_payment','active')) AS active_orders_count,
		       (SELECT COUNT(*)::bigint FROM ai_runs ar WHERE ar.conversation_id = cv.id AND ar.status = 'drafted') AS draft_count,
		       EXISTS(SELECT 1 FROM revision_approval_requests rr WHERE rr.conversation_id = cv.id AND rr.status = 'approved') AS has_approved_revision
		FROM conversations cv
		JOIN customers c ON c.id = cv.customer_id
		JOIN brands b ON b.id = cv.brand_id
		WHERE ($1 = '' OR lower(c.name) LIKE '%' || $1 || '%' OR c.phone LIKE '%' || $1 || '%' OR lower(cv.last_message_preview) LIKE '%' || $1 || '%')
	`
	if brandFilter != nil {
		args = append(args, *brandFilter)
		sql += fmt.Sprintf(" AND cv.brand_id = $%d", len(args))
	} else if p.Role == "worker" {
		args = append(args, allowedCS)
		sql += fmt.Sprintf(" AND cv.brand_id = ANY($%d)", len(args))
	}
	switch filter {
	case "unread":
		sql += " AND cv.unread_count > 0"
	case "manual", "copilot", "auto":
		sql += fmt.Sprintf(" AND cv.ai_mode = '%s'", filter)
	}
	sql += " ORDER BY cv.last_message_at DESC NULLS LAST LIMIT 100"

	rows, err := s.pool.Query(r.Context(), sql, args...)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()

	type row struct {
		ID                 uuid.UUID  `json:"id"`
		BrandID            uuid.UUID  `json:"brand_id"`
		BrandName          string     `json:"brand_name"`
		BrandColor         string     `json:"brand_color"`
		GatewayDeviceID    string     `json:"gateway_device_id"`
		CustomerID         uuid.UUID  `json:"customer_id"`
		CustomerName       string     `json:"customer_name"`
		CustomerPhone      string     `json:"customer_phone"`
		WAJID              string     `json:"wa_jid"`
		AvatarSeed         string     `json:"avatar_seed"`
		LatestSource       string     `json:"latest_source"`
		AIMode             string     `json:"ai_mode"`
		IsMuted            bool       `json:"is_muted"`
		UnreadCount        int        `json:"unread_count"`
		LastMessageAt      *time.Time `json:"last_message_at"`
		LastMessagePreview string     `json:"last_message_preview"`
		ActiveOrderID      *uuid.UUID `json:"active_order_id"`
		ChatVersion        int64      `json:"chat_version"`
		ActiveOrdersCount   int64      `json:"active_orders_count"`
		DraftCount          int64      `json:"draft_count"`
		HasApprovedRevision bool       `json:"has_approved_revision"`
	}
	items := make([]row, 0)
	for rows.Next() {
		var it row
		if err := rows.Scan(&it.ID, &it.BrandID, &it.BrandName, &it.BrandColor, &it.GatewayDeviceID, &it.CustomerID, &it.CustomerName, &it.CustomerPhone, &it.WAJID, &it.AvatarSeed, &it.LatestSource, &it.AIMode, &it.IsMuted, &it.UnreadCount, &it.LastMessageAt, &it.LastMessagePreview, &it.ActiveOrderID, &it.ChatVersion, &it.ActiveOrdersCount, &it.DraftCount, &it.HasApprovedRevision); err == nil {
			items = append(items, it)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleGetConversationMessages(w http.ResponseWriter, r *http.Request) {
	convID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	ctx := r.Context()

	var custID, convBrandID uuid.UUID
	var custName, custPhone, waJID, aiMode string
	var isMuted bool
	var activeOrderID *uuid.UUID
	var chatVersion int64
	err = s.pool.QueryRow(ctx, `
		SELECT cv.customer_id, cv.brand_id, c.name, c.phone, c.wa_jid, cv.ai_mode, cv.is_muted, cv.active_order_id, cv.chat_version
		FROM conversations cv JOIN customers c ON c.id = cv.customer_id
		WHERE cv.id = $1
	`, convID).Scan(&custID, &convBrandID, &custName, &custPhone, &waJID, &aiMode, &isMuted, &activeOrderID, &chatVersion)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	if p, ok := auth.PrincipalFromContext(ctx); ok && p.Role == "worker" {
		if !s.userHasBrandAccess(ctx, p, convBrandID, true) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "cs_forbidden", "message": "Akses CS ke percakapan brand ini tidak diizinkan"})
			return
		}
	}

	// Mark read on open
	_, _ = s.pool.Exec(ctx, `UPDATE conversations SET unread_count = 0 WHERE id = $1 AND unread_count > 0`, convID)

	// Messages (oldest -> newest)
	type msgItem struct {
		ID               uuid.UUID  `json:"id"`
		GatewayMessageID *string    `json:"gateway_message_id"`
		Direction        string     `json:"direction"`
		Origin           string     `json:"origin"`
		ContentType      string     `json:"content_type"`
		Body             string     `json:"body"`
		QuotedMessageID  *uuid.UUID `json:"quoted_message_id"`
		DeliveryStatus   string     `json:"delivery_status"`
		SentAt           time.Time  `json:"sent_at"`
	}
	msgs := make([]msgItem, 0)
	mrows, err := s.pool.Query(ctx, `
		SELECT id, gateway_message_id, direction, origin, content_type, body, quoted_message_id, delivery_status, sent_at
		FROM messages WHERE conversation_id = $1 ORDER BY sent_at ASC LIMIT 200
	`, convID)
	if err == nil {
		defer mrows.Close()
		for mrows.Next() {
			var m msgItem
			if err := mrows.Scan(&m.ID, &m.GatewayMessageID, &m.Direction, &m.Origin, &m.ContentType, &m.Body, &m.QuotedMessageID, &m.DeliveryStatus, &m.SentAt); err == nil {
				msgs = append(msgs, m)
			}
		}
	}

	// Customer's orders for right context panel
	type orderSummary struct {
		ID                    uuid.UUID       `json:"id"`
		OrderCode             string          `json:"order_code"`
		ClientOrderNumber     int             `json:"client_order_number"`
		ClientOrderLabel      string          `json:"client_order_label"`
		GroupCode             string          `json:"group_code"`
		GroupPosition         int             `json:"group_position"`
		Topic                 string          `json:"topic"`
		PageCount             *int            `json:"page_count"`
		SpecialInstructions   string          `json:"special_instructions"`
		MissingFields         json.RawMessage `json:"missing_fields"`
		Version               int             `json:"version"`
		Title                 string          `json:"title"`
		Status                string          `json:"status"`
		PaymentStatus         string          `json:"payment_status"`
		JobStatus             string          `json:"job_status"`
		NetAmount             int64           `json:"net_amount"`
		PaidAmount            int64           `json:"paid_amount"`
		RemainingAmount       int64           `json:"remaining_amount"`
		NeedsOwnerPrice       bool            `json:"needs_owner_price"`
		HasApprovedSubmission bool            `json:"has_approved_submission"`
		DeadlineAt            *time.Time      `json:"deadline_at"`
		CreatedAt             time.Time       `json:"created_at"`
	}
	orders := make([]orderSummary, 0)
	orows, err := s.pool.Query(ctx, `
		SELECT o.id, o.order_code, COALESCE(o.client_order_number, 0),
		       COALESCE(og.group_code, ''), COALESCE(o.group_position, 1),
		       COALESCE(o.topic, ''), o.page_count, COALESCE(o.special_instructions, ''),
		       COALESCE(o.missing_fields, '[]'::jsonb), COALESCE(o.version, 1),
		       o.title, o.status, o.payment_status,
		       COALESCE(a.status, 'pending_assignment') AS job_status,
		       o.net_amount, o.paid_amount, o.remaining_amount, o.needs_owner_price,
		       (o.approved_submission_id IS NOT NULL) AS has_approved_submission,
		       o.deadline_at, o.created_at
		FROM orders o
		LEFT JOIN assignments a ON a.order_id = o.id
		LEFT JOIN order_groups og ON og.id = o.group_id
		WHERE o.customer_id = $1 AND o.is_recorded = TRUE
		ORDER BY o.created_at DESC
	`, custID)
	if err == nil {
		defer orows.Close()
		for orows.Next() {
			var o orderSummary
			if err := orows.Scan(&o.ID, &o.OrderCode, &o.ClientOrderNumber, &o.GroupCode, &o.GroupPosition, &o.Topic, &o.PageCount, &o.SpecialInstructions, &o.MissingFields, &o.Version, &o.Title, &o.Status, &o.PaymentStatus, &o.JobStatus, &o.NetAmount, &o.PaidAmount, &o.RemainingAmount, &o.NeedsOwnerPrice, &o.HasApprovedSubmission, &o.DeadlineAt, &o.CreatedAt); err == nil {
				o.ClientOrderLabel = formatClientOrderNumber(o.ClientOrderNumber)
				orders = append(orders, o)
			}
		}
	}

	// Pending AI drafts
	type aiDraft struct {
		ID            uuid.UUID       `json:"id"`
		Intent        string          `json:"intent"`
		DraftReply    string          `json:"draft_reply"`
		ChatVersion   int64           `json:"chat_version"`
		StructuredOut json.RawMessage `json:"structured_out"`
		Status        string          `json:"status"`
		TokensIn      int             `json:"tokens_in"`
		TokensOut     int             `json:"tokens_out"`
		CostIDR       int64           `json:"cost_idr"`
		CreatedAt     time.Time       `json:"created_at"`
	}
	drafts := make([]aiDraft, 0)
	drows, err := s.pool.Query(ctx, `
		SELECT id, intent, draft_reply, chat_version, structured_out, status, tokens_in, tokens_out, cost_idr, created_at
		FROM ai_runs WHERE conversation_id = $1 AND status = 'drafted' ORDER BY created_at DESC LIMIT 5
	`, convID)
	if err == nil {
		defer drows.Close()
		for drows.Next() {
			var d aiDraft
			if err := drows.Scan(&d.ID, &d.Intent, &d.DraftReply, &d.ChatVersion, &d.StructuredOut, &d.Status, &d.TokensIn, &d.TokensOut, &d.CostIDR, &d.CreatedAt); err == nil {
				drafts = append(drafts, d)
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"conversation": map[string]any{
			"id":              convID,
			"customer_id":     custID,
			"customer_name":   custName,
			"customer_phone":  custPhone,
			"wa_jid":          waJID,
			"ai_mode":         aiMode,
			"is_muted":        isMuted,
			"active_order_id": activeOrderID,
			"chat_version":    chatVersion,
			"memory_reset_at": s.loadConversationMemoryResetAt(ctx, convID),
		},
		"messages":        msgs,
		"orders":          orders,
		"revisions":       s.loadConversationRevisions(ctx, convID),
		"pending_draft":   s.loadConversationPendingDraft(ctx, convID),
		"memory_reset_at": s.loadConversationMemoryResetAt(ctx, convID),
		"ai_drafts":       drafts,
	})
}

func (s *Server) handleUpdateConversation(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	convID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		AIMode        *string    `json:"ai_mode"`
		IsMuted       *bool      `json:"is_muted"`
		ActiveOrderID *uuid.UUID `json:"active_order_id"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	if req.AIMode != nil {
		m := strings.ToLower(*req.AIMode)
		if m != "manual" && m != "copilot" && m != "auto" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_ai_mode"})
			return
		}
		if m != "manual" {
			var waJID string
			if qerr := s.pool.QueryRow(r.Context(), `
				SELECT c.wa_jid FROM conversations cv
				JOIN customers c ON c.id = cv.customer_id
				WHERE cv.id = $1
			`, convID).Scan(&waJID); qerr == nil && strings.HasSuffix(strings.ToLower(strings.TrimSpace(waJID)), "@g.us") {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "group_ai_forbidden", "message": "AI tidak boleh diaktifkan pada chat grup WhatsApp"})
				return
			}
		}
		_, _ = s.pool.Exec(r.Context(), `UPDATE conversations SET ai_mode=$2, chat_version=chat_version+1, updated_at=NOW() WHERE id=$1`, convID, m)
		if m == "manual" {
			_, _ = s.pool.Exec(r.Context(), `UPDATE ai_runs SET status='cancelled', error_message='Owner beralih ke mode manual' WHERE conversation_id=$1 AND status='drafted'`, convID)
		}
		s.audit(r.Context(), p, "conversation.ai_mode_changed", "conversation", convID.String(), map[string]any{"ai_mode": m})
	}
	if req.IsMuted != nil {
		_, _ = s.pool.Exec(r.Context(), `UPDATE conversations SET is_muted=$2, updated_at=NOW() WHERE id=$1`, convID, *req.IsMuted)
	}
	if req.ActiveOrderID != nil {
		_, _ = s.pool.Exec(r.Context(), `UPDATE conversations SET active_order_id=$2, updated_at=NOW() WHERE id=$1`, convID, *req.ActiveOrderID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "updated"})
}

func (s *Server) handleSendConversationMessage(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	convID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		Body            string     `json:"body"`
		QuotedMessageID *uuid.UUID `json:"quoted_message_id"`
		Takeover        bool       `json:"takeover"`
	}
	if err := readJSON(r, &req); err != nil || strings.TrimSpace(req.Body) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "empty_message", "message": "Isi pesan wajib diisi"})
		return
	}

	var waJID, convDeviceID string
	var convBrandID uuid.UUID
	err = s.pool.QueryRow(r.Context(), `
		SELECT c.wa_jid, cv.brand_id, COALESCE(cv.gateway_device_id,'')
		FROM conversations cv JOIN customers c ON c.id = cv.customer_id WHERE cv.id = $1
	`, convID).Scan(&waJID, &convBrandID, &convDeviceID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	if p != nil && p.Role == "worker" && !s.userHasBrandAccess(r.Context(), p, convBrandID, true) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "cs_forbidden", "message": "Akses CS ke percakapan brand ini tidak diizinkan"})
		return
	}
	replyDevice := strings.TrimSpace(convDeviceID)
	if replyDevice == "" {
		replyDevice = s.cfg.GowaDeviceID
	}

	var gwMsgID *string
	var gwErr error
	deliveryStatus := "sent"
	if live, ok := s.liveGOWA(); ok {
		code, raw, lerr := live.ProxyJSON(r.Context(), http.MethodPost, "/send/message", replyDevice, map[string]any{
			"phone":   waJID,
			"message": req.Body,
		})
		if lerr != nil || code < 200 || code >= 300 {
			gwErr = lerr
			deliveryStatus = "queued"
		} else {
			var parsed struct {
				Results struct {
					MessageID string `json:"message_id"`
				} `json:"results"`
			}
			_ = json.Unmarshal(raw, &parsed)
			if parsed.Results.MessageID != "" {
				idCopy := parsed.Results.MessageID
				gwMsgID = &idCopy
			}
		}
	} else {
		resp, err := s.gw.SendText(r.Context(), struct {
			To              string `json:"to"`
			Body            string `json:"body"`
			QuotedMessageID string `json:"quoted_message_id,omitempty"`
		}{To: waJID, Body: req.Body})
		if err != nil {
			gwErr = err
			deliveryStatus = "queued"
		} else if resp.GatewayMessageID != "" {
			idCopy := resp.GatewayMessageID
			gwMsgID = &idCopy
		}
	}

	msgID := uuid.New()
	now := time.Now().UTC()
	_, err = s.pool.Exec(r.Context(), `
		INSERT INTO messages (id, conversation_id, gateway_account, gateway_message_id, direction, origin, content_type, body, quoted_message_id, delivery_status, sent_at)
		VALUES ($1, $2, $3, $4, 'outbound', 'owner_ui', 'text', $5, $6, $7, $8)
	`, msgID, convID, replyDevice, gwMsgID, req.Body, req.QuotedMessageID, deliveryStatus, now)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}

	preview := req.Body
	if len(preview) > 120 {
		preview = preview[:120] + "…"
	}
	if req.Takeover {
		_, _ = s.pool.Exec(r.Context(), `
			UPDATE conversations SET ai_mode='manual', last_message_at=$2, last_message_preview=$3, chat_version=chat_version+1, updated_at=NOW() WHERE id=$1
		`, convID, now, preview)
	} else {
		_, _ = s.pool.Exec(r.Context(), `
			UPDATE conversations SET last_message_at=$2, last_message_preview=$3, chat_version=chat_version+1, updated_at=NOW() WHERE id=$1
		`, convID, now, preview)
	}
	// Cancel any pending AI draft because owner replied manually
	_, _ = s.pool.Exec(r.Context(), `UPDATE ai_runs SET status='cancelled', error_message='Owner membalas manual' WHERE conversation_id=$1 AND status='drafted'`, convID)
	s.audit(r.Context(), p, "inbox.message_sent", "conversation", convID.String(), map[string]any{"delivery_status": deliveryStatus, "takeover": req.Takeover})
	s.hub.BroadcastToRoles(ws.Event{Type: "inbox.message", Payload: map[string]any{"conversation_id": convID, "message_id": msgID, "origin": "owner_ui", "body": req.Body}}, "owner")

	writeJSON(w, http.StatusCreated, map[string]any{
		"message_id":         msgID,
		"gateway_message_id": gwMsgID,
		"delivery_status":    deliveryStatus,
		"gateway_error":      errStr(gwErr),
	})
}

func errStr(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (s *Server) handleSimWhatsAppInbound(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.SimulationMode {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "simulation_disabled"})
		return
	}
	var p waHookPayload
	if err := readJSON(r, &p); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	if p.GatewayMessageID == "" {
		p.GatewayMessageID = fmt.Sprintf("SIM-IN-%d", time.Now().UnixNano())
	}
	res, code, err := s.processWhatsAppEvent(r.Context(), p)
	if err != nil {
		writeJSON(w, code, map[string]any{"error": "sim_failed", "message": err.Error()})
		return
	}
	// Trigger real signed webhook path sanity helper? Return result directly
	_ = bytes.NewReader(nil)
	writeJSON(w, code, res)
}
