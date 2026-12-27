package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/projekgowa/app/internal/gateway"
	"github.com/projekgowa/app/internal/ws"
)

type chatLastMsgRow struct {
	DeviceID    string
	ChatJID     string
	MessageID   string
	SenderName  string
	IsFromMe    bool
	MediaType   string
	Filename    string
	Content     string
	MessageTime time.Time
}

type chatReactionRow struct {
	DeviceID      string
	ChatJID       string
	MessageID     string    `json:"message_id"`
	SenderJID     string    `json:"sender_jid"`
	SenderName    string    `json:"sender_name"`
	IsFromMe      bool      `json:"is_from_me"`
	Emoji         string    `json:"emoji"`
	TargetPreview string    `json:"target_preview"`
	ReactedAt     time.Time `json:"reacted_at"`
}

func truncateSingleLine(s string, maxRunes int) string {
	clean := strings.Join(strings.Fields(s), " ")
	if maxRunes <= 0 || utf8.RuneCountInString(clean) <= maxRunes {
		return clean
	}
	runes := []rune(clean)
	return strings.TrimSpace(string(runes[:maxRunes])) + "…"
}

func formatMediaLabel(mediaType, filename, content string) string {
	text := truncateSingleLine(content, 120)
	mt := strings.ToLower(strings.TrimSpace(mediaType))
	fn := truncateSingleLine(filename, 48)
	switch mt {
	case "image":
		if text != "" {
			return "📷 " + text
		}
		return "📷 Foto"
	case "sticker":
		return "🎨 Stiker"
	case "video":
		if text != "" {
			return "🎥 " + text
		}
		return "🎥 Video"
	case "audio", "ptt":
		return "🎵 Audio"
	case "document", "file":
		if fn != "" {
			return "📄 " + fn
		}
		if text != "" {
			return "📄 " + text
		}
		return "📄 Dokumen"
	case "call":
		return "📞 Panggilan"
	default:
		if text != "" {
			return text
		}
		if fn != "" {
			return "📄 " + fn
		}
		return ""
	}
}

func formatReactionTargetLabel(mediaType, filename, content string) string {
	mt := strings.ToLower(strings.TrimSpace(mediaType))
	if mt == "sticker" {
		return "Stiker"
	}
	if mt == "image" {
		if t := truncateSingleLine(content, 40); t != "" {
			return "Foto: " + t
		}
		return "Foto"
	}
	if mt == "video" {
		return "Video"
	}
	if mt == "audio" || mt == "ptt" {
		return "Audio"
	}
	if mt == "document" || mt == "file" {
		if fn := truncateSingleLine(filename, 40); fn != "" {
			return fn
		}
		return "Dokumen"
	}
	return truncateSingleLine(content, 45)
}

func formatChatListPreview(isGroup bool, msg *chatLastMsgRow, latestReaction *chatReactionRow) (string, bool, string) {
	showReaction := latestReaction != nil && strings.TrimSpace(latestReaction.Emoji) != "" &&
		(msg == nil || !latestReaction.ReactedAt.Before(msg.MessageTime))
	if showReaction {
		target := truncateSingleLine(latestReaction.TargetPreview, 42)
		if target == "" && msg != nil {
			target = formatReactionTargetLabel(msg.MediaType, msg.Filename, msg.Content)
		}
		if target == "" {
			target = "pesan"
		}
		if latestReaction.IsFromMe {
			return fmt.Sprintf(`Anda bereaksi %s pada: "%s"`, latestReaction.Emoji, target), true, latestReaction.Emoji
		}
		if isGroup && strings.TrimSpace(latestReaction.SenderName) != "" {
			return fmt.Sprintf(`%s bereaksi %s pada: "%s"`, latestReaction.SenderName, latestReaction.Emoji, target), true, latestReaction.Emoji
		}
		return fmt.Sprintf(`Bereaksi %s pada: "%s"`, latestReaction.Emoji, target), true, latestReaction.Emoji
	}
	if msg == nil {
		return "", false, ""
	}
	body := formatMediaLabel(msg.MediaType, msg.Filename, msg.Content)
	if body == "" {
		return "", false, ""
	}
	if msg.IsFromMe {
		return "Anda: " + body, false, ""
	}
	if isGroup && strings.TrimSpace(msg.SenderName) != "" {
		return msg.SenderName + ": " + body, false, ""
	}
	return body, false, ""
}

func parseGowaTime(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

func upsertChatReaction(
	ctx context.Context,
	pool *pgxpool.Pool,
	deviceID, chatJID, msgID, senderJID, senderName string,
	isFromMe bool,
	emoji, targetPreview string,
	reactedAt time.Time,
) error {
	if pool == nil || deviceID == "" || msgID == "" || senderJID == "" {
		return nil
	}
	em := strings.TrimSpace(emoji)
	if em == "" {
		_, err := pool.Exec(ctx, `
			DELETE FROM chat_message_reactions
			WHERE device_id = $1 AND message_id = $2 AND sender_jid = $3
		`, deviceID, msgID, senderJID)
		return err
	}
	if reactedAt.IsZero() {
		reactedAt = time.Now()
	}
	tp := truncateSingleLine(targetPreview, 80)
	_, err := pool.Exec(ctx, `
		INSERT INTO chat_message_reactions (device_id, chat_jid, message_id, sender_jid, sender_name, is_from_me, emoji, target_preview, reacted_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (device_id, message_id, sender_jid) DO UPDATE SET
			chat_jid = CASE WHEN EXCLUDED.chat_jid <> '' THEN EXCLUDED.chat_jid ELSE chat_message_reactions.chat_jid END,
			sender_name = CASE WHEN EXCLUDED.sender_name <> '' THEN EXCLUDED.sender_name ELSE chat_message_reactions.sender_name END,
			is_from_me = EXCLUDED.is_from_me,
			emoji = EXCLUDED.emoji,
			target_preview = CASE WHEN EXCLUDED.target_preview <> '' THEN EXCLUDED.target_preview ELSE chat_message_reactions.target_preview END,
			reacted_at = EXCLUDED.reacted_at
	`, deviceID, chatJID, msgID, senderJID, senderName, isFromMe, em, tp, reactedAt)
	return err
}

func upsertChatLastMessage(ctx context.Context, pool *pgxpool.Pool, row chatLastMsgRow) {
	if pool == nil || row.DeviceID == "" || row.ChatJID == "" {
		return
	}
	if row.MessageTime.IsZero() {
		row.MessageTime = time.Now()
	}
	_, _ = pool.Exec(ctx, `
		INSERT INTO chat_last_messages (device_id, chat_jid, message_id, sender_name, is_from_me, media_type, filename, content, message_time, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, NOW())
		ON CONFLICT (device_id, chat_jid) DO UPDATE SET
			message_id = EXCLUDED.message_id,
			sender_name = EXCLUDED.sender_name,
			is_from_me = EXCLUDED.is_from_me,
			media_type = EXCLUDED.media_type,
			filename = EXCLUDED.filename,
			content = EXCLUDED.content,
			message_time = EXCLUDED.message_time,
			updated_at = NOW()
		WHERE EXCLUDED.message_time >= chat_last_messages.message_time
	`, row.DeviceID, row.ChatJID, row.MessageID, row.SenderName, row.IsFromMe, row.MediaType, row.Filename, row.Content, row.MessageTime)
}

func (s *Server) hydrateChatLastMessages(ctx context.Context, live *gateway.LiveGOWAGateway, deviceID string, chats []struct {
	jid             string
	lastMessageTime time.Time
}) map[string]*chatLastMsgRow {
	result := make(map[string]*chatLastMsgRow, len(chats))
	if len(chats) == 0 {
		return result
	}
	jids := make([]string, 0, len(chats))
	for _, c := range chats {
		jids = append(jids, c.jid)
	}

	rows, err := s.pool.Query(ctx, `
		SELECT device_id, chat_jid, message_id, sender_name, is_from_me, media_type, filename, content, message_time
		FROM chat_last_messages
		WHERE device_id = $1 AND chat_jid = ANY($2::text[])
	`, deviceID, jids)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var m chatLastMsgRow
			if rows.Scan(&m.DeviceID, &m.ChatJID, &m.MessageID, &m.SenderName, &m.IsFromMe, &m.MediaType, &m.Filename, &m.Content, &m.MessageTime) == nil {
				mc := m
				result[m.ChatJID] = &mc
			}
		}
	}

	// Determine missing or stale chats compared to GOWA last_message_time
	var stale []string
	for _, c := range chats {
		cached, ok := result[c.jid]
		if !ok || (!c.lastMessageTime.IsZero() && c.lastMessageTime.After(cached.MessageTime.Add(2*time.Second))) {
			stale = append(stale, c.jid)
		}
	}
	if len(stale) == 0 || live == nil {
		return result
	}

	sem := make(chan struct{}, 8)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, jid := range stale {
		wg.Add(1)
		go func(chatJID string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			fctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			ep := fmt.Sprintf("/chat/%s/messages?limit=1&offset=0", url.PathEscape(chatJID))
			code, raw, err := live.ProxyJSON(fctx, http.MethodGet, ep, deviceID, nil)
			if err != nil || code < 200 || code >= 300 {
				return
			}
			var parsed struct {
				Results struct {
					Data []struct {
						ID                string `json:"id"`
						SenderDisplayName string `json:"sender_display_name"`
						IsFromMe          bool   `json:"is_from_me"`
						MediaType         string `json:"media_type"`
						Filename          string `json:"filename"`
						Content           string `json:"content"`
						Timestamp         string `json:"timestamp"`
					} `json:"data"`
				} `json:"results"`
			}
			if json.Unmarshal(raw, &parsed) != nil || len(parsed.Results.Data) == 0 {
				return
			}
			m0 := parsed.Results.Data[0]
			ts := parseGowaTime(m0.Timestamp)
			if ts.IsZero() {
				ts = time.Now()
			}
			row := chatLastMsgRow{
				DeviceID:    deviceID,
				ChatJID:     chatJID,
				MessageID:   m0.ID,
				SenderName:  strings.TrimSpace(m0.SenderDisplayName),
				IsFromMe:    m0.IsFromMe,
				MediaType:   strings.TrimSpace(m0.MediaType),
				Filename:    strings.TrimSpace(m0.Filename),
				Content:     m0.Content,
				MessageTime: ts,
			}
			upsertChatLastMessage(context.Background(), s.pool, row)
			mu.Lock()
			rc := row
			result[chatJID] = &rc
			mu.Unlock()
		}(jid)
	}
	wg.Wait()
	return result
}

func (s *Server) handleGowaMessageReaction(w http.ResponseWriter, r *http.Request) {
	live, ok := s.liveGOWA()
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "not_live_mode"})
		return
	}
	msgID := strings.TrimSpace(chi.URLParam(r, "message_id"))
	var req struct {
		DeviceID      string `json:"device_id"`
		Phone         string `json:"phone"`
		Emoji         string `json:"emoji"`
		TargetPreview string `json:"target_preview"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	dev := strings.TrimSpace(req.DeviceID)
	if dev == "" {
		dev = s.cfg.GowaDeviceID
	}
	phone := strings.TrimSpace(req.Phone)
	emoji := strings.TrimSpace(req.Emoji)

	endpoint := fmt.Sprintf("/message/%s/reaction", url.PathEscape(msgID))
	code, raw, err := live.ProxyJSON(r.Context(), http.MethodPost, endpoint, dev, map[string]any{
		"phone": phone,
		"emoji": emoji,
	})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "gowa_unreachable", "message": err.Error()})
		return
	}
	if code >= 200 && code < 300 {
		_ = upsertChatReaction(
			r.Context(), s.pool, dev, phone, msgID,
			"me", "Anda", true, emoji, req.TargetPreview, time.Now(),
		)
		s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
			"event": "message.reaction", "device_id": dev, "chat_jid": phone, "message_id": msgID, "emoji": emoji,
		}}, "owner")
	}
	proxyWrite(w, code, raw)
}
