package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
	"log/slog"
)

type chatAttachmentRow struct {
	ID                uuid.UUID           `json:"id"`
	BrandID           uuid.UUID           `json:"brand_id"`
	DeviceID          string              `json:"device_id"`
	ConversationID    uuid.UUID           `json:"conversation_id"`
	CustomerID        uuid.UUID           `json:"customer_id"`
	GatewayMessageID  string              `json:"gateway_message_id"`
	QuotedGatewayID   string              `json:"quoted_gateway_id"`
	MediaType         string              `json:"media_type"`
	Filename          string              `json:"filename"`
	MimeType          string              `json:"mime_type"`
	DetectedKind      string              `json:"detected_kind"`
	SizeBytes         int64               `json:"size_bytes"`
	SHA256            string              `json:"sha256"`
	SourcePath        string              `json:"source_path,omitempty"`
	Caption           string              `json:"caption"`
	ProcessingStatus  string              `json:"processing_status"`
	ProcessingError   string              `json:"processing_error"`
	PageCount         int                 `json:"page_count"`
	WordCount         int                 `json:"word_count"`
	HasImages         bool                `json:"has_images"`
	HasTables         bool                `json:"has_tables"`
	HasComments       bool                `json:"has_comments"`
	UnreadablePages   []int               `json:"unreadable_pages"`
	Sections          []AttachmentSection `json:"section_index"`
	Pages             []AttachmentPage    `json:"extracted_pages"`
	CommentsText      string              `json:"comments_text"`
	InferredRole      string              `json:"inferred_role"`
	RoleReason        string              `json:"role_reason"`
	LinkedOrderID     *uuid.UUID          `json:"linked_order_id"`
	InjectionDetected bool                `json:"injection_detected"`
	ReceivedAt        time.Time           `json:"received_at"`
}

type fileAnalysisResult struct {
	Intent                  string
	Attachments             []chatAttachmentRow
	AIContexts              []ai.AttachmentContext
	TotalPagesExtracted     int
	TotalPagesSent          int
	ConflictDetected        bool
	ConflictNote            string
	NeedsOrderClarification bool
	ClarificationReply      string
	AllUnclearNoText        bool
}

var (
	fileExplicitOrderRe  = regexp.MustCompile(`(?i)\b(?:mau\s+(?:order|pesan|joki)|fix\s+(?:order|pesan)|kirim(?:kan)?\s+form|jadi\s+(?:order|pesan)|lanjut\s+order|deal|acc\s+harga|setuju\s+dp)\b`)
	fileCapabilityAskRe  = regexp.MustCompile(`(?i)\b(?:bisa\s+bantu|bisa\s+kerjain|bisa\s+ngerjain|bisa\s+joki|maksud\s+(?:soalnya|tugasnya)|ini\s+ada\s+soal|ada\s+soal|gimana\s+maksud|bisa\s+kah|bisakah|apakah\s+bisa|nanya\s+boleh|boleh\s+tanya|mau\s+tanya|cek\s+dulu)\b`)
	fileEstimateAskRe    = regexp.MustCompile(`(?i)\b(?:estimasi|berapa\s+(?:lama|hari|harganya|biaya|harga)|tarif|kisaran\s+harga)\b`)
	fileRevisionReqRe    = regexp.MustCompile(`(?i)\b(?:revisi|perbaiki|perbaikan|sesuaikan|edit(?:in)?|benerin|koreksi|ubah\s+bagian)\b`)
	fileCompleteOrderRe  = regexp.MustCompile(`(?i)\b(?:lampiran\s+tambahan|data\s+lengkap|tambahan\s+bahan|ini\s+data\s+nya|ini\s+bahannya|susulan)\b`)
	fileOrderNumRefRe    = regexp.MustCompile(`(?i)order(?:an)?\s*0*(\d+)`)
	fileBabRefRe         = regexp.MustCompile(`(?i)\bbab\s*(\d+|[ivx]+)\b`)
	fileDaftarPustakaRe  = regexp.MustCompile(`(?i)(?:daftar\s+pustaka|referensi|sitasi|bibliografi)`)
	fileMetodeRefRe      = regexp.MustCompile(`(?i)(?:metode\s+penelitian|metodologi)`)
	fileFormatRefRe      = regexp.MustCompile(`(?i)(?:format|tata\s+letak|layout|cover|sampul|margin|font|spasi|header|footer|daftar\s+isi)`)
	fileOrdinalPairRe    = regexp.MustCompile(`(?i)file\s*(?:pertama|1|ke-?1)[^.\n,]{0,60}(?:contoh|acuan|referensi|pedoman|panduan)`)
	fileOrdinalSecondRe  = regexp.MustCompile(`(?i)(?:file\s*(?:kedua|2|ke-?2)|yang\s+kedua)[^.\n,]{0,60}(?:punya\s+saya|draf|draft|revisi|dokumen\s+saya|file\s+saya)`)
	fileFilenameExamRe   = regexp.MustCompile(`(?i)(?:soal|uas|uts|ujian|quiz|kuis|tugas)`)
	fileFilenameExampRe  = regexp.MustCompile(`(?i)(?:contoh|sample|template|ref(?:erensi)?|acuan|pedoman)`)
	fileContentExamRe    = regexp.MustCompile(`(?i)(?:ujian\s+akhir\s+semester|ujian\s+tengah\s+semester|soal\s+no|kerjakan\s+soal|petunjuk\s+pengerjaan)`)
	fileContentThesisRe  = regexp.MustCompile(`(?i)(?:skripsi|tesis|disertasi|daftar\s+isi|abstrak)`)
	fileCorrectionRe     = regexp.MustCompile(`(?i)\b(?:salah\s+file|bukan\s+file\s+itu|bukan\s+yang\s+itu|keliru\s+kirim|ralat\s+file)\b`)
)

func (s *Server) attachmentWaitLimit() time.Duration {
	if s.attachmentWaitMax > 0 {
		return s.attachmentWaitMax
	}
	return 8 * time.Second
}

// loadAttachmentsForBatch resolves chat_attachments belonging to this batch's messages,
// any quoted gateway message IDs, OR recent unlinked attachments from the same conversation (last 30m).
func (s *Server) loadAttachmentsForBatch(ctx context.Context, brandID, convID uuid.UUID, batch debouncedBatch, combinedText string) []chatAttachmentRow {
	idSet := make(map[string]bool)
	for _, m := range batch.Messages {
		if id := strings.TrimSpace(m.GatewayMessageID); id != "" {
			idSet[id] = true
		}
		if q := strings.TrimSpace(m.QuotedGatewayID); q != "" {
			idSet[q] = true
		}
	}
	for _, q := range batch.QuotedGatewayIDs {
		if strings.TrimSpace(q) != "" {
			idSet[strings.TrimSpace(q)] = true
		}
	}
	ids := make([]string, 0, len(idSet))
	for id := range idSet {
		ids = append(ids, id)
	}

	// Pull exact batch/quoted attachments first.
	attMap := make(map[uuid.UUID]chatAttachmentRow)
	queryRows := func(sql string, args ...any) {
		rows, err := s.pool.Query(ctx, sql, args...)
		if err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			var a chatAttachmentRow
			var unreadB, secB, pagesB []byte
			if rows.Scan(
				&a.ID, &a.BrandID, &a.DeviceID, &a.ConversationID, &a.CustomerID,
				&a.GatewayMessageID, &a.QuotedGatewayID, &a.MediaType, &a.Filename, &a.MimeType,
				&a.DetectedKind, &a.SizeBytes, &a.SHA256, &a.SourcePath, &a.Caption,
				&a.ProcessingStatus, &a.ProcessingError,
				&a.PageCount, &a.WordCount, &a.HasImages, &a.HasTables, &a.HasComments,
				&unreadB, &secB, &pagesB, &a.CommentsText,
				&a.InferredRole, &a.RoleReason, &a.LinkedOrderID, &a.InjectionDetected, &a.ReceivedAt,
			) == nil {
				_ = json.Unmarshal(unreadB, &a.UnreadablePages)
				_ = json.Unmarshal(secB, &a.Sections)
				_ = json.Unmarshal(pagesB, &a.Pages)
				attMap[a.ID] = a
			}
		}
	}

	const selectCols = `
		SELECT id, brand_id, device_id, conversation_id, customer_id,
		       gateway_message_id, quoted_gateway_id, media_type, filename, mime_type,
		       detected_kind, size_bytes, sha256, source_path, caption,
		       processing_status, processing_error,
		       page_count, word_count, has_images, has_tables, has_comments,
		       unreadable_pages, section_index, extracted_pages, comments_text,
		       inferred_role, role_reason, linked_order_id, injection_detected, received_at
		FROM chat_attachments
	`

	if len(ids) > 0 {
		queryRows(selectCols+`
			WHERE brand_id = $1 AND conversation_id = $2
			  AND LOWER(COALESCE(media_type, '')) <> 'sticker'
			  AND (gateway_message_id = ANY($3::text[]) OR quoted_gateway_id = ANY($3::text[]))
			ORDER BY received_at ASC
		`, brandID, convID, ids)
	}

	// If client sends a follow-up referencing file/soal/contoh/bab/revisi/format after debounce,
	// attach the conversation's recent attachments (within 30 minutes) so follow-ups reuse cached extraction.
	low := strings.ToLower(combinedText)
	refersToRecentFile := strings.Contains(low, "file") || strings.Contains(low, "dokumen") ||
		strings.Contains(low, "soal") || strings.Contains(low, "contoh") ||
		strings.Contains(low, "lampiran") || strings.Contains(low, "skripsi") ||
		strings.Contains(low, "proposal") || strings.Contains(low, "pdf") ||
		strings.Contains(low, "word") || strings.Contains(low, "daftar pustaka") ||
		strings.Contains(low, "metode") || strings.Contains(low, "format") ||
		fileBabRefRe.MatchString(combinedText) || fileRevisionReqRe.MatchString(combinedText) ||
		fileCorrectionRe.MatchString(combinedText)
	if refersToRecentFile {
		var attCutoff *time.Time
		if resetAt := s.loadConversationMemoryResetAt(ctx, convID); resetAt != nil && !isMemoryRecallRequested(combinedText) {
			attCutoff = resetAt
		}
		queryRows(selectCols+`
			WHERE brand_id = $1 AND conversation_id = $2
			  AND LOWER(COALESCE(media_type, '')) <> 'sticker'
			  AND received_at >= NOW() - interval '30 minutes'
			  AND COALESCE(inferred_role, '') <> 'payment_proof'
			  AND NOT (processing_status = 'failed' AND (media_type IN ('video','audio','ptt') OR detected_kind IN ('video','audio','unsupported')))
			  AND ($3::timestamptz IS NULL OR received_at >= $3)
			ORDER BY received_at ASC
			LIMIT 5
		`, brandID, convID, attCutoff)
	}

	out := make([]chatAttachmentRow, 0, len(attMap))
	for _, a := range attMap {
		out = append(out, a)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].ReceivedAt.Before(out[j].ReceivedAt)
	})
	return out
}

// waitForBatchAttachments waits up to maxWait for any 'received'/'reading' attachments to finish,
// aborting immediately if a newer client message supersedes this run.
func (s *Server) waitForBatchAttachments(ctx context.Context, brandID, convID uuid.UUID, atts []chatAttachmentRow, maxWait time.Duration, isSuperseded func() bool) ([]chatAttachmentRow, bool, int, error) {
	if len(atts) == 0 {
		return nil, true, 0, nil
	}
	ids := make([]uuid.UUID, 0, len(atts))
	for _, a := range atts {
		ids = append(ids, a.ID)
	}

	deadline := time.Now().Add(maxWait)
	for {
		if isSuperseded != nil && isSuperseded() {
			return atts, false, 0, context.Canceled
		}
		pending := 0
		for i := range atts {
			var st, dKind, pErr, sha, srcPath, cText, infRole, roleReason string
			var pc, wc int
			var hi, ht, hc, inj bool
			var ub, sb, pb []byte
			if err := s.pool.QueryRow(ctx, `
				SELECT processing_status, detected_kind, processing_error, sha256, source_path,
				       page_count, word_count, has_images, has_tables, has_comments,
				       unreadable_pages, section_index, extracted_pages, comments_text,
				       inferred_role, role_reason, injection_detected
				FROM chat_attachments WHERE id = $1 AND brand_id = $2 AND conversation_id = $3
			`, atts[i].ID, brandID, convID).Scan(&st, &dKind, &pErr, &sha, &srcPath, &pc, &wc, &hi, &ht, &hc, &ub, &sb, &pb, &cText, &infRole, &roleReason, &inj); err == nil {
				atts[i].ProcessingStatus = st
				atts[i].DetectedKind = dKind
				atts[i].ProcessingError = pErr
				atts[i].SHA256 = sha
				atts[i].SourcePath = srcPath
				atts[i].PageCount = pc
				atts[i].WordCount = wc
				atts[i].HasImages = hi
				atts[i].HasTables = ht
				atts[i].HasComments = hc
				atts[i].CommentsText = cText
				atts[i].InferredRole = infRole
				atts[i].RoleReason = roleReason
				atts[i].InjectionDetected = inj
				atts[i].UnreadablePages = nil
				atts[i].Sections = nil
				atts[i].Pages = nil
				_ = json.Unmarshal(ub, &atts[i].UnreadablePages)
				_ = json.Unmarshal(sb, &atts[i].Sections)
				_ = json.Unmarshal(pb, &atts[i].Pages)
			}
			if atts[i].ProcessingStatus == "received" || atts[i].ProcessingStatus == "reading" {
				pending++
			}
		}
		if pending == 0 {
			return atts, true, 0, nil
		}
		if time.Now().After(deadline) {
			return atts, false, pending, nil
		}
		select {
		case <-ctx.Done():
			return atts, false, pending, ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}

func isAttachmentUnreadableByAI(a chatAttachmentRow) bool {
	mt := strings.ToLower(strings.TrimSpace(a.MediaType))
	dk := strings.ToLower(strings.TrimSpace(a.DetectedKind))
	if mt == "sticker" || a.InferredRole == "payment_proof" || a.InferredRole == "documentation_skipped" {
		return false
	}
	if mt == "video" || mt == "audio" || mt == "ptt" || dk == "video" || dk == "audio" {
		return true
	}
	if a.ProcessingStatus == "failed" {
		return true
	}
	if a.ProcessingStatus == "partial" && a.WordCount == 0 && len(a.UnreadablePages) > 0 {
		return true
	}
	if isImageAttachmentRow(a) && strings.TrimSpace(a.ProcessingError) != "" && a.WordCount == 0 {
		return true
	}
	return false
}

func findFreshUnreadableAttachments(batch debouncedBatch, atts []chatAttachmentRow) []chatAttachmentRow {
	var out []chatAttachmentRow
	for _, a := range atts {
		if batchContainsGatewayMessageID(batch, a.GatewayMessageID) && isAttachmentUnreadableByAI(a) {
			out = append(out, a)
		}
	}
	return out
}

func formatUnreadableAttachmentLabel(a chatAttachmentRow) string {
	mt := strings.ToLower(strings.TrimSpace(a.MediaType))
	dk := strings.ToLower(strings.TrimSpace(a.DetectedKind))
	switch {
	case mt == "video" || dk == "video":
		return "Video"
	case mt == "audio" || mt == "ptt" || dk == "audio":
		return "Audio / Voice Note"
	case dk == "pdf_encrypted":
		return "PDF Terkunci"
	case dk == "zip":
		return "File Arsip (ZIP)"
	case dk == "oversized":
		return "File Terlalu Besar"
	case dk == "corrupt":
		return "File Rusak"
	case isImageAttachmentRow(a):
		return "Gambar Tidak Terbaca"
	default:
		return "File Tidak Didukung"
	}
}

// classifyClientIntent separates what the client wants from what each file is for.
func classifyClientIntent(text string, hasAttachments bool) string {
	t := strings.TrimSpace(text)
	if t == "" {
		if hasAttachments {
			return "send_material_only"
		}
		return "followup_question"
	}
	if fileExplicitOrderRe.MatchString(t) {
		return "new_order"
	}
	if fileRevisionReqRe.MatchString(t) {
		return "request_revision"
	}
	if fileCapabilityAskRe.MatchString(t) {
		return "ask_capability"
	}
	if fileEstimateAskRe.MatchString(t) {
		return "ask_estimate"
	}
	if fileCompleteOrderRe.MatchString(t) {
		return "complete_order"
	}
	return "followup_question"
}

func isPureConsultationNoOrderIntent(text string) bool {
	t := strings.TrimSpace(text)
	if t == "" || fileExplicitOrderRe.MatchString(t) {
		return false
	}
	return fileCapabilityAskRe.MatchString(t) || fileEstimateAskRe.MatchString(t) || fileCorrectionRe.MatchString(t)
}

func pageTextCombinedSample(a chatAttachmentRow) string {
	var b strings.Builder
	for i, p := range a.Pages {
		if i >= 2 {
			break
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(p.Text)
		if b.Len() > 1500 {
			break
		}
	}
	return b.String()
}

// analyzeBatchAttachments classifies intent + each file's role, checks contradictions,
// enforces multi-order target ambiguity guard, and builds token-budgeted AI contexts.
func (s *Server) analyzeBatchAttachments(
	ctx context.Context,
	brandID, convID, custID uuid.UUID,
	combinedText string,
	atts []chatAttachmentRow,
) fileAnalysisResult {
	res := fileAnalysisResult{
		Intent:      classifyClientIntent(combinedText, len(atts) > 0),
		Attachments: atts,
	}
	if len(atts) == 0 {
		return res
	}

	lowMsg := strings.ToLower(combinedText)
	multiOrderPair := len(atts) >= 2 && (fileOrdinalPairRe.MatchString(combinedText) || fileOrdinalSecondRe.MatchString(combinedText))

	// Check active RECORDED orders strictly within this (brand, customer).
	// Unrecorded pre-DP staging drafts must NOT trigger multi-order file clarification.
	type ordLite struct {
		ID     uuid.UUID
		Num    int
		Title  string
		Status string
	}
	var activeOrders []ordLite
	if orows, oerr := s.pool.Query(ctx, `
		SELECT id, COALESCE(client_order_number, 0), title, status
		FROM orders
		WHERE brand_id = $1 AND customer_id = $2
		  AND is_recorded = TRUE
		  AND status IN ('draft','awaiting_initial_payment','active')
		ORDER BY COALESCE(client_order_number, 0) ASC, created_at ASC
	`, brandID, custID); oerr == nil {
		for orows.Next() {
			var o ordLite
			if orows.Scan(&o.ID, &o.Num, &o.Title, &o.Status) == nil {
				activeOrders = append(activeOrders, o)
			}
		}
		orows.Close()
	}

	// Determine unambiguous target order (only if explicit Orderan XX mention or single active order with clear order intent).
	var targetOrderID *uuid.UUID
	if m := fileOrderNumRefRe.FindStringSubmatch(combinedText); len(m) == 2 {
		if num, err := strconv.Atoi(m[1]); err == nil && num > 0 {
			for _, o := range activeOrders {
				if o.Num == num {
					id := o.ID
					targetOrderID = &id
					break
				}
			}
		}
	}
	if targetOrderID == nil && len(activeOrders) == 1 && (res.Intent == "complete_order" || res.Intent == "request_revision" || res.Intent == "new_order") {
		id := activeOrders[0].ID
		targetOrderID = &id
	}
	// Determine if all attachments in this batch are payment proofs so we never ask "file ini untuk yang mana ya?" for a transfer receipt.
	allPaymentProof := len(atts) > 0
	for _, a := range atts {
		hint := strings.TrimSpace(combinedText + " " + a.Caption)
		if a.InferredRole != "payment_proof" && !isPaymentProofCaption(hint) {
			allPaymentProof = false
			break
		}
	}

	// If multiple active orders exist and user didn't identify which order the file belongs to:
	// NEVER mutate any order — ask for clarification using permanent Orderan XX labels!
	if !allPaymentProof && targetOrderID == nil && len(activeOrders) > 1 && !fileCapabilityAskRe.MatchString(combinedText) {
		res.NeedsOrderClarification = true
		var opts []string
		var optIDs []string
		for _, o := range activeOrders {
			lbl := formatClientOrderLabel(o.Num, o.Title, "")
			if lbl == "" {
				lbl = o.Title
			}
			opts = append(opts, "- "+lbl)
			optIDs = append(optIDs, o.ID.String())
		}
		res.ClarificationReply = "File-nya sudah kami terima, Kak. Karena ada beberapa pesanan yang sedang aktif, file ini untuk yang mana ya?\n\n" +
			strings.Join(opts, "\n") +
			"\n\nBoleh sebutkan nomor orderannya ya, Kak 😊"
		if s.pool != nil {
			candJSON, _ := json.Marshal(optIDs)
			attIDs := make([]string, 0, len(atts))
			for _, a := range atts {
				attIDs = append(attIDs, a.ID.String())
			}
			propJSON, _ := json.Marshal(map[string]any{
				"source":         "stage4_file",
				"attachment_ids": attIDs,
			})
			srcRef := ""
			if len(atts) > 0 {
				srcRef = atts[0].GatewayMessageID
			}
			if _, perr := s.pool.Exec(ctx, `
				INSERT INTO conversation_pending_clarifications
					(id, brand_id, conversation_id, customer_id, action_intent, proposed_fields, candidate_order_ids, question_text, source_message_ref, status)
				VALUES ($1,$2,$3,$4,'attachment_target',$5,$6,$7,$8,'pending')
			`, uuid.New(), brandID, convID, custID, propJSON, candJSON, res.ClarificationReply, srcRef); perr != nil {
				slog.Warn("stage4.pending_clarification_insert_failed", "conversation_id", convID, "err", perr)
			}
		}
	}

	allUnclearNoCaption := true
	for i := range res.Attachments {
		a := &res.Attachments[i]
		combinedHint := strings.ToLower(strings.TrimSpace(combinedText + " " + a.Caption))
		sample := strings.ToLower(pageTextCombinedSample(*a))
		fname := strings.ToLower(strings.TrimSpace(a.Filename))

		role := "unclear"
		reason := "belum ada keterangan eksplisit"

		// Preserve roles determined by Smart Image Gate / Vision AI.
		if a.InferredRole == "documentation_skipped" || a.InferredRole == "payment_proof" {
			role = a.InferredRole
			reason = a.RoleReason
			allUnclearNoCaption = false
		} else if multiOrderPair {
			if i == 0 && (strings.Contains(lowMsg, "pertama") || strings.Contains(lowMsg, "contoh") || strings.Contains(lowMsg, "acuan")) {
				role = "example"
				reason = "disebut sebagai file pertama / contoh"
			} else if i == 1 && (strings.Contains(lowMsg, "kedua") || strings.Contains(lowMsg, "punya saya") || strings.Contains(lowMsg, "draf") || strings.Contains(lowMsg, "draft")) {
				role = "revision_target"
				reason = "disebut sebagai file kedua / dokumen klien yang disesuaikan"
			}
		}

		if role == "unclear" {
			switch {
			case strings.Contains(combinedHint, "pedoman") || strings.Contains(combinedHint, "panduan") || strings.Contains(combinedHint, "ketentuan"):
				role = "guideline"
				reason = "pesan menyebut pedoman/panduan"
			case strings.Contains(combinedHint, "contoh") || strings.Contains(combinedHint, "referensi") || strings.Contains(combinedHint, "seperti ini") || strings.Contains(combinedHint, "acuan"):
				role = "example"
				reason = "pesan menyebut contoh/referensi"
			case fileRevisionReqRe.MatchString(combinedHint) && !strings.Contains(combinedHint, "contoh"):
				role = "revision_target"
				reason = "pesan meminta revisi/perbaikan pada dokumen"
			case strings.Contains(combinedHint, "soal") || strings.Contains(combinedHint, "uas") || strings.Contains(combinedHint, "uts") || strings.Contains(combinedHint, "tugas"):
				role = "main_material"
				reason = "pesan menyebut soal/tugas utama"
			case strings.Contains(combinedHint, "data") || strings.Contains(combinedHint, "lampiran") || strings.Contains(combinedHint, "bahan"):
				role = "supporting_data"
				reason = "pesan menyebut bahan/data pendukung"
			case fileContentExamRe.MatchString(sample):
				role = "main_material"
				reason = "isi terdeteksi berupa soal/naskah ujian"
			case fileFilenameExampRe.MatchString(fname) && combinedHint == "":
				role = "example"
				reason = "nama file mengindikasikan contoh (perlu konfirmasi)"
			case fileFilenameExamRe.MatchString(fname) && combinedHint == "":
				role = "main_material"
				reason = "nama file mengindikasikan soal/tugas (perlu konfirmasi)"
			}
		}

		if strings.TrimSpace(combinedHint) != "" {
			allUnclearNoCaption = false
		}

		// Detect contradiction between filename, actual content, and client message.
		fnameSaysExample := fileFilenameExampRe.MatchString(fname)
		fnameSaysExam := fileFilenameExamRe.MatchString(fname)
		contentSaysExam := fileContentExamRe.MatchString(sample)
		contentSaysThesis := fileContentThesisRe.MatchString(sample)
		if fnameSaysExample && contentSaysExam && (fileRevisionReqRe.MatchString(combinedHint) || strings.Contains(combinedHint, "soal")) {
			res.ConflictDetected = true
			res.ConflictNote = fmt.Sprintf("Nama file (%s) terkesan contoh, tetapi isinya terdeteksi soal/naskah ujian dan pesan klien meminta pengerjaan/revisi.", filepath.Base(a.Filename))
		} else if fnameSaysExample && fileRevisionReqRe.MatchString(combinedHint) && !strings.Contains(combinedHint, "contoh") {
			res.ConflictDetected = true
			res.ConflictNote = fmt.Sprintf("Nama file (%s) mengindikasikan contoh/referensi, tetapi pesan meminta revisi langsung pada file tersebut.", filepath.Base(a.Filename))
		} else if fnameSaysExam && contentSaysThesis && strings.Contains(combinedHint, "revisi") {
			res.ConflictDetected = true
			res.ConflictNote = fmt.Sprintf("Nama file (%s) mengindikasikan soal, tetapi isinya tampak seperti skripsi/proposal.", filepath.Base(a.Filename))
		}

		a.InferredRole = role
		a.RoleReason = reason
		if targetOrderID != nil && !res.NeedsOrderClarification {
			a.LinkedOrderID = targetOrderID
			_, _ = s.pool.Exec(ctx, `
				UPDATE chat_attachments SET inferred_role=$2, role_reason=$3, linked_order_id=$4, updated_at=NOW() WHERE id=$1
			`, a.ID, role, reason, *targetOrderID)
		} else {
			_, _ = s.pool.Exec(ctx, `
				UPDATE chat_attachments SET inferred_role=$2, role_reason=$3, updated_at=NOW() WHERE id=$1
			`, a.ID, role, reason)
		}

		aiCtx, sentPages := buildSelectiveAttachmentContext(*a, combinedText, res.Intent)
		res.AIContexts = append(res.AIContexts, aiCtx)
		res.TotalPagesExtracted += a.PageCount
		res.TotalPagesSent += sentPages
	}

	res.AllUnclearNoText = allUnclearNoCaption && strings.TrimSpace(combinedText) == ""
	return res
}

// buildSelectiveAttachmentContext enforces the Section 3 reading matrix & Section 5 token budget.
func buildSelectiveAttachmentContext(a chatAttachmentRow, combinedText, intent string) (ai.AttachmentContext, int) {
	ac := ai.AttachmentContext{
		Filename:          a.Filename,
		DetectedKind:      a.DetectedKind,
		Status:            a.ProcessingStatus,
		Error:             a.ProcessingError,
		Role:              a.InferredRole,
		RoleReason:        a.RoleReason,
		Caption:           a.Caption,
		PageCount:         a.PageCount,
		WordCount:         a.WordCount,
		HasImages:         a.HasImages,
		HasTables:         a.HasTables,
		HasComments:       a.HasComments,
		UnreadablePages:   a.UnreadablePages,
		InjectionDetected: a.InjectionDetected,
	}

	// Copy compact section index (max 15 items) so LLM always knows document structure.
	if len(a.Sections) > 0 {
		limit := len(a.Sections)
		if limit > 15 {
			limit = 15
		}
		for _, sec := range a.Sections[:limit] {
			ac.SectionIndex = append(ac.SectionIndex, fmt.Sprintf("Hlm %d-%d: %s", sec.PageStart, sec.PageEnd, truncatePreview(sec.Title, 80)))
		}
	}

	if a.ProcessingStatus == "failed" || a.InferredRole == "documentation_skipped" {
		return ac, 0
	}

	totalChars := 0
	for _, p := range a.Pages {
		totalChars += len([]rune(p.Text))
	}

	// Case 1: Short document (<= 4 pages and <= 9,000 chars) -> include full sanitized content.
	if a.PageCount <= 4 && totalChars <= 9000 {
		sent := 0
		for _, p := range a.Pages {
			if strings.TrimSpace(p.Text) == "" {
				continue
			}
			ac.Excerpts = append(ac.Excerpts, fmt.Sprintf("[Halaman %d]\n%s", p.Page, p.Text))
			sent++
		}
		if a.CommentsText != "" {
			ac.CommentsText = truncatePreview(a.CommentsText, 1200)
		}
		ac.PagesSent = sent
		return ac, sent
	}

	// Case 2: Long document (e.g., 200-page thesis) -> NEVER send all pages!
	// Match targeted sections requested by client (Bab X, Daftar Pustaka, Metode Penelitian, Format/Cover).
	targetPages := selectTargetPagesForLongDoc(a, combinedText)
	if len(targetPages) > 0 {
		sent := 0
		const maxLongChars = 4500
		usedChars := 0
		for _, p := range targetPages {
			if sent >= 3 || usedChars >= maxLongChars {
				break
			}
			txt := p.Text
			rem := maxLongChars - usedChars
			if len([]rune(txt)) > rem {
				txt = truncatePreview(txt, rem)
			}
			if strings.TrimSpace(txt) == "" {
				continue
			}
			ac.Excerpts = append(ac.Excerpts, fmt.Sprintf("[Halaman %d]\n%s", p.Page, txt))
			usedChars += len([]rune(txt))
			sent++
		}
		if a.CommentsText != "" && (intent == "request_revision" || a.InferredRole == "revision_target") {
			ac.CommentsText = truncatePreview(a.CommentsText, 1200)
		}
		ac.PagesSent = sent
		return ac, sent
	}

	// Case 3: Long doc without specific section mentioned -> ONLY page 1 preview + TOC index!
	sent := 0
	for _, p := range a.Pages {
		if strings.TrimSpace(p.Text) == "" {
			continue
		}
		ac.Excerpts = append(ac.Excerpts, fmt.Sprintf("[Cuplikan Awal Hlm %d]\n%s", p.Page, truncatePreview(p.Text, 800)))
		sent = 1
		break
	}
	ac.PagesSent = sent
	return ac, sent
}

func selectTargetPagesForLongDoc(a chatAttachmentRow, combinedText string) []AttachmentPage {
	specificTerms := make([]string, 0, 4)
	if m := fileBabRefRe.FindStringSubmatch(combinedText); len(m) == 2 {
		num := strings.ToLower(m[1])
		specificTerms = append(specificTerms, "bab "+num)
		switch num {
		case "1":
			specificTerms = append(specificTerms, "bab i ", "bab i\n", "pendahuluan")
		case "2":
			specificTerms = append(specificTerms, "bab ii ", "bab ii\n", "tinjauan pustaka", "landasan teori")
		case "3":
			specificTerms = append(specificTerms, "bab iii ", "bab iii\n", "metode penelitian", "metodologi")
		case "4":
			specificTerms = append(specificTerms, "bab iv ", "bab iv\n", "hasil dan pembahasan")
		case "5":
			specificTerms = append(specificTerms, "bab v ", "bab v\n", "penutup", "kesimpulan")
		}
	}
	if fileDaftarPustakaRe.MatchString(combinedText) {
		specificTerms = append(specificTerms, "daftar pustaka", "referensi", "bibliografi")
	}
	if fileMetodeRefRe.MatchString(combinedText) {
		specificTerms = append(specificTerms, "metode penelitian", "metodologi")
	}
	wantsFormat := fileFormatRefRe.MatchString(combinedText) && len(specificTerms) == 0
	matchTerms := specificTerms
	if len(matchTerms) == 0 && wantsFormat {
		matchTerms = []string{"daftar isi", "cover", "sampul", "bab 1", "bab i"}
	}
	if len(matchTerms) == 0 {
		return nil
	}
	skipTOC := len(specificTerms) > 0 && !strings.Contains(strings.ToLower(combinedText), "daftar isi")

	pageByNum := make(map[int]AttachmentPage, len(a.Pages))
	for _, p := range a.Pages {
		pageByNum[p.Page] = p
	}

	isTOCText := func(s string) bool {
		return strings.HasPrefix(strings.ToLower(strings.TrimSpace(s)), "daftar isi")
	}
	matchesAny := func(s string) bool {
		ls := strings.ToLower(s)
		for _, term := range matchTerms {
			if strings.Contains(ls, term) {
				return true
			}
		}
		return false
	}

	picked := make(map[int]bool)
	var out []AttachmentPage

	// Pass 1: Match directly on non-TOC page headings (most accurate for chapters like Bab 3).
	for _, p := range a.Pages {
		if skipTOC && (isTOCText(p.Heading) || isTOCText(p.Text)) {
			continue
		}
		if p.Heading != "" && matchesAny(p.Heading) {
			picked[p.Page] = true
			out = append(out, p)
			if pn := p.Page + 1; len(out) < 3 {
				if nextP, ok := pageByNum[pn]; ok && !picked[pn] {
					picked[pn] = true
					out = append(out, nextP)
				}
			}
			if len(out) >= 3 {
				return out
			}
		}
	}
	if len(out) > 0 {
		return out
	}

	// Pass 2: Match on section index titles (skipping TOC if asking for a specific chapter).
	for _, sec := range a.Sections {
		if skipTOC && isTOCText(sec.Title) {
			continue
		}
		if matchesAny(sec.Title) {
			for pn := sec.PageStart; pn <= sec.PageEnd && len(out) < 3; pn++ {
				if p, ok := pageByNum[pn]; ok && !picked[pn] {
					picked[pn] = true
					out = append(out, p)
				}
			}
		}
	}
	if len(out) > 0 {
		return out
	}

	// Pass 3: Fallback scan of page body text (still skipping TOC when specific chapter requested).
	for _, p := range a.Pages {
		if skipTOC && isTOCText(p.Text) {
			continue
		}
		if matchesAny(p.Text) {
			out = append(out, p)
			if len(out) >= 3 {
				break
			}
		}
	}
	return out
}

func (s *Server) recordAttachmentModelMetrics(ctx context.Context, brandID, convID uuid.UUID, atts []chatAttachmentRow, aiContexts []ai.AttachmentContext, aiCalls, tokensIn, tokensOut int) {
	if s.pool == nil || len(atts) == 0 {
		return
	}
	for i, a := range atts {
		callCount := 0
		tIn, tOut := 0, 0
		if i == 0 {
			callCount = aiCalls
			tIn = tokensIn
			tOut = tokensOut
		}
		sent := 0
		if i < len(aiContexts) {
			sent = aiContexts[i].PagesSent
		}
		_, _ = s.pool.Exec(ctx, `
			INSERT INTO attachment_extraction_metrics
				(id, brand_id, conversation_id, attachment_id, pages_extracted, pages_sent_to_model, cache_reused, ai_calls, tokens_in, tokens_out)
			VALUES ($1,$2,$3,$4,$5,$6,FALSE,$7,$8,$9)
		`, uuid.New(), brandID, convID, a.ID, a.PageCount, sent, callCount, tIn, tOut)
	}
}

var (
	fileSimpleDigitRe = regexp.MustCompile(`(?i)(?:^|\b(?:yang|nomor|no|ke)\s*)0*([1-9]\d?)(?:\s*$|\s*[.!?,])`)
)

// tryResolvePendingAttachmentClarification resolves a pending multi-order attachment target clarification
// strictly within (brand_id, customer_id, conversation_id) when the client replies with Orderan XX,
// a short digit/ordinal ("1", "pertama", "kedua"), or an unambiguous topic/title match.
func (s *Server) tryResolvePendingAttachmentClarification(ctx context.Context, brandID, convID, custID uuid.UUID, combinedText string) (bool, string) {
	if s.pool == nil {
		return false, ""
	}
	trimmed := strings.TrimSpace(combinedText)
	if trimmed == "" {
		return false, ""
	}

	var clarID uuid.UUID
	var propRaw, candRaw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id, proposed_fields, candidate_order_ids
		FROM conversation_pending_clarifications
		WHERE brand_id = $1 AND customer_id = $2 AND conversation_id = $3
		  AND action_intent = 'attachment_target' AND status = 'pending'
		ORDER BY created_at DESC LIMIT 1
	`, brandID, custID, convID).Scan(&clarID, &propRaw, &candRaw)
	if err != nil {
		return false, ""
	}

	var candIDs []uuid.UUID
	_ = json.Unmarshal(candRaw, &candIDs)
	if len(candIDs) == 0 {
		return false, ""
	}
	var prop struct {
		AttachmentIDs []uuid.UUID `json:"attachment_ids"`
	}
	_ = json.Unmarshal(propRaw, &prop)

	type ordCand struct {
		ID    uuid.UUID
		Num   int
		Title string
		Topic string
	}
	rows, qerr := s.pool.Query(ctx, `
		SELECT id, COALESCE(client_order_number, 0), title, COALESCE(topic, '')
		FROM orders
		WHERE brand_id = $1 AND customer_id = $2 AND id = ANY($3::uuid[])
		ORDER BY COALESCE(client_order_number, 0) ASC, created_at ASC
	`, brandID, custID, candIDs)
	if qerr != nil {
		return false, ""
	}
	var cands []ordCand
	for rows.Next() {
		var o ordCand
		if rows.Scan(&o.ID, &o.Num, &o.Title, &o.Topic) == nil {
			cands = append(cands, o)
		}
	}
	rows.Close()
	if len(cands) == 0 {
		return false, ""
	}

	low := strings.ToLower(trimmed)
	var matched []ordCand
	if m := fileOrderNumRefRe.FindStringSubmatch(trimmed); len(m) == 2 {
		if num, perr := strconv.Atoi(m[1]); perr == nil && num > 0 {
			for _, o := range cands {
				if o.Num == num {
					matched = append(matched, o)
				}
			}
		}
	}
	if len(matched) == 0 {
		if strings.Contains(low, "pertama") && len(cands) >= 1 {
			matched = append(matched, cands[0])
		} else if strings.Contains(low, "kedua") && len(cands) >= 2 {
			matched = append(matched, cands[1])
		} else if len([]rune(trimmed)) <= 20 {
			if m := fileSimpleDigitRe.FindStringSubmatch(trimmed); len(m) == 2 {
				if num, perr := strconv.Atoi(m[1]); perr == nil && num > 0 {
					for _, o := range cands {
						if o.Num == num {
							matched = append(matched, o)
						}
					}
					if len(matched) == 0 && num <= len(cands) {
						matched = append(matched, cands[num-1])
					}
				}
			}
		}
	}
	if len(matched) == 0 {
		for _, o := range cands {
			tl := strings.ToLower(strings.TrimSpace(o.Topic))
			titleL := strings.ToLower(strings.TrimSpace(o.Title))
			if (tl != "" && strings.Contains(low, tl)) || (titleL != "" && strings.Contains(low, titleL)) {
				matched = append(matched, o)
			}
		}
	}
	if len(matched) != 1 {
		return false, ""
	}

	target := matched[0]
	if len(prop.AttachmentIDs) > 0 {
		_, _ = s.pool.Exec(ctx, `
			UPDATE chat_attachments
			SET linked_order_id = $1, updated_at = NOW()
			WHERE id = ANY($2::uuid[]) AND brand_id = $3 AND conversation_id = $4
		`, target.ID, prop.AttachmentIDs, brandID, convID)
	}
	resIDs, _ := json.Marshal([]string{target.ID.String()})
	_, _ = s.pool.Exec(ctx, `
		UPDATE conversation_pending_clarifications
		SET status = 'resolved', resolved_order_ids = $2, updated_at = NOW()
		WHERE id = $1
	`, clarID, resIDs)

	lbl := formatClientOrderLabel(target.Num, target.Title, "")
	if lbl == "" {
		lbl = target.Title
	}
	return true, "Siap, Kak! File-nya sudah kami hubungkan ke " + lbl + " ya 😊"
}
