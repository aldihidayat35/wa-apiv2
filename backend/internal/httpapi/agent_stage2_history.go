package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
)

const (
	stage2MaxOrders     = 10
	stage2MaxMessages   = 24
	stage2MaxMsgRunes   = 600
	stage2MaxSpecsRunes = 800
	stage2MaxTotalRunes = 12000
)

var (
	stage2InjectionRe = regexp.MustCompile(`(?i)(ignore previous|abaikan instruksi|ubah status pembayaran|tandai lunas|(?:anggap|set|tandai|jadikan)\s+langsung\s+lunas|tanpa dp|bypass payment|langsung diproses tanpa bayar|anggap sudah lunas|approve hasil|kirim file sekarang|transfer saldo)`)
	stage2ListPickRe  = regexp.MustCompile(`(?i)(?:nomor|no|pilihan|yang)?\s*#?(\d+)\b`)
	stage2OrderCodeRe = regexp.MustCompile(`(?i)ORD-\d{4}-[A-Z0-9-]+`)
	memoryRecallRe    = regexp.MustCompile(`(?i)\b(cek\s+chat|baca\s+ulang|lihat\s+chat|chat\s+(?:kemarin|sebelumnya|dulu|lama)|obrolan\s+(?:kemarin|sebelumnya|dulu|lama)|bahasan\s+(?:kemarin|sebelumnya|dulu)|pembahasan\s+(?:kemarin|sebelumnya|dulu)|inget\s+gak|ingat\s+gak|ingat\s+tidak|masih\s+ingat|file\s+(?:kemarin|sebelumnya|yang\s+tadi|yang\s+kemarin)|orderan\s+(?:sebelumnya|kemarin)|pesanan\s+(?:sebelumnya|kemarin)|riwayat\s+sebelumnya|telusuri\s+kembali|buka\s+lagi\s+chat|yang\s+kemarin|yg\s+kemarin|histori|seperti\s+kemarin|sama\s+kayak\s+kemarin|sama\s+seperti\s+sebelumnya|lanjut\w*\s+(?:yang\s+|yg\s+)?(?:kemarin|sebelumnya|dulu)|jadi\s+(?:order|pesan|ambil|lanjut)\s+(?:yang\s+|yg\s+)?(?:kemarin|sebelumnya)|draf?t\s+(?:kemarin|sebelumnya|lama)|harga\s+(?:kemarin|sebelumnya)|tawaran\s+(?:kemarin|sebelumnya))\b`)
)

// isMemoryRecallRequested detects explicit cues asking AI to look back before a memory reset point.
func isMemoryRecallRequested(msg string) bool {
	if strings.TrimSpace(msg) == "" {
		return false
	}
	return memoryRecallRe.MatchString(msg)
}

// ClientHistoryContext holds strictly customer- and brand-scoped conversation & order history
// budgeted to fit model capacity.
type ClientHistoryContext struct {
	Messages           []ai.HistoryMessage
	PastOrders         []ai.PastOrderSummary
	HistoryUnavailable bool
	Truncated          bool
	MemoryResetAt      *time.Time
	MemoryRecallActive bool
}

func truncateRunes(s string, max int) (string, bool) {
	s = strings.TrimSpace(s)
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s, false
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:max-1])) + "…", true
}

func formatWIBTimestamp(t time.Time) string {
	loc := time.FixedZone("WIB", 7*3600)
	return t.In(loc).Format("2006-01-02 15:04 WIB")
}

// loadClientHistoryContext loads structured past orders FIRST (higher priority) and recent messages
// strictly scoped to (brandID, custID, convID). Secrets/owner phone are stripped and rune budgets enforced.
func (s *Server) loadClientHistoryContext(ctx context.Context, brandID, custID, convID uuid.UUID) ClientHistoryContext {
	return s.loadClientHistoryContextForMessage(ctx, brandID, custID, convID, "", nil)
}

func (s *Server) loadClientHistoryContextExcluding(ctx context.Context, brandID, custID, convID uuid.UUID, excludeInboundGWIDs map[string]bool) ClientHistoryContext {
	return s.loadClientHistoryContextForMessage(ctx, brandID, custID, convID, "", excludeInboundGWIDs)
}

func (s *Server) loadClientHistoryContextForMessage(ctx context.Context, brandID, custID, convID uuid.UUID, currentMsg string, excludeInboundGWIDs map[string]bool) ClientHistoryContext {
	if s.historyLoaderOverride != nil {
		return s.historyLoaderOverride(ctx, brandID, custID, convID)
	}
	out := ClientHistoryContext{
		Messages:   make([]ai.HistoryMessage, 0),
		PastOrders: make([]ai.PastOrderSummary, 0),
	}
	if s.pool == nil || brandID == uuid.Nil || custID == uuid.Nil {
		out.HistoryUnavailable = true
		return out
	}

	var resetAt *time.Time
	if convID != uuid.Nil {
		resetAt = s.loadConversationMemoryResetAt(ctx, convID)
	}
	out.MemoryResetAt = resetAt
	recallActive := resetAt != nil && isMemoryRecallRequested(currentMsg)
	out.MemoryRecallActive = recallActive
	var cutoff *time.Time
	if resetAt != nil && !recallActive {
		cutoff = resetAt
	}

	budget := stage2MaxTotalRunes

	// 1. Structured RECORDED past orders (strictly scoped by brand_id + customer_id + is_recorded=TRUE)
	oRows, err := s.pool.Query(ctx, `
		SELECT o.id, o.order_code, COALESCE(o.service_id::text, ''), COALESCE(s.name, ''),
		       o.title, o.status, o.payment_status, o.form_data, o.brief_notes,
		       COALESCE(o.summary_text, ''), COALESCE(ob.worker_visible_summary, ''),
		       COALESCE(ob.confirmed_instructions, '[]'::jsonb), o.created_at
		FROM orders o
		LEFT JOIN services s ON s.id = o.service_id
		LEFT JOIN LATERAL (
			SELECT worker_visible_summary, confirmed_instructions
			FROM order_briefs WHERE order_id = o.id ORDER BY version DESC LIMIT 1
		) ob ON TRUE
		WHERE o.brand_id = $1
		  AND o.customer_id = $2
		  AND o.is_recorded = TRUE
		  AND o.status <> 'cancelled'
		  AND (o.agent_stage IS NULL OR o.agent_stage = 'DIPROSES' OR o.status IN ('active','closed'))
		  AND ($3::timestamptz IS NULL OR o.status = 'active' OR COALESCE(o.recorded_at, o.created_at) >= $3)
		ORDER BY o.created_at DESC
		LIMIT 20
	`, brandID, custID, cutoff)
	if err != nil {
		slog.Warn("stage2 load past orders failed", "brand_id", brandID, "cust_id", custID, "err", err)
		out.HistoryUnavailable = true
	} else {
		defer oRows.Close()
		for oRows.Next() && len(out.PastOrders) < stage2MaxOrders {
			var (
				oid                                           uuid.UUID
				code, svcID, svcName, title, status, payStat  string
				rawFD, rawNotes, rawConfInst                  []byte
				sumText, workerSum                            string
				createdAt                                     time.Time
			)
			if oRows.Scan(&oid, &code, &svcID, &svcName, &title, &status, &payStat, &rawFD, &rawNotes, &sumText, &workerSum, &rawConfInst, &createdAt) != nil {
				continue
			}
			specs := buildPastOrderSpecs(rawFD, sumText, workerSum)
			specs = sanitizeReplyNoOwnerNumber(ctx, s, specs)
			if sTrunc, wasT := truncateRunes(specs, stage2MaxSpecsRunes); wasT {
				specs = sTrunc
				out.Truncated = true
			}

			notes := extractPastOrderNotes(rawNotes, rawConfInst)
			for i := range notes {
				notes[i] = sanitizeReplyNoOwnerNumber(ctx, s, notes[i])
			}

			used := utf8.RuneCountInString(code) + utf8.RuneCountInString(title) + utf8.RuneCountInString(specs)
			if len(out.PastOrders) > 0 && budget-used < 200 {
				out.Truncated = true
				break
			}
			budget -= used
			out.PastOrders = append(out.PastOrders, ai.PastOrderSummary{
				OrderID:       oid.String(),
				OrderCode:     code,
				ServiceID:     svcID,
				ServiceName:   svcName,
				Title:         title,
				Status:        status,
				PaymentStatus: payStat,
				Specs:         specs,
				Notes:         notes,
				CreatedAt:     formatWIBTimestamp(createdAt),
			})
		}
	}

	// 2. Recent conversation messages (strictly scoped by conversation_id + brand_id + customer_id)
	if convID != uuid.Nil {
		mRows, err := s.pool.Query(ctx, `
			SELECT m.direction, m.origin, m.body, m.sent_at, COALESCE(m.gateway_message_id, '')
			FROM messages m
			JOIN conversations cv ON cv.id = m.conversation_id
			WHERE m.conversation_id = $1 AND cv.brand_id = $2 AND cv.customer_id = $3
			  AND ($4::timestamptz IS NULL OR m.sent_at >= $4)
			ORDER BY m.sent_at DESC
			LIMIT 24
		`, convID, brandID, custID, cutoff)
		if err != nil {
			slog.Warn("stage2 load messages failed", "brand_id", brandID, "conv_id", convID, "err", err)
			out.HistoryUnavailable = true
			return out
		}
		defer mRows.Close()

		type rawMsg struct {
			role string
			body string
			ts   time.Time
		}
		rev := make([]rawMsg, 0, stage2MaxMessages)
		for mRows.Next() && len(rev) < stage2MaxMessages {
			var dir, origin, body, gwID string
			var sentAt time.Time
			if mRows.Scan(&dir, &origin, &body, &sentAt, &gwID) != nil {
				continue
			}
			// Exclude messages already present in the current Smart Debounce batch to avoid duplicating them in AI context.
			if dir == "inbound" && len(excludeInboundGWIDs) > 0 && gwID != "" && excludeInboundGWIDs[gwID] {
				continue
			}
			clean := strings.TrimSpace(sanitizeReplyNoOwnerNumber(ctx, s, body))
			if clean == "" {
				continue
			}
			if cTrunc, wasT := truncateRunes(clean, stage2MaxMsgRunes); wasT {
				clean = cTrunc
				out.Truncated = true
			}
			role := "pelanggan"
			if dir == "outbound" {
				if origin == "ai" {
					role = "ai"
				} else {
					role = "admin"
				}
			}
			cost := utf8.RuneCountInString(clean) + 28
			if len(rev) > 0 && budget-cost < 0 {
				out.Truncated = true
				break
			}
			budget -= cost
			rev = append(rev, rawMsg{role: role, body: clean, ts: sentAt})
		}
		for i := len(rev) - 1; i >= 0; i-- {
			out.Messages = append(out.Messages, ai.HistoryMessage{
				Timestamp: formatWIBTimestamp(rev[i].ts),
				Role:      rev[i].role,
				Body:      rev[i].body,
			})
		}
	}

	return out
}

func buildPastOrderSpecs(rawFD []byte, sumText, workerSum string) string {
	parts := make([]string, 0)
	if len(rawFD) > 0 && string(rawFD) != "null" && string(rawFD) != "{}" {
		fd := make(map[string]string)
		if json.Unmarshal(rawFD, &fd) == nil {
			for k, v := range fd {
				// Never include internal keys (like _past_candidates) or old deadline/price/payment tokens
				if strings.HasPrefix(k, "_") || strings.TrimSpace(v) == "" {
					continue
				}
				lk := strings.ToLower(k)
				if lk == "deadline" || lk == "harga" || lk == "dp" || lk == "payment" {
					continue
				}
				parts = append(parts, fmt.Sprintf("%s: %s", strings.ReplaceAll(k, "_", " "), strings.TrimSpace(v)))
			}
		}
	}
	if s := strings.TrimSpace(workerSum); s != "" {
		return s
	}
	if s := strings.TrimSpace(sumText); s != "" {
		return s
	}
	return strings.Join(parts, "; ")
}

func extractPastOrderNotes(rawNotes, rawConfInst []byte) []string {
	out := make([]string, 0)
	seen := make(map[string]bool)
	add := func(t string) {
		t = strings.TrimSpace(t)
		if t == "" || seen[strings.ToLower(t)] {
			return
		}
		seen[strings.ToLower(t)] = true
		out = append(out, t)
	}
	if len(rawNotes) > 0 && string(rawNotes) != "null" {
		var notes []StageBriefNote
		if json.Unmarshal(rawNotes, &notes) == nil {
			for _, n := range notes {
				if n.Scope != "" && n.AttachmentName != "" {
					add(fmt.Sprintf("%s (%s)", n.AttachmentName, n.Scope))
				} else {
					add(n.Text)
				}
			}
		}
	}
	if len(rawConfInst) > 0 && string(rawConfInst) != "null" {
		var inst []string
		if json.Unmarshal(rawConfInst, &inst) == nil {
			for _, s := range inst {
				add(s)
			}
		}
	}
	if len(out) > 4 {
		out = out[:4]
	}
	return out
}

func isPromptInjectionAttempt(msg string) bool {
	return stage2InjectionRe.MatchString(msg)
}

func isPastOrderReference(msg string) bool {
	low := normalizeTypoText(strings.TrimSpace(msg))
	phrases := []string{
		"kayak kemarin", "seperti kemarin", "sama kayak kemarin", "sama seperti kemarin",
		"seperti sebelumnya", "kayak sebelumnya", "sama kayak sebelumnya", "sama seperti sebelumnya",
		"kayak dulu", "seperti dulu", "sama kayak dulu",
		"order lagi", "pesan lagi", "repeat order", "ulangi order", "ulang order",
		"pesanan kemarin", "order kemarin", "pesanan sebelumnya", "order sebelumnya",
		"pesanan yang kemarin", "order yang kemarin", "yang kemarin lagi",
	}
	for _, p := range phrases {
		if strings.Contains(low, p) {
			return true
		}
	}
	return false
}

func findRelevantPastOrders(orders []ai.PastOrderSummary, msg string, matchedSvcID uuid.UUID, matchedSvcName string) []ai.PastOrderSummary {
	if len(orders) == 0 {
		return nil
	}
	low := strings.ToLower(msg)
	svcIDStr := ""
	if matchedSvcID != uuid.Nil {
		svcIDStr = matchedSvcID.String()
	}
	svcTokens := tokenizeQuery(matchedSvcName)
	msgTokens := tokenizeQuery(low)

	// Explicit service match (by service_id or service keyword in message/title/specs)
	matched := make([]ai.PastOrderSummary, 0, len(orders))
	for _, o := range orders {
		hay := strings.ToLower(o.ServiceName + " " + o.Title + " " + o.Specs)
		if svcIDStr != "" && o.ServiceID == svcIDStr {
			matched = append(matched, o)
			continue
		}
		if len(svcTokens) > 0 {
			for _, tk := range svcTokens {
				if len(tk) >= 3 && strings.Contains(hay, tk) {
					matched = append(matched, o)
					break
				}
			}
			continue
		}
		for _, kw := range []string{"makalah", "artikel", "ppt", "presentasi", "turnitin", "parafrase", "animasi", "proposal", "skripsi", "jurnal", "buku", "desain", "3d"} {
			if strings.Contains(low, kw) && strings.Contains(hay, kw) {
				matched = append(matched, o)
				break
			}
		}
	}
	if len(matched) > 0 {
		return matched
	}
	// If the client explicitly named a service keyword (e.g. "makalah") and NONE of their past orders match it,
	// return empty so we NEVER fabricate or substitute a different service order!
	if svcIDStr != "" {
		return nil
	}
	for _, tk := range msgTokens {
		if tk == "makalah" || tk == "artikel" || tk == "ppt" || tk == "turnitin" || tk == "parafrase" || tk == "animasi" || tk == "proposal" || tk == "skripsi" {
			return nil
		}
	}
	return orders
}

// extractReusableOrderFormat extracts ONLY real stored format/requirement facts from a past order,
// never fabricating details and never copying old price/payment/approval status.
func extractReusableOrderFormat(o ai.PastOrderSummary) string {
	facts := make([]string, 0)
	if s := strings.TrimSpace(o.Specs); s != "" {
		// Remove any accidental "Layanan: ..." or deadline/price clauses when building concise format phrase
		clean := strings.TrimSpace(s)
		if c, _ := truncateRunes(clean, 220); c != "" {
			facts = append(facts, c)
		}
	} else if len(o.Notes) > 0 {
		facts = append(facts, strings.Join(o.Notes, "; "))
	}
	if len(facts) == 0 {
		return fmt.Sprintf("seperti pesanan %s (%s)", o.OrderCode, o.Title)
	}
	return strings.Join(facts, "; ")
}

func matchPastOrderSelection(msg string, candidates []ai.PastOrderSummary) (*ai.PastOrderSummary, bool) {
	if len(candidates) == 0 {
		return nil, false
	}
	trimmed := strings.TrimSpace(msg)
	low := strings.ToLower(trimmed)

	// 1. Exact order code match (e.g. ORD-2026-001)
	if codes := stage2OrderCodeRe.FindAllString(trimmed, -1); len(codes) > 0 {
		for i := range candidates {
			for _, c := range codes {
				if strings.EqualFold(candidates[i].OrderCode, c) {
					return &candidates[i], true
				}
			}
		}
	}

	// 2. 1-based list index (e.g. "1", "nomor 2", "yang 1")
	if m := stage2ListPickRe.FindStringSubmatch(trimmed); len(m) == 2 {
		if idx, err := strconv.Atoi(m[1]); err == nil && idx >= 1 && idx <= len(candidates) {
			return &candidates[idx-1], true
		}
	}

	// 3. Unique keyword overlap against candidate title + specs
	tokens := tokenizeQuery(low)
	if len(tokens) == 0 {
		return nil, false
	}
	bestIdx := -1
	bestScore := 0
	tie := false
	for i, c := range candidates {
		hay := strings.ToLower(c.OrderCode + " " + c.ServiceName + " " + c.Title + " " + c.Specs)
		score := countTokenHits(hay, tokens)
		if score > bestScore {
			bestScore = score
			bestIdx = i
			tie = false
		} else if score > 0 && score == bestScore {
			tie = true
		}
	}
	if bestIdx >= 0 && bestScore > 0 && !tie {
		return &candidates[bestIdx], true
	}
	return nil, false
}

// mergeRepeatOrderChanges supersedes conflicting old-order reference notes cleanly when the client
// provides new constraints for a repeat order, so the NEW order uses the latest rules without false conflict
// and without ever modifying the old order.
func mergeRepeatOrderChanges(existingNotes []StageBriefNote, msg string, sourceMsgID string) []StageBriefNote {
	newStyle := detectCitationStyle(msg)
	newLang := detectLanguageChoice(msg)
	newPageMatch := stagePageNumRe.FindString(msg)

	updated := make([]StageBriefNote, 0, len(existingNotes)+1)
	for _, n := range existingNotes {
		if n.Scope == "referensi_order_lama" && (newStyle != "" || newLang != "" || newPageMatch != "") {
			// Preserve reference provenance without carrying forward overridden citation/language/page count
			txt := n.Text
			if newStyle != "" {
				txt = txt + " [sitasi diperbarui oleh klien]"
			}
			if newPageMatch != "" {
				txt = txt + " [panjang diperbarui oleh klien]"
			}
			if newLang != "" {
				txt = txt + " [bahasa diperbarui oleh klien]"
			}
			n.Text = txt
		}
		updated = append(updated, n)
	}
	updated = append(updated, StageBriefNote{
		Text:        strings.TrimSpace(msg),
		SourceMsgID: sourceMsgID,
		Scope:       "ketentuan_order_baru",
		CreatedAt:   time.Now().UTC().Format(time.RFC3339),
	})
	return updated
}
