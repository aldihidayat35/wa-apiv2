package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/gateway"
	"github.com/projekgowa/app/internal/ws"
)

const (
	StageMenungguDetailRevisi = "MENUNGGU_DETAIL_REVISI"
	StageMenungguACCRevisi    = "MENUNGGU_ACC_REVISI"
)

var (
	revisionDeadlineLineRe = regexp.MustCompile(`(?im)^\s*(?:deadline|tenggat)\s*:\s*(.+)$`)
	revisionTitleLineRe    = regexp.MustCompile(`(?im)^\s*(?:topik\s*/\s*dokumen|dokumen|topik|judul)\s*:\s*(.+)$`)
)

func isRevisionRequestIntent(msg string) bool {
	l := normalizeTypoText(strings.TrimSpace(msg))
	if l == "" {
		return false
	}
	for _, kw := range []string{
		"revisi", "refisi", "mau revisi", "minta revisi", "bisa revisi", "ada revisi",
		"tolong perbaiki", "mau perbaiki", "perbaikan", "hasil cek",
		"perlu di italic", "perlu diitalic", "minta diubah", "ganti bagian", "ubah bagian",
	} {
		if strings.Contains(l, kw) {
			return true
		}
	}
	return false
}

// isPureRevisionAsk returns true only when client asks whether they can revise without specifying concrete revision points/cancellations yet.
func isPureRevisionAsk(msg string) bool {
	l := normalizeTypoText(strings.TrimSpace(msg))
	if !isRevisionRequestIntent(l) {
		return false
	}
	for _, detail := range []string{
		"gak jadi", "ga jadi", "nggak jadi", "batal", "hapus", "coret",
		"ganti", "ubah", "tambah", "tambahkan", "rubah", "kurangi", "perbaiki di",
		"halaman", "judul", "dosen", "kelompok", "nama", "tabel", "bab", "lampiran", "gambar", "font", "spasi", "format",
		"italic", "miring", "spesifik", "berikut", "poin", ":", "-", "\n",
	} {
		if strings.Contains(l, detail) {
			return false
		}
	}
	return len([]rune(l)) <= 45
}

// conversationRevisionDTO is returned in Inbox Panel 3 for active pending/approved revisions.
type conversationRevisionDTO struct {
	ID               uuid.UUID  `json:"id"`
	OrderID          *uuid.UUID `json:"order_id"`
	OrderCode        string     `json:"order_code"`
	Title            string     `json:"title"`
	RevisionSummary  string     `json:"revision_summary"`
	DeadlineNote     string     `json:"deadline_note"`
	AttachedFilename string     `json:"attached_filename"`
	Status           string     `json:"status"`
	RejectReason     string     `json:"reject_reason"`
	DecidedAt        *time.Time `json:"decided_at"`
	CompletedAt      *time.Time `json:"completed_at"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

func (s *Server) loadConversationRevisions(ctx context.Context, convID uuid.UUID) []conversationRevisionDTO {
	out := make([]conversationRevisionDTO, 0)
	if s.pool == nil || convID == uuid.Nil {
		return out
	}
	rows, err := s.pool.Query(ctx, `
		SELECT rr.id, rr.order_id, COALESCE(o.order_code, ''),
		       COALESCE(NULLIF(rr.title, ''), 'Revisi Pesanan'),
		       rr.revision_summary, COALESCE(rr.deadline_note, ''), COALESCE(rr.attached_filename, ''),
		       rr.status, COALESCE(rr.reject_reason, ''), rr.decided_at, rr.completed_at,
		       rr.created_at, rr.updated_at
		FROM revision_approval_requests rr
		LEFT JOIN orders o ON o.id = rr.order_id
		WHERE rr.conversation_id = $1
		  AND rr.status IN ('pending', 'approved')
		ORDER BY CASE WHEN rr.status = 'approved' THEN 0 ELSE 1 END, rr.updated_at DESC
		LIMIT 10
	`, convID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var r conversationRevisionDTO
		if rows.Scan(
			&r.ID, &r.OrderID, &r.OrderCode, &r.Title,
			&r.RevisionSummary, &r.DeadlineNote, &r.AttachedFilename,
			&r.Status, &r.RejectReason, &r.DecidedAt, &r.CompletedAt,
			&r.CreatedAt, &r.UpdatedAt,
		) == nil {
			out = append(out, r)
		}
	}
	return out
}

func (s *Server) sendOwnerRevisionApprovalAlert(
	ctx context.Context,
	brandID uuid.UUID,
	orderID *uuid.UUID,
	orderCode, title, clientName, revSummary, deadlineNote, attachedFilename, deviceID string,
) (string, string, error) {
	brandName, _ := s.loadBrandNameAndColor(ctx, brandID)
	gcfg := s.loadGlobalSettings(ctx)
	ownerPhone := normalizeOwnerWAPhone(gcfg.OwnerWANumber)
	orderLabel := strings.TrimSpace(orderCode)
	if orderLabel == "" {
		orderLabel = "Order Lama (Belum Tercatat)"
	}
	if strings.TrimSpace(title) != "" && orderID != nil && *orderID != uuid.Nil {
		orderLabel = fmt.Sprintf("%s (%s)", orderLabel, strings.TrimSpace(title))
	} else if strings.TrimSpace(title) != "" {
		orderLabel = fmt.Sprintf("%s — %s", orderLabel, strings.TrimSpace(title))
	}
	metaExtra := ""
	if strings.TrimSpace(attachedFilename) != "" {
		metaExtra += fmt.Sprintf("\n• File: %s", strings.TrimSpace(attachedFilename))
	}
	if strings.TrimSpace(deadlineNote) != "" {
		metaExtra += fmt.Sprintf("\n• Deadline: %s", strings.TrimSpace(deadlineNote))
	}
	refID := ""
	if orderID != nil && *orderID != uuid.Nil {
		refID = orderID.String()
	}
	if ownerPhone == "" {
		errMsg := "Nomor WhatsApp Owner belum diatur di Pengaturan Global."
		s.notifyOwnersEscalation(ctx, brandID, "Persetujuan Revisi • "+brandName,
			fmt.Sprintf("%s • %s • Revisi: %s. %s", brandName, orderLabel, revSummary, errMsg), refID)
		return "", "", fmt.Errorf("%s", errMsg)
	}

	ownerMsg := fmt.Sprintf("✏️ *PERSETUJUAN REVISI*\n\n• Brand: %s\n• Pesanan: %s\n• Klien: %s%s\n\n📋 *Poin Revisi Diminta*\n%s\n\n👉 *Reply pesan ini dengan:*\n• ACC — setujui & tampilkan label Revisi\n• TOLAK-<alasan> — tolak (wajib disertai alasan untuk klien)",
		brandName, orderLabel, strings.TrimSpace(clientName), metaExtra, revSummary)

	ownerJID := ownerPhone + "@s.whatsapp.net"
	dev := strings.TrimSpace(deviceID)
	if dev == "" {
		if devs := s.listDeviceIDsForBrand(ctx, brandID); len(devs) > 0 {
			dev = devs[0]
		}
	}

	var gwMsgID string
	var sendErr error
	if live, ok := s.liveGOWA(); ok {
		dev = s.resolveLiveSendDevice(ctx, live, dev)
		code, raw, err := live.ProxyJSON(ctx, http.MethodPost, "/send/message", dev, map[string]any{
			"phone":   ownerJID,
			"message": ownerMsg,
		})
		if err != nil {
			sendErr = err
		} else if code < 200 || code >= 300 {
			sendErr = fmt.Errorf("GOWA HTTP %d: %s", code, string(raw))
		} else {
			var parsed struct {
				Results struct {
					MessageID string `json:"message_id"`
				} `json:"results"`
			}
			_ = json.Unmarshal(raw, &parsed)
			gwMsgID = parsed.Results.MessageID
		}
	} else {
		resp, err := s.gw.SendText(ctx, gateway.SendTextRequest{To: ownerJID, Body: ownerMsg})
		if err != nil {
			sendErr = err
		} else {
			gwMsgID = resp.GatewayMessageID
		}
	}

	s.notifyOwnersEscalation(ctx, brandID, "Persetujuan Revisi • "+brandName,
		fmt.Sprintf("%s • %s: %s (balas ACC / TOLAK-<alasan> di WA owner).", brandName, orderLabel, revSummary), refID)
	return dev, gwMsgID, sendErr
}

func (s *Server) latestAttachmentFilenameForConv(ctx context.Context, brandID, convID uuid.UUID) string {
	if s.pool == nil || convID == uuid.Nil {
		return ""
	}
	resetAt := s.loadConversationMemoryResetAt(ctx, convID)
	var fname string
	_ = s.pool.QueryRow(ctx, `
		SELECT COALESCE(filename, '')
		FROM chat_attachments
		WHERE brand_id = $1 AND conversation_id = $2
		  AND (media_type = 'document' OR detected_kind IN ('docx','pdf','text'))
		  AND COALESCE(inferred_role, '') <> 'payment_proof'
		  AND received_at >= NOW() - interval '60 minutes'
		  AND ($3::timestamptz IS NULL OR received_at >= $3)
		ORDER BY received_at DESC
		LIMIT 1
	`, brandID, convID, resetAt).Scan(&fname)
	return strings.TrimSpace(fname)
}

func extractRevisionMeta(summary, fallbackTitle, fallbackFile string) (title, deadlineNote string) {
	title = strings.TrimSpace(fallbackTitle)
	if title == "" {
		title = "Revisi Pesanan"
	}
	if m := revisionTitleLineRe.FindStringSubmatch(summary); len(m) == 2 {
		cand := strings.TrimSpace(m[1])
		if cand != "" && !strings.EqualFold(cand, "-") {
			if len([]rune(cand)) > 64 {
				cand = strings.TrimSpace(string([]rune(cand)[:64])) + "…"
			}
			title = "Revisi " + cand
		}
	} else if strings.TrimSpace(fallbackFile) != "" && title == "Revisi Pesanan" {
		title = "Revisi · " + trimRunesMax(fallbackFile, 40)
	}
	if m := revisionDeadlineLineRe.FindStringSubmatch(summary); len(m) == 2 {
		cand := strings.TrimSpace(m[1])
		if cand != "" && !strings.EqualFold(cand, "-") {
			deadlineNote = trimRunesMax(cand, 100)
		}
	}
	return title, deadlineNote
}

// summarizeRevisionFromHistory uses the live LLM to read the full conversation history
// (including additions, cancellations like "gak jadi", file names, and deadlines)
// and produce a crisp formal summary ready for Owner ACC & worker copy, plus a warm client reply.
func (s *Server) summarizeRevisionFromHistory(
	ctx context.Context,
	brandID, convID, custID uuid.UUID,
	deviceID, custName, orderCode, orderTitle, attachedFilename, latestMsg string,
) (finalSummary, title, deadlineNote, clientReply string) {
	fallbackSummary := strings.TrimSpace(latestMsg)
	if attachedFilename != "" && !strings.Contains(strings.ToLower(fallbackSummary), strings.ToLower(attachedFilename)) {
		fallbackSummary += "\nFile Lampiran: " + attachedFilename
	}
	fallbackTitle, fallbackDL := extractRevisionMeta(fallbackSummary, orderTitle, attachedFilename)
	fallbackReply := "Baik Kak, permintaan revisinya sudah kami catat dan diteruskan ke tim untuk dicek dulu ya. Mohon ditunggu sebentar, Kak."

	eff := s.loadEffectiveAIConfig(ctx)
	if !eff.GlobalEnabled || eff.Mode != "live" || eff.BaseURL == "" || eff.APIKey == "" {
		return fallbackSummary, fallbackTitle, fallbackDL, fallbackReply
	}
	histCtx := s.loadClientHistoryContextForMessage(ctx, brandID, custID, convID, latestMsg, nil)
	recentHistory := make([]string, 0, len(histCtx.Messages))
	for _, m := range histCtx.Messages {
		recentHistory = append(recentHistory, fmt.Sprintf("[%s] %s: %s", m.Timestamp, m.Role, m.Body))
	}
	provider := ai.NewSumoPodProvider(eff.BaseURL, eff.APIKey, eff.Model)
	sys := "Kamu adalah asisten admin yang merangkum daftar revisi akhir dari seluruh riwayat percakapan klien dengan bahasa Indonesia formal, detail, dan jelas agar worker tinggal copy & eksekusi. " +
		"HAPUS TOTAL semua poin revisi yang dibatalkan klien (mis. 'gak jadi', 'batal', 'hapus') — JANGAN sebutkan poin yang dibatalkan di dalam field facts. " +
		"Field facts HANYA boleh berisi poin revisi aktif yang konkret (array kosong [] jika klien membatalkan semua revisinya). " +
		"Balas STRICTLY JSON: {\"intent\": \"revision_summary\", \"facts\": string[], \"draft_reply\": string}. " +
		"Format draft_reply (isi sebagai catatan formal ringkas 1-3 baris header opsional): boleh awali dengan 'Topik / Dokumen: ...' dan 'Deadline: ...' jika disebut klien, lalu diakhiri dengan ringkasan poin revisi yang jelas."
	stageMeta := map[string]any{
		"order_code":        orderCode,
		"order_title":       orderTitle,
		"attached_filename": attachedFilename,
		"action":            "summarize_active_revision_points",
	}
	out, err := provider.GenerateDraft(ctx, ai.Request{
		CustomerName:    custName,
		OmitProfileName: true,
		MessageText:     latestMsg,
		RecentHistory:   recentHistory,
		HistoryMessages: histCtx.Messages,
		SystemPrompt:    sys,
		Temperature:     0.2,
		MaxTokens:       8192,
		ReasoningEffort: eff.ReasoningEffort,
		StageContext:    stageMeta,
	})
	if err != nil || (len(out.Facts) == 0 && strings.TrimSpace(out.DraftReply) == "") {
		slog.Warn("revision LLM summary failed", "order_code", orderCode, "err", err)
		return fallbackSummary, fallbackTitle, fallbackDL, fallbackReply
	}
	reply := sanitizeNoProfileName(sanitizeReplyNoOwnerNumber(ctx, s, out.DraftReply), custName)
	var sumLines []string
	for i, f := range out.Facts {
		t := strings.TrimSpace(f)
		if t != "" {
			sumLines = append(sumLines, fmt.Sprintf("%d) %s", i+1, t))
		}
	}
	if len(sumLines) == 0 {
		// All revision points cancelled — return empty summary so owner is NOT alerted!
		return "", fallbackTitle, "", reply
	}

	rawTitle, rawDL := extractRevisionMeta(reply, orderTitle, attachedFilename)
	var headerParts []string
	if strings.TrimSpace(rawTitle) != "" && rawTitle != "Revisi Pesanan" {
		headerParts = append(headerParts, "Topik / Dokumen: "+strings.TrimPrefix(rawTitle, "Revisi "))
	}
	if strings.TrimSpace(attachedFilename) != "" {
		headerParts = append(headerParts, "File Lampiran: "+attachedFilename)
	}
	if strings.TrimSpace(rawDL) != "" {
		headerParts = append(headerParts, "Deadline: "+rawDL)
	}
	pointsBlock := strings.Join(sumLines, "\n")
	fullSummary := pointsBlock
	if len(headerParts) > 0 {
		fullSummary = strings.Join(headerParts, "\n") + "\n\nPoin Revisi:\n" + pointsBlock
	}
	cleanReply := fmt.Sprintf("Siap, Kak 😊 Kesimpulan revisi finalnya:\n\n%s\n\nPermintaan revisinya sudah kami teruskan ke tim dulu untuk dicek ya, Kak. Begitu ada kabar selanjutnya, langsung kami infokan 😊", pointsBlock)
	return fullSummary, rawTitle, rawDL, cleanReply
}

// tryHandleClientRevisionTurn handles post-delivery revision requests BOTH when an order exists
// AND for orderless legacy WA chats (like chat 9179 where no order is recorded in Ping! yet):
// 1. Pure ask ("mau revisi bisa?") -> asks for details (and mentions exact catalog quota if order exists).
// 2. Details / additions / follow-up file or deadline / cancellations ->
//    summarizes active revision points across full history via LLM, creates/updates pending draft in
//    revision_approval_requests (visible immediately in Panel 3 Manajemen Pesanan), and alerts Owner WA.
func (s *Server) tryHandleClientRevisionTurn(
	ctx context.Context,
	brandID, convID, custID uuid.UUID,
	deviceID, waJID, custName, text string,
	autoSend bool,
) (stageTurnResult, bool) {
	var res stageTurnResult
	if s.pool == nil || brandID == uuid.Nil || convID == uuid.Nil {
		return res, false
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || isOrderStatusInquiry(trimmed) {
		return res, false
	}

	var (
		orderID     uuid.UUID
		orderCode   string
		orderTitle  string
		orderStatus string
		agentStage  string
		revLimit    int
	)
	hasOrder := s.pool.QueryRow(ctx, `
		SELECT o.id, o.order_code, o.title, o.status, COALESCE(o.agent_stage, ''),
		       COALESCE(s.revision_limit, 1)
		FROM orders o
		LEFT JOIN services s ON s.id = o.service_id
		WHERE o.brand_id = $1 AND o.conversation_id = $2 AND o.status <> 'cancelled'
		  AND (o.status = 'closed' OR o.approved_submission_id IS NOT NULL)
		ORDER BY o.updated_at DESC
		LIMIT 1
	`, brandID, convID).Scan(&orderID, &orderCode, &orderTitle, &orderStatus, &agentStage, &revLimit) == nil && orderID != uuid.Nil

	// --- Branch A: Recorded Order Revision (keeps exact catalog quota enforcement) ---
	if hasOrder {
		// Enforce free revision quota BEFORE accepting a new revision request (both pure asks & direct revision details).
		if agentStage != StageMenungguDetailRevisi && agentStage != StageMenungguACCRevisi && (isPureRevisionAsk(trimmed) || isRevisionRequestIntent(trimmed)) {
			var usedCount int
			_ = s.pool.QueryRow(ctx, `
				SELECT COUNT(*) FROM reviews WHERE order_id = $1 AND decision = 'revision_requested'
			`, orderID).Scan(&usedCount)
			remaining := revLimit - usedCount
			if revLimit == 0 {
				reply := "Mohon maaf Kak, untuk layanan ini tidak termasuk free revisi sesuai katalog. Jika ingin dilakukan penyesuaian tambahan, tetap bisa kami bantu dengan biaya tambahan — kabari saja kalau berkenan ya, Kak 😊"
				if autoSend {
					_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
				}
				res.Handled = true
				res.OrderID = orderID
				res.OrderCode = orderCode
				res.Stage = agentStage
				res.ReplyText = reply
				res.Intent = "revision_quota_exhausted"
				return res, true
			}
			if revLimit < 99 && remaining <= 0 {
				reply := fmt.Sprintf("Mohon maaf Kak, jatah free revisi sesuai katalog (%d kali) untuk pesanan ini sudah terpakai ya, Kak. Jika masih ingin revisi tambahan, tetap bisa kami bantu dengan biaya tambahan — kabari saja kalau berkenan ya, Kak 😊", revLimit)
				if autoSend {
					_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
				}
				res.Handled = true
				res.OrderID = orderID
				res.OrderCode = orderCode
				res.Stage = agentStage
				res.ReplyText = reply
				res.Intent = "revision_quota_exhausted"
				return res, true
			}
		}

		// Step 1: Pure ask to revise when not yet in revision flow (and quota is available!)
		if agentStage != StageMenungguDetailRevisi && agentStage != StageMenungguACCRevisi && isPureRevisionAsk(trimmed) {
			var usedCount int
			_ = s.pool.QueryRow(ctx, `
				SELECT COUNT(*) FROM reviews WHERE order_id = $1 AND decision = 'revision_requested'
			`, orderID).Scan(&usedCount)
			remaining := revLimit - usedCount
			var reply string
			switch {
			case revLimit >= 99:
				reply = "Bisa Kak, kakak punya free revisi sampai ACC sesuai katalog. Boleh kirimkan bagian mana yang mau direvisi ya, Kak."
			case remaining == 1:
				reply = "Bisa Kak, kakak punya free revisi satu kali sesuai katalog. Boleh kirimkan bagian mana yang mau direvisi ya, Kak."
			default:
				reply = fmt.Sprintf("Bisa Kak, kakak punya free revisi %d kali sesuai katalog. Boleh kirimkan bagian mana yang mau direvisi ya, Kak.", remaining)
			}
			if _, uerr := s.pool.Exec(ctx, `UPDATE orders SET agent_stage=$2, updated_at=NOW() WHERE id=$1`, orderID, StageMenungguDetailRevisi); uerr != nil {
				slog.Error("failed to set MENUNGGU_DETAIL_REVISI", "order_id", orderID, "err", uerr)
			}
			if autoSend {
				_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
			}
			res.Handled = true
			res.OrderID = orderID
			res.OrderCode = orderCode
			res.Stage = StageMenungguDetailRevisi
			res.ReplyText = reply
			res.Intent = "revision_quota_explained"
			return res, true
		}

		if agentStage == StageMenungguDetailRevisi || agentStage == StageMenungguACCRevisi || isRevisionRequestIntent(trimmed) {
			if isSimpleGreetingOrPing(trimmed) || (agentStage == StageMenungguACCRevisi && isShortAffirmative(trimmed)) {
				reply := "Halo Kak, boleh kirimkan bagian mana yang mau direvisi atau diubah ya, Kak?"
				if agentStage == StageMenungguACCRevisi {
					reply = "Baik Kak, permintaan revisinya masih menunggu konfirmasi tim ya. Begitu ada keputusan, langsung kami infokan 😊"
				}
				if autoSend {
					_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
				}
				res.Handled = true
				res.OrderID = orderID
				res.OrderCode = orderCode
				res.Stage = agentStage
				res.ReplyText = reply
				res.Intent = "revision_wait_details"
				return res, true
			}
			oPtr := orderID
			return s.upsertAndAlertRevisionDraft(ctx, brandID, convID, custID, &oPtr, orderCode, orderTitle, deviceID, waJID, custName, trimmed, autoSend)
		}
		return res, false
	}

	// --- Branch B: Orderless Revision Draft (legacy WA chats like #9179 with NO order in Ping!) ---
	var hasActivePreDiproses bool
	_ = s.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM orders
			WHERE brand_id = $1 AND conversation_id = $2
			  AND status IN ('draft', 'awaiting_initial_payment')
			  AND agent_stage IS NOT NULL AND agent_stage <> 'DIPROSES'
		)
	`, brandID, convID).Scan(&hasActivePreDiproses)
	if hasActivePreDiproses {
		return res, false
	}

	var hasPendingOrderless bool
	_ = s.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM revision_approval_requests
			WHERE conversation_id = $1 AND order_id IS NULL AND status = 'pending'
		)
	`, convID).Scan(&hasPendingOrderless)

	if !hasPendingOrderless && !isRevisionRequestIntent(trimmed) {
		return res, false
	}
	if !hasPendingOrderless && isPureRevisionAsk(trimmed) {
		reply := "Bisa Kak, boleh kirimkan poin revisinya dan filenya (jika ada) ya Kak, nanti kami bantu cek dengan tim 😊"
		if autoSend {
			_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
		}
		res.Handled = true
		res.Stage = StageMenungguDetailRevisi
		res.ReplyText = reply
		res.Intent = "revision_ask_details_orderless"
		return res, true
	}
	if hasPendingOrderless && (isSimpleGreetingOrPing(trimmed) || isShortAffirmative(trimmed)) {
		if _, isTiny := isTinyEmojiOrThanksAck(trimmed); isTiny {
			return res, false
		}
		reply := "Baik Kak, permintaan revisinya masih menunggu konfirmasi tim ya. Begitu ada keputusan, langsung kami infokan 😊"
		if autoSend {
			_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
		}
		res.Handled = true
		res.Stage = StageMenungguACCRevisi
		res.ReplyText = reply
		res.Intent = "revision_already_pending_owner"
		return res, true
	}
	return s.upsertAndAlertRevisionDraft(ctx, brandID, convID, custID, nil, "", "", deviceID, waJID, custName, trimmed, autoSend)
}

func (s *Server) upsertAndAlertRevisionDraft(
	ctx context.Context,
	brandID, convID, custID uuid.UUID,
	orderID *uuid.UUID,
	orderCode, orderTitle, deviceID, waJID, custName, trimmed string,
	autoSend bool,
) (stageTurnResult, bool) {
	var res stageTurnResult
	attachedFilename := s.latestAttachmentFilenameForConv(ctx, brandID, convID)
	summary, revTitle, deadlineNote, reply := s.summarizeRevisionFromHistory(
		ctx, brandID, convID, custID, deviceID, custName, orderCode, orderTitle, attachedFilename, trimmed,
	)

	// If client cancelled ALL revision points, do NOT alert owner — close pending request cleanly!
	if strings.TrimSpace(summary) == "" {
		if orderID != nil && *orderID != uuid.Nil {
			_, _ = s.pool.Exec(ctx, `UPDATE revision_approval_requests SET status='rejected', reject_reason='Dibatalkan klien', decided_at=NOW(), updated_at=NOW() WHERE order_id=$1 AND status='pending'`, *orderID)
			_, _ = s.pool.Exec(ctx, `UPDATE orders SET agent_stage=$2, updated_at=NOW() WHERE id=$1`, *orderID, StageDiproses)
			res.OrderID = *orderID
			res.OrderCode = orderCode
		} else {
			_, _ = s.pool.Exec(ctx, `UPDATE revision_approval_requests SET status='rejected', reject_reason='Dibatalkan klien', decided_at=NOW(), updated_at=NOW() WHERE conversation_id=$1 AND order_id IS NULL AND status='pending'`, convID)
		}
		if autoSend {
			_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
		}
		if s.hub != nil {
			s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
				"event": "revision.updated", "device_id": deviceID, "chat_jid": waJID, "conversation_id": convID,
			}}, "owner")
		}
		res.Handled = true
		res.Stage = StageDiproses
		res.ReplyText = reply
		res.Intent = "revision_cancelled_by_client"
		return res, true
	}

	gcfg := s.loadGlobalSettings(ctx)
	ownerPhone := normalizeOwnerWAPhone(gcfg.OwnerWANumber)

	var (
		reqID                                  uuid.UUID
		existingSummary, existingNotifyID      string
		existingDL, existingFile               string
		hasPending                             bool
	)
	if orderID != nil && *orderID != uuid.Nil {
		hasPending = s.pool.QueryRow(ctx, `
			SELECT id, revision_summary, COALESCE(notify_gateway_message_id,''), COALESCE(deadline_note,''), COALESCE(attached_filename,'')
			FROM revision_approval_requests
			WHERE order_id = $1 AND status = 'pending'
			ORDER BY created_at DESC LIMIT 1
		`, *orderID).Scan(&reqID, &existingSummary, &existingNotifyID, &existingDL, &existingFile) == nil && reqID != uuid.Nil
	} else {
		hasPending = s.pool.QueryRow(ctx, `
			SELECT id, revision_summary, COALESCE(notify_gateway_message_id,''), COALESCE(deadline_note,''), COALESCE(attached_filename,'')
			FROM revision_approval_requests
			WHERE conversation_id = $1 AND order_id IS NULL AND status = 'pending'
			ORDER BY created_at DESC LIMIT 1
		`, convID).Scan(&reqID, &existingSummary, &existingNotifyID, &existingDL, &existingFile) == nil && reqID != uuid.Nil
	}

	normSum := func(v string) string {
		return strings.ToLower(strings.Join(strings.Fields(v), " "))
	}
	sameContent := hasPending && existingNotifyID != "" &&
		normSum(existingSummary) == normSum(summary) &&
		normSum(existingDL) == normSum(deadlineNote) &&
		normSum(existingFile) == normSum(attachedFilename)
	if sameContent {
		waitReply := "Baik Kak, permintaan revisinya masih menunggu konfirmasi tim ya. Begitu ada keputusan, langsung kami infokan 😊"
		if autoSend {
			_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, waitReply, "ai")
		}
		res.Handled = true
		if orderID != nil {
			res.OrderID = *orderID
			res.OrderCode = orderCode
		}
		res.Stage = StageMenungguACCRevisi
		res.ReplyText = waitReply
		res.Intent = "revision_already_pending_owner"
		return res, true
	}

	if hasPending {
		_, _ = s.pool.Exec(ctx, `
			UPDATE revision_approval_requests
			SET title = $2, revision_summary = $3, deadline_note = $4, attached_filename = $5, updated_at = NOW()
			WHERE id = $1
		`, reqID, revTitle, summary, deadlineNote, attachedFilename)
	} else {
		reqID = uuid.New()
		if _, ierr := s.pool.Exec(ctx, `
			INSERT INTO revision_approval_requests (
				id, brand_id, order_id, conversation_id, title, revision_summary, deadline_note, attached_filename, owner_phone_snapshot, status
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'pending')
		`, reqID, brandID, orderID, convID, revTitle, summary, deadlineNote, attachedFilename, ownerPhone); ierr != nil {
			slog.Error("failed to insert revision_approval_requests", "conv_id", convID, "err", ierr)
		}
	}

	if orderID != nil && *orderID != uuid.Nil {
		if _, uerr := s.pool.Exec(ctx, `UPDATE orders SET agent_stage=$2, updated_at=NOW() WHERE id=$1`, *orderID, StageMenungguACCRevisi); uerr != nil {
			slog.Error("failed to set MENUNGGU_ACC_REVISI", "order_id", *orderID, "err", uerr)
		}
		res.OrderID = *orderID
		res.OrderCode = orderCode
	}

	if autoSend {
		_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
	}
	notifyDev, notifyMsgID, nerr := s.sendOwnerRevisionApprovalAlert(ctx, brandID, orderID, orderCode, revTitle, custName, summary, deadlineNote, attachedFilename, deviceID)
	if nerr != nil {
		_, _ = s.pool.Exec(ctx, `UPDATE revision_approval_requests SET status='failed', notify_device_id=$2, updated_at=NOW() WHERE id=$1`, reqID, notifyDev)
	} else {
		_, _ = s.pool.Exec(ctx, `UPDATE revision_approval_requests SET notify_device_id=$2, notify_gateway_message_id=$3, updated_at=NOW() WHERE id=$1`, reqID, notifyDev, notifyMsgID)
		s.scheduleOwnerCallReminder(ctx, ownerCallReminderInput{
			SourceType:             "revision_approval",
			SourceID:               &reqID,
			BrandID:                &brandID,
			ConversationID:         &convID,
			OwnerPhone:             ownerPhone,
			DeviceID:               notifyDev,
			NotifyGatewayMessageID: notifyMsgID,
			Summary:                fmt.Sprintf("Persetujuan revisi %s", revTitle),
		})
		res.OwnerNotified = true
		res.OwnerMsgID = notifyMsgID
	}
	if s.hub != nil {
		s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
			"event": "revision.updated", "device_id": deviceID, "chat_jid": waJID, "conversation_id": convID,
		}}, "owner")
	}
	res.Handled = true
	res.Stage = StageMenungguACCRevisi
	res.ReplyText = reply
	res.Intent = "revision_pending_owner_acc"
	return res, true
}

// applyRevisionDecision atomically approves or rejects (with mandatory reason) a pending revision request,
// updates linked order/assignment/reviews if present, notifies client & owner, and broadcasts WS events.
func (s *Server) applyRevisionDecision(ctx context.Context, reqID uuid.UUID, isACC bool, rejectReason string, notifyOwnerWA bool, ownerPhone string) (map[string]any, int, error) {
	reason := strings.TrimSpace(rejectReason)
	if !isACC && reason == "" {
		return map[string]any{
			"status":     "revision_reject_reason_required",
			"request_id": reqID,
			"error":      "reason_required",
			"message":    "Penolakan revisi wajib disertai alasan untuk klien.",
		}, http.StatusBadRequest, fmt.Errorf("alasan penolakan wajib diisi")
	}

	var (
		brandID, convID       uuid.UUID
		orderID               *uuid.UUID
		revSummary, notifyDev string
		reqStat, revTitle     string
	)
	err := s.pool.QueryRow(ctx, `
		SELECT brand_id, order_id, conversation_id, COALESCE(NULLIF(title,''), 'Revisi Pesanan'), revision_summary, COALESCE(notify_device_id,''), status
		FROM revision_approval_requests
		WHERE id = $1
	`, reqID).Scan(&brandID, &orderID, &convID, &revTitle, &revSummary, &notifyDev, &reqStat)
	if err != nil {
		return map[string]any{"error": "not_found"}, http.StatusNotFound, err
	}

	sendOwnerFeedback := func(devID, msg string) {
		if !notifyOwnerWA || ownerPhone == "" {
			return
		}
		ownerJID := ownerPhone + "@s.whatsapp.net"
		if live, ok := s.liveGOWA(); ok {
			d := s.resolveLiveSendDevice(ctx, live, devID)
			_, _, _ = live.ProxyJSON(ctx, http.MethodPost, "/send/message", d, map[string]any{
				"phone":   ownerJID,
				"message": msg,
			})
		} else {
			_, _ = s.gw.SendText(ctx, gateway.SendTextRequest{To: ownerJID, Body: msg})
		}
	}

	if reqStat != "pending" {
		sendOwnerFeedback(notifyDev, fmt.Sprintf("ℹ️ Permintaan revisi ini sebelumnya sudah diproses (%s).", reqStat))
		return map[string]any{"status": "revision_already_decided", "current_status": reqStat, "request_id": reqID}, http.StatusOK, nil
	}

	var clientWAJID, convDev, orderCode string
	var approvedSubID *uuid.UUID
	_ = s.pool.QueryRow(ctx, `
		SELECT COALESCE(cv.gateway_device_id, ''), c.wa_jid
		FROM conversations cv
		JOIN customers c ON c.id = cv.customer_id
		WHERE cv.id = $1
	`, convID).Scan(&convDev, &clientWAJID)
	if orderID != nil && *orderID != uuid.Nil {
		_ = s.pool.QueryRow(ctx, `
			SELECT o.order_code, o.approved_submission_id
			FROM orders o WHERE o.id = $1
		`, *orderID).Scan(&orderCode, &approvedSubID)
	}
	if convDev == "" {
		convDev = notifyDev
	}
	orderLabel := orderCode
	if orderLabel == "" {
		orderLabel = revTitle
	}

	var ownerUserID *uuid.UUID
	var uid uuid.UUID
	if s.pool.QueryRow(ctx, `SELECT id FROM users WHERE role='owner' ORDER BY created_at ASC LIMIT 1`).Scan(&uid) == nil {
		ownerUserID = &uid
	}

	tx, terr := s.pool.Begin(ctx)
	if terr != nil {
		return map[string]any{"error": "db_error"}, http.StatusInternalServerError, terr
	}
	defer tx.Rollback(ctx)

	if isACC {
		_, _ = tx.Exec(ctx, `UPDATE revision_approval_requests SET status='approved', decided_at=NOW(), updated_at=NOW() WHERE id=$1`, reqID)
		if orderID != nil && *orderID != uuid.Nil {
			_, _ = tx.Exec(ctx, `UPDATE orders SET status='active', agent_stage=$2, updated_at=NOW() WHERE id=$1`, *orderID, StageDiproses)
			_, _ = tx.Exec(ctx, `
				INSERT INTO assignments (id, order_id, executor_type, status, worker_id, worker_fee, category, required_skill, public_summary, hold_reason)
				VALUES ($1,$2,'owner','revision_requested',$3,0,'internal','owner','Revisi pesanan',$4)
				ON CONFLICT (order_id) DO UPDATE SET
					status = 'revision_requested',
					hold_reason = $4,
					updated_at = NOW()
			`, uuid.New(), *orderID, ownerUserID, revSummary)
			if approvedSubID != nil && *approvedSubID != uuid.Nil && ownerUserID != nil {
				_, _ = tx.Exec(ctx, `
					INSERT INTO reviews (id, order_id, submission_id, reviewer_id, decision, notes)
					VALUES ($1,$2,$3,$4,'revision_requested',$5)
				`, uuid.New(), *orderID, *approvedSubID, *ownerUserID, revSummary)
			}
		}
		if err := tx.Commit(ctx); err != nil {
			slog.Warn("commit revision approval failed", "req_id", reqID, "err", err)
			return map[string]any{"error": "commit_error"}, http.StatusInternalServerError, err
		}
		s.markOwnerCallReminderAnswered(ctx, "revision_approval", reqID)
		clientMsg := "Revisi disetujui dan sedang kami proses ya, Kak 🙏"
		_, _ = s.sendOutboundStageText(ctx, brandID, convID, convDev, clientWAJID, clientMsg, "ai")
		sendOwnerFeedback(convDev, fmt.Sprintf("✅ Revisi %s disetujui, label Revisi aktif di daftar chat, dan klien sudah dikabari.", orderLabel))
		if s.hub != nil {
			s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
				"event": "revision.updated", "device_id": convDev, "chat_jid": clientWAJID, "conversation_id": convID, "revision_status": "approved",
			}}, "owner")
			if orderID != nil && *orderID != uuid.Nil {
				s.hub.BroadcastToRoles(ws.Event{Type: "order.updated", Payload: map[string]any{
					"order_id": *orderID, "order_code": orderCode, "status": "active", "revision_status": "revision_requested",
				}}, "owner")
			}
		}
		resp := map[string]any{"status": "revision_acc_recorded", "request_id": reqID, "decided_at": time.Now()}
		if orderID != nil {
			resp["order_id"] = *orderID
			resp["order_code"] = orderCode
		}
		return resp, http.StatusOK, nil
	}

	// TOLAK (mandatory reason already validated above)
	_, _ = tx.Exec(ctx, `UPDATE revision_approval_requests SET status='rejected', reject_reason=$2, decided_at=NOW(), updated_at=NOW() WHERE id=$1`, reqID, reason)
	if orderID != nil && *orderID != uuid.Nil {
		_, _ = tx.Exec(ctx, `UPDATE orders SET agent_stage=$2, updated_at=NOW() WHERE id=$1`, *orderID, StageDiproses)
	}
	if err := tx.Commit(ctx); err != nil {
		return map[string]any{"error": "commit_error"}, http.StatusInternalServerError, err
	}
	s.markOwnerCallReminderAnswered(ctx, "revision_approval", reqID)
	clientMsg := fmt.Sprintf("Maaf Kak, untuk permintaan revisinya belum bisa diklaim ya.\n\nAlasan: %s", reason)
	_, _ = s.sendOutboundStageText(ctx, brandID, convID, convDev, clientWAJID, clientMsg, "ai")
	sendOwnerFeedback(convDev, fmt.Sprintf("❌ Revisi %s ditolak (alasan: %s), dihapus dari daftar pesanan, dan klien sudah dikabari.", orderLabel, reason))
	if s.hub != nil {
		s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
			"event": "revision.updated", "device_id": convDev, "chat_jid": clientWAJID, "conversation_id": convID, "revision_status": "rejected",
		}}, "owner")
		if orderID != nil && *orderID != uuid.Nil {
			s.hub.BroadcastToRoles(ws.Event{Type: "order.updated", Payload: map[string]any{
				"order_id": *orderID, "order_code": orderCode, "revision_status": "rejected", "reject_reason": reason,
			}}, "owner")
		}
	}
	resp := map[string]any{"status": "revision_rejected", "request_id": reqID, "reject_reason": reason}
	if orderID != nil {
		resp["order_id"] = *orderID
		resp["order_code"] = orderCode
	}
	return resp, http.StatusOK, nil
}

// tryHandleOwnerRevisionVerificationReply processes owner's direct WA Reply (ACC / TOLAK-<alasan>) to a revision approval alert.
func (s *Server) tryHandleOwnerRevisionVerificationReply(ctx context.Context, p waHookPayload) (bool, map[string]any, int) {
	if p.FromMe || strings.HasSuffix(p.WAJID, "@g.us") {
		return false, nil, 0
	}
	gcfg := s.loadGlobalSettings(ctx)
	ownerPhone := normalizeOwnerWAPhone(gcfg.OwnerWANumber)
	senderPhone := normalizeOwnerWAPhone(p.Phone)
	if senderPhone == "" {
		senderPhone = normalizeOwnerWAPhone(strings.Split(p.WAJID, "@")[0])
	}
	if ownerPhone == "" || senderPhone != ownerPhone {
		return false, nil, 0
	}

	rawBody := strings.TrimSpace(p.Body)
	low := strings.ToLower(strings.Trim(rawBody, ".!?, "))
	isACC := low == "acc" || low == "setuju" || low == "ok" || low == "oke" || low == "ya" || low == "gas" || low == "proses"
	isReject := false
	rejectReason := ""
	switch {
	case low == "tolak" || low == "tidak" || low == "no" || low == "reject" || low == "batal" || low == "tidak bisa" || low == "gabisa" || low == "ga bisa":
		isReject = true
	case strings.HasPrefix(low, "tolak-"):
		isReject = true
		rejectReason = strings.TrimSpace(rawBody[len("tolak-"):])
	case strings.HasPrefix(low, "tolak -"):
		isReject = true
		rejectReason = strings.TrimSpace(rawBody[len("tolak -"):])
	case strings.HasPrefix(low, "tolak:"):
		isReject = true
		rejectReason = strings.TrimSpace(rawBody[len("tolak:"):])
	case strings.HasPrefix(low, "tolak "):
		isReject = true
		rejectReason = strings.TrimSpace(rawBody[len("tolak "):])
	}
	if !isACC && !isReject {
		return false, nil, 0
	}
	quoted := strings.TrimSpace(p.QuotedGatewayID)
	if quoted == "" {
		return false, nil, 0
	}

	var reqID uuid.UUID
	var notifyDev, reqStat string
	if err := s.pool.QueryRow(ctx, `
		SELECT id, COALESCE(notify_device_id,''), status
		FROM revision_approval_requests
		WHERE notify_gateway_message_id = $1
		LIMIT 1
	`, quoted).Scan(&reqID, &notifyDev, &reqStat); err != nil {
		return false, nil, 0
	}

	// Enforce mandatory reject reason via WA reply!
	if isReject && strings.TrimSpace(rejectReason) == "" {
		if reqStat != "pending" {
			return true, map[string]any{"status": "revision_already_decided", "current_status": reqStat, "request_id": reqID}, http.StatusOK
		}
		warnMsg := "⚠️ Penolakan revisi wajib disertai alasan untuk klien.\nSilakan reply ulang pesan persetujuan tadi dengan format:\nTOLAK-<alasan>\n\nContoh: TOLAK-kuota free revisi sudah habis"
		ownerJID := ownerPhone + "@s.whatsapp.net"
		if live, ok := s.liveGOWA(); ok {
			d := s.resolveLiveSendDevice(ctx, live, notifyDev)
			_, _, _ = live.ProxyJSON(ctx, http.MethodPost, "/send/message", d, map[string]any{
				"phone":   ownerJID,
				"message": warnMsg,
			})
		} else {
			_, _ = s.gw.SendText(ctx, gateway.SendTextRequest{To: ownerJID, Body: warnMsg})
		}
		return true, map[string]any{"status": "revision_reject_reason_required", "request_id": reqID}, http.StatusOK
	}

	resp, code, _ := s.applyRevisionDecision(ctx, reqID, isACC, rejectReason, true, ownerPhone)
	return true, resp, code
}

func (s *Server) handleDecideRevision(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	reqID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	dec := strings.ToLower(strings.TrimSpace(req.Decision))
	if dec != "approve" && dec != "reject" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_decision", "message": "decision harus 'approve' atau 'reject'"})
		return
	}
	ownerPhone := normalizeOwnerWAPhone(s.loadGlobalSettings(r.Context()).OwnerWANumber)
	resp, code, _ := s.applyRevisionDecision(r.Context(), reqID, dec == "approve", req.Reason, false, ownerPhone)
	if code < 400 {
		s.audit(r.Context(), actor, "revision."+dec, "revision", reqID.String(), map[string]any{"reason": req.Reason})
	}
	writeJSON(w, code, resp)
}

func (s *Server) handleCompleteRevision(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	reqID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	ctx := r.Context()
	var convID uuid.UUID
	var deviceID, waJID string
	err = s.pool.QueryRow(ctx, `
		UPDATE revision_approval_requests rr
		SET status = 'completed', completed_at = NOW(), updated_at = NOW()
		FROM conversations cv
		JOIN customers c ON c.id = cv.customer_id
		WHERE rr.id = $1 AND cv.id = rr.conversation_id AND rr.status = 'approved'
		RETURNING rr.conversation_id, COALESCE(cv.gateway_device_id, ''), c.wa_jid
	`, reqID).Scan(&convID, &deviceID, &waJID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "Revisi ACC tidak ditemukan atau sudah selesai."})
		return
	}
	if s.hub != nil {
		s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
			"event": "revision.updated", "device_id": deviceID, "chat_jid": waJID, "conversation_id": convID, "revision_status": "completed",
		}}, "owner")
	}
	s.audit(ctx, actor, "revision.completed", "revision", reqID.String(), map[string]any{"conversation_id": convID})
	writeJSON(w, http.StatusOK, map[string]any{"status": "completed", "request_id": reqID})
}
