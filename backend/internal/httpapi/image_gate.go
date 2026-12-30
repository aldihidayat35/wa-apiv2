package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
)

const smartImageGateBulkThreshold = 5

// paymentProofAlertPayload carries raw payment proof bytes and AI Vision analysis for Owner WA forwarding.
type paymentProofAlertPayload struct {
	AttachmentID uuid.UUID
	SourceMsgID  string
	ImageBytes   []byte
	Filename     string
	MimeType     string
	Analysis     *ai.PaymentProofAnalysis
}

func isConfirmedPaymentProofAnalysis(a *ai.PaymentProofAnalysis) bool {
	if a == nil || !a.Analyzed {
		return false
	}
	return a.IsPaymentProof || a.Amount > 0 || a.Status == "berhasil" || a.Status == "pending"
}

func hasValidPaymentProofPayload(p *paymentProofAlertPayload) bool {
	if p == nil {
		return false
	}
	if p.Analysis == nil || !p.Analysis.Analyzed {
		return true
	}
	return isConfirmedPaymentProofAnalysis(p.Analysis)
}

func isImageAttachmentRow(a chatAttachmentRow) bool {
	return strings.EqualFold(strings.TrimSpace(a.MediaType), "image") ||
		strings.EqualFold(strings.TrimSpace(a.DetectedKind), "image") ||
		strings.HasPrefix(strings.ToLower(strings.TrimSpace(a.MimeType)), "image/")
}

// isDocumentationImageCaption detects captions indicating bulk/gallery/documentation photos
// (NOT task questions, guidelines, revisions, or payment proofs).
func isDocumentationImageCaption(combinedText string, images []chatAttachmentRow) bool {
	parts := []string{combinedText}
	for _, img := range images {
		if strings.TrimSpace(img.Caption) != "" {
			parts = append(parts, img.Caption)
		}
	}
	low := strings.ToLower(strings.TrimSpace(strings.Join(parts, " ")))
	if low == "" {
		return false
	}

	// Never treat images as documentation if the message mentions task questions, instructions, revisions, or payment proof.
	for _, keepKW := range []string{
		"soal", "ujian", "uts", "uas", "quiz", "kuis", "instruksi", "rubrik",
		"revisi", "perbaiki", "bukti tf", "bukti bayar", "bukti transfer",
		"sudah tf", "udah tf", "sudah bayar", "udah bayar", "struk", "nota",
	} {
		if strings.Contains(low, keepKW) {
			return false
		}
	}

	for _, docKW := range []string{
		"dokumentasi", "foto kegiatan", "foto acara", "foto lapangan",
		"foto observasi", "foto praktek", "foto praktik", "foto magang",
		"foto kkn", "lampiran foto", "galeri", "foto untuk dimasukkan",
		"foto untuk laporan", "foto untuk ppt", "foto produk",
		"foto anggota", "foto kelompok", "dokumentasi kegiatan",
		"foto-foto", "foto foto", "ini fotonya", "kirim foto",
	} {
		if strings.Contains(low, docKW) {
			return true
		}
	}
	return false
}

// countRecentBurstImages counts distinct image attachments in a conversation received within the last 3 minutes,
// merged with the current batch's image attachments, so multi-bubble bursts (>5 images) are accurately detected.
func (s *Server) countRecentBurstImages(ctx context.Context, brandID, convID uuid.UUID, batchImages []chatAttachmentRow) int {
	seen := make(map[uuid.UUID]bool, len(batchImages))
	for _, img := range batchImages {
		if img.ID != uuid.Nil {
			seen[img.ID] = true
		}
	}
	if s.pool == nil || convID == uuid.Nil {
		return len(seen)
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id FROM chat_attachments
		WHERE brand_id = $1 AND conversation_id = $2
		  AND (media_type = 'image' OR detected_kind = 'image' OR mime_type LIKE 'image/%')
		  AND received_at >= NOW() - interval '3 minutes'
	`, brandID, convID)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var id uuid.UUID
			if rows.Scan(&id) == nil && id != uuid.Nil {
				seen[id] = true
			}
		}
	}
	return len(seen)
}

func (s *Server) hasPendingPaymentOrderForConv(ctx context.Context, brandID, convID uuid.UUID) (awaiting bool, expectedAmt int64) {
	if s.pool == nil || brandID == uuid.Nil || convID == uuid.Nil {
		return false, 0
	}
	// Check active settlement / addon invoice first.
	err := s.pool.QueryRow(ctx, `
		SELECT i.amount
		FROM orders o
		JOIN invoices i ON i.order_id = o.id
		WHERE o.brand_id = $1 AND o.conversation_id = $2
		  AND o.status NOT IN ('cancelled', 'closed')
		  AND i.invoice_type IN ('settlement', 'addon')
		  AND i.status IN ('created', 'pending')
		ORDER BY i.created_at DESC
		LIMIT 1
	`, brandID, convID).Scan(&expectedAmt)
	if err == nil {
		return true, expectedAmt
	}
	// Check Stage 1 DP / full upfront awaiting payment or verification.
	var stage string
	var invAmt int64
	err = s.pool.QueryRow(ctx, `
		SELECT COALESCE(o.agent_stage, ''), COALESCE((
			SELECT i.amount FROM invoices i
			WHERE i.order_id = o.id AND i.invoice_type IN ('dp','full') AND i.status IN ('created','pending')
			ORDER BY i.created_at DESC LIMIT 1
		), COALESCE(o.dp_offered_amount, o.dp_amount, 0))
		FROM orders o
		WHERE o.brand_id = $1 AND o.conversation_id = $2
		  AND o.status NOT IN ('cancelled', 'closed')
		  AND o.payment_status = 'unpaid'
		  AND (o.agent_stage IN ('MENUNGGU_BAYAR_DP','MENUNGGU_VERIFIKASI_OWNER')
		       OR o.status IN ('awaiting_initial_payment','awaiting_final_payment'))
		ORDER BY o.updated_at DESC
		LIMIT 1
	`, brandID, convID).Scan(&stage, &invAmt)
	if err == nil {
		return true, invAmt
	}
	return false, 0
}

func (s *Server) analyzePaymentProofWithActiveModel(ctx context.Context, imgBytes []byte, mimeType string, expectedAmt int64, caption string) ai.PaymentProofAnalysis {
	if s.visionProofAnalyzer != nil {
		return s.visionProofAnalyzer(ctx, imgBytes, mimeType, expectedAmt, caption)
	}
	eff := s.loadEffectiveAIConfig(ctx)
	if eff.Mode != "live" || strings.TrimSpace(eff.APIKey) == "" {
		return ai.PaymentProofAnalysis{
			Status:       "tidak_terbaca",
			Analyzed:     false,
			Supported:    false,
			FallbackNote: "Mode AI live atau API Key belum aktif. Mohon cek manual dari gambar bukti terlampir.",
			ModelID:      eff.Model,
		}
	}
	vctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	prov := ai.NewSumoPodProvider(eff.BaseURL, eff.APIKey, eff.Model)
	return prov.AnalyzePaymentProof(vctx, imgBytes, mimeType, expectedAmt, caption)
}

func (s *Server) analyzeGeneralImageWithActiveModel(ctx context.Context, imgBytes []byte, mimeType, caption, contextHint string) ai.VisionImageResult {
	if s.visionImageAnalyzer != nil {
		return s.visionImageAnalyzer(ctx, imgBytes, mimeType, caption, contextHint)
	}
	eff := s.loadEffectiveAIConfig(ctx)
	if eff.Mode != "live" || strings.TrimSpace(eff.APIKey) == "" {
		return ai.VisionImageResult{
			Category:  "other",
			Analyzed:  false,
			Supported: false,
			Error:     "mode AI live atau API Key belum aktif",
			ModelID:   eff.Model,
		}
	}
	vctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	prov := ai.NewSumoPodProvider(eff.BaseURL, eff.APIKey, eff.Model)
	return prov.AnalyzeGeneralImage(vctx, imgBytes, mimeType, caption, contextHint)
}

func hasVisionExtractedPage(a chatAttachmentRow) bool {
	for _, p := range a.Pages {
		if p.Method == "vision" && strings.TrimSpace(p.Text) != "" {
			return true
		}
	}
	return false
}

// applySmartImageGateAndVision enforces the hybrid 2-layer Smart Image Gate after Smart Debounce flush:
// Layer 1 (Payment Proof): always read the latest proof screenshot (when awaiting payment or caption indicates payment)
//                          and return payload for forwarding image + structured analysis to Owner WA.
// Layer 2 (Non-Payment):   skip AI Vision (0 tokens) when >5 images in burst OR caption indicates documentation;
//                          otherwise read up to 5 task/question/revision screenshots with the active chat model.
func (s *Server) applySmartImageGateAndVision(
	ctx context.Context,
	brandID, convID, custID uuid.UUID,
	deviceID, waJID, combinedInbound string,
	atts []chatAttachmentRow,
	awaitingPayment bool,
	expectedAmt int64,
) ([]chatAttachmentRow, *paymentProofAlertPayload) {
	if len(atts) == 0 {
		return atts, nil
	}
	var imgIndices []int
	var imgRows []chatAttachmentRow
	for i, a := range atts {
		if isImageAttachmentRow(a) {
			imgIndices = append(imgIndices, i)
			imgRows = append(imgRows, a)
		}
	}
	if len(imgIndices) == 0 {
		return atts, nil
	}
	_ = custID
	_ = deviceID

	traceID := s.activeTraceForConv(convID)
	ownTrace := false
	if traceID == uuid.Nil && len(imgIndices) > 0 {
		traceID = s.startAITrace(ctx, aiTraceStartParams{
			BrandID:        brandID,
			DeviceID:       deviceID,
			ConversationID: convID,
			WAJID:          waJID,
			Kind:           "vision_image",
			Title:          "Analisis Gambar · " + nonEmptyStr(atts[imgIndices[0]].Filename, "gambar"),
			InputPreview:   combinedInbound,
		})
		ownTrace = true
		defer func() {
			if ownTrace {
				s.finishAITrace(ctx, traceID, "completed", "", "")
			}
		}()
	}

	// --- LAYER 1: Payment Proof Analysis ---
	// Only consider images that have NOT already been Vision-analyzed as payment_proof,
	// so historical proof screenshots pulled for a follow-up message never re-trigger Vision or duplicate replies.
	var freshPayImgIndices []int
	captionPayProof := false
	for _, idx := range imgIndices {
		img := atts[idx]
		if img.InferredRole == "payment_proof" && hasVisionExtractedPage(img) {
			continue
		}
		freshPayImgIndices = append(freshPayImgIndices, idx)
		cl := strings.ToLower(img.Caption)
		if strings.Contains(cl, "bukti") || strings.Contains(cl, "transfer") || strings.Contains(cl, "tf") || strings.Contains(cl, "bayar") || strings.Contains(cl, "struk") || strings.Contains(cl, "lunas") {
			captionPayProof = true
		}
	}
	explicitPayReport := isPaymentReportMessage(combinedInbound, true) && (strings.TrimSpace(combinedInbound) != "" || awaitingPayment)
	if len(freshPayImgIndices) > 0 && (awaitingPayment || explicitPayReport || captionPayProof) {
		// Check fresh images from latest to oldest so a proof sent alongside another image is still found,
		// and non-receipt images fall through to Layer 2 instead of falsely alerting the owner.
		for ri := len(freshPayImgIndices) - 1; ri >= 0; ri-- {
			targetIdx := freshPayImgIndices[ri]
			target := &atts[targetIdx]
			raw, err := s.downloadAndReadGowaAttachment(ctx, target.DeviceID, waJID, target.GatewayMessageID, target.SourcePath)
			if err != nil {
				slog.Warn("image_gate.proof_download_failed", "attachment_id", target.ID, "err", err)
				continue
			}
			capText := strings.TrimSpace(target.Caption)
			if capText == "" {
				capText = strings.TrimSpace(combinedInbound)
			}
			vStart := time.Now()
			analysis := s.analyzePaymentProofWithActiveModel(ctx, raw, target.MimeType, expectedAmt, capText)
			if ctx.Err() != nil {
				return atts, nil
			}
			vLat := int(time.Since(vStart).Milliseconds())
			summaryLine := "Bukti pembayaran diterima"
			if analysis.Analyzed {
				summaryLine = fmt.Sprintf("Bukti pembayaran terdeteksi (status: %s, nominal: %s, kanal: %s)", analysis.Status, formatRupiahID(analysis.Amount), analysis.Channel)
			}
			vStatus := "sent"
			vErr := ""
			if !analysis.Analyzed {
				vStatus = "failed"
				vErr = analysis.FallbackNote
			}
			cidPtr := convID
			s.recordAIUsage(ctx, aiUsageRecord{
				BrandID:        brandID,
				ConversationID: &cidPtr,
				ModelID:        analysis.ModelID,
				PromptVersion:  "vision-proof-v1",
				UsagePurpose:   "vision_payment_proof",
				UsageDetail:    fmt.Sprintf("Baca bukti pembayaran · %s (status: %s, nominal: %s)", target.Filename, analysis.Status, formatRupiahID(analysis.Amount)),
				Intent:         "vision_payment_proof",
				DraftReply:     summaryLine,
				TokensIn:       analysis.TokensIn,
				TokensOut:      analysis.TokensOut,
				CostIDR:        analysis.CostIDR,
				LatencyMS:      vLat,
				Status:         vStatus,
				ErrorMessage:   vErr,
			})
			if s.pool != nil && (analysis.TokensIn > 0 || analysis.TokensOut > 0) {
				_, _ = s.pool.Exec(ctx, `
					UPDATE attachment_extraction_metrics
					SET ai_calls = ai_calls + 1, tokens_in = tokens_in + $2, tokens_out = tokens_out + $3
					WHERE attachment_id = $1
				`, target.ID, analysis.TokensIn, analysis.TokensOut)
			}
			if analysis.Analyzed && !isConfirmedPaymentProofAnalysis(&analysis) {
				s.traceStepStart(ctx, traceID, "vision_proof_"+target.ID.String(), "vision", "Vision · Cek Bukti Pembayaran", target.Filename)
				s.traceStepUpdate(ctx, traceID, "vision_proof_"+target.ID.String(), "skipped", "Bukan bukti pembayaran ("+analysis.Status+")")
				slog.Info("image_gate.layer1_not_payment_proof",
					"conversation_id", convID,
					"attachment_id", target.ID,
					"status", analysis.Status,
				)
				continue
			}
			s.traceStepStart(ctx, traceID, "vision_proof_"+target.ID.String(), "vision", "Vision · Analisis Bukti Pembayaran ("+target.Filename+")", "Memeriksa nominal & status transfer")
			if analysis.Analyzed {
				s.traceStepUpdate(ctx, traceID, "vision_proof_"+target.ID.String(), "done", summaryLine)
				s.traceSetMeta(ctx, traceID, func(d *aiLiveTraceDTO) {
					if ownTrace {
						d.Kind = "vision_payment"
						d.Title = "Vision Bukti Bayar · " + target.Filename
					}
					d.ModelID = nonEmptyStr(analysis.ModelID, d.ModelID)
					d.TokensIn += analysis.TokensIn
					d.TokensOut += analysis.TokensOut
					d.CostIDR += analysis.CostIDR
				})
			} else {
				s.traceStepUpdate(ctx, traceID, "vision_proof_"+target.ID.String(), "failed", nonEmptyStr(analysis.FallbackNote, "Vision gagal membaca bukti"))
			}
			pageMethod := "vision"
			if !analysis.Analyzed {
				pageMethod = "vision_failed"
			}
			target.InferredRole = "payment_proof"
			target.RoleReason = "bukti pembayaran terdeteksi"
			target.Pages = []AttachmentPage{{Page: 1, Heading: "Bukti Pembayaran", Text: summaryLine, Method: pageMethod}}
			target.WordCount = countWords(summaryLine)
			if s.pool != nil {
				pb, _ := json.Marshal(target.Pages)
				_, _ = s.pool.Exec(ctx, `
					UPDATE chat_attachments
					SET inferred_role='payment_proof', role_reason='bukti pembayaran terdeteksi',
					    extracted_pages=$2, word_count=$3, updated_at=NOW()
					WHERE id=$1
				`, target.ID, pb, target.WordCount)
			}
			payload := &paymentProofAlertPayload{
				AttachmentID: target.ID,
				SourceMsgID:  target.GatewayMessageID,
				ImageBytes:   raw,
				Filename:     target.Filename,
				MimeType:     target.MimeType,
				Analysis:     &analysis,
			}
			slog.Info("image_gate.payment_proof_analyzed",
				"conversation_id", convID,
				"attachment_id", target.ID,
				"analyzed", analysis.Analyzed,
				"status", analysis.Status,
				"amount", analysis.Amount,
				"expected", expectedAmt,
			)
			return atts, payload
		}
	}

	// --- LAYER 2: Non-Payment Smart Image Gate (Token Saver) ---
	burstCount := s.countRecentBurstImages(ctx, brandID, convID, imgRows)
	isDocCaption := isDocumentationImageCaption(combinedInbound, imgRows)
	if burstCount > smartImageGateBulkThreshold || isDocCaption {
		reason := fmt.Sprintf("Terdapat %d gambar dokumentasi (>%d gambar), pembacaan AI Vision dilewati untuk hemat token; seluruh foto tetap tersimpan untuk tim.", burstCount, smartImageGateBulkThreshold)
		if burstCount <= smartImageGateBulkThreshold {
			reason = "Terdeteksi sebagai foto dokumentasi/lampiran gambar, pembacaan AI Vision dilewati untuk hemat token; foto tetap tersimpan untuk tim."
		}
		for _, idx := range imgIndices {
			atts[idx].InferredRole = "documentation_skipped"
			atts[idx].RoleReason = reason
			atts[idx].ProcessingError = ""
			if s.pool != nil {
				_, _ = s.pool.Exec(ctx, `
					UPDATE chat_attachments
					SET inferred_role='documentation_skipped', role_reason=$2, processing_error='', updated_at=NOW()
					WHERE id=$1
				`, atts[idx].ID, reason)
			}
		}
		s.traceStepStart(ctx, traceID, "vision_gate", "vision", "Smart Image Gate", reason)
		s.traceStepUpdate(ctx, traceID, "vision_gate", "skipped", reason)
		slog.Info("image_gate.skipped_documentation",
			"conversation_id", convID,
			"burst_count", burstCount,
			"doc_caption", isDocCaption,
			"batch_images", len(imgIndices),
		)
		return atts, nil
	}

	// Read <= 5 non-documentation images via Vision AI (active chat model).
	// If Vision detects an unsolicited/proactive payment_proof screenshot (e.g. captionless reorder payment to old QRIS),
	// immediately extract payment details and promote it into a paymentProofAlertPayload for Owner Reply ACC.
	var promotedProof *paymentProofAlertPayload
	for _, idx := range imgIndices {
		a := &atts[idx]
		if hasVisionExtractedPage(*a) {
			continue
		}
		raw, err := s.downloadAndReadGowaAttachment(ctx, a.DeviceID, waJID, a.GatewayMessageID, a.SourcePath)
		if err != nil {
			slog.Warn("image_gate.vision_download_failed", "attachment_id", a.ID, "err", err)
			continue
		}
		vStepKey := "vision_img_" + a.ID.String()
		s.traceStepStart(ctx, traceID, vStepKey, "vision", "AI Vision · Analisis Gambar ("+a.Filename+")", "Membaca kategori & teks gambar")
		vStart := time.Now()
		vres := s.analyzeGeneralImageWithActiveModel(ctx, raw, a.MimeType, a.Caption, combinedInbound)
		if ctx.Err() != nil {
			s.traceStepUpdate(ctx, traceID, vStepKey, "cancelled", "Dibatalkan karena pesan baru masuk")
			return atts, nil
		}
		vLat := int(time.Since(vStart).Milliseconds())
		if vres.Analyzed {
			s.traceStepUpdate(ctx, traceID, vStepKey, "done", fmt.Sprintf("Kategori: %s · %s", vres.Category, truncateTraceText(vres.Summary, 160)))
			s.traceSetMeta(ctx, traceID, func(d *aiLiveTraceDTO) {
				d.ModelID = nonEmptyStr(vres.ModelID, d.ModelID)
				d.TokensIn += vres.TokensIn
				d.TokensOut += vres.TokensOut
				d.CostIDR += vres.CostIDR
			})
		} else {
			s.traceStepUpdate(ctx, traceID, vStepKey, "failed", nonEmptyStr(vres.Error, "Gagal menganalisis gambar"))
		}
		vStatus := "sent"
		if !vres.Analyzed {
			vStatus = "failed"
		}
		cidPtr := convID
		s.recordAIUsage(ctx, aiUsageRecord{
			BrandID:        brandID,
			ConversationID: &cidPtr,
			ModelID:        vres.ModelID,
			PromptVersion:  "vision-image-v1",
			UsagePurpose:   "vision_general_image",
			UsageDetail:    fmt.Sprintf("Baca gambar · %s (kategori: %s)", a.Filename, vres.Category),
			Intent:         "vision_general_image",
			DraftReply:     vres.Summary,
			TokensIn:       vres.TokensIn,
			TokensOut:      vres.TokensOut,
			CostIDR:        vres.CostIDR,
			LatencyMS:      vLat,
			Status:         vStatus,
			ErrorMessage:   vres.Error,
		})
		if s.pool != nil && (vres.TokensIn > 0 || vres.TokensOut > 0) {
			_, _ = s.pool.Exec(ctx, `
				UPDATE attachment_extraction_metrics
				SET ai_calls = ai_calls + 1, tokens_in = tokens_in + $2, tokens_out = tokens_out + $3
				WHERE attachment_id = $1
			`, a.ID, vres.TokensIn, vres.TokensOut)
		}
		if !vres.Analyzed {
			a.ProcessingError = "Gambar diterima, analisis otomatis belum tersedia pada model aktif."
			if s.pool != nil {
				_, _ = s.pool.Exec(ctx, `
					UPDATE chat_attachments SET processing_error=$2, updated_at=NOW() WHERE id=$1
				`, a.ID, a.ProcessingError)
			}
			continue
		}
		cleanSummary, inj1 := sanitizeDocumentTextForPrompt(vres.Summary)
		cleanText, inj2 := sanitizeDocumentTextForPrompt(vres.ExtractedText)
		if inj1 || inj2 {
			a.InjectionDetected = true
		}
		body := strings.TrimSpace(cleanText)
		if body == "" {
			body = cleanSummary
		} else if cleanSummary != "" {
			body = cleanSummary + "\n" + body
		}
		role := a.InferredRole
		roleReason := a.RoleReason
		switch vres.Category {
		case "documentation":
			role = "documentation_skipped"
			roleReason = "AI mendeteksi gambar ini sebagai foto dokumentasi/kegiatan; tersimpan untuk tim."
			body = cleanSummary
		case "task_question":
			role = "main_material"
			roleReason = "AI membaca screenshot soal/instruksi tugas."
		case "payment_proof":
			role = "payment_proof"
			roleReason = "AI mendeteksi gambar bukti pembayaran."
			capText := strings.TrimSpace(a.Caption)
			if capText == "" {
				capText = strings.TrimSpace(combinedInbound)
			}
			pStart := time.Now()
			analysis := s.analyzePaymentProofWithActiveModel(ctx, raw, a.MimeType, expectedAmt, capText)
			if ctx.Err() != nil {
				return atts, nil
			}
			pLat := int(time.Since(pStart).Milliseconds())
			summaryLine := "Bukti pembayaran terdeteksi"
			if analysis.Analyzed {
				summaryLine = fmt.Sprintf("Bukti pembayaran terdeteksi (status: %s, nominal: %s, kanal: %s)", analysis.Status, formatRupiahID(analysis.Amount), analysis.Channel)
			}
			body = summaryLine
			pStatus := "sent"
			pErr := ""
			if !analysis.Analyzed {
				pStatus = "failed"
				pErr = analysis.FallbackNote
			}
			s.recordAIUsage(ctx, aiUsageRecord{
				BrandID:        brandID,
				ConversationID: &cidPtr,
				ModelID:        analysis.ModelID,
				PromptVersion:  "vision-proof-v1",
				UsagePurpose:   "vision_payment_proof",
				UsageDetail:    fmt.Sprintf("Baca bukti pembayaran proaktif · %s (status: %s, nominal: %s)", a.Filename, analysis.Status, formatRupiahID(analysis.Amount)),
				Intent:         "vision_payment_proof",
				DraftReply:     summaryLine,
				TokensIn:       analysis.TokensIn,
				TokensOut:      analysis.TokensOut,
				CostIDR:        analysis.CostIDR,
				LatencyMS:      pLat,
				Status:         pStatus,
				ErrorMessage:   pErr,
			})
			promotedProof = &paymentProofAlertPayload{
				AttachmentID: a.ID,
				SourceMsgID:  a.GatewayMessageID,
				ImageBytes:   raw,
				Filename:     a.Filename,
				MimeType:     a.MimeType,
				Analysis:     &analysis,
			}
			slog.Info("image_gate.layer2_promoted_payment_proof",
				"conversation_id", convID,
				"attachment_id", a.ID,
				"analyzed", analysis.Analyzed,
				"status", analysis.Status,
				"amount", analysis.Amount,
			)
		}
		if body != "" {
			a.Pages = []AttachmentPage{{Page: 1, Heading: truncatePreview(cleanSummary, 100), Text: body, Method: "vision"}}
			a.WordCount = countWords(body)
			a.UnreadablePages = nil
			a.ProcessingError = ""
		}
		a.InferredRole = role
		a.RoleReason = roleReason
		if s.pool != nil {
			pb, _ := json.Marshal(a.Pages)
			_, _ = s.pool.Exec(ctx, `
				UPDATE chat_attachments
				SET extracted_pages=$2, word_count=$3, unreadable_pages='[]'::jsonb,
				    processing_error='', inferred_role=$4, role_reason=$5, injection_detected=$6, updated_at=NOW()
				WHERE id=$1
			`, a.ID, pb, a.WordCount, role, roleReason, a.InjectionDetected)
		}
		// Only ack non-payment, non-documentation images AFTER Vision confirms it is safe (payment proofs remain 100% silent!).
		if vres.Category != "payment_proof" && vres.Category != "documentation" && promotedProof == nil {
			s.sendFileReadingAckIfEligible(ctx, brandID, convID, deviceID, waJID, a.GatewayMessageID, "image", a.Filename, a.MimeType, a.Caption)
		}
	}
	return atts, promotedProof
}
