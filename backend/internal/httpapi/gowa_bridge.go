package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/gateway"
	"github.com/projekgowa/app/internal/ws"
)

const defaultWebhookEvents = "message,message.reaction,message.revoked,message.edited,message.ack,device.paired,device.connected,device.disconnected,device.logged_out"

func (s *Server) liveGOWA() (*gateway.LiveGOWAGateway, bool) {
	live, ok := s.gw.(*gateway.LiveGOWAGateway)
	return live, ok
}

func (s *Server) gowaWebhookURL() string {
	return fmt.Sprintf("http://127.0.0.1:%d/hooks/whatsapp", s.cfg.Port)
}

func (s *Server) deviceParam(r *http.Request) string {
	d := strings.TrimSpace(r.URL.Query().Get("device_id"))
	if d == "" {
		d = s.cfg.GowaDeviceID
	}
	return d
}

func proxyWrite(w http.ResponseWriter, code int, raw []byte) {
	if code == 0 {
		code = http.StatusBadGateway
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	if len(raw) == 0 {
		_, _ = w.Write([]byte(`{}`))
		return
	}
	_, _ = w.Write(raw)
}

func rewriteStaticProxyURL(rawURL string) string {
	if rawURL == "" {
		return ""
	}
	if strings.HasPrefix(rawURL, "/statics/") {
		return "/api/v1/gowa/media-proxy?path=" + url.QueryEscape(rawURL)
	}
	if u, err := url.Parse(rawURL); err == nil && strings.HasPrefix(u.Path, "/statics/") {
		return "/api/v1/gowa/media-proxy?path=" + url.QueryEscape(u.Path)
	}
	return rawURL
}

func (s *Server) syncDeviceWebhook(ctx context.Context, live *gateway.LiveGOWAGateway, deviceID string) (int, []byte, error) {
	payload := map[string]any{
		"webhook_url":     s.gowaWebhookURL(),
		"webhook_secret":  s.cfg.GowaWebhookSec,
		"webhook_events":  defaultWebhookEvents,
	}
	return live.ProxyJSON(ctx, http.MethodPatch, "/devices/"+url.PathEscape(deviceID)+"/webhook", "", payload)
}

// --- Session / Device Management ---

func (s *Server) handleGowaListDevices(w http.ResponseWriter, r *http.Request) {
	live, ok := s.liveGOWA()
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"mode": "simulator", "items": []any{}, "webhook_target": s.gowaWebhookURL()})
		return
	}
	code, raw, err := live.ProxyJSON(r.Context(), http.MethodGet, "/devices", "", nil)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "gowa_unreachable", "message": err.Error(), "items": []any{}})
		return
	}
	if code < 200 || code >= 300 {
		proxyWrite(w, code, raw)
		return
	}
	var parsed struct {
		Results struct {
			Data []struct {
				ID          string `json:"id"`
				PhoneNumber string `json:"phone_number"`
				DisplayName string `json:"display_name"`
				State       string `json:"state"`
				JID         string `json:"jid"`
				CreatedAt   string `json:"created_at"`
			} `json:"data"`
		} `json:"results"`
	}
	_ = json.Unmarshal(raw, &parsed)

	target := s.gowaWebhookURL()
	defPkgID, _ := s.ensureDefaultPackage(r.Context())
	defPkgName := "Umum / Default"
	_ = s.pool.QueryRow(r.Context(), `SELECT name FROM template_packages WHERE id = $1`, defPkgID).Scan(&defPkgName)

	assignedPkgs := make(map[string]struct {
		id   string
		name string
	})
	if prows, perr := s.pool.Query(r.Context(), `
		SELECT stp.device_id, p.id::text, p.name
		FROM session_template_packages stp
		JOIN template_packages p ON p.id = stp.package_id
	`); perr == nil {
		for prows.Next() {
			var did, pid, pname string
			if prows.Scan(&did, &pid, &pname) == nil {
				assignedPkgs[did] = struct {
					id   string
					name string
				}{id: pid, name: pname}
			}
		}
		prows.Close()
	}

	defAgentID, _ := s.ensureDefaultAIAgent(r.Context())
	defAgentName := "Akademik"
	_ = s.pool.QueryRow(r.Context(), `SELECT name FROM ai_agents WHERE id = $1`, defAgentID).Scan(&defAgentName)

	assignedAgents := make(map[string]struct {
		id   string
		name string
	})
	if arows, aerr := s.pool.Query(r.Context(), `
		SELECT sa.device_id, a.id::text, a.name
		FROM session_ai_agents sa
		JOIN ai_agents a ON a.id = sa.agent_id
	`); aerr == nil {
		for arows.Next() {
			var did, aid, aname string
			if arows.Scan(&did, &aid, &aname) == nil {
				assignedAgents[did] = struct {
					id   string
					name string
				}{id: aid, name: aname}
			}
		}
		arows.Close()
	}

	assignedBrands := make(map[string]struct {
		id    string
		name  string
		color string
	})
	if brows, berr := s.pool.Query(r.Context(), `
		SELECT bd.device_id, b.id::text, b.name, b.color_token
		FROM brand_devices bd
		JOIN brands b ON b.id = bd.brand_id
	`); berr == nil {
		for brows.Next() {
			var did, bid, bname, bcolor string
			if brows.Scan(&did, &bid, &bname, &bcolor) == nil {
				assignedBrands[did] = struct {
					id    string
					name  string
					color string
				}{id: bid, name: bname, color: bcolor}
			}
		}
		brows.Close()
	}
	defBrandID := s.ensureDefaultBrand(r.Context())
	defBrandName, defBrandColor := s.loadBrandNameAndColor(r.Context(), defBrandID)
	brandFilterRaw := strings.ToLower(parseRequestedBrandID(r))
	autoAIMap := s.loadSessionAutoAIMap(r.Context())

	items := make([]map[string]any, 0, len(parsed.Results.Data))
	for _, d := range parsed.Results.Data {
		brandIDStr := defBrandID.String()
		brandName := defBrandName
		brandColor := defBrandColor
		if ab, ok := assignedBrands[d.ID]; ok {
			brandIDStr = ab.id
			brandName = ab.name
			brandColor = ab.color
		}
		if brandFilterRaw != "" && brandFilterRaw != "all" && !strings.EqualFold(brandIDStr, brandFilterRaw) {
			continue
		}
		whURL := ""
		whEvents := ""
		if wc, wraw, werr := live.ProxyJSON(r.Context(), http.MethodGet, "/devices/"+url.PathEscape(d.ID)+"/webhook", "", nil); werr == nil && wc == 200 {
			var wp struct {
				Results struct {
					WebhookURL    string `json:"webhook_url"`
					WebhookEvents string `json:"webhook_events"`
				} `json:"results"`
			}
			_ = json.Unmarshal(wraw, &wp)
			whURL = wp.Results.WebhookURL
			whEvents = wp.Results.WebhookEvents
		}
		pkgIDStr := defPkgID.String()
		pkgName := defPkgName
		if ap, ok := assignedPkgs[d.ID]; ok {
			pkgIDStr = ap.id
			pkgName = ap.name
		}
		agentIDStr := defAgentID.String()
		agentName := defAgentName
		if aa, ok := assignedAgents[d.ID]; ok {
			agentIDStr = aa.id
			agentName = aa.name
		}
		items = append(items, map[string]any{
			"id":                    d.ID,
			"phone_number":          d.PhoneNumber,
			"display_name":          d.DisplayName,
			"state":                 d.State,
			"jid":                   d.JID,
			"created_at":            d.CreatedAt,
			"webhook_url":           whURL,
			"webhook_events":        whEvents,
			"webhook_synced":        strings.Contains(whURL, target),
			"is_default":            d.ID == s.cfg.GowaDeviceID,
			"brand_id":              brandIDStr,
			"brand_name":            brandName,
			"brand_color":           brandColor,
			"template_package_id":   pkgIDStr,
			"template_package_name": pkgName,
			"ai_agent_id":           agentIDStr,
			"ai_agent_name":         agentName,
			"auto_ai_enabled":       autoAIMap[d.ID],
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"mode":           "live",
		"base_url":       live.BaseURL(),
		"webhook_target": target,
		"items":          items,
	})
}

func (s *Server) handleGowaCreateDevice(w http.ResponseWriter, r *http.Request) {
	live, ok := s.liveGOWA()
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "not_live_mode"})
		return
	}
	var req struct {
		DeviceID string `json:"device_id"`
	}
	if err := readJSON(r, &req); err != nil || strings.TrimSpace(req.DeviceID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_device_id", "message": "ID sesi wajib diisi"})
		return
	}
	id := strings.TrimSpace(req.DeviceID)
	code, raw, err := live.ProxyJSON(r.Context(), http.MethodPost, "/devices", "", map[string]any{
		"device_id":      id,
		"webhook_url":    s.gowaWebhookURL(),
		"webhook_secret": s.cfg.GowaWebhookSec,
		"webhook_events": defaultWebhookEvents,
	})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "gowa_unreachable", "message": err.Error()})
		return
	}
	if code >= 200 && code < 300 {
		// Ensure webhook is synced even if GOWA ignored fields during create
		_, _, _ = s.syncDeviceWebhook(r.Context(), live, id)
	}
	proxyWrite(w, code, raw)
}

func (s *Server) handleGowaDeleteDevice(w http.ResponseWriter, r *http.Request) {
	live, ok := s.liveGOWA()
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "not_live_mode"})
		return
	}
	id := chi.URLParam(r, "device_id")
	code, raw, err := live.ProxyJSON(r.Context(), http.MethodDelete, "/devices/"+url.PathEscape(id), "", nil)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "gowa_unreachable", "message": err.Error()})
		return
	}
	proxyWrite(w, code, raw)
}

func (s *Server) handleGowaDeviceStatus(w http.ResponseWriter, r *http.Request) {
	live, ok := s.liveGOWA()
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "not_live_mode"})
		return
	}
	id := chi.URLParam(r, "device_id")
	code, raw, err := live.ProxyJSON(r.Context(), http.MethodGet, "/devices/"+url.PathEscape(id)+"/status", "", nil)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "gowa_unreachable", "message": err.Error()})
		return
	}
	proxyWrite(w, code, raw)
}

func (s *Server) handleGowaDeviceLoginQR(w http.ResponseWriter, r *http.Request) {
	live, ok := s.liveGOWA()
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "not_live_mode"})
		return
	}
	id := chi.URLParam(r, "device_id")
	code, raw, err := live.ProxyJSON(r.Context(), http.MethodGet, "/devices/"+url.PathEscape(id)+"/login", "", nil)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "gowa_unreachable", "message": err.Error()})
		return
	}
	if code >= 200 && code < 300 {
		var parsed map[string]any
		if json.Unmarshal(raw, &parsed) == nil {
			if res, ok := parsed["results"].(map[string]any); ok {
				if qr, ok := res["qr_link"].(string); ok && qr != "" {
					res["qr_proxy_url"] = rewriteStaticProxyURL(qr)
				}
			}
			b, _ := json.Marshal(parsed)
			proxyWrite(w, code, b)
			return
		}
	}
	proxyWrite(w, code, raw)
}

func (s *Server) handleGowaDeviceLoginCode(w http.ResponseWriter, r *http.Request) {
	live, ok := s.liveGOWA()
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "not_live_mode"})
		return
	}
	id := chi.URLParam(r, "device_id")
	var req struct {
		Phone string `json:"phone"`
	}
	if err := readJSON(r, &req); err != nil || strings.TrimSpace(req.Phone) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_phone", "message": "Nomor HP wajib diisi (mis. 62812...)"})
		return
	}
	code, raw, err := live.ProxyJSON(r.Context(), http.MethodPost, "/devices/"+url.PathEscape(id)+"/login/code", "", map[string]any{"phone": strings.TrimSpace(req.Phone)})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "gowa_unreachable", "message": err.Error()})
		return
	}
	proxyWrite(w, code, raw)
}

func (s *Server) handleGowaDeviceReconnect(w http.ResponseWriter, r *http.Request) {
	live, ok := s.liveGOWA()
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "not_live_mode"})
		return
	}
	id := chi.URLParam(r, "device_id")
	code, raw, err := live.ProxyJSON(r.Context(), http.MethodPost, "/devices/"+url.PathEscape(id)+"/reconnect", "", nil)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "gowa_unreachable", "message": err.Error()})
		return
	}
	proxyWrite(w, code, raw)
}

func (s *Server) handleGowaDeviceLogout(w http.ResponseWriter, r *http.Request) {
	live, ok := s.liveGOWA()
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "not_live_mode"})
		return
	}
	id := chi.URLParam(r, "device_id")
	code, raw, err := live.ProxyJSON(r.Context(), http.MethodPost, "/devices/"+url.PathEscape(id)+"/logout", "", nil)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "gowa_unreachable", "message": err.Error()})
		return
	}
	proxyWrite(w, code, raw)
}

func (s *Server) handleGowaDeviceWebhookSync(w http.ResponseWriter, r *http.Request) {
	live, ok := s.liveGOWA()
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "not_live_mode"})
		return
	}
	id := chi.URLParam(r, "device_id")
	code, raw, err := s.syncDeviceWebhook(r.Context(), live, id)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "gowa_unreachable", "message": err.Error()})
		return
	}
	actor, _ := auth.PrincipalFromContext(r.Context())
	s.audit(r.Context(), actor, "gowa.webhook_synced", "device", id, map[string]any{"webhook_url": s.gowaWebhookURL(), "status_code": code})
	proxyWrite(w, code, raw)
}

// --- Chats & Messages with PostgreSQL Business Overlay ---

func (s *Server) handleGowaListChats(w http.ResponseWriter, r *http.Request) {
	live, ok := s.liveGOWA()
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"items": []any{}, "total": 0, "mode": "simulator"})
		return
	}
	deviceID := s.deviceParam(r)
	chatBrandID, chatBrandName := s.resolveBrandForDevice(r.Context(), deviceID)
	_, chatBrandColor := s.loadBrandNameAndColor(r.Context(), chatBrandID)
	if p, ok := auth.PrincipalFromContext(r.Context()); ok && p.Role == "worker" {
		if !s.userHasBrandAccess(r.Context(), p, chatBrandID, true) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "cs_forbidden", "message": "Anda tidak memiliki akses CS untuk brand sesi ini"})
			return
		}
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 100 {
		limit = 40
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if offset < 0 {
		offset = 0
	}
	search := strings.TrimSpace(r.URL.Query().Get("search"))
	chatType := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("type"))) // all | dm | group | archived

	q := url.Values{}
	// Fetch a bit extra when filtering dm/group because status@broadcast & other type may be stripped
	fetchLimit := limit
	if chatType == "dm" || chatType == "group" || chatType == "all" || chatType == "" {
		fetchLimit = limit + 25
		if fetchLimit > 100 {
			fetchLimit = 100
		}
	}
	q.Set("limit", strconv.Itoa(fetchLimit))
	q.Set("offset", strconv.Itoa(offset))
	if search != "" {
		q.Set("search", search)
	}
	if chatType == "archived" {
		q.Set("archived", "true")
	} else {
		q.Set("archived", "false")
	}

	code, raw, err := live.ProxyJSON(r.Context(), http.MethodGet, "/chats?"+q.Encode(), deviceID, nil)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "gowa_unreachable", "message": err.Error()})
		return
	}
	if code < 200 || code >= 300 {
		proxyWrite(w, code, raw)
		return
	}

	var parsed struct {
		Results struct {
			Data []struct {
				JID             string `json:"jid"`
				Name            string `json:"name"`
				LastMessageTime string `json:"last_message_time"`
				Archived        bool   `json:"archived"`
			} `json:"data"`
			Pagination struct {
				Total  int `json:"total"`
				Limit  int `json:"limit"`
				Offset int `json:"offset"`
			} `json:"pagination"`
		} `json:"results"`
	}
	_ = json.Unmarshal(raw, &parsed)

	// Load PostgreSQL overlay maps in one query for all returned JIDs
	jids := make([]string, 0, len(parsed.Results.Data))
	for _, c := range parsed.Results.Data {
		if c.JID != "" && c.JID != "status@broadcast" {
			jids = append(jids, c.JID)
		}
	}
	type overlay struct {
		customerID          string
		aiMode              string
		activeOrders        int64
		hasApprovedRevision bool
	}
	overlays := make(map[string]overlay)
	if len(jids) > 0 {
		rows, err := s.pool.Query(r.Context(), `
			SELECT c.wa_jid, c.id, COALESCE(cv.ai_mode, 'manual'),
			       (SELECT COUNT(*)::bigint FROM orders o WHERE o.customer_id=c.id AND o.is_recorded = TRUE AND o.status IN ('draft','awaiting_initial_payment','active')),
			       EXISTS(SELECT 1 FROM revision_approval_requests rr WHERE rr.conversation_id = cv.id AND rr.status = 'approved')
			FROM customers c
			LEFT JOIN conversations cv ON cv.customer_id = c.id
			WHERE c.wa_jid = ANY($1::text[])
		`, jids)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var j string
				var ov overlay
				if rows.Scan(&j, &ov.customerID, &ov.aiMode, &ov.activeOrders, &ov.hasApprovedRevision) == nil {
					overlays[j] = ov
				}
			}
		}
	}

	items := make([]map[string]any, 0, limit)
	type chatMeta struct {
		jid             string
		name            string
		isGroup         bool
		archived        bool
		lastMessageRaw  string
		lastMessageTime time.Time
	}
	selected := make([]chatMeta, 0, limit)
	hydrateList := make([]struct {
		jid             string
		lastMessageTime time.Time
	}, 0, limit)
	selectedJIDs := make([]string, 0, limit)

	for _, c := range parsed.Results.Data {
		// Always hide status@broadcast from chat list
		if c.JID == "status@broadcast" || c.JID == "" {
			continue
		}
		isGroup := strings.HasSuffix(c.JID, "@g.us")
		if chatType == "archived" && !c.Archived {
			continue
		}
		if chatType != "archived" && c.Archived {
			continue
		}
		if chatType == "dm" && isGroup {
			continue
		}
		if chatType == "group" && !isGroup {
			continue
		}
		name := strings.TrimSpace(c.Name)
		if name == "" {
			name = strings.Split(c.JID, "@")[0]
		}
		lt := parseGowaTime(c.LastMessageTime)
		selected = append(selected, chatMeta{
			jid:             c.JID,
			name:            name,
			isGroup:         isGroup,
			archived:        c.Archived,
			lastMessageRaw:  c.LastMessageTime,
			lastMessageTime: lt,
		})
		hydrateList = append(hydrateList, struct {
			jid             string
			lastMessageTime time.Time
		}{jid: c.JID, lastMessageTime: lt})
		selectedJIDs = append(selectedJIDs, c.JID)
		if len(selected) >= limit {
			break
		}
	}

	lastMsgMap := s.hydrateChatLastMessages(r.Context(), live, deviceID, hydrateList)
	latestReactions := make(map[string]*chatReactionRow, len(selectedJIDs))
	if len(selectedJIDs) > 0 {
		rrows, rerr := s.pool.Query(r.Context(), `
			SELECT DISTINCT ON (chat_jid) device_id, chat_jid, message_id, sender_jid, sender_name, is_from_me, emoji, target_preview, reacted_at
			FROM chat_message_reactions
			WHERE device_id = $1 AND chat_jid = ANY($2::text[])
			ORDER BY chat_jid, reacted_at DESC
		`, deviceID, selectedJIDs)
		if rerr == nil {
			defer rrows.Close()
			for rrows.Next() {
				var rr chatReactionRow
				if rrows.Scan(&rr.DeviceID, &rr.ChatJID, &rr.MessageID, &rr.SenderJID, &rr.SenderName, &rr.IsFromMe, &rr.Emoji, &rr.TargetPreview, &rr.ReactedAt) == nil {
					rc := rr
					latestReactions[rr.ChatJID] = &rc
				}
			}
		}
	}

	sessionAutoAI := s.isSessionAutoAIEnabled(r.Context(), deviceID)
	for _, c := range selected {
		ov, hasOv := overlays[c.jid]
		aiMode := "manual"
		if !c.isGroup {
			if hasOv && ov.aiMode != "" {
				aiMode = ov.aiMode
			} else if sessionAutoAI {
				aiMode = "auto"
			}
		}
		preview, isReaction, reactionEmoji := formatChatListPreview(c.isGroup, lastMsgMap[c.jid], latestReactions[c.jid])
		items = append(items, map[string]any{
			"jid":                      c.jid,
			"device_id":                deviceID,
			"brand_id":                 chatBrandID,
			"brand_name":               chatBrandName,
			"brand_color":              chatBrandColor,
			"name":                     c.name,
			"is_group":                 c.isGroup,
			"last_message_time":        c.lastMessageRaw,
			"last_message_preview":     preview,
			"last_preview_is_reaction": isReaction,
			"last_reaction_emoji":      reactionEmoji,
			"archived":                 c.archived,
			"customer_id":              ov.customerID,
			"ai_mode":                  aiMode,
			"active_orders_count":      ov.activeOrders,
			"has_approved_revision":    ov.hasApprovedRevision,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"device_id":               deviceID,
		"brand_id":                chatBrandID,
		"brand_name":              chatBrandName,
		"brand_color":             chatBrandColor,
		"session_auto_ai_enabled": sessionAutoAI,
		"items":                   items,
		"total":                   parsed.Results.Pagination.Total,
		"offset":                  offset,
		"next_offset":             offset + len(parsed.Results.Data),
		"has_more":                offset+len(parsed.Results.Data) < parsed.Results.Pagination.Total,
	})
}

func (s *Server) handleGowaGetChatMessages(w http.ResponseWriter, r *http.Request) {
	live, ok := s.liveGOWA()
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "not_live_mode"})
		return
	}
	jid, err := url.PathUnescape(chi.URLParam(r, "jid"))
	if err != nil || jid == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_jid"})
		return
	}
	deviceID := s.deviceParam(r)
	chatBrandID, _ := s.resolveBrandForDevice(r.Context(), deviceID)
	if p, ok := auth.PrincipalFromContext(r.Context()); ok && p.Role == "worker" {
		if !s.userHasBrandAccess(r.Context(), p, chatBrandID, true) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "cs_forbidden", "message": "Anda tidak memiliki akses CS untuk brand sesi ini"})
			return
		}
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))

	path := fmt.Sprintf("/chat/%s/messages?limit=%d&offset=%d", url.PathEscape(jid), limit, offset)
	code, raw, err := live.ProxyJSON(r.Context(), http.MethodGet, path, deviceID, nil)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "gowa_unreachable", "message": err.Error()})
		return
	}
	if code < 200 || code >= 300 {
		proxyWrite(w, code, raw)
		return
	}

	var parsed struct {
		Results struct {
			Data       []map[string]any `json:"data"`
			ChatInfo   map[string]any   `json:"chat_info"`
			Pagination map[string]any   `json:"pagination"`
		} `json:"results"`
	}
	_ = json.Unmarshal(raw, &parsed)

	// Reverse GOWA newest-first list into chronological order (oldest -> newest) for chat UI
	msgs := make([]map[string]any, len(parsed.Results.Data))
	msgIDs := make([]string, 0, len(parsed.Results.Data))
	for i, m := range parsed.Results.Data {
		msgs[len(parsed.Results.Data)-1-i] = m
		if idStr, ok := m["id"].(string); ok && idStr != "" {
			msgIDs = append(msgIDs, idStr)
		}
	}

	// Resolve quoted/replied messages from GOWA context_metadata + PostgreSQL fallback
	contactName := ""
	if parsed.Results.ChatInfo != nil {
		if nm, ok := parsed.Results.ChatInfo["name"].(string); ok {
			contactName = strings.TrimSpace(nm)
		}
	}
	s.attachQuotedMessages(r.Context(), deviceID, msgs, contactName)

	// Attach persistent reactions from PostgreSQL
	if len(msgIDs) > 0 {
		rxMap := make(map[string][]chatReactionRow, len(msgIDs))
		rrows, rerr := s.pool.Query(r.Context(), `
			SELECT device_id, chat_jid, message_id, sender_jid, sender_name, is_from_me, emoji, target_preview, reacted_at
			FROM chat_message_reactions
			WHERE device_id = $1 AND message_id = ANY($2::text[])
			ORDER BY reacted_at ASC
		`, deviceID, msgIDs)
		if rerr == nil {
			defer rrows.Close()
			for rrows.Next() {
				var rr chatReactionRow
				if rrows.Scan(&rr.DeviceID, &rr.ChatJID, &rr.MessageID, &rr.SenderJID, &rr.SenderName, &rr.IsFromMe, &rr.Emoji, &rr.TargetPreview, &rr.ReactedAt) == nil {
					rxMap[rr.MessageID] = append(rxMap[rr.MessageID], rr)
				}
			}
		}
		for _, m := range msgs {
			if idStr, ok := m["id"].(string); ok {
				if list, ok := rxMap[idStr]; ok {
					m["reactions"] = list
				} else {
					m["reactions"] = []chatReactionRow{}
				}
			}
		}
	}

	// Keep Panel 1 last-message preview cache fresh for this chat
	if len(msgs) > 0 {
		last := msgs[len(msgs)-1]
		strVal := func(k string) string {
			v, _ := last[k].(string)
			return v
		}
		fromMe, _ := last["is_from_me"].(bool)
		ts := parseGowaTime(strVal("timestamp"))
		if !ts.IsZero() {
			upsertChatLastMessage(r.Context(), s.pool, chatLastMsgRow{
				DeviceID:    deviceID,
				ChatJID:     jid,
				MessageID:   strVal("id"),
				SenderName:  strings.TrimSpace(strVal("sender_display_name")),
				IsFromMe:    fromMe,
				MediaType:   strings.TrimSpace(strVal("media_type")),
				Filename:    strings.TrimSpace(strVal("filename")),
				Content:     strVal("content"),
				MessageTime: ts,
			})
		}
	}

	// PostgreSQL CRM business overlay for this JID
	isGroup := strings.HasSuffix(strings.ToLower(strings.TrimSpace(jid)), "@g.us")
	var customerID, convID, aiMode string
	aiMode = "manual"
	err = s.pool.QueryRow(r.Context(), `
		SELECT c.id::text, COALESCE(cv.id::text, ''), COALESCE(cv.ai_mode, 'manual')
		FROM customers c LEFT JOIN conversations cv ON cv.customer_id = c.id
		WHERE c.wa_jid = $1 LIMIT 1
	`, jid).Scan(&customerID, &convID, &aiMode)
	if isGroup {
		aiMode = "manual"
	} else if (err != nil || convID == "") && s.isSessionAutoAIEnabled(r.Context(), deviceID) {
		aiMode = "auto"
	}

	orders := make([]map[string]any, 0)
	drafts := make([]map[string]any, 0)
	if err == nil && customerID != "" {
		if rows, qerr := s.pool.Query(r.Context(), `
			SELECT o.id, o.order_code, COALESCE(o.client_order_number, 0),
			       COALESCE(og.group_code, ''), COALESCE(o.group_position, 1),
			       COALESCE(o.topic, ''), o.page_count, COALESCE(o.special_instructions, ''),
			       COALESCE(o.missing_fields, '[]'::jsonb), COALESCE(o.version, 1), o.deadline_at,
			       o.title, o.status, o.payment_status,
			       COALESCE(a.status, 'pending_assignment') AS job_status,
			       o.net_amount, o.paid_amount, o.remaining_amount, o.needs_owner_price,
			       (o.approved_submission_id IS NOT NULL) AS has_approved_submission,
			       o.created_at
			FROM orders o
			LEFT JOIN assignments a ON a.order_id = o.id
			LEFT JOIN order_groups og ON og.id = o.group_id
			WHERE o.customer_id = $1 AND o.is_recorded = TRUE
			ORDER BY o.created_at DESC
			LIMIT 50
		`, customerID); qerr == nil {
			defer rows.Close()
			for rows.Next() {
				var oid uuid.UUID
				var codeS, groupCode, topic, specInstr, title, st, pst, jst string
				var cNum, gPos, ver int
				var pageCnt *int
				var dlAt *time.Time
				var rawMiss []byte
				var net, paid, rem int64
				var needsP, hasApproved bool
				var createdAt time.Time
				if rows.Scan(&oid, &codeS, &cNum, &groupCode, &gPos, &topic, &pageCnt, &specInstr, &rawMiss, &ver, &dlAt, &title, &st, &pst, &jst, &net, &paid, &rem, &needsP, &hasApproved, &createdAt) == nil {
					orders = append(orders, map[string]any{
						"id": oid, "order_code": codeS, "client_order_number": cNum, "client_order_label": formatClientOrderNumber(cNum),
						"group_code": groupCode, "group_position": gPos, "topic": topic, "page_count": pageCnt,
						"special_instructions": specInstr, "missing_fields": json.RawMessage(rawMiss), "version": ver, "deadline_at": dlAt,
						"title": title, "status": st,
						"payment_status": pst, "job_status": jst, "net_amount": net,
						"paid_amount": paid, "remaining_amount": rem,
						"needs_owner_price": needsP, "has_approved_submission": hasApproved,
						"created_at": createdAt,
					})
				}
			}
		}
		if convID != "" {
			if drows, derr := s.pool.Query(r.Context(), `
				SELECT id, intent, draft_reply, tokens_in, tokens_out, cost_idr, created_at
				FROM ai_runs WHERE conversation_id = $1 AND status = 'drafted' ORDER BY created_at DESC LIMIT 5
			`, convID); derr == nil {
				defer drows.Close()
				for drows.Next() {
					var did uuid.UUID
					var intent, reply string
					var ti, to int
					var cost int64
					var cat time.Time
					if drows.Scan(&did, &intent, &reply, &ti, &to, &cost, &cat) == nil {
						drafts = append(drafts, map[string]any{
							"id": did, "intent": intent, "draft_reply": reply,
							"tokens_in": ti, "tokens_out": to, "cost_idr": cost, "created_at": cat,
						})
					}
				}
			}
		}
	}

	archived := false
	if parsed.Results.ChatInfo != nil {
		if a, ok := parsed.Results.ChatInfo["archived"].(bool); ok {
			archived = a
		}
	}

	var pendingDraft *pendingDraftDTO
	var memoryResetAt *time.Time
	revisions := make([]conversationRevisionDTO, 0)
	if convID != "" {
		if parsedCID, perr := uuid.Parse(convID); perr == nil && parsedCID != uuid.Nil {
			pendingDraft = s.loadConversationPendingDraft(r.Context(), parsedCID)
			memoryResetAt = s.loadConversationMemoryResetAt(r.Context(), parsedCID)
			revisions = s.loadConversationRevisions(r.Context(), parsedCID)
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"device_id":       deviceID,
		"jid":             jid,
		"is_group":        strings.HasSuffix(jid, "@g.us"),
		"archived":        archived,
		"chat_info":       parsed.Results.ChatInfo,
		"messages":        msgs,
		"pagination":      parsed.Results.Pagination,
		"customer_id":     customerID,
		"conv_id":         convID,
		"ai_mode":         aiMode,
		"orders":          orders,
		"revisions":       revisions,
		"pending_draft":   pendingDraft,
		"memory_reset_at": memoryResetAt,
		"ai_drafts":       drafts,
	})
}

func (s *Server) ensureCustomerForJID(ctx context.Context, jid, displayName string) (custID, convID uuid.UUID, err error) {
	custID, convID, _, err = s.ensureCustomerForJIDWithDevice(ctx, "", jid, displayName)
	return custID, convID, err
}

func (s *Server) ensureCustomerForJIDWithDevice(ctx context.Context, deviceID, jid, displayName string) (custID, convID uuid.UUID, aiMode string, err error) {
	deviceID = strings.TrimSpace(deviceID)
	phone := strings.Split(jid, "@")[0]
	if strings.TrimSpace(displayName) == "" {
		displayName = phone
	}
	isGroup := strings.HasSuffix(strings.ToLower(strings.TrimSpace(jid)), "@g.us")
	var brandID uuid.UUID
	if deviceID != "" {
		brandID, _ = s.resolveBrandForDevice(ctx, deviceID)
	} else {
		brandID = s.ensureDefaultBrand(ctx)
	}
	err = s.pool.QueryRow(ctx, `SELECT id FROM customers WHERE wa_jid = $1 LIMIT 1`, jid).Scan(&custID)
	if err != nil {
		custID = uuid.New()
		_, err = s.pool.Exec(ctx, `
			INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed, latest_source)
			VALUES ($1,$2,$3,$4,$5,$6,'whatsapp')
		`, custID, brandID, jid, phone, displayName, strings.ToLower(strings.Split(displayName, " ")[0]))
		if err != nil {
			return uuid.Nil, uuid.Nil, "manual", err
		}
	}
	err = s.pool.QueryRow(ctx, `SELECT id, ai_mode FROM conversations WHERE customer_id = $1 LIMIT 1`, custID).Scan(&convID, &aiMode)
	if err != nil {
		convID = uuid.New()
		defaultMode := "manual"
		if !isGroup && deviceID != "" && s.isSessionAutoAIEnabled(ctx, deviceID) {
			defaultMode = "auto"
		}
		aiMode = defaultMode
		_, err = s.pool.Exec(ctx, `
			INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode, unread_count, chat_version)
			VALUES ($1,$2,$3,$4,$5,0,1)
		`, convID, brandID, deviceID, custID, defaultMode)
	} else if isGroup && aiMode != "manual" {
		aiMode = "manual"
		_, _ = s.pool.Exec(ctx, `UPDATE conversations SET ai_mode = 'manual', updated_at = NOW() WHERE id = $1`, convID)
	} else if deviceID != "" {
		_, _ = s.pool.Exec(ctx, `UPDATE conversations SET gateway_device_id = $2 WHERE id = $1 AND COALESCE(gateway_device_id, '') = ''`, convID, deviceID)
	}
	return custID, convID, aiMode, err
}

func (s *Server) handleGowaEnsureCustomer(w http.ResponseWriter, r *http.Request) {
	jid, _ := url.PathUnescape(chi.URLParam(r, "jid"))
	var req struct {
		Name     string `json:"name"`
		DeviceID string `json:"device_id"`
	}
	_ = readJSON(r, &req)
	dev := strings.TrimSpace(req.DeviceID)
	if dev == "" {
		dev = s.deviceParam(r)
	}
	custID, convID, aiMode, err := s.ensureCustomerForJIDWithDevice(r.Context(), dev, jid, req.Name)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"customer_id": custID, "conversation_id": convID, "ai_mode": aiMode})
}

func (s *Server) handleGowaSendText(w http.ResponseWriter, r *http.Request) {
	live, ok := s.liveGOWA()
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "not_live_mode"})
		return
	}
	jid, _ := url.PathUnescape(chi.URLParam(r, "jid"))
	var req struct {
		DeviceID       string `json:"device_id"`
		Message        string `json:"message"`
		ReplyMessageID string `json:"reply_message_id"`
		DisplayName    string `json:"display_name"`
	}
	if err := readJSON(r, &req); err != nil || strings.TrimSpace(req.Message) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "empty_message", "message": "Pesan tidak boleh kosong"})
		return
	}
	dev := req.DeviceID
	if dev == "" {
		dev = s.cfg.GowaDeviceID
	}
	payload := map[string]any{"phone": jid, "message": req.Message}
	if strings.TrimSpace(req.ReplyMessageID) != "" {
		payload["reply_message_id"] = strings.TrimSpace(req.ReplyMessageID)
	}
	code, raw, err := live.ProxyJSON(r.Context(), http.MethodPost, "/send/message", dev, payload)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "gowa_unreachable", "message": err.Error()})
		return
	}
	if code >= 200 && code < 300 {
		var parsed struct {
			Results struct {
				MessageID string `json:"message_id"`
			} `json:"results"`
		}
		_ = json.Unmarshal(raw, &parsed)
		// Save sent message ID in PostgreSQL so webhook echo does NOT trigger phone takeover
		if _, convID, cerr := s.ensureCustomerForJID(r.Context(), jid, req.DisplayName); cerr == nil && parsed.Results.MessageID != "" {
			_, _ = s.pool.Exec(r.Context(), `
				INSERT INTO messages (id, conversation_id, gateway_account, gateway_message_id, direction, origin, content_type, body, delivery_status, sent_at)
				VALUES ($1,$2,$3,$4,'outbound','owner_ui','text',$5,'sent',NOW())
				ON CONFLICT (gateway_account, gateway_message_id) WHERE gateway_message_id IS NOT NULL DO NOTHING
			`, uuid.New(), convID, dev, parsed.Results.MessageID, req.Message)
		}
		upsertChatLastMessage(r.Context(), s.pool, chatLastMsgRow{
			DeviceID:    dev,
			ChatJID:     jid,
			MessageID:   parsed.Results.MessageID,
			SenderName:  "Anda",
			IsFromMe:    true,
			Content:     req.Message,
			MessageTime: time.Now(),
		})
		s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{"event": "message", "device_id": dev, "chat_jid": jid, "message_id": parsed.Results.MessageID}}, "owner")
	}
	proxyWrite(w, code, raw)
}

func (s *Server) handleGowaSendMedia(w http.ResponseWriter, r *http.Request) {
	live, ok := s.liveGOWA()
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "not_live_mode"})
		return
	}
	jid, _ := url.PathUnescape(chi.URLParam(r, "jid"))
	maxBytes := int64(s.cfg.MaxUploadMB) * 1024 * 1024
	if maxBytes <= 0 {
		maxBytes = 25 * 1024 * 1024
	}
	if err := r.ParseMultipartForm(maxBytes + (1 << 20)); err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "file_too_large"})
		return
	}
	mediaType := strings.ToLower(strings.TrimSpace(r.FormValue("media_type")))
	if mediaType == "" {
		mediaType = "file"
	}
	endpoint := "/send/file"
	fieldName := "file"
	switch mediaType {
	case "image":
		endpoint = "/send/image"
		fieldName = "image"
	case "video":
		endpoint = "/send/video"
		fieldName = "video"
	case "audio":
		endpoint = "/send/audio"
		fieldName = "audio"
	case "sticker":
		endpoint = "/send/sticker"
		fieldName = "sticker"
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing_file", "message": "Pilih file media terlebih dahulu"})
		return
	}
	defer file.Close()

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("phone", jid)
	if capTxt := strings.TrimSpace(r.FormValue("caption")); capTxt != "" && mediaType != "audio" && mediaType != "sticker" {
		_ = mw.WriteField("caption", capTxt)
	}
	if repID := strings.TrimSpace(r.FormValue("reply_message_id")); repID != "" {
		_ = mw.WriteField("reply_message_id", repID)
	}
	if mediaType == "image" {
		rawBytes, rerr := io.ReadAll(io.LimitReader(file, maxBytes))
		if rerr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "copy_error"})
			return
		}
		sendBytes, sendName, sendMIME, cerr := ensureGowaSendableImage(r.Context(), rawBytes, hdr.Filename)
		if cerr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "image_convert_failed", "message": cerr.Error()})
			return
		}
		part, err := createMultipartFileWithMIME(mw, fieldName, sendName, sendMIME)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "multipart_error"})
			return
		}
		if _, err := part.Write(sendBytes); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "copy_error"})
			return
		}
	} else {
		part, err := mw.CreateFormFile(fieldName, hdr.Filename)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "multipart_error"})
			return
		}
		if _, err := io.Copy(part, io.LimitReader(file, maxBytes)); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "copy_error"})
			return
		}
	}
	_ = mw.Close()

	dev := strings.TrimSpace(r.FormValue("device_id"))
	if dev == "" {
		dev = s.cfg.GowaDeviceID
	}
	code, raw, err := live.ProxyMultipart(r.Context(), endpoint, dev, mw.FormDataContentType(), &buf)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "gowa_unreachable", "message": err.Error()})
		return
	}
	if code >= 200 && code < 300 {
		var mp struct {
			Results struct {
				MessageID string `json:"message_id"`
			} `json:"results"`
		}
		_ = json.Unmarshal(raw, &mp)
		upsertChatLastMessage(r.Context(), s.pool, chatLastMsgRow{
			DeviceID:    dev,
			ChatJID:     jid,
			MessageID:   mp.Results.MessageID,
			SenderName:  "Anda",
			IsFromMe:    true,
			MediaType:   mediaType,
			Filename:    hdr.Filename,
			Content:     strings.TrimSpace(r.FormValue("caption")),
			MessageTime: time.Now(),
		})
		s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{"event": "message", "device_id": dev, "chat_jid": jid}}, "owner")
	}
	proxyWrite(w, code, raw)
}

// --- Message Actions ---

func (s *Server) handleGowaMessageAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		live, ok := s.liveGOWA()
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "not_live_mode"})
			return
		}
		msgID := chi.URLParam(r, "message_id")
		var body map[string]any
		_ = readJSON(r, &body)
		if body == nil {
			body = map[string]any{}
		}
		dev := s.cfg.GowaDeviceID
		if d, ok := body["device_id"].(string); ok && d != "" {
			dev = d
			delete(body, "device_id")
		}
		endpoint := fmt.Sprintf("/message/%s/%s", url.PathEscape(msgID), action)
		code, raw, err := live.ProxyJSON(r.Context(), http.MethodPost, endpoint, dev, body)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "gowa_unreachable", "message": err.Error()})
			return
		}
		proxyWrite(w, code, raw)
	}
}

func sanitizeDownloadFilename(name, fallbackPath string) string {
	pick := strings.TrimSpace(name)
	if pick == "" {
		norm := strings.ReplaceAll(strings.TrimSpace(fallbackPath), "\\", "/")
		pick = path.Base(norm)
	}
	pick = strings.ReplaceAll(pick, "\\", "/")
	pick = path.Base(pick)
	var b strings.Builder
	for _, r := range pick {
		if r < 32 || r == 127 || r == '"' || r == ';' || r == '/' || r == '\\' {
			continue
		}
		b.WriteRune(r)
	}
	clean := strings.TrimSpace(b.String())
	if clean == "" || clean == "." || clean == ".." {
		return "download"
	}
	return clean
}

func formatContentDisposition(disposition, filename string) string {
	clean := sanitizeDownloadFilename(filename, "")
	var ascii strings.Builder
	for _, r := range clean {
		if r >= 32 && r <= 126 && r != '"' && r != '\\' && r != ';' {
			ascii.WriteRune(r)
		} else {
			ascii.WriteByte('_')
		}
	}
	asciiName := strings.TrimSpace(ascii.String())
	if asciiName == "" {
		asciiName = "download"
	}
	return fmt.Sprintf(`%s; filename="%s"; filename*=UTF-8''%s`, disposition, asciiName, url.PathEscape(clean))
}

func (s *Server) handleGowaMessageDownload(w http.ResponseWriter, r *http.Request) {
	live, ok := s.liveGOWA()
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "not_live_mode"})
		return
	}
	msgID := chi.URLParam(r, "message_id")
	phone := r.URL.Query().Get("phone")
	reqFilename := strings.TrimSpace(r.URL.Query().Get("filename"))
	dev := s.deviceParam(r)
	endpoint := fmt.Sprintf("/message/%s/download?phone=%s", url.PathEscape(msgID), url.QueryEscape(phone))
	code, raw, err := live.ProxyJSON(r.Context(), http.MethodGet, endpoint, dev, nil)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "gowa_unreachable", "message": err.Error()})
		return
	}
	if code >= 200 && code < 300 {
		var parsed map[string]any
		if json.Unmarshal(raw, &parsed) == nil {
			if res, ok := parsed["results"].(map[string]any); ok {
				fp, _ := res["file_path"].(string)
				fu, _ := res["file_url"].(string)
				fn, _ := res["filename"].(string)
				if norm, ok := normalizeGowaStaticPath(fp, fu); ok {
					dlName := reqFilename
					if dlName == "" {
						dlName = fn
					}
					dlName = sanitizeDownloadFilename(dlName, norm)
					proxyURL := rewriteStaticProxyURL(norm) + "&download=1&filename=" + url.QueryEscape(dlName)
					res["download_proxy_url"] = proxyURL
					res["download_filename"] = dlName
				}
			}
			b, _ := json.Marshal(parsed)
			proxyWrite(w, code, b)
			return
		}
	}
	proxyWrite(w, code, raw)
}

// --- Chat Controls (Pin, Archive, Mute, Labels) ---

func (s *Server) handleGowaChatAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		live, ok := s.liveGOWA()
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "not_live_mode"})
			return
		}
		jid, _ := url.PathUnescape(chi.URLParam(r, "jid"))
		var body map[string]any
		_ = readJSON(r, &body)
		if body == nil {
			body = map[string]any{}
		}
		dev := s.cfg.GowaDeviceID
		if d, ok := body["device_id"].(string); ok && d != "" {
			dev = d
			delete(body, "device_id")
		}
		endpoint := fmt.Sprintf("/chat/%s/%s", url.PathEscape(jid), action)
		code, raw, err := live.ProxyJSON(r.Context(), http.MethodPost, endpoint, dev, body)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "gowa_unreachable", "message": err.Error()})
			return
		}
		proxyWrite(w, code, raw)
	}
}

// autoUnarchiveChatIfArchived checks if a live WhatsApp chat is currently archived
// and automatically unarchives it when a new inbound message arrives.
func (s *Server) autoUnarchiveChatIfArchived(parentCtx context.Context, deviceID, chatJID string) {
	live, ok := s.liveGOWA()
	if !ok || strings.TrimSpace(chatJID) == "" || chatJID == "status@broadcast" {
		return
	}
	ctx, cancel := context.WithTimeout(parentCtx, 10*time.Second)
	defer cancel()

	dev := strings.TrimSpace(deviceID)
	if dev == "" {
		dev = s.cfg.GowaDeviceID
	}

	// Check current archive state first so we only hit /archive when actually needed.
	code, raw, err := live.ProxyJSON(ctx, http.MethodGet, "/chat/"+url.PathEscape(chatJID)+"/messages?limit=1", dev, nil)
	if err != nil || code < 200 || code >= 300 {
		return
	}
	var parsed struct {
		Results struct {
			ChatInfo struct {
				Archived bool `json:"archived"`
			} `json:"chat_info"`
		} `json:"results"`
	}
	if json.Unmarshal(raw, &parsed) != nil || !parsed.Results.ChatInfo.Archived {
		return
	}

	acode, _, aerr := live.ProxyJSON(ctx, http.MethodPost, "/chat/"+url.PathEscape(chatJID)+"/archive", dev, map[string]any{
		"archived": false,
	})
	if aerr != nil || acode < 200 || acode >= 300 {
		return
	}
	s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
		"event":     "chat.unarchived",
		"device_id": dev,
		"chat_jid":  chatJID,
	}}, "owner")
}

func (s *Server) handleGowaListLabels(w http.ResponseWriter, r *http.Request) {
	live, ok := s.liveGOWA()
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"results": map[string]any{"data": []any{}}})
		return
	}
	code, raw, err := live.ProxyJSON(r.Context(), http.MethodGet, "/labels", s.deviceParam(r), nil)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "gowa_unreachable", "message": err.Error()})
		return
	}
	proxyWrite(w, code, raw)
}

// --- Contacts, Check WA Number & Profile ---

func (s *Server) handleGowaListContacts(w http.ResponseWriter, r *http.Request) {
	live, ok := s.liveGOWA()
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"items": []any{}, "total": 0})
		return
	}
	dev := s.deviceParam(r)
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	code, raw, err := live.ProxyJSON(r.Context(), http.MethodGet, "/user/my/contacts", dev, nil)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "gowa_unreachable", "message": err.Error()})
		return
	}
	if code < 200 || code >= 300 {
		proxyWrite(w, code, raw)
		return
	}
	var parsed struct {
		Results struct {
			Data []struct {
				JID  string `json:"jid"`
				Name string `json:"name"`
			} `json:"data"`
		} `json:"results"`
	}
	_ = json.Unmarshal(raw, &parsed)
	filtered := make([]map[string]any, 0, 150)
	totalMatched := 0
	for _, c := range parsed.Results.Data {
		name := strings.TrimSpace(c.Name)
		if name == "" {
			name = strings.Split(c.JID, "@")[0]
		}
		if q != "" && !strings.Contains(strings.ToLower(name), q) && !strings.Contains(strings.ToLower(c.JID), q) {
			continue
		}
		totalMatched++
		if len(filtered) < 150 {
			filtered = append(filtered, map[string]any{"jid": c.JID, "name": name})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"device_id": dev,
		"items":     filtered,
		"total":     totalMatched,
	})
}

func (s *Server) handleGowaUserCheck(w http.ResponseWriter, r *http.Request) {
	live, ok := s.liveGOWA()
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "not_live_mode"})
		return
	}
	phone := strings.TrimSpace(r.URL.Query().Get("phone"))
	if phone == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing_phone"})
		return
	}
	code, raw, err := live.ProxyJSON(r.Context(), http.MethodGet, "/user/check?phone="+url.QueryEscape(phone), s.deviceParam(r), nil)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "gowa_unreachable", "message": err.Error()})
		return
	}
	proxyWrite(w, code, raw)
}

func (s *Server) handleGowaUserProfileUpdate(endpoint string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		live, ok := s.liveGOWA()
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "not_live_mode"})
			return
		}
		var body map[string]any
		if err := readJSON(r, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
			return
		}
		dev := s.cfg.GowaDeviceID
		if d, ok := body["device_id"].(string); ok && d != "" {
			dev = d
			delete(body, "device_id")
		}
		code, raw, err := live.ProxyJSON(r.Context(), http.MethodPost, endpoint, dev, body)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "gowa_unreachable", "message": err.Error()})
			return
		}
		proxyWrite(w, code, raw)
	}
}

// --- Quoted / Replied Message Resolution (GOWA context_metadata + DB fallback) ---

func parseGowaQuotedRef(m map[string]any) (repliedID, repliedSender string) {
	firstNonEmpty := func(src map[string]any, keys ...string) string {
		for _, k := range keys {
			if v, ok := src[k].(string); ok {
				if s := strings.TrimSpace(v); s != "" {
					return s
				}
			}
		}
		return ""
	}
	if cm := m["context_metadata"]; cm != nil {
		var meta map[string]any
		switch v := cm.(type) {
		case string:
			raw := strings.TrimSpace(v)
			if raw != "" {
				_ = json.Unmarshal([]byte(raw), &meta)
			}
		case map[string]any:
			meta = v
		}
		if len(meta) > 0 {
			repliedID = firstNonEmpty(meta, "replied_to_id", "quoted_message_id", "stanza_id")
			repliedSender = firstNonEmpty(meta, "replied_to_sender", "quoted_sender", "participant")
		}
	}
	if repliedID == "" {
		repliedID = firstNonEmpty(m, "replied_to_id", "quoted_message_id")
	}
	if repliedSender == "" {
		repliedSender = firstNonEmpty(m, "replied_to_sender", "quoted_sender")
	}
	return repliedID, repliedSender
}

func (s *Server) attachQuotedMessages(ctx context.Context, deviceID string, msgs []map[string]any, fallbackContactName string) {
	if len(msgs) == 0 {
		return
	}
	type quoteRef struct {
		targetID string
		sender   string
	}
	byID := make(map[string]map[string]any, len(msgs))
	refs := make([]quoteRef, len(msgs))
	needSelfDB := make([]string, 0)

	for i, m := range msgs {
		idStr, _ := m["id"].(string)
		idStr = strings.TrimSpace(idStr)
		if idStr != "" {
			byID[idStr] = m
		}
		rid, rsender := parseGowaQuotedRef(m)
		refs[i] = quoteRef{targetID: rid, sender: rsender}
		if rid == "" && idStr != "" {
			needSelfDB = append(needSelfDB, idStr)
		}
	}

	// Fallback 1: if GOWA omitted context_metadata on any message, check PostgreSQL messages.quoted_message_id.
	if s != nil && s.pool != nil && len(needSelfDB) > 0 {
		qrows, qerr := s.pool.Query(ctx, `
			SELECT m.gateway_message_id, q.gateway_message_id
			FROM messages m
			JOIN messages q ON q.id = m.quoted_message_id
			WHERE m.gateway_account = $1 AND m.gateway_message_id = ANY($2::text[])
			  AND COALESCE(q.gateway_message_id, '') <> ''
		`, deviceID, needSelfDB)
		if qerr == nil {
			dbSelfMap := make(map[string]string, len(needSelfDB))
			for qrows.Next() {
				var selfID, qGwID string
				if qrows.Scan(&selfID, &qGwID) == nil {
					dbSelfMap[selfID] = qGwID
				}
			}
			qrows.Close()
			for i, m := range msgs {
				if refs[i].targetID != "" {
					continue
				}
				if idStr, _ := m["id"].(string); idStr != "" {
					if qid, ok := dbSelfMap[strings.TrimSpace(idStr)]; ok {
						refs[i].targetID = qid
					}
				}
			}
		}
	}

	// Collect quoted message IDs not present in the current 50-message GOWA page.
	missingSet := make(map[string]struct{})
	for _, rf := range refs {
		if rf.targetID != "" {
			if _, ok := byID[rf.targetID]; !ok {
				missingSet[rf.targetID] = struct{}{}
			}
		}
	}

	type dbQuotedTarget struct {
		ID         string
		SenderName string
		IsFromMe   bool
		Content    string
		MediaType  string
		Filename   string
	}
	dbTargets := make(map[string]dbQuotedTarget, len(missingSet))
	if s != nil && s.pool != nil && len(missingSet) > 0 {
		missingIDs := make([]string, 0, len(missingSet))
		for id := range missingSet {
			missingIDs = append(missingIDs, id)
		}
		trows, terr := s.pool.Query(ctx, `
			SELECT m.gateway_message_id, m.direction, COALESCE(m.content_type, 'text'), COALESCE(m.body, ''),
			       COALESCE(c.name, ''), COALESCE(ca.filename, '')
			FROM messages m
			JOIN conversations cv ON cv.id = m.conversation_id
			JOIN customers c ON c.id = cv.customer_id
			LEFT JOIN chat_attachments ca ON ca.device_id = m.gateway_account AND ca.gateway_message_id = m.gateway_message_id
			WHERE m.gateway_account = $1 AND m.gateway_message_id = ANY($2::text[])
		`, deviceID, missingIDs)
		if terr == nil {
			for trows.Next() {
				var gwID, dir, ctype, body, cname, fname string
				if trows.Scan(&gwID, &dir, &ctype, &body, &cname, &fname) == nil {
					isMe := strings.EqualFold(dir, "outbound")
					sender := "Anda"
					if !isMe {
						sender = strings.TrimSpace(cname)
						if sender == "" {
							sender = strings.TrimSpace(fallbackContactName)
						}
						if sender == "" {
							sender = "Klien"
						}
					}
					mt := strings.ToLower(strings.TrimSpace(ctype))
					if mt == "text" {
						mt = ""
					}
					dbTargets[gwID] = dbQuotedTarget{
						ID:         gwID,
						SenderName: sender,
						IsFromMe:   isMe,
						Content:    body,
						MediaType:  mt,
						Filename:   fname,
					}
				}
			}
			trows.Close()
		}
	}

	cleanSenderPhone := func(jid string) string {
		j := strings.TrimSpace(jid)
		if j == "" || strings.HasSuffix(strings.ToLower(j), "@lid") {
			return ""
		}
		return strings.Split(strings.Split(j, "@")[0], ":")[0]
	}

	for i, m := range msgs {
		rf := refs[i]
		if rf.targetID == "" {
			continue
		}
		if target, ok := byID[rf.targetID]; ok {
			isMe, _ := target["is_from_me"].(bool)
			sender := "Anda"
			if !isMe {
				if dn, _ := target["sender_display_name"].(string); strings.TrimSpace(dn) != "" {
					sender = strings.TrimSpace(dn)
				} else if strings.TrimSpace(fallbackContactName) != "" {
					sender = strings.TrimSpace(fallbackContactName)
				} else if ph := cleanSenderPhone(rf.sender); ph != "" {
					sender = ph
				} else {
					sender = "Klien"
				}
			}
			content, _ := target["content"].(string)
			mediaType, _ := target["media_type"].(string)
			filename, _ := target["filename"].(string)
			m["quoted_message"] = map[string]any{
				"id":          rf.targetID,
				"sender_name": sender,
				"is_from_me":  isMe,
				"content":     content,
				"media_type":  strings.ToLower(strings.TrimSpace(mediaType)),
				"filename":    strings.TrimSpace(filename),
				"found":       true,
			}
			continue
		}
		if dt, ok := dbTargets[rf.targetID]; ok {
			m["quoted_message"] = map[string]any{
				"id":          dt.ID,
				"sender_name": dt.SenderName,
				"is_from_me":  dt.IsFromMe,
				"content":     dt.Content,
				"media_type":  dt.MediaType,
				"filename":    dt.Filename,
				"found":       true,
			}
			continue
		}
		m["quoted_message"] = map[string]any{
			"id":          rf.targetID,
			"sender_name": "Pesan sebelumnya",
			"is_from_me":  false,
			"content":     "Pesan sebelumnya (tidak ada di halaman ini)",
			"media_type":  "",
			"filename":    "",
			"found":       false,
		}
	}
}

// --- Safe /statics/ Media & QR Proxy ---

func (s *Server) handleGowaMediaProxy(w http.ResponseWriter, r *http.Request) {
	live, ok := s.liveGOWA()
	if !ok {
		http.NotFound(w, r)
		return
	}
	rawRel := strings.TrimSpace(r.URL.Query().Get("path"))
	rel, okPath := normalizeGowaStaticPath(rawRel, "")
	if !okPath {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_path"})
		return
	}
	resp, err := live.ProxyStream(r.Context(), rel, s.deviceParam(r))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "proxy_failed"})
		return
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	reqFilename := strings.TrimSpace(r.URL.Query().Get("filename"))
	if r.URL.Query().Get("download") == "1" || reqFilename != "" {
		dlName := sanitizeDownloadFilename(reqFilename, rel)
		w.Header().Set("Content-Disposition", formatContentDisposition("attachment", dlName))
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 25<<20))
}

// --- 1-Click Per-Session Auto-AI Toggle (Groups ALWAYS excluded) ---

const sessionAutoAISettingKey = "session_auto_ai"

func (s *Server) loadSessionAutoAIMap(ctx context.Context) map[string]bool {
	out := make(map[string]bool)
	if s.pool == nil {
		return out
	}
	var raw []byte
	if err := s.pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key = $1`, sessionAutoAISettingKey).Scan(&raw); err != nil || len(raw) == 0 {
		return out
	}
	_ = json.Unmarshal(raw, &out)
	return out
}

func (s *Server) isSessionAutoAIEnabled(ctx context.Context, deviceID string) bool {
	deviceID = strings.TrimSpace(deviceID)
	if deviceID == "" {
		return false
	}
	return s.loadSessionAutoAIMap(ctx)[deviceID]
}

func (s *Server) setSessionAutoAIState(ctx context.Context, deviceID string, enabled bool) error {
	deviceID = strings.TrimSpace(deviceID)
	m := s.loadSessionAutoAIMap(ctx)
	m[deviceID] = enabled
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_at)
		VALUES ($1, $2, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
	`, sessionAutoAISettingKey, b)
	return err
}

func (s *Server) handleGowaToggleSessionAutoAI(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	deviceID, _ := url.PathUnescape(chi.URLParam(r, "device_id"))
	deviceID = strings.TrimSpace(deviceID)
	if deviceID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_device_id", "message": "ID sesi wajib diisi"})
		return
	}
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	_ = readJSON(r, &req)
	enabled := !s.isSessionAutoAIEnabled(r.Context(), deviceID)
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	if err := s.setSessionAutoAIState(r.Context(), deviceID, enabled); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": "Gagal menyimpan status Auto AI sesi"})
		return
	}

	brandID, _ := s.resolveBrandForDevice(r.Context(), deviceID)
	targetMode := "manual"
	if enabled {
		targetMode = "auto"
	}

	tag, err := s.pool.Exec(r.Context(), `
		UPDATE conversations cv
		SET ai_mode = $1,
		    gateway_device_id = CASE WHEN COALESCE(cv.gateway_device_id, '') = '' THEN $2 ELSE cv.gateway_device_id END,
		    chat_version = cv.chat_version + 1,
		    updated_at = NOW()
		FROM customers c
		WHERE cv.customer_id = c.id
		  AND LOWER(c.wa_jid) NOT LIKE '%@g.us'
		  AND LOWER(c.wa_jid) <> 'status@broadcast'
		  AND (
		    cv.gateway_device_id = $2
		    OR (COALESCE(cv.gateway_device_id, '') = '' AND cv.brand_id = $3)
		  )
	`, targetMode, deviceID, brandID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": "Gagal memperbarui mode AI percakapan"})
		return
	}
	updatedCount := tag.RowsAffected()

	// Hard safety invariant: WhatsApp group chats MUST ALWAYS remain manual.
	_, _ = s.pool.Exec(r.Context(), `
		UPDATE conversations cv
		SET ai_mode = 'manual', updated_at = NOW()
		FROM customers c
		WHERE cv.customer_id = c.id
		  AND LOWER(c.wa_jid) LIKE '%@g.us'
		  AND cv.ai_mode <> 'manual'
	`)

	var groupCount int64
	_ = s.pool.QueryRow(r.Context(), `SELECT COUNT(*)::bigint FROM customers WHERE LOWER(wa_jid) LIKE '%@g.us'`).Scan(&groupCount)

	s.audit(r.Context(), p, "session.auto_ai_toggled", "gowa_device", deviceID, map[string]any{
		"enabled":               enabled,
		"updated_conversations": updatedCount,
		"group_chats_protected": groupCount,
	})
	s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
		"event":           "session_auto_ai",
		"device_id":       deviceID,
		"auto_ai_enabled": enabled,
	}}, "owner")

	msg := "Auto AI sesi dinonaktifkan — semua chat personal kembali ke mode Manual"
	if enabled {
		msg = "Auto AI sesi diaktifkan untuk semua chat personal (grup tetap nonaktif)"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"device_id":             deviceID,
		"auto_ai_enabled":       enabled,
		"ai_mode":               targetMode,
		"updated_conversations": updatedCount,
		"group_chats_protected": groupCount,
		"message":               msg,
	})
}
