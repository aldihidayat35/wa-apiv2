package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/ws"
)

type adminCopilotMsgDTO struct {
	ID             uuid.UUID                      `json:"id"`
	BrandID        uuid.UUID                      `json:"brand_id"`
	ConversationID uuid.UUID                      `json:"conversation_id"`
	Role           string                         `json:"role"`
	Content        string                         `json:"content"`
	ProposedAction *ai.AdminCopilotProposedAction `json:"proposed_action,omitempty"`
	ActionStatus   string                         `json:"action_status"`
	AppliedRefType string                         `json:"applied_ref_type,omitempty"`
	AppliedRefID   *uuid.UUID                     `json:"applied_ref_id,omitempty"`
	ModelID        string                         `json:"model_id,omitempty"`
	TokensIn       int                            `json:"tokens_in,omitempty"`
	TokensOut      int                            `json:"tokens_out,omitempty"`
	CostIDR        int64                          `json:"cost_idr,omitempty"`
	CreatedAt      time.Time                      `json:"created_at"`
}

func questionRequestsImageAnalysis(q string) bool {
	s := strings.ToLower(strings.TrimSpace(q))
	if s == "" {
		return false
	}
	keywords := []string{
		"gambar", "screenshot", "tangkap layar", "tangkapan layar",
		"foto", "bukti transfer", "bukti bayar", "bukti tf", "lampiran gambar",
		"baca gambar", "cek gambar", "lihat gambar", "analisa gambar", "analisis gambar",
		"image", " ss ", " ss?", " ss.", "cek ss", "lihat ss", "baca ss",
	}
	padded := " " + s + " "
	for _, kw := range keywords {
		if strings.Contains(padded, kw) {
			return true
		}
	}
	return s == "ss"
}

func nonEmptyStr(val, fallback string) string {
	if s := strings.TrimSpace(val); s != "" {
		return s
	}
	return fallback
}

func truncateUTF8(s string, maxChars int) string {
	s = strings.TrimSpace(s)
	if maxChars <= 0 || utf8.RuneCountInString(s) <= maxChars {
		return s
	}
	return string([]rune(s)[:maxChars]) + "…"
}

func (s *Server) resolveAdminCopilotConversation(
	ctx context.Context,
	convIDStr, deviceID, jid string,
	createIfMissing bool,
) (brandID, custID, convID uuid.UUID, waJID, custName, custPhone, devID string, err error) {
	devID = strings.TrimSpace(deviceID)
	waJID = strings.TrimSpace(jid)

	if cidStr := strings.TrimSpace(convIDStr); cidStr != "" {
		parsed, perr := uuid.Parse(cidStr)
		if perr != nil {
			return uuid.Nil, uuid.Nil, uuid.Nil, "", "", "", devID, fmt.Errorf("invalid_conversation_id")
		}
		qerr := s.pool.QueryRow(ctx, `
			SELECT cv.id, cv.brand_id, cv.customer_id, COALESCE(cv.gateway_device_id, ''),
			       COALESCE(c.wa_jid, ''), COALESCE(c.name, ''), COALESCE(c.phone, '')
			FROM conversations cv
			JOIN customers c ON c.id = cv.customer_id
			WHERE cv.id = $1
		`, parsed).Scan(&convID, &brandID, &custID, &devID, &waJID, &custName, &custPhone)
		if qerr != nil {
			return uuid.Nil, uuid.Nil, uuid.Nil, "", "", "", "", fmt.Errorf("conversation_not_found")
		}
		return brandID, custID, convID, waJID, custName, custPhone, devID, nil
	}

	if waJID == "" {
		return uuid.Nil, uuid.Nil, uuid.Nil, "", "", "", devID, fmt.Errorf("conversation_or_jid_required")
	}

	qerr := s.pool.QueryRow(ctx, `
		SELECT cv.id, cv.brand_id, cv.customer_id, COALESCE(cv.gateway_device_id, ''),
		       COALESCE(c.name, ''), COALESCE(c.phone, '')
		FROM customers c
		JOIN conversations cv ON cv.customer_id = c.id
		WHERE c.wa_jid = $1
		ORDER BY (CASE WHEN cv.gateway_device_id = $2 THEN 0 ELSE 1 END), cv.updated_at DESC
		LIMIT 1
	`, waJID, devID).Scan(&convID, &brandID, &custID, &devID, &custName, &custPhone)
	if qerr == nil {
		if devID == "" {
			devID = strings.TrimSpace(deviceID)
		}
		return brandID, custID, convID, waJID, custName, custPhone, devID, nil
	}

	if !createIfMissing {
		return uuid.Nil, uuid.Nil, uuid.Nil, waJID, "", strings.Split(waJID, "@")[0], devID, nil
	}

	displayName := strings.Split(waJID, "@")[0]
	cid, cvid, _, eerr := s.ensureCustomerForJIDWithDevice(ctx, devID, waJID, displayName)
	if eerr != nil {
		return uuid.Nil, uuid.Nil, uuid.Nil, "", "", "", "", eerr
	}
	_ = s.pool.QueryRow(ctx, `SELECT brand_id, COALESCE(gateway_device_id, '') FROM conversations WHERE id = $1`, cvid).Scan(&brandID, &devID)
	_ = s.pool.QueryRow(ctx, `SELECT COALESCE(name, ''), COALESCE(phone, '') FROM customers WHERE id = $1`, cid).Scan(&custName, &custPhone)
	if brandID == uuid.Nil {
		brandID, _ = s.resolveBrandForDevice(ctx, devID)
	}
	return brandID, cid, cvid, waJID, custName, custPhone, devID, nil
}

type copilotMergedMsg struct {
	Key        string
	Timestamp  time.Time
	Sender     string
	Body       string
	Attachment string
	MediaType  string
	GWMsgID    string
	SourcePath string
	Filename   string
}

func (s *Server) buildAdminCopilotContext(
	ctx context.Context,
	brandID, custID, convID uuid.UUID,
	devID, waJID, custName, question string,
) (ai.AdminCopilotRequest, int, error) {
	brandName, _ := s.loadBrandNameAndColor(ctx, brandID)
	req := ai.AdminCopilotRequest{
		BrandName:     brandName,
		CustomerLabel: strings.TrimSpace(custName),
		Question:      strings.TrimSpace(question),
	}

	mergedMap := make(map[string]*copilotMergedMsg)
	addMsg := func(m copilotMergedMsg) {
		key := m.Key
		if key == "" {
			key = fmt.Sprintf("%d:%s:%s", m.Timestamp.Unix(), m.Sender, truncateUTF8(m.Body, 24))
		}
		if prev, ok := mergedMap[key]; ok {
			if strings.TrimSpace(prev.Body) == "" && strings.TrimSpace(m.Body) != "" {
				prev.Body = m.Body
			}
			if prev.Attachment == "" && m.Attachment != "" {
				prev.Attachment = m.Attachment
			}
			if prev.SourcePath == "" && m.SourcePath != "" {
				prev.SourcePath = m.SourcePath
			}
			if prev.MediaType == "" && m.MediaType != "" {
				prev.MediaType = m.MediaType
			}
			if prev.Filename == "" && m.Filename != "" {
				prev.Filename = m.Filename
			}
			if prev.Timestamp.IsZero() && !m.Timestamp.IsZero() {
				prev.Timestamp = m.Timestamp
			}
			return
		}
		cp := m
		mergedMap[key] = &cp
	}

	// 1. Local DB messages (up to 80 newest)
	mrows, merr := s.pool.Query(ctx, `
		SELECT COALESCE(gateway_message_id, ''), direction, COALESCE(content_type, 'text'),
		       COALESCE(body, ''), created_at
		FROM messages
		WHERE conversation_id = $1
		ORDER BY created_at DESC
		LIMIT 80
	`, convID)
	if merr == nil {
		for mrows.Next() {
			var gwID, dir, ctype, body string
			var ts time.Time
			if mrows.Scan(&gwID, &dir, &ctype, &body, &ts) == nil {
				sender := "Klien"
				if dir == "outbound" {
					sender = "Admin"
				}
				att := ""
				if ctype != "" && ctype != "text" {
					att = "[" + ctype + "]"
				}
				addMsg(copilotMergedMsg{
					Key:        strings.TrimSpace(gwID),
					Timestamp:  ts,
					Sender:     sender,
					Body:       strings.TrimSpace(body),
					Attachment: att,
					MediaType:  ctype,
					GWMsgID:    strings.TrimSpace(gwID),
				})
			}
		}
		mrows.Close()
	}

	// 2. Live GOWA messages (limit=80) to cover legacy chats not stored in local DB
	if live, ok := s.liveGOWA(); ok && strings.TrimSpace(waJID) != "" {
		gctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		ep := fmt.Sprintf("/chat/%s/messages?limit=80", url.PathEscape(waJID))
		code, raw, err := live.ProxyJSON(gctx, http.MethodGet, ep, devID, nil)
		cancel()
		if err == nil && code >= 200 && code < 300 {
			var parsed struct {
				Results struct {
					Data []map[string]any `json:"data"`
				} `json:"results"`
			}
			if json.Unmarshal(raw, &parsed) == nil {
				strOf := func(m map[string]any, keys ...string) string {
					for _, k := range keys {
						if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
							return strings.TrimSpace(v)
						}
					}
					return ""
				}
				for _, item := range parsed.Results.Data {
					gwID := strOf(item, "id")
					fromMe, _ := item["is_from_me"].(bool)
					sender := "Klien"
					if fromMe {
						sender = "Admin"
					}
					body := strOf(item, "content", "body", "caption")
					mType := strings.ToLower(strOf(item, "media_type"))
					fn := strOf(item, "filename", "file_name")
					fp := strOf(item, "file_path", "media_path", "url")
					if strings.HasPrefix(fp, "statics/") {
						fp = "/" + fp
					}
					att := ""
					if mType != "" || fn != "" {
						if fn != "" {
							att = fmt.Sprintf("[%s: %s]", nonEmptyStr(mType, "file"), fn)
						} else {
							att = "[" + mType + "]"
						}
					}
					ts := parseGowaTime(strOf(item, "timestamp"))
					addMsg(copilotMergedMsg{
						Key:        gwID,
						Timestamp:  ts,
						Sender:     sender,
						Body:       body,
						Attachment: att,
						MediaType:  mType,
						GWMsgID:    gwID,
						SourcePath: fp,
						Filename:   fn,
					})
				}
			}
		}
	}

	mergedList := make([]*copilotMergedMsg, 0, len(mergedMap))
	for _, v := range mergedMap {
		if strings.TrimSpace(v.Body) == "" && strings.TrimSpace(v.Attachment) == "" {
			continue
		}
		mergedList = append(mergedList, v)
	}
	sort.Slice(mergedList, func(i, j int) bool {
		return mergedList[i].Timestamp.Before(mergedList[j].Timestamp)
	})
	if len(mergedList) > 80 {
		mergedList = mergedList[len(mergedList)-80:]
	}
	for _, m := range mergedList {
		tStr := ""
		if !m.Timestamp.IsZero() {
			tStr = m.Timestamp.In(time.FixedZone("WIB", 7*3600)).Format("02/01 15:04")
		}
		req.ChatMessages = append(req.ChatMessages, ai.AdminCopilotChatLine{
			Sender:     m.Sender,
			Time:       tStr,
			Body:       truncateUTF8(m.Body, 800),
			Attachment: m.Attachment,
		})
	}

	// 3. Extracted document texts from chat_attachments (0 tokens!)
	seenDocMsgIDs := make(map[string]bool)
	totalDocChars := 0
	const maxTotalDocChars = 9000
	arows, aerr := s.pool.Query(ctx, `
		SELECT gateway_message_id, COALESCE(filename, ''), COALESCE(detected_kind, media_type),
		       extracted_pages, COALESCE(comments_text, '')
		FROM chat_attachments
		WHERE conversation_id = $1
		  AND processing_status IN ('complete', 'partial')
		ORDER BY received_at DESC
		LIMIT 6
	`, convID)
	if aerr == nil {
		for arows.Next() {
			var gwID, fn, kind, comments string
			var rawPages []byte
			if arows.Scan(&gwID, &fn, &kind, &rawPages, &comments) != nil {
				continue
			}
			seenDocMsgIDs[gwID] = true
			if totalDocChars >= maxTotalDocChars {
				continue
			}
			var pages []AttachmentPage
			_ = json.Unmarshal(rawPages, &pages)
			var sb strings.Builder
			for _, pg := range pages {
				if strings.TrimSpace(pg.Text) != "" {
					sb.WriteString(strings.TrimSpace(pg.Text))
					sb.WriteString("\n")
				}
				if sb.Len() > 3000 {
					break
				}
			}
			if strings.TrimSpace(comments) != "" {
				sb.WriteString("\n[Komentar Dokumen]: ")
				sb.WriteString(strings.TrimSpace(comments))
			}
			excerpt := truncateUTF8(sb.String(), 3000)
			if excerpt != "" {
				req.Documents = append(req.Documents, ai.AdminCopilotDocument{
					Filename: nonEmptyStr(fn, kind),
					Kind:     kind,
					Excerpt:  excerpt,
				})
				totalDocChars += utf8.RuneCountInString(excerpt)
			}
		}
		arows.Close()
	}

	// Best-effort 0-token local extraction for up to 2 recent live GOWA doc attachments not yet cached in DB
	if _, isLive := s.liveGOWA(); isLive && totalDocChars < maxTotalDocChars {
		docCount := 0
		for i := len(mergedList) - 1; i >= 0 && docCount < 2 && totalDocChars < maxTotalDocChars; i-- {
			m := mergedList[i]
			if m.GWMsgID == "" || seenDocMsgIDs[m.GWMsgID] {
				continue
			}
			mt := strings.ToLower(m.MediaType)
			fnLow := strings.ToLower(m.Filename)
			isDoc := mt == "document" || mt == "file" || strings.HasSuffix(fnLow, ".docx") || strings.HasSuffix(fnLow, ".pdf") || strings.HasSuffix(fnLow, ".txt")
			if !isDoc {
				continue
			}
			dctx, cancel := context.WithTimeout(ctx, 12*time.Second)
			rawBytes, derr := s.downloadAndReadGowaAttachment(dctx, devID, waJID, m.GWMsgID, m.SourcePath)
			cancel()
			if derr != nil || len(rawBytes) == 0 {
				continue
			}
			docCount++
			ectx, ecancel := context.WithTimeout(ctx, 10*time.Second)
			extRes := extractChatFileLocally(ectx, rawBytes, m.Filename, "")
			ecancel()
			var sb strings.Builder
			for _, pg := range extRes.Pages {
				if strings.TrimSpace(pg.Text) != "" {
					sb.WriteString(strings.TrimSpace(pg.Text))
					sb.WriteString("\n")
				}
				if sb.Len() > 2800 {
					break
				}
			}
			if strings.TrimSpace(extRes.CommentsText) != "" {
				sb.WriteString("\n[Komentar Dokumen]: ")
				sb.WriteString(strings.TrimSpace(extRes.CommentsText))
			}
			excerpt := truncateUTF8(sb.String(), 2800)
			if excerpt != "" {
				req.Documents = append(req.Documents, ai.AdminCopilotDocument{
					Filename: nonEmptyStr(m.Filename, extRes.DetectedKind),
					Kind:     extRes.DetectedKind,
					Excerpt:  excerpt,
				})
				totalDocChars += utf8.RuneCountInString(excerpt)
			}
		}
	}

	// 4. On-demand Vision (STRICTLY when admin asks about images/screenshots)
	visionRead := 0
	if questionRequestsImageAnalysis(question) {
		eff := s.loadEffectiveAIConfig(ctx)
		if eff.APIKey != "" || s.visionImageAnalyzer != nil {
			type imgCandidate struct {
				GWMsgID    string
				SourcePath string
				Filename   string
				Caption    string
			}
			cands := make([]imgCandidate, 0, 2)
			for i := len(mergedList) - 1; i >= 0 && len(cands) < 2; i-- {
				m := mergedList[i]
				mt := strings.ToLower(m.MediaType)
				fnLow := strings.ToLower(m.Filename)
				isImg := mt == "image" || strings.HasSuffix(fnLow, ".jpg") || strings.HasSuffix(fnLow, ".jpeg") || strings.HasSuffix(fnLow, ".png") || strings.HasSuffix(fnLow, ".webp")
				if isImg && m.GWMsgID != "" {
					cands = append(cands, imgCandidate{
						GWMsgID:    m.GWMsgID,
						SourcePath: m.SourcePath,
						Filename:   m.Filename,
						Caption:    m.Body,
					})
				}
			}
			for idx, cand := range cands {
				dctx, cancel := context.WithTimeout(ctx, 12*time.Second)
				imgBytes, derr := s.downloadAndReadGowaAttachment(dctx, devID, waJID, cand.GWMsgID, cand.SourcePath)
				cancel()
				if derr != nil || len(imgBytes) == 0 {
					continue
				}
				mime := http.DetectContentType(imgBytes)
				var vRes ai.VisionImageResult
				vStart := time.Now()
				if s.visionImageAnalyzer != nil {
					vRes = s.visionImageAnalyzer(ctx, imgBytes, mime, cand.Caption, question)
				} else {
					vResolved := s.resolveAIModelForFeature(ctx, "vision_general", "")
					prov := vResolved.NewLiveProvider()
					vRes = prov.AnalyzeGeneralImage(ctx, imgBytes, mime, cand.Caption, question)
				}
				vLat := int(time.Since(vStart).Milliseconds())
				if vRes.Analyzed || vRes.Error != "" {
					st := "sent"
					if !vRes.Analyzed {
						st = "failed"
					}
					cp := convID
					s.recordAIUsage(ctx, aiUsageRecord{
						BrandID:        brandID,
						ConversationID: &cp,
						ModelID:        nonEmptyStr(vRes.ModelID, eff.Model),
						PromptVersion:  "admin-copilot-vision-v1",
						UsagePurpose:   "vision_general_image",
						UsageDetail:    fmt.Sprintf("Vision Asisten Admin · gambar #%d", idx+1),
						Intent:         "admin_copilot_vision",
						DraftReply:     truncateUTF8(vRes.Summary, 400),
						TokensIn:       vRes.TokensIn,
						TokensOut:      vRes.TokensOut,
						CostIDR:        vRes.CostIDR,
						LatencyMS:      vLat,
						Status:         st,
						ErrorMessage:   vRes.Error,
					})
				}
				if vRes.Analyzed {
					visionRead++
					note := fmt.Sprintf("Gambar %s: %s", nonEmptyStr(cand.Filename, fmt.Sprintf("#%d", idx+1)), strings.TrimSpace(vRes.Summary))
					if strings.TrimSpace(vRes.ExtractedText) != "" {
						note += " | Teks: " + truncateUTF8(vRes.ExtractedText, 1200)
					}
					req.VisionNotes = append(req.VisionNotes, note)
				}
			}
		}
	}

	// 5. Existing orders for this customer in this brand
	orows, oerr := s.pool.Query(ctx, `
		SELECT id, order_code, title, status, payment_status, net_amount, paid_amount, COALESCE(is_recorded, TRUE), COALESCE(summary_text, '')
		FROM orders
		WHERE brand_id = $1 AND customer_id = $2
		ORDER BY created_at DESC
		LIMIT 10
	`, brandID, custID)
	if oerr == nil {
		for orows.Next() {
			var osum ai.AdminCopilotOrderSummary
			var oid uuid.UUID
			if orows.Scan(&oid, &osum.OrderCode, &osum.Title, &osum.Status, &osum.PaymentStatus, &osum.NetAmount, &osum.PaidAmount, &osum.IsRecorded, &osum.SummaryText) == nil {
				osum.OrderID = oid.String()
				osum.SummaryText = truncateUTF8(osum.SummaryText, 400)
				req.ExistingOrders = append(req.ExistingOrders, osum)
			}
		}
		orows.Close()
	}

	// 6. Existing revisions for this conversation
	rrows, rerr := s.pool.Query(ctx, `
		SELECT id, order_id, COALESCE(title, 'Revisi Pesanan'), status, revision_summary, COALESCE(deadline_note, '')
		FROM revision_approval_requests
		WHERE conversation_id = $1 AND status IN ('pending', 'approved', 'completed')
		ORDER BY created_at DESC
		LIMIT 10
	`, convID)
	if rerr == nil {
		for rrows.Next() {
			var rv ai.AdminCopilotRevisionSummary
			var rid uuid.UUID
			var oid *uuid.UUID
			if rrows.Scan(&rid, &oid, &rv.Title, &rv.Status, &rv.RevisionSummary, &rv.DeadlineNote) == nil {
				rv.RevisionID = rid.String()
				if oid != nil {
					rv.OrderID = oid.String()
				}
				rv.RevisionSummary = truncateUTF8(rv.RevisionSummary, 400)
				req.ExistingRevs = append(req.ExistingRevs, rv)
			}
		}
		rrows.Close()
	}

	// 7. Brand catalog services
	srows, serr := s.pool.Query(ctx, `
		SELECT id, code, name, base_price, is_fixed_price, COALESCE(revision_limit, 1), is_active
		FROM services
		WHERE brand_id = $1
		ORDER BY is_active DESC, name ASC
		LIMIT 40
	`, brandID)
	if serr == nil {
		for srows.Next() {
			var svc ai.AdminCopilotServiceCatalog
			var sid uuid.UUID
			if srows.Scan(&sid, &svc.Code, &svc.Name, &svc.BasePrice, &svc.IsFixedPrice, &svc.FreeRevLimit, &svc.IsActive) == nil {
				svc.ServiceID = sid.String()
				req.CatalogServices = append(req.CatalogServices, svc)
			}
		}
		srows.Close()
	}

	// 8. Recent copilot conversation history (last 10 turns)
	hrows, herr := s.pool.Query(ctx, `
		SELECT role, content
		FROM admin_copilot_messages
		WHERE conversation_id = $1
		ORDER BY created_at DESC
		LIMIT 10
	`, convID)
	if herr == nil {
		turns := make([]ai.AdminCopilotHistoryTurn, 0, 10)
		for hrows.Next() {
			var t ai.AdminCopilotHistoryTurn
			if hrows.Scan(&t.Role, &t.Content) == nil {
				t.Content = truncateUTF8(t.Content, 800)
				turns = append(turns, t)
			}
		}
		hrows.Close()
		for i := len(turns) - 1; i >= 0; i-- {
			req.CopilotHistory = append(req.CopilotHistory, turns[i])
		}
	}

	return req, visionRead, nil
}

func (s *Server) handleListAdminCopilotMessages(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, _, convID, _, _, _, _, err := s.resolveAdminCopilotConversation(
		ctx,
		r.URL.Query().Get("conversation_id"),
		r.URL.Query().Get("device_id"),
		r.URL.Query().Get("jid"),
		false,
	)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if convID == uuid.Nil {
		writeJSON(w, http.StatusOK, map[string]any{"conversation_id": "", "messages": []adminCopilotMsgDTO{}})
		return
	}
	rows, qerr := s.pool.Query(ctx, `
		SELECT id, brand_id, conversation_id, role, content, proposed_action, action_status,
		       applied_ref_type, applied_ref_id, model_id, tokens_in, tokens_out, cost_idr, created_at
		FROM admin_copilot_messages
		WHERE conversation_id = $1
		ORDER BY created_at ASC
		LIMIT 100
	`, convID)
	if qerr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": qerr.Error()})
		return
	}
	defer rows.Close()
	items := make([]adminCopilotMsgDTO, 0)
	for rows.Next() {
		var it adminCopilotMsgDTO
		var rawAction []byte
		if rows.Scan(&it.ID, &it.BrandID, &it.ConversationID, &it.Role, &it.Content, &rawAction, &it.ActionStatus,
			&it.AppliedRefType, &it.AppliedRefID, &it.ModelID, &it.TokensIn, &it.TokensOut, &it.CostIDR, &it.CreatedAt) == nil {
			if len(rawAction) > 0 && string(rawAction) != "null" {
				var act ai.AdminCopilotProposedAction
				if json.Unmarshal(rawAction, &act) == nil && act.Type != "" {
					it.ProposedAction = &act
				}
			}
			items = append(items, it)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"conversation_id": convID, "messages": items})
}

func (s *Server) handleClearAdminCopilotMessages(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, _, convID, _, _, _, _, err := s.resolveAdminCopilotConversation(
		ctx,
		r.URL.Query().Get("conversation_id"),
		r.URL.Query().Get("device_id"),
		r.URL.Query().Get("jid"),
		false,
	)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if convID != uuid.Nil {
		_, _ = s.pool.Exec(ctx, `DELETE FROM admin_copilot_messages WHERE conversation_id = $1`, convID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"cleared": true, "conversation_id": convID})
}

func (s *Server) handleAskAdminCopilot(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	var req struct {
		ConversationID string `json:"conversation_id"`
		DeviceID       string `json:"device_id"`
		JID            string `json:"jid"`
		Question       string `json:"question"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	question := strings.TrimSpace(req.Question)
	if question == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "empty_question", "message": "Pertanyaan tidak boleh kosong."})
		return
	}

	ctx := r.Context()
	brandID, custID, convID, waJID, custName, custPhone, devID, err := s.resolveAdminCopilotConversation(
		ctx, req.ConversationID, req.DeviceID, req.JID, true,
	)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "message": "Percakapan tidak ditemukan."})
		return
	}

	aiReq, visionRead, err := s.buildAdminCopilotContext(ctx, brandID, custID, convID, devID, waJID, custName, question)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "context_error", "message": err.Error()})
		return
	}

	resolved := s.resolveAIModelForFeature(ctx, "admin_copilot", "")
	aiReq.ReasoningEffort = resolved.ReasoningEffort

	copTraceID := s.startAITrace(ctx, aiTraceStartParams{
		BrandID:        brandID,
		DeviceID:       devID,
		ConversationID: convID,
		CustomerName:   custName,
		CustomerPhone:  custPhone,
		WAJID:          waJID,
		Kind:           "admin_copilot",
		Title:          "Copilot Admin · " + truncateTraceText(question, 50),
		ModelID:        resolved.ModelID,
		InputPreview:   question,
	})
	s.traceStepStart(ctx, copTraceID, "thinking", "thinking", "Analisis Copilot Admin ("+resolved.ModelID+")", "Membaca konteks chat & order")

	callStart := time.Now()
	var aiResp ai.AdminCopilotResponse
	if s.adminCopilotFn != nil {
		aiResp, err = s.adminCopilotFn(ctx, aiReq)
	} else {
		if !resolved.HasCredentials() {
			s.traceStepUpdate(ctx, copTraceID, "thinking", "failed", "API Key model AI belum dikonfigurasi")
			s.finishAITrace(ctx, copTraceID, "failed", "", "API Key model AI belum dikonfigurasi")
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "ai_not_configured", "message": "API Key model AI belum dikonfigurasi."})
			return
		}
		prov := resolved.NewLiveProvider()
		aiResp, err = prov.AnalyzeAdminCopilotQuery(ctx, aiReq)
	}
	latencyMS := int(time.Since(callStart).Milliseconds())

	convPtr := convID
	if err != nil {
		s.traceStepUpdate(ctx, copTraceID, "thinking", "failed", err.Error())
		s.finishAITrace(ctx, copTraceID, "failed", "", err.Error())
		s.recordAIUsage(ctx, aiUsageRecord{
			BrandID:        brandID,
			ConversationID: &convPtr,
			ModelID:        resolved.ModelID,
			PromptVersion:  "admin-copilot-v1",
			UsagePurpose:   "admin_copilot",
			UsageDetail:    "Gagal analisis · " + truncateUTF8(question, 60),
			Intent:         "admin_copilot_query",
			LatencyMS:      latencyMS,
			Status:         "failed",
			ErrorMessage:   err.Error(),
		})
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "ai_failed", "message": "Gagal menghubungi Asisten AI: " + err.Error()})
		return
	}

	s.traceStepUpdate(ctx, copTraceID, "thinking", "done", fmt.Sprintf("%d→%d tok", aiResp.TokensIn, aiResp.TokensOut))
	s.traceSetMeta(ctx, copTraceID, func(d *aiLiveTraceDTO) {
		d.ModelID = nonEmptyStr(aiResp.ModelID, resolved.ModelID)
		d.TokensIn = aiResp.TokensIn
		d.TokensOut = aiResp.TokensOut
		d.CostIDR = aiResp.CostIDR
		d.Intent = "admin_copilot_query"
	})
	s.finishAITrace(ctx, copTraceID, "completed", aiResp.Answer, "")

	s.recordAIUsage(ctx, aiUsageRecord{
		BrandID:        brandID,
		ConversationID: &convPtr,
		ModelID:        nonEmptyStr(aiResp.ModelID, resolved.ModelID),
		PromptVersion:  "admin-copilot-v1",
		UsagePurpose:   "admin_copilot",
		UsageDetail:    "Asisten AI Admin · " + truncateUTF8(question, 60),
		Intent:         "admin_copilot_query",
		DraftReply:     truncateUTF8(aiResp.Answer, 400),
		TokensIn:       aiResp.TokensIn,
		TokensOut:      aiResp.TokensOut,
		CostIDR:        aiResp.CostIDR,
		LatencyMS:      latencyMS,
		Status:         "sent",
	})

	// Sanitize proposed_action before saving
	var cleanAction *ai.AdminCopilotProposedAction
	actionStatus := "none"
	if aiResp.ProposedAction != nil {
		a := *aiResp.ProposedAction
		a.Type = strings.TrimSpace(strings.ToLower(a.Type))
		switch a.Type {
		case "record_revision":
			a.Title = nonEmptyStr(strings.TrimSpace(a.Title), "Revisi Pesanan")
			a.RevisionSummary = s.stripWorkerUnsafePII(ctx, a.RevisionSummary, custName, custPhone)
			a.DeadlineNote = strings.TrimSpace(a.DeadlineNote)
			a.AttachedFilename = strings.TrimSpace(a.AttachedFilename)
			if oid, oerr := uuid.Parse(strings.TrimSpace(a.OrderID)); oerr == nil {
				var okOrd bool
				_ = s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM orders WHERE id=$1 AND brand_id=$2 AND customer_id=$3)`, oid, brandID, custID).Scan(&okOrd)
				if !okOrd {
					a.OrderID = ""
					a.OrderCode = ""
				}
			} else {
				a.OrderID = ""
			}
			if strings.TrimSpace(a.RevisionSummary) != "" {
				cleanAction = &a
				actionStatus = "pending"
			}
		case "record_order":
			a.Title = strings.TrimSpace(a.Title)
			a.Notes = s.stripWorkerUnsafePII(ctx, a.Notes, custName, custPhone)
			if a.PriceTotal < 0 {
				a.PriceTotal = 0
			}
			if a.DPAmount < 0 {
				a.DPAmount = 0
			}
			if a.PaymentStatus != "unpaid" && a.PaymentStatus != "dp_paid" && a.PaymentStatus != "paid_full" {
				a.PaymentStatus = "unpaid"
			}
			if sid, serr := uuid.Parse(strings.TrimSpace(a.ServiceID)); serr == nil {
				var sName string
				var basePrice int64
				if qerr := s.pool.QueryRow(ctx, `SELECT name, base_price FROM services WHERE id=$1 AND brand_id=$2`, sid, brandID).Scan(&sName, &basePrice); qerr == nil {
					if a.ServiceName == "" {
						a.ServiceName = sName
					}
					if a.PriceTotal == 0 && basePrice > 0 {
						a.PriceTotal = basePrice
					}
				} else {
					a.ServiceID = ""
				}
			} else {
				a.ServiceID = ""
			}
			if a.Title != "" || a.ServiceName != "" {
				if a.Title == "" {
					a.Title = a.ServiceName
				}
				cleanAction = &a
				actionStatus = "pending"
			}
		}
	}

	userMsgID := uuid.New()
	asstMsgID := uuid.New()
	now := time.Now().UTC()
	var actorPtr *uuid.UUID
	if actor != nil && actor.UserID != uuid.Nil {
		uid := actor.UserID
		actorPtr = &uid
	}

	var actionJSON any
	if cleanAction != nil {
		b, _ := json.Marshal(cleanAction)
		actionJSON = b
	}

	if _, err := s.pool.Exec(ctx, `
		INSERT INTO admin_copilot_messages (id, brand_id, conversation_id, user_id, role, content, action_status, created_at, updated_at)
		VALUES ($1,$2,$3,$4,'user',$5,'none',$6,$6)
	`, userMsgID, brandID, convID, actorPtr, question, now); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	asstTime := now.Add(time.Millisecond)
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO admin_copilot_messages (
			id, brand_id, conversation_id, user_id, role, content, proposed_action, action_status,
			model_id, tokens_in, tokens_out, cost_idr, created_at, updated_at
		) VALUES ($1,$2,$3,$4,'assistant',$5,$6,$7,$8,$9,$10,$11,$12,$12)
	`, asstMsgID, brandID, convID, actorPtr, strings.TrimSpace(aiResp.Answer), actionJSON, actionStatus,
		nonEmptyStr(aiResp.ModelID, resolved.ModelID), aiResp.TokensIn, aiResp.TokensOut, aiResp.CostIDR, asstTime); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"conversation_id":    convID,
		"vision_images_read": visionRead,
		"user_message": adminCopilotMsgDTO{
			ID: userMsgID, BrandID: brandID, ConversationID: convID, Role: "user", Content: question,
			ActionStatus: "none", CreatedAt: now,
		},
		"assistant_message": adminCopilotMsgDTO{
			ID: asstMsgID, BrandID: brandID, ConversationID: convID, Role: "assistant", Content: strings.TrimSpace(aiResp.Answer),
			ProposedAction: cleanAction, ActionStatus: actionStatus,
			ModelID: nonEmptyStr(aiResp.ModelID, resolved.ModelID), TokensIn: aiResp.TokensIn, TokensOut: aiResp.TokensOut, CostIDR: aiResp.CostIDR,
			CreatedAt: asstTime,
		},
	})
}

func (s *Server) handleAdminCopilotAction(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	msgID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		Decision string                         `json:"decision"` // "apply" | "dismiss"
		Override *ai.AdminCopilotProposedAction `json:"override,omitempty"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	decision := strings.TrimSpace(strings.ToLower(req.Decision))
	if decision != "apply" && decision != "dismiss" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_decision"})
		return
	}

	ctx := r.Context()
	var (
		brandID, convID, custID uuid.UUID
		actionStatus, devID     string
		waJID, custName, cPhone string
		rawAction               []byte
	)
	err = s.pool.QueryRow(ctx, `
		SELECT m.brand_id, m.conversation_id, cv.customer_id, m.action_status, m.proposed_action,
		       COALESCE(cv.gateway_device_id, ''), COALESCE(c.wa_jid, ''), COALESCE(c.name, ''), COALESCE(c.phone, '')
		FROM admin_copilot_messages m
		JOIN conversations cv ON cv.id = m.conversation_id
		JOIN customers c ON c.id = cv.customer_id
		WHERE m.id = $1 AND m.role = 'assistant'
	`, msgID).Scan(&brandID, &convID, &custID, &actionStatus, &rawAction, &devID, &waJID, &custName, &cPhone)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	if actionStatus != "pending" {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "already_processed", "action_status": actionStatus})
		return
	}

	if decision == "dismiss" {
		_, _ = s.pool.Exec(ctx, `
			UPDATE admin_copilot_messages SET action_status='dismissed', updated_at=NOW() WHERE id=$1 AND action_status='pending'
		`, msgID)
		writeJSON(w, http.StatusOK, map[string]any{"status": "dismissed", "message_id": msgID})
		return
	}

	var action ai.AdminCopilotProposedAction
	if err := json.Unmarshal(rawAction, &action); err != nil || (action.Type != "record_revision" && action.Type != "record_order") {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_proposed_action"})
		return
	}

	// Merge optional inline edit override fields
	if req.Override != nil {
		ov := req.Override
		if strings.TrimSpace(ov.Title) != "" {
			action.Title = strings.TrimSpace(ov.Title)
		}
		if action.Type == "record_revision" {
			action.OrderID = strings.TrimSpace(ov.OrderID)
			if strings.TrimSpace(ov.RevisionSummary) != "" {
				action.RevisionSummary = strings.TrimSpace(ov.RevisionSummary)
			}
			action.DeadlineNote = strings.TrimSpace(ov.DeadlineNote)
			if strings.TrimSpace(ov.AttachedFilename) != "" {
				action.AttachedFilename = strings.TrimSpace(ov.AttachedFilename)
			}
		} else if action.Type == "record_order" {
			action.ServiceID = strings.TrimSpace(ov.ServiceID)
			if strings.TrimSpace(ov.ServiceName) != "" {
				action.ServiceName = strings.TrimSpace(ov.ServiceName)
			}
			if strings.TrimSpace(ov.Notes) != "" {
				action.Notes = strings.TrimSpace(ov.Notes)
			}
			if ov.PriceTotal >= 0 {
				action.PriceTotal = ov.PriceTotal
			}
			if ov.DPAmount >= 0 {
				action.DPAmount = ov.DPAmount
			}
			if ov.PaymentStatus == "unpaid" || ov.PaymentStatus == "dp_paid" || ov.PaymentStatus == "paid_full" {
				action.PaymentStatus = ov.PaymentStatus
			}
			action.DeadlineNote = strings.TrimSpace(ov.DeadlineNote)
		}
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(ctx)

	var actorPtr *uuid.UUID
	if actor != nil && actor.UserID != uuid.Nil {
		uid := actor.UserID
		actorPtr = &uid
	}

	switch action.Type {
	case "record_revision":
		action.Title = nonEmptyStr(strings.TrimSpace(action.Title), "Revisi Pesanan")
		action.RevisionSummary = s.stripWorkerUnsafePII(ctx, action.RevisionSummary, custName, cPhone)
		if strings.TrimSpace(action.RevisionSummary) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "empty_revision_summary", "message": "Poin revisi wajib diisi."})
			return
		}
		var orderIDPtr *uuid.UUID
		if oid, oerr := uuid.Parse(strings.TrimSpace(action.OrderID)); oerr == nil {
			var foundCode string
			if qerr := tx.QueryRow(ctx, `SELECT order_code FROM orders WHERE id=$1 AND brand_id=$2 AND customer_id=$3`, oid, brandID, custID).Scan(&foundCode); qerr == nil {
				idCopy := oid
				orderIDPtr = &idCopy
				action.OrderCode = foundCode
			} else {
				action.OrderID = ""
				action.OrderCode = ""
			}
		} else {
			action.OrderID = ""
			action.OrderCode = ""
		}

		revID := uuid.New()
		// Strictly internal & immediately approved (purple badge active), ZERO WA messages sent!
		if _, err := tx.Exec(ctx, `
			INSERT INTO revision_approval_requests (
				id, brand_id, order_id, conversation_id, title, revision_summary,
				deadline_note, attached_filename, owner_phone_snapshot, status,
				decided_at, created_at, updated_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'','approved',NOW(),NOW(),NOW())
		`, revID, brandID, orderIDPtr, convID, action.Title, action.RevisionSummary, action.DeadlineNote, action.AttachedFilename); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": err.Error()})
			return
		}
		if orderIDPtr != nil {
			_, _ = tx.Exec(ctx, `UPDATE orders SET status='active', agent_stage=$2, updated_at=NOW() WHERE id=$1`, *orderIDPtr, StageDiproses)
			_, _ = tx.Exec(ctx, `
				INSERT INTO assignments (id, order_id, executor_type, status, worker_id, worker_fee, category, required_skill, public_summary, hold_reason)
				VALUES ($1,$2,'owner','revision_requested',$3,0,'internal','owner','Revisi pesanan',$4)
				ON CONFLICT (order_id) DO UPDATE SET
					status = 'revision_requested',
					hold_reason = $4,
					updated_at = NOW()
			`, uuid.New(), *orderIDPtr, actorPtr, action.RevisionSummary)
		}

		updatedJSON, _ := json.Marshal(action)
		tag, err := tx.Exec(ctx, `
			UPDATE admin_copilot_messages
			SET action_status='applied', applied_ref_type='revision', applied_ref_id=$2, proposed_action=$3, updated_at=NOW()
			WHERE id=$1 AND action_status='pending'
		`, msgID, revID, updatedJSON)
		if err != nil || tag.RowsAffected() == 0 {
			writeJSON(w, http.StatusConflict, map[string]any{"error": "already_processed"})
			return
		}
		if err := tx.Commit(ctx); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
			return
		}

		if s.hub != nil {
			s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
				"event": "revision.updated", "device_id": devID, "chat_jid": waJID, "conversation_id": convID, "revision_status": "approved",
			}}, "owner")
		}
		slog.Info("admin_copilot.revision_recorded", "conv_id", convID, "rev_id", revID, "orderless", orderIDPtr == nil)
		writeJSON(w, http.StatusOK, map[string]any{
			"status":     "applied",
			"ref_type":   "revision",
			"ref_id":     revID,
			"message_id": msgID,
			"action":     action,
		})
		return

	case "record_order":
		action.Title = strings.TrimSpace(action.Title)
		if action.Title == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "empty_title", "message": "Judul pesanan wajib diisi."})
			return
		}
		action.Notes = s.stripWorkerUnsafePII(ctx, action.Notes, custName, cPhone)

		var svcIDPtr *uuid.UUID
		var latestPVID *uuid.UUID
		durDays := 3
		basePrice := int64(0)
		if sid, serr := uuid.Parse(strings.TrimSpace(action.ServiceID)); serr == nil {
			var sName string
			if qerr := tx.QueryRow(ctx, `SELECT name, base_price, duration_days FROM services WHERE id=$1 AND brand_id=$2`, sid, brandID).Scan(&sName, &basePrice, &durDays); qerr == nil {
				idCopy := sid
				svcIDPtr = &idCopy
				action.ServiceName = sName
				var pv uuid.UUID
				if pverr := tx.QueryRow(ctx, `SELECT id FROM price_versions WHERE service_id=$1 ORDER BY version DESC LIMIT 1`, sid).Scan(&pv); pverr == nil {
					latestPVID = &pv
				}
			} else {
				action.ServiceID = ""
			}
		} else {
			action.ServiceID = ""
		}

		netAmt := action.PriceTotal
		if netAmt <= 0 && basePrice > 0 {
			netAmt = basePrice
			action.PriceTotal = netAmt
		}
		if netAmt < 0 {
			netAmt = 0
		}
		payStatus := action.PaymentStatus
		if payStatus != "unpaid" && payStatus != "dp_paid" && payStatus != "paid_full" {
			payStatus = "unpaid"
		}
		dpAmt := action.DPAmount
		if dpAmt <= 0 && netAmt > 0 {
			dpAmt = (netAmt * 30) / 100
		}
		if dpAmt > netAmt {
			dpAmt = netAmt
		}
		dpPct := 30
		if netAmt > 0 {
			dpPct = int((dpAmt * 100) / netAmt)
			if dpPct < 0 {
				dpPct = 0
			} else if dpPct > 100 {
				dpPct = 100
			}
		}

		paidAmt := int64(0)
		orderStatus := "awaiting_initial_payment"
		agentStage := StageMenungguBayarDP
		switch payStatus {
		case "dp_paid":
			paidAmt = dpAmt
			orderStatus = "active"
			agentStage = StageDiproses
		case "paid_full":
			paidAmt = netAmt
			orderStatus = "active"
			agentStage = StageDiproses
		}
		remAmt := netAmt - paidAmt
		if remAmt < 0 {
			remAmt = 0
		}

		var seq int64
		_ = tx.QueryRow(ctx, `SELECT COUNT(*) + 1 FROM orders`).Scan(&seq)
		orderCode := fmt.Sprintf("ORD-%d-%03d-%s", time.Now().Year(), seq, strings.ToUpper(uuid.NewString()[:3]))
		orderID := uuid.New()
		deadline := time.Now().UTC().Add(time.Duration(durDays) * 24 * time.Hour)
		clientNum, _ := allocateClientOrderNumberTx(ctx, tx, brandID, custID)
		var clientNumPtr *int
		if clientNum > 0 {
			cn := clientNum
			clientNumPtr = &cn
		}

		summaryText := strings.TrimSpace(action.Notes)
		if summaryText == "" {
			summaryText = action.Title
		}
		if action.DeadlineNote != "" && !strings.Contains(strings.ToLower(summaryText), strings.ToLower(action.DeadlineNote)) {
			summaryText = summaryText + "\nDeadline: " + action.DeadlineNote
		}

		// Strictly internal & immediately recorded (is_recorded=TRUE), ZERO WA messages sent!
		if _, err := tx.Exec(ctx, `
			INSERT INTO orders (
				id, brand_id, order_code, customer_id, conversation_id, service_id, title,
				status, payment_status, agent_stage,
				total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount,
				deadline_at, is_recorded, recorded_at, summary_text, summary_version, latest_source, client_order_number
			) VALUES (
				$1,$2,$3,$4,$5,$6,$7,
				$8,$9,$10,
				$11,0,$11,$12,$13,$14,$15,
				$16,TRUE,NOW(),$17,1,'whatsapp',$18
			)
		`, orderID, brandID, orderCode, custID, convID, svcIDPtr, action.Title,
			orderStatus, payStatus, agentStage,
			netAmt, dpPct, dpAmt, paidAmt, remAmt,
			deadline, summaryText, clientNumPtr); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": err.Error()})
			return
		}

		quoteID := uuid.New()
		if _, err := tx.Exec(ctx, `
			INSERT INTO quote_versions (id, order_id, version, scope, deadline_at, subtotal, discount, total, dp_amount, status, service_price_version_id, created_by)
			VALUES ($1,$2,1,$3,$4,$5,0,$5,$6,'accepted',$7,$8)
		`, quoteID, orderID, action.Title, deadline, netAmt, dpAmt, latestPVID, actorPtr); err == nil {
			_, _ = tx.Exec(ctx, `UPDATE orders SET active_quote_version_id=$2 WHERE id=$1`, orderID, quoteID)
		}

		_, _ = tx.Exec(ctx, `
			INSERT INTO order_briefs (id, order_id, version, deliverables, specs, deadline_at, owner_notes, worker_visible_summary)
			VALUES ($1,$2,1,$3,$4,$5,'',$4)
		`, uuid.New(), orderID, action.Title, summaryText, deadline)

		if netAmt > 0 {
			invType := "dp"
			invAmt := dpAmt
			if payStatus == "paid_full" || dpAmt <= 0 || dpAmt >= netAmt {
				invType = "full"
				invAmt = netAmt
			}
			invStatus := "pending"
			var paidAt *time.Time
			if payStatus == "dp_paid" || payStatus == "paid_full" {
				invStatus = "paid"
				now := time.Now().UTC()
				paidAt = &now
			}
			invCode := fmt.Sprintf("INV-%d-%s", time.Now().Year(), strings.ToUpper(uuid.NewString()[:6]))
			_, _ = tx.Exec(ctx, `
				INSERT INTO invoices (id, order_id, quote_version_id, invoice_code, invoice_type, amount, currency, status, provider, paid_at)
				VALUES ($1,$2,$3,$4,$5,$6,'IDR',$7,'manual_copilot',$8)
			`, uuid.New(), orderID, quoteID, invCode, invType, invAmt, invStatus, paidAt)
		}

		_, _ = tx.Exec(ctx, `UPDATE conversations SET active_order_id=$2, updated_at=NOW() WHERE id=$1`, convID, orderID)

		updatedJSON, _ := json.Marshal(action)
		tag, err := tx.Exec(ctx, `
			UPDATE admin_copilot_messages
			SET action_status='applied', applied_ref_type='order', applied_ref_id=$2, proposed_action=$3, updated_at=NOW()
			WHERE id=$1 AND action_status='pending'
		`, msgID, orderID, updatedJSON)
		if err != nil || tag.RowsAffected() == 0 {
			writeJSON(w, http.StatusConflict, map[string]any{"error": "already_processed"})
			return
		}
		if err := tx.Commit(ctx); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
			return
		}

		if s.hub != nil {
			s.hub.BroadcastToRoles(ws.Event{Type: "order.updated", Payload: map[string]any{
				"order_id": orderID, "order_code": orderCode, "status": orderStatus, "payment_status": payStatus,
			}}, "owner")
		}
		slog.Info("admin_copilot.order_recorded", "conv_id", convID, "order_id", orderID, "order_code", orderCode, "payment_status", payStatus)
		writeJSON(w, http.StatusOK, map[string]any{
			"status":     "applied",
			"ref_type":   "order",
			"ref_id":     orderID,
			"order_code": orderCode,
			"message_id": msgID,
			"action":     action,
		})
		return
	}
}
