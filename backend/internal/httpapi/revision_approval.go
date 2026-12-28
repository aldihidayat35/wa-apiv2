package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
	"github.com/projekgowa/app/internal/gateway"
	"github.com/projekgowa/app/internal/ws"
)

const (
	StageMenungguDetailRevisi = "MENUNGGU_DETAIL_REVISI"
	StageMenungguACCRevisi    = "MENUNGGU_ACC_REVISI"
)

func isRevisionRequestIntent(msg string) bool {
	l := strings.ToLower(strings.TrimSpace(msg))
	if l == "" {
		return false
	}
	for _, kw := range []string{
		"revisi", "mau revisi", "minta revisi", "bisa revisi", "ada revisi",
		"tolong perbaiki", "mau perbaiki", "ganti bagian", "ubah bagian",
	} {
		if strings.Contains(l, kw) {
			return true
		}
	}
	return false
}

// isPureRevisionAsk returns true only when client asks whether they can revise without specifying concrete revision points/cancellations yet.
func isPureRevisionAsk(msg string) bool {
	l := strings.ToLower(strings.TrimSpace(msg))
	if !isRevisionRequestIntent(l) {
		return false
	}
	for _, detail := range []string{
		"gak jadi", "ga jadi", "nggak jadi", "batal", "hapus", "coret",
		"ganti", "ubah", "tambah", "tambahkan", "rubah", "kurangi", "perbaiki di",
		"halaman", "judul", "dosen", "kelompok", "nama", "tabel", "bab", "lampiran", "gambar", "font", "spasi", "format",
	} {
		if strings.Contains(l, detail) {
			return false
		}
	}
	return len([]rune(l)) <= 45
}

func (s *Server) sendOwnerRevisionApprovalAlert(
	ctx context.Context,
	brandID, orderID uuid.UUID,
	orderCode, title, clientName, revSummary, deviceID string,
) (string, string, error) {
	brandName, _ := s.loadBrandNameAndColor(ctx, brandID)
	gcfg := s.loadGlobalSettings(ctx)
	ownerPhone := normalizeOwnerWAPhone(gcfg.OwnerWANumber)
	if ownerPhone == "" {
		errMsg := "Nomor WhatsApp Owner belum diatur di Pengaturan Global."
		s.notifyOwnersEscalation(ctx, brandID, "Persetujuan Revisi • "+brandName,
			fmt.Sprintf("%s • %s • Revisi: %s. %s", brandName, orderCode, revSummary, errMsg), orderID.String())
		return "", "", fmt.Errorf("%s", errMsg)
	}

	ownerMsg := fmt.Sprintf("✏️ *PERSETUJUAN REVISI*\n\n• Brand: %s\n• Pesanan: %s (%s)\n• Klien: %s\n\n📋 *Poin Revisi Diminta*\n%s\n\n👉 *Reply pesan ini dengan:*\n• ACC — setujui & catat revisi otomatis\n• TOLAK — tolak permintaan revisi\n• TOLAK-<alasan> — tolak disertai alasan untuk klien",
		brandName, orderCode, title, strings.TrimSpace(clientName), revSummary)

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
		fmt.Sprintf("%s • %s: %s (balas ACC / TOLAK di WA owner).", brandName, orderCode, revSummary), orderID.String())
	return dev, gwMsgID, sendErr
}

// summarizeRevisionFromHistory uses the live LLM to read the full conversation history
// (including additions AND cancellations like "revisi nomor halaman nya gak jadi kak")
// and produce both a clean final bullet summary for the owner and a warm reply to the client.
func (s *Server) summarizeRevisionFromHistory(
	ctx context.Context,
	brandID, convID, custID uuid.UUID,
	deviceID, custName, orderCode, orderTitle, latestMsg string,
) (finalSummary string, clientReply string) {
	fallbackSummary := strings.TrimSpace(latestMsg)
	fallbackReply := "Baik Kak, permintaan revisinya sudah kami catat dan diteruskan ke tim untuk dicek dulu ya. Mohon ditunggu sebentar, Kak."

	eff := s.loadEffectiveAIConfig(ctx)
	if !eff.GlobalEnabled || eff.Mode != "live" || eff.BaseURL == "" || eff.APIKey == "" {
		return fallbackSummary, fallbackReply
	}
	histCtx := s.loadClientHistoryContext(ctx, brandID, custID, convID)
	recentHistory := make([]string, 0, len(histCtx.Messages))
	for _, m := range histCtx.Messages {
		recentHistory = append(recentHistory, fmt.Sprintf("[%s] %s: %s", m.Timestamp, m.Role, m.Body))
	}
	provider := ai.NewSumoPodProvider(eff.BaseURL, eff.APIKey, eff.Model)
	sys := "Kamu adalah asisten admin yang merangkum daftar revisi akhir dari seluruh riwayat percakapan klien. " +
		"HAPUS TOTAL semua poin revisi yang dibatalkan klien (mis. 'gak jadi', 'batal', 'hapus') — JANGAN sebutkan poin yang dibatalkan di dalam field facts. " +
		"Field facts HANYA boleh berisi poin revisi yang MASIH AKTIF/JADI saja (array kosong [] jika klien membatalkan semua revisinya). " +
		"Balas STRICTLY JSON: {\"intent\": \"revision_summary\", \"facts\": string[], \"draft_reply\": string}. " +
		"Isi draft_reply dengan balasan ramah ke klien (panggil 'Kak', tanpa nama profil WA, tanpa kata 'owner' atau nomor internal): jika ada poin aktif, tampilkan list bernomor di baris masing-masing lalu tambahkan 1 baris kosong (\\n\\n) sebelum kalimat penutup bahwa permintaan revisi sudah diteruskan ke tim untuk dicek (JANGAN menyatakan 'langsung kami proses sekarang' sebelum persetujuan tim!). Jika semua poin dibatalkan (facts kosong), konfirmasi revisi dibatalkan dengan sopan."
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
		StageContext: map[string]any{
			"order_code":  orderCode,
			"order_title": orderTitle,
			"action":      "summarize_active_revision_points",
		},
	})
	if err != nil || strings.TrimSpace(out.DraftReply) == "" {
		slog.Warn("revision LLM summary failed", "order_code", orderCode, "err", err)
		return fallbackSummary, fallbackReply
	}
	reply := sanitizeNoProfileName(sanitizeReplyNoOwnerNumber(ctx, s, out.DraftReply), custName)
	var sumLines []string
	for i, f := range out.Facts {
		t := strings.TrimSpace(f)
		if t != "" {
			sumLines = append(sumLines, fmt.Sprintf("%d) %s", i+1, t))
		}
	}
	summary := strings.Join(sumLines, "\n")
	if summary == "" {
		// All revision points cancelled — return empty summary so owner is NOT alerted!
		return "", reply
	}
	// Guarantee crisp WhatsApp formatting with a blank line after the list before the closing sentence.
	cleanReply := fmt.Sprintf("Siap, Kak 😊 Kesimpulan revisi finalnya:\n\n%s\n\nPermintaan revisinya sudah kami teruskan ke tim dulu untuk dicek ya, Kak. Begitu ada kabar selanjutnya, langsung kami infokan 😊", summary)
	return summary, cleanReply
}

// tryHandleClientRevisionTurn handles post-delivery revision requests cleanly:
// 1. Pure ask ("mau revisi bisa?") -> replies with exact catalog free revision quota & asks for details.
// 2. Details / additions / cancellations ("ganti nama dosen", "nomor halaman gak jadi") ->
//    summarizes active revision points across full history via LLM, saves/updates pending revision_approval_requests,
//    and forwards the clean final summary to Owner WA (ACC / TOLAK).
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
	err := s.pool.QueryRow(ctx, `
		SELECT o.id, o.order_code, o.title, o.status, COALESCE(o.agent_stage, ''),
		       COALESCE(s.revision_limit, 1)
		FROM orders o
		LEFT JOIN services s ON s.id = o.service_id
		WHERE o.brand_id = $1 AND o.conversation_id = $2 AND o.status <> 'cancelled'
		  AND (o.status = 'closed' OR o.approved_submission_id IS NOT NULL)
		ORDER BY o.updated_at DESC
		LIMIT 1
	`, brandID, convID).Scan(&orderID, &orderCode, &orderTitle, &orderStatus, &agentStage, &revLimit)
	if err != nil {
		return res, false
	}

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

	// Step 2: Client is providing revision details, adding a point, or cancelling a point
	// (either already in revision flow OR message directly gives concrete revision details/cancellation)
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

		// Use live LLM to read full history and produce updated final revision summary (removing cancelled points!)
		summary, reply := s.summarizeRevisionFromHistory(ctx, brandID, convID, custID, deviceID, custName, orderCode, orderTitle, trimmed)
		// If client cancelled ALL revision points, do NOT alert owner — close pending request cleanly!
		if strings.TrimSpace(summary) == "" {
			_, _ = s.pool.Exec(ctx, `UPDATE revision_approval_requests SET status='rejected', reject_reason='Dibatalkan klien', decided_at=NOW(), updated_at=NOW() WHERE order_id=$1 AND status='pending'`, orderID)
			_, _ = s.pool.Exec(ctx, `UPDATE orders SET agent_stage=$2, updated_at=NOW() WHERE id=$1`, orderID, StageDiproses)
			if autoSend {
				_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
			}
			res.Handled = true
			res.OrderID = orderID
			res.OrderCode = orderCode
			res.Stage = StageDiproses
			res.ReplyText = reply
			res.Intent = "revision_cancelled_by_client"
			return res, true
		}
		gcfg := s.loadGlobalSettings(ctx)
		ownerPhone := normalizeOwnerWAPhone(gcfg.OwnerWANumber)

		// Check if there is already a pending request with the EXACT SAME summary (prevent duplicate summaries & duplicate owner alerts!)
		var reqID uuid.UUID
		var existingSummary, existingNotifyID string
		hasPending := s.pool.QueryRow(ctx, `
			SELECT id, revision_summary, COALESCE(notify_gateway_message_id,'')
			FROM revision_approval_requests
			WHERE order_id = $1 AND status = 'pending'
			ORDER BY created_at DESC LIMIT 1
		`, orderID).Scan(&reqID, &existingSummary, &existingNotifyID) == nil && reqID != uuid.Nil

		normSum := func(v string) string {
			return strings.ToLower(strings.Join(strings.Fields(v), " "))
		}
		if hasPending && existingNotifyID != "" && normSum(existingSummary) == normSum(summary) {
			waitReply := "Baik Kak, permintaan revisinya masih menunggu konfirmasi tim ya. Begitu ada keputusan, langsung kami infokan 😊"
			if autoSend {
				_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, waitReply, "ai")
			}
			res.Handled = true
			res.OrderID = orderID
			res.OrderCode = orderCode
			res.Stage = StageMenungguACCRevisi
			res.ReplyText = waitReply
			res.Intent = "revision_already_pending_owner"
			return res, true
		}

		if hasPending {
			// Update existing pending summary & send updated alert to owner
			_, _ = s.pool.Exec(ctx, `
				UPDATE revision_approval_requests SET revision_summary = $2, updated_at = NOW() WHERE id = $1
			`, reqID, summary)
		} else {
			reqID = uuid.New()
			if _, ierr := s.pool.Exec(ctx, `
				INSERT INTO revision_approval_requests (
					id, brand_id, order_id, conversation_id, revision_summary, owner_phone_snapshot, status
				) VALUES ($1,$2,$3,$4,$5,$6,'pending')
			`, reqID, brandID, orderID, convID, summary, ownerPhone); ierr != nil {
				slog.Error("failed to insert revision_approval_requests", "order_id", orderID, "err", ierr)
			}
		}

		if _, uerr := s.pool.Exec(ctx, `UPDATE orders SET agent_stage=$2, updated_at=NOW() WHERE id=$1`, orderID, StageMenungguACCRevisi); uerr != nil {
			slog.Error("failed to set MENUNGGU_ACC_REVISI", "order_id", orderID, "err", uerr)
		}

		if autoSend {
			_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
		}
		notifyDev, notifyMsgID, nerr := s.sendOwnerRevisionApprovalAlert(ctx, brandID, orderID, orderCode, orderTitle, custName, summary, deviceID)
		if nerr != nil {
			_, _ = s.pool.Exec(ctx, `UPDATE revision_approval_requests SET status='failed', notify_device_id=$2, updated_at=NOW() WHERE id=$1`, reqID, notifyDev)
		} else {
			_, _ = s.pool.Exec(ctx, `UPDATE revision_approval_requests SET notify_device_id=$2, notify_gateway_message_id=$3, updated_at=NOW() WHERE id=$1`, reqID, notifyDev, notifyMsgID)
			res.OwnerNotified = true
			res.OwnerMsgID = notifyMsgID
		}
		res.Handled = true
		res.OrderID = orderID
		res.OrderCode = orderCode
		res.Stage = StageMenungguACCRevisi
		res.ReplyText = reply
		res.Intent = "revision_pending_owner_acc"
		return res, true
	}

	return res, false
}

// tryHandleOwnerRevisionVerificationReply processes owner's direct WA Reply (ACC / TOLAK) to a revision approval alert.
// On ACC: automatically records the revision in orders/assignments/reviews so it immediately appears in the dashboard UI,
// and replies "Oke kami proses." to the client.
// On TOLAK: leaves the order untouched and replies "Maaf Kak, untuk yang kakak minta tidak bisa direvisi."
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

	var (
		reqID, brandID, orderID, convID uuid.UUID
		revSummary, notifyDev, reqStat  string
	)
	err := s.pool.QueryRow(ctx, `
		SELECT id, brand_id, order_id, conversation_id, revision_summary, COALESCE(notify_device_id,''), status
		FROM revision_approval_requests
		WHERE notify_gateway_message_id = $1
		LIMIT 1
	`, quoted).Scan(&reqID, &brandID, &orderID, &convID, &revSummary, &notifyDev, &reqStat)
	if err != nil {
		return false, nil, 0
	}

	sendOwnerFeedback := func(devID, msg string) {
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
		return true, map[string]any{"status": "revision_already_decided", "current_status": reqStat, "order_id": orderID}, http.StatusOK
	}

	var clientWAJID, orderCode, convDev string
	var approvedSubID *uuid.UUID
	_ = s.pool.QueryRow(ctx, `
		SELECT o.order_code, o.approved_submission_id, cv.gateway_device_id, c.wa_jid
		FROM orders o
		JOIN conversations cv ON cv.id = o.conversation_id
		JOIN customers c ON c.id = o.customer_id
		WHERE o.id = $1
	`, orderID).Scan(&orderCode, &approvedSubID, &convDev, &clientWAJID)
	if convDev == "" {
		convDev = notifyDev
	}

	var ownerUserID *uuid.UUID
	var uid uuid.UUID
	if s.pool.QueryRow(ctx, `SELECT id FROM users WHERE role='owner' ORDER BY created_at ASC LIMIT 1`).Scan(&uid) == nil {
		ownerUserID = &uid
	}

	tx, terr := s.pool.Begin(ctx)
	if terr != nil {
		return true, map[string]any{"error": "db_error"}, http.StatusInternalServerError
	}
	defer tx.Rollback(ctx)

	if isACC {
		_, _ = tx.Exec(ctx, `UPDATE revision_approval_requests SET status='approved', decided_at=NOW(), updated_at=NOW() WHERE id=$1`, reqID)
		_, _ = tx.Exec(ctx, `UPDATE orders SET status='active', agent_stage=$2, updated_at=NOW() WHERE id=$1`, orderID, StageDiproses)
		_, _ = tx.Exec(ctx, `
			INSERT INTO assignments (id, order_id, executor_type, status, worker_id, worker_fee, category, required_skill, public_summary, hold_reason)
			VALUES ($1,$2,'owner','revision_requested',$3,0,'internal','owner','Revisi pesanan',$4)
			ON CONFLICT (order_id) DO UPDATE SET
				status = 'revision_requested',
				hold_reason = $4,
				updated_at = NOW()
		`, uuid.New(), orderID, ownerUserID, revSummary)
		if approvedSubID != nil && *approvedSubID != uuid.Nil && ownerUserID != nil {
			_, _ = tx.Exec(ctx, `
				INSERT INTO reviews (id, order_id, submission_id, reviewer_id, decision, notes)
				VALUES ($1,$2,$3,$4,'revision_requested',$5)
			`, uuid.New(), orderID, *approvedSubID, *ownerUserID, revSummary)
		}
		if err := tx.Commit(ctx); err != nil {
			slog.Warn("commit revision approval failed", "order_id", orderID, "err", err)
			return true, map[string]any{"error": "commit_error"}, http.StatusInternalServerError
		}
		clientMsg := "Revisi disetujui dan sedang kami proses ya, Kak."
		_, _ = s.sendOutboundStageText(ctx, brandID, convID, convDev, clientWAJID, clientMsg, "ai")
		sendOwnerFeedback(convDev, fmt.Sprintf("✅ Revisi %s disetujui, tercatat otomatis di dashboard, dan klien sudah dikabari.", orderCode))
		s.hub.BroadcastToRoles(ws.Event{Type: "order.updated", Payload: map[string]any{
			"order_id": orderID, "order_code": orderCode, "status": "active", "revision_status": "revision_requested",
		}}, "owner")
		return true, map[string]any{"status": "revision_acc_recorded", "order_id": orderID, "order_code": orderCode, "decided_at": time.Now()}, http.StatusOK
	}

	// TOLAK (optional reason via TOLAK-<alasan>)
	_, _ = tx.Exec(ctx, `UPDATE revision_approval_requests SET status='rejected', reject_reason=$2, decided_at=NOW(), updated_at=NOW() WHERE id=$1`, reqID, rejectReason)
	_, _ = tx.Exec(ctx, `UPDATE orders SET agent_stage=$2, updated_at=NOW() WHERE id=$1`, orderID, StageDiproses)
	if err := tx.Commit(ctx); err != nil {
		return true, map[string]any{"error": "commit_error"}, http.StatusInternalServerError
	}
	clientMsg := "Maaf Kak, untuk yang kakak minta tidak bisa direvisi."
	if strings.TrimSpace(rejectReason) != "" {
		clientMsg = fmt.Sprintf("Maaf Kak, untuk yang kakak minta tidak bisa direvisi.\n\nAlasan: %s", strings.TrimSpace(rejectReason))
	}
	_, _ = s.sendOutboundStageText(ctx, brandID, convID, convDev, clientWAJID, clientMsg, "ai")
	if strings.TrimSpace(rejectReason) != "" {
		sendOwnerFeedback(convDev, fmt.Sprintf("❌ Revisi %s ditolak (alasan: %s) dan klien sudah dikabari.", orderCode, strings.TrimSpace(rejectReason)))
	} else {
		sendOwnerFeedback(convDev, fmt.Sprintf("❌ Revisi %s ditolak dan klien sudah dikabari.", orderCode))
	}
	s.hub.BroadcastToRoles(ws.Event{Type: "order.updated", Payload: map[string]any{
		"order_id": orderID, "order_code": orderCode, "revision_status": "rejected", "reject_reason": rejectReason,
	}}, "owner")
	return true, map[string]any{"status": "revision_rejected", "order_id": orderID, "order_code": orderCode, "reject_reason": rejectReason}, http.StatusOK
}
