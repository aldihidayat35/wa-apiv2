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
	"github.com/projekgowa/app/internal/ws"
)

// stripWorkerUnsafePII removes customer name, customer phone (raw & normalized), and owner phone
// from worker-facing brief text so copied notes never leak client PII.
func (s *Server) stripWorkerUnsafePII(ctx context.Context, text, custName, custPhone string) string {
	out := sanitizeReplyNoOwnerNumber(ctx, s, text)
	if n := strings.TrimSpace(custName); n != "" && len([]rune(n)) >= 3 {
		out = sanitizeNoProfileName(out, n)
		re := regexp.MustCompile(`(?i)` + regexp.QuoteMeta(n))
		out = re.ReplaceAllString(out, "")
	}
	digits := normalizeOwnerWAPhone(custPhone)
	for _, tok := range []string{strings.TrimSpace(custPhone), digits} {
		if len(tok) >= 7 {
			out = strings.ReplaceAll(out, tok, "")
			if strings.HasPrefix(tok, "62") && len(tok) > 8 {
				out = strings.ReplaceAll(out, "0"+tok[2:], "")
			}
		}
	}
	return strings.TrimSpace(formatListSpacing(out))
}

func buildFallbackOrderNotes(title string, rawFormData, rawBriefNotes []byte, existingSummary string, inputFiles []string) string {
	parts := make([]string, 0, 6)
	if strings.TrimSpace(title) != "" {
		parts = append(parts, "Layanan: "+strings.TrimSpace(title))
	}
	fd := map[string]string{}
	if len(rawFormData) > 0 && json.Unmarshal(rawFormData, &fd) == nil && len(fd) > 0 {
		for k, v := range fd {
			if strings.HasPrefix(k, "_") || strings.TrimSpace(v) == "" {
				continue
			}
			label := strings.ReplaceAll(k, "_", " ")
			parts = append(parts, fmt.Sprintf("- %s: %s", label, strings.TrimSpace(v)))
		}
	}
	notes := make([]StageBriefNote, 0)
	if len(rawBriefNotes) > 0 && json.Unmarshal(rawBriefNotes, &notes) == nil && len(notes) > 0 {
		for _, n := range notes {
			if strings.TrimSpace(n.Text) != "" {
				parts = append(parts, "- "+strings.TrimSpace(n.Text))
			}
		}
	}
	if len(parts) <= 1 && strings.TrimSpace(existingSummary) != "" {
		return strings.TrimSpace(existingSummary)
	}
	if len(inputFiles) > 0 {
		parts = append(parts, "", "File Lampiran:")
		for _, fn := range inputFiles {
			parts = append(parts, "- "+fn)
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

// summarizeOrderBriefFromHistory reads the order metadata and full conversation history (up to 80 messages),
// generates a clean worker-ready summary via live SumoPod LLM (or structured fallback in non-live mode),
// strips all client/owner PII, and persists the result into orders.summary_text + order_briefs.
func (s *Server) summarizeOrderBriefFromHistory(ctx context.Context, orderID uuid.UUID) (string, int, error) {
	var (
		brandID, custID uuid.UUID
		convIDPtr       *uuid.UUID
		orderCode       string
		title           string
		existingSummary string
		rawFormData     []byte
		rawBriefNotes   []byte
		deadlineAt      *time.Time
		custName        string
		custPhone       string
	)
	err := s.pool.QueryRow(ctx, `
		SELECT o.brand_id, o.conversation_id, o.customer_id, o.order_code, o.title,
		       COALESCE(o.summary_text, ''), o.form_data, o.brief_notes, o.deadline_at,
		       COALESCE(c.name, ''), COALESCE(c.phone, '')
		FROM orders o
		LEFT JOIN customers c ON c.id = o.customer_id
		WHERE o.id = $1
	`, orderID).Scan(
		&brandID, &convIDPtr, &custID, &orderCode, &title,
		&existingSummary, &rawFormData, &rawBriefNotes, &deadlineAt,
		&custName, &custPhone,
	)
	if err != nil {
		return "", 0, err
	}

	inputFiles := make([]string, 0)
	if arows, aerr := s.pool.Query(ctx, `
		SELECT filename FROM assets
		WHERE order_id = $1 AND kind = 'customer_input'
		ORDER BY created_at ASC
	`, orderID); aerr == nil {
		defer arows.Close()
		for arows.Next() {
			var fn string
			if arows.Scan(&fn) == nil && strings.TrimSpace(fn) != "" {
				inputFiles = append(inputFiles, strings.TrimSpace(fn))
			}
		}
	}

	fallback := buildFallbackOrderNotes(title, rawFormData, rawBriefNotes, existingSummary, inputFiles)
	summary := fallback

	eff := s.loadEffectiveAIConfig(ctx)
	var convID uuid.UUID
	if convIDPtr != nil {
		convID = *convIDPtr
	}
	if eff.GlobalEnabled && eff.Mode == "live" && strings.TrimSpace(eff.BaseURL) != "" && strings.TrimSpace(eff.APIKey) != "" && convID != uuid.Nil {
		histCtx := s.loadClientHistoryContext(ctx, brandID, custID, convID)
		recentHistory := make([]string, 0, len(histCtx.Messages))
		for _, m := range histCtx.Messages {
			recentHistory = append(recentHistory, fmt.Sprintf("[%s] %s: %s", m.Timestamp, m.Role, m.Body))
		}
		stageMeta := map[string]any{
			"order_code":        orderCode,
			"service_title":     title,
			"form_data":         json.RawMessage(rawFormData),
			"customer_files":    inputFiles,
			"action":            "summarize_worker_order_notes",
		}
		if deadlineAt != nil {
			stageMeta["deadline_wib"] = formatWIBTimestamp(*deadlineAt)
		}
		sys := "Kamu adalah asisten admin yang menyusun CATATAN ORDER berisi SPESIFIKASI TUGAS SAJA dalam BAHASA INDONESIA FORMAL DAN TERSTRUKTUR untuk worker/pekerja dari seluruh riwayat percakapan klien. " +
			"Tulis di field draft_reply menggunakan format rapi per baris (hanya cantumkan bagian yang datanya benar-benar tersedia):\n" +
			"Layanan: ...\n" +
			"Judul / Topik: ...\n" +
			"Spesifikasi & Format: ...\n" +
			"Identitas Tugas: ...\n" +
			"Deadline: ...\n" +
			"Catatan Teknis: ...\n" +
			"Ubah seluruh gaya bahasa santai klien menjadi kalimat bahasa Indonesia formal yang baku, jelas, dan profesional (contoh: 'bebas aja kak' diubah menjadi 'Mengikuti ketentuan standar / fleksibel sesuai kebutuhan'). " +
			"DILARANG KERAS menulis narasi status/proses seperti 'pelanggan aktif', 'menunggu file revisi', 'sudah dibayar', 'sedang diproses', 'klien ingin', 'sudah dikonfirmasi', atau riwayat revisi/obrolan. " +
			"DILARANG KERAS mencantumkan nama klien, nomor WhatsApp klien, harga/biaya/DP, kata 'owner', atau nomor telepon owner. " +
			"Abaikan layanan atau permintaan yang dibatalkan klien. Jangan menyapa klien. " +
			"Balas STRICTLY JSON: {\"intent\": \"order_notes_summary\", \"draft_reply\": string}."
		provider := ai.NewSumoPodProvider(eff.BaseURL, eff.APIKey, eff.Model)
		sumStart := time.Now()
		out, llmErr := provider.GenerateDraft(ctx, ai.Request{
			CustomerName:    custName,
			OmitProfileName: true,
			MessageText:     "Buat ringkasan catatan order terbaru yang siap dikirim ke worker.",
			RecentHistory:   recentHistory,
			HistoryMessages: histCtx.Messages,
			SystemPrompt:    sys,
			Temperature:     0.2,
			MaxTokens:       8192,
			ReasoningEffort: eff.ReasoningEffort,
			StageContext:    stageMeta,
		})
		sumLat := int(time.Since(sumStart).Milliseconds())
		var convPtr *uuid.UUID
		if convID != uuid.Nil {
			cp := convID
			convPtr = &cp
		}
		ordPtr := orderID
		if llmErr == nil {
			s.recordAIUsage(ctx, aiUsageRecord{
				BrandID:        brandID,
				ConversationID: convPtr,
				OrderID:        &ordPtr,
				ModelID:        out.ModelID,
				PromptVersion:  "order-notes-v1",
				UsagePurpose:   "order_summary",
				UsageDetail:    "Rangkum catatan formal order · " + orderCode,
				Intent:         "order_notes_summary",
				DraftReply:     out.DraftReply,
				TokensIn:       out.TokensIn,
				TokensOut:      out.TokensOut,
				CostIDR:        out.CostIDR,
				LatencyMS:      sumLat,
				Status:         "sent",
			})
			if strings.TrimSpace(out.DraftReply) != "" {
				summary = out.DraftReply
			}
		} else {
			s.recordAIUsage(ctx, aiUsageRecord{
				BrandID:        brandID,
				ConversationID: convPtr,
				OrderID:        &ordPtr,
				ModelID:        eff.Model,
				PromptVersion:  "order-notes-v1",
				UsagePurpose:   "order_summary",
				UsageDetail:    "Gagal rangkum catatan order · " + orderCode,
				Intent:         "order_notes_summary",
				LatencyMS:      sumLat,
				Status:         "failed",
				ErrorMessage:   llmErr.Error(),
			})
			slog.Warn("order notes LLM summary fallback", "order_id", orderID, "err", llmErr)
		}
	}

	summary = s.stripWorkerUnsafePII(ctx, summary, custName, custPhone)
	if summary == "" {
		summary = s.stripWorkerUnsafePII(ctx, fallback, custName, custPhone)
	}

	tx, terr := s.pool.Begin(ctx)
	if terr != nil {
		return "", 0, terr
	}
	defer tx.Rollback(ctx)

	var newSumVer int
	if err := tx.QueryRow(ctx, `
		UPDATE orders
		SET summary_text = $2, summary_version = GREATEST(COALESCE(summary_version, 0), 0) + 1, updated_at = NOW()
		WHERE id = $1
		RETURNING summary_version
	`, orderID, summary).Scan(&newSumVer); err != nil {
		return "", 0, err
	}

	var nextBriefVer int
	_ = tx.QueryRow(ctx, `SELECT COALESCE(MAX(version), 0) + 1 FROM order_briefs WHERE order_id = $1`, orderID).Scan(&nextBriefVer)
	if _, err := tx.Exec(ctx, `
		INSERT INTO order_briefs (id, order_id, version, deliverables, specs, deadline_at, owner_notes, worker_visible_summary)
		VALUES ($1, $2, $3, $4, $5, $6, '', $5)
	`, uuid.New(), orderID, nextBriefVer, title, summary, deadlineAt); err != nil {
		return "", 0, err
	}

	if err := tx.Commit(ctx); err != nil {
		return "", 0, err
	}
	return summary, newSumVer, nil
}

// triggerOrderSummaryIfEmptyAsync runs summarizeOrderBriefFromHistory in the background ONLY
// when the order does not have a summary yet, so entering DP/DIPROSES never blocks the WA reply.
func (s *Server) triggerOrderSummaryIfEmptyAsync(orderID uuid.UUID) {
	if orderID == uuid.Nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		var existing string
		err := s.pool.QueryRow(ctx, `SELECT TRIM(COALESCE(summary_text, '')) FROM orders WHERE id = $1`, orderID).Scan(&existing)
		if err != nil {
			return
		}
		isRawSemicolon := strings.Contains(existing, "; ") && !strings.Contains(existing, "\n")
		if existing != "" && !isRawSemicolon {
			return
		}
		summary, ver, err := s.summarizeOrderBriefFromHistory(ctx, orderID)
		if err != nil {
			slog.Warn("async order notes summary failed", "order_id", orderID, "err", err)
			return
		}
		s.hub.BroadcastToRoles(ws.Event{Type: "order.updated", Payload: map[string]any{
			"order_id": orderID, "summary_version": ver, "summary_ready": summary != "",
		}}, "owner")
	}()
}

// handleSummarizeOrderNotes handles POST /api/v1/orders/{id}/summarize-notes (owner action: "Perbarui dari Chat").
func (s *Server) handleSummarizeOrderNotes(w http.ResponseWriter, r *http.Request) {
	orderID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var exists bool
	if err := s.pool.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM orders WHERE id = $1)`, orderID).Scan(&exists); err != nil || !exists {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "Pesanan tidak ditemukan"})
		return
	}
	summary, ver, err := s.summarizeOrderBriefFromHistory(r.Context(), orderID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "summarize_failed", "message": "Gagal merangkum catatan order dari chat"})
		return
	}
	s.hub.BroadcastToRoles(ws.Event{Type: "order.updated", Payload: map[string]any{
		"order_id": orderID, "summary_version": ver, "summary_ready": summary != "",
	}}, "owner")
	writeJSON(w, http.StatusOK, map[string]any{
		"order_id":        orderID,
		"summary_text":    summary,
		"summary_version": ver,
	})
}
