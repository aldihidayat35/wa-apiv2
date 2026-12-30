package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/gateway"
	"github.com/projekgowa/app/internal/ws"
)

func (s *Server) isAssignedWorker(ctx context.Context, orderID, userID uuid.UUID) bool {
	var ok bool
	_ = s.pool.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM assignments WHERE order_id = $1 AND worker_id = $2 AND status NOT IN ('open','pending_assignment'))
	`, orderID, userID).Scan(&ok)
	return ok
}

func (s *Server) handleUploadOrderAsset(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	orderID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	if p.Role == "affiliate" || (p.Role == "worker" && !s.isAssignedWorker(r.Context(), orderID, p.UserID)) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "forbidden", "message": "Anda tidak memiliki izin mengunggah file pada pesanan ini"})
		return
	}

	maxBytes := int64(s.cfg.MaxUploadMB) * 1024 * 1024
	if maxBytes <= 0 {
		maxBytes = 25 * 1024 * 1024
	}

	var filename, mimeType, kind string
	var isWorkerVisible bool
	var data []byte

	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(strings.ToLower(ct), "multipart/form-data") {
		if err := r.ParseMultipartForm(maxBytes + (1 << 20)); err != nil {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "file_too_large"})
			return
		}
		f, hdr, err := r.FormFile("file")
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing_file"})
			return
		}
		defer f.Close()
		filename = hdr.Filename
		mimeType = hdr.Header.Get("Content-Type")
		kind = r.FormValue("kind")
		isWorkerVisible = r.FormValue("is_worker_visible") == "true"
		data, err = io.ReadAll(io.LimitReader(f, maxBytes+1))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "read_error"})
			return
		}
	} else {
		var req struct {
			Filename        string `json:"filename"`
			MimeType        string `json:"mime_type"`
			ContentBase64   string `json:"content_base64"`
			Kind            string `json:"kind"`
			IsWorkerVisible bool   `json:"is_worker_visible"`
		}
		if err := readJSON(r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
			return
		}
		filename = req.Filename
		mimeType = req.MimeType
		kind = req.Kind
		isWorkerVisible = req.IsWorkerVisible
		data, err = base64.StdEncoding.DecodeString(req.ContentBase64)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_base64"})
			return
		}
	}

	if int64(len(data)) > maxBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "file_too_large", "message": fmt.Sprintf("Ukuran file melebihi batas %d MB", s.cfg.MaxUploadMB)})
		return
	}
	if len(data) == 0 || strings.TrimSpace(filename) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_file"})
		return
	}
	if mimeType == "" {
		mimeType = http.DetectContentType(data)
	}
	if kind == "" {
		if p.Role == "worker" {
			kind = "worker_result"
		} else {
			kind = "customer_input"
		}
	}
	if p.Role == "worker" {
		kind = "worker_result"
		isWorkerVisible = true
	}

	assetID := uuid.New()
	sum := sha256.Sum256(data)
	hashHex := hex.EncodeToString(sum[:])

	uploadRoot := s.cfg.UploadDir
	if uploadRoot == "" {
		uploadRoot = ".local/uploads"
	}
	relKey := filepath.Join(orderID.String(), assetID.String())
	fullPath := filepath.Join(uploadRoot, relKey)
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o700); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "storage_error"})
		return
	}
	if err := os.WriteFile(fullPath, data, 0o600); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "storage_write_error"})
		return
	}

	_, err = s.pool.Exec(r.Context(), `
		INSERT INTO assets (id, owner_user_id, order_id, kind, filename, mime_type, size_bytes, sha256, storage_key, is_worker_visible)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
	`, assetID, p.UserID, orderID, kind, filepath.Base(filename), mimeType, int64(len(data)), hashHex, relKey, isWorkerVisible)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	s.audit(r.Context(), p, "asset.uploaded", "asset", assetID.String(), map[string]any{"order_id": orderID, "kind": kind, "size": len(data)})
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":         assetID,
		"order_id":   orderID,
		"filename":   filepath.Base(filename),
		"mime_type":  mimeType,
		"size_bytes": len(data),
		"sha256":     hashHex,
		"kind":       kind,
	})
}

func (s *Server) handleDownloadAsset(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	assetID, err := uuid.Parse(chi.URLParam(r, "asset_id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var orderID uuid.UUID
	var ownerUser *uuid.UUID
	var kind, filename, mimeType, storageKey string
	var isWorkerVisible bool
	err = s.pool.QueryRow(r.Context(), `
		SELECT order_id, owner_user_id, kind, filename, mime_type, storage_key, is_worker_visible
		FROM assets WHERE id = $1
	`, assetID).Scan(&orderID, &ownerUser, &kind, &filename, &mimeType, &storageKey, &isWorkerVisible)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}

	// Strict RBAC (U16, DEL-01)
	if p.Role == "affiliate" {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "forbidden"})
		return
	}
	if p.Role == "worker" {
		var orderBrandID uuid.UUID
		_ = s.pool.QueryRow(r.Context(), `SELECT brand_id FROM orders WHERE id = $1`, orderID).Scan(&orderBrandID)
		isOwnerOfFile := ownerUser != nil && *ownerUser == p.UserID
		if !s.userHasBrandAccess(r.Context(), p, orderBrandID, false) || !s.isAssignedWorker(r.Context(), orderID, p.UserID) || (!isWorkerVisible && !isOwnerOfFile) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "forbidden", "message": "Akses file ditolak"})
			return
		}
	}

	uploadRoot := s.cfg.UploadDir
	if uploadRoot == "" {
		uploadRoot = ".local/uploads"
	}
	fullPath := filepath.Join(uploadRoot, storageKey)
	if _, err := os.Stat(fullPath); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "file_missing"})
		return
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	http.ServeFile(w, r, fullPath)
}

func (s *Server) handleCreateSubmission(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	orderID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	if p.Role == "affiliate" || (p.Role == "worker" && !s.isAssignedWorker(r.Context(), orderID, p.UserID)) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "forbidden"})
		return
	}
	var req struct {
		BriefVersion int    `json:"brief_version"`
		Notes        string `json:"notes"`
		Files        []struct {
			AssetID   uuid.UUID `json:"asset_id"`
			SortOrder int       `json:"sort_order"`
			Caption   string    `json:"caption"`
			SendAs    string    `json:"send_as"`
		} `json:"files"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	// DEL-02: strictly enforce 1..20 files per submission package
	if len(req.Files) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "no_files", "message": "Minimal 1 file hasil harus diunggah sebelum mengajukan pemeriksaan"})
		return
	}
	if len(req.Files) > 20 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "too_many_files", "message": "Maksimal 20 file per paket hasil. Mohon pecah menjadi beberapa paket."})
		return
	}

	ctx := r.Context()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(ctx)

	var assignID *uuid.UUID
	var aID uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT id FROM assignments WHERE order_id=$1`, orderID).Scan(&aID); err == nil {
		assignID = &aID
	}

	// Verify all assets belong to this exact order
	for _, f := range req.Files {
		var belongs bool
		_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM assets WHERE id=$1 AND order_id=$2)`, f.AssetID, orderID).Scan(&belongs)
		if !belongs {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_asset", "message": "Ada file yang tidak termasuk dalam pesanan ini"})
			return
		}
	}

	var nextVer int
	_ = tx.QueryRow(ctx, `SELECT COALESCE(MAX(version), 0) + 1 FROM submissions WHERE order_id=$1`, orderID).Scan(&nextVer)
	if req.BriefVersion <= 0 {
		req.BriefVersion = 1
	}
	subID := uuid.New()
	_, err = tx.Exec(ctx, `
		INSERT INTO submissions (id, order_id, assignment_id, version, brief_version, submitted_by, status, notes, submitted_at)
		VALUES ($1,$2,$3,$4,$5,$6,'submitted',$7,NOW())
	`, subID, orderID, assignID, nextVer, req.BriefVersion, p.UserID, req.Notes)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}

	for idx, f := range req.Files {
		orderNum := f.SortOrder
		if orderNum <= 0 {
			orderNum = idx + 1
		}
		sendAs := f.SendAs
		if sendAs != "media" {
			sendAs = "document"
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO submission_files (id, submission_id, asset_id, sort_order, caption, send_as)
			VALUES ($1,$2,$3,$4,$5,$6)
		`, uuid.New(), subID, f.AssetID, orderNum, f.Caption, sendAs)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
			return
		}
	}

	// Only move assignment to awaiting_review — NEVER create invoices, deliveries, or commissions here!
	if assignID != nil {
		_, _ = tx.Exec(ctx, `UPDATE assignments SET status='awaiting_review', updated_at=NOW() WHERE id=$1`, *assignID)
	}
	if err := tx.Commit(ctx); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
		return
	}
	s.audit(ctx, p, "submission.created", "submission", subID.String(), map[string]any{"order_id": orderID, "version": nextVer, "file_count": len(req.Files)})
	writeJSON(w, http.StatusCreated, map[string]any{
		"submission_id": subID,
		"order_id":      orderID,
		"version":       nextVer,
		"file_count":    len(req.Files),
		"status":        "awaiting_review",
	})
}

func (s *Server) handleReviewSubmission(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	orderID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		SubmissionID uuid.UUID `json:"submission_id"`
		Decision     string    `json:"decision"` // approved | revision_requested
		Notes        string    `json:"notes"`
	}
	if err := readJSON(r, &req); err != nil || (req.Decision != "approved" && req.Decision != "revision_requested") {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input"})
		return
	}
	ctx := r.Context()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(ctx)

	var subVer int
	var subStatus string
	err = tx.QueryRow(ctx, `SELECT version, status FROM submissions WHERE id=$1 AND order_id=$2 FOR UPDATE`, req.SubmissionID, orderID).Scan(&subVer, &subStatus)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "submission_not_found"})
		return
	}
	// Optimistic version check: reject reviewing an older superseded version
	var latestVer int
	_ = tx.QueryRow(ctx, `SELECT COALESCE(MAX(version), 0) FROM submissions WHERE order_id=$1`, orderID).Scan(&latestVer)
	if subVer != latestVer || subStatus != "submitted" {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "stale_submission", "message": "Versi hasil sudah berubah; muat ulang versi terbaru sebelum memutuskan"})
		return
	}

	_, _ = tx.Exec(ctx, `INSERT INTO reviews (id, order_id, submission_id, reviewer_id, decision, notes) VALUES ($1,$2,$3,$4,$5,$6)`,
		uuid.New(), orderID, req.SubmissionID, actor.UserID, req.Decision, req.Notes)
	_, _ = tx.Exec(ctx, `UPDATE submissions SET status=$2 WHERE id=$1`, req.SubmissionID, req.Decision)

	if req.Decision == "revision_requested" {
		_, _ = tx.Exec(ctx, `UPDATE assignments SET status='revision_requested', updated_at=NOW() WHERE order_id=$1`, orderID)
		if err := tx.Commit(ctx); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
			return
		}
		s.audit(ctx, actor, "review.revision_requested", "order", orderID.String(), map[string]any{"submission_id": req.SubmissionID, "version": subVer})
		writeJSON(w, http.StatusOK, map[string]any{"decision": "revision_requested", "version": subVer, "deliveries_queued": 0})
		return
	}

	// Approved!
	_, _ = tx.Exec(ctx, `UPDATE assignments SET status='approved', updated_at=NOW() WHERE order_id=$1`, orderID)
	_, _ = tx.Exec(ctx, `UPDATE orders SET approved_submission_id=$2, updated_at=NOW() WHERE id=$1`, orderID, req.SubmissionID)

	var remAmt int64
	var payStatus string
	_ = tx.QueryRow(ctx, `SELECT remaining_amount, payment_status FROM orders WHERE id=$1`, orderID).Scan(&remAmt, &payStatus)

	var settlementInvoiceCode string
	if remAmt > 0 || payStatus != "paid_full" {
		// U07: auto-create/reuse settlement invoice and KEEP ALL DELIVERIES LOCKED
		var exCode string
		err := tx.QueryRow(ctx, `
			SELECT invoice_code FROM invoices
			WHERE order_id=$1 AND invoice_type IN ('settlement','addon') AND amount=$2 AND status IN ('created','pending')
			ORDER BY created_at DESC LIMIT 1
		`, orderID, remAmt).Scan(&exCode)
		if err != nil && remAmt > 0 {
			invID := uuid.New()
			exCode = fmt.Sprintf("INV-SET-%s", strings.ToUpper(invID.String()[:6]))
			_, _ = tx.Exec(ctx, `
				INSERT INTO invoices (id, order_id, invoice_code, invoice_type, amount, currency, status, provider, payment_url, expires_at)
				VALUES ($1,$2,$3,'settlement',$4,'IDR','pending',$5,$6,$7)
			`, invID, orderID, exCode, remAmt, s.cfg.PaymentProvider, fmt.Sprintf("http://127.0.0.1:%d/pay-sim/%s", s.cfg.Port, exCode), time.Now().UTC().Add(48*time.Hour))
		}
		settlementInvoiceCode = exCode
		if err := tx.Commit(ctx); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
			return
		}
		s.audit(ctx, actor, "review.approved_awaiting_settlement", "order", orderID.String(), map[string]any{"remaining": remAmt, "settlement_invoice": settlementInvoiceCode})
		writeJSON(w, http.StatusOK, map[string]any{
			"decision":           "approved",
			"version":            subVer,
			"delivery_locked":    true,
			"remaining_amount":   remAmt,
			"settlement_invoice": settlementInvoiceCode,
		})
		return
	}

	if err := tx.Commit(ctx); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
		return
	}

	// Already paid_full (U05) -> run unified eligibility gate & sequential delivery!
	delivRes, err := s.queueAndAttemptDelivery(ctx, orderID)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"decision": "approved", "version": subVer, "delivery_error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"decision":        "approved",
		"version":         subVer,
		"delivery_locked": false,
		"delivery":        delivRes,
	})
}

// Single delivery eligibility gate used by ALL paths (manual/#send, post-QC, post-payment).
func (s *Server) checkDeliveryEligibility(ctx context.Context, orderID uuid.UUID) (subID uuid.UUID, recipientJID string, err error) {
	var orderStatus, payStatus string
	var remAmt int64
	var approvedSub *uuid.UUID
	err = s.pool.QueryRow(ctx, `
		SELECT o.status, o.payment_status, o.remaining_amount, o.approved_submission_id, c.wa_jid
		FROM orders o JOIN customers c ON c.id = o.customer_id
		WHERE o.id = $1
	`, orderID).Scan(&orderStatus, &payStatus, &remAmt, &approvedSub, &recipientJID)
	if err != nil {
		return uuid.Nil, "", errors.New("order_not_found")
	}
	if orderStatus == "cancelled" {
		return uuid.Nil, "", errors.New("order_cancelled")
	}
	if approvedSub == nil {
		return uuid.Nil, "", errors.New("submission_not_approved")
	}
	if payStatus != "paid_full" || remAmt > 0 {
		return uuid.Nil, "", errors.New("payment_not_settled")
	}
	return *approvedSub, recipientJID, nil
}

func (s *Server) queueAndAttemptDelivery(ctx context.Context, orderID uuid.UUID) (map[string]any, error) {
	subID, recipientJID, err := s.checkDeliveryEligibility(ctx, orderID)
	if err != nil {
		return nil, err
	}

	// Queue per-file delivery rows idempotently (UNIQUE(order_id, submission_id, submission_file_id, recipient_jid))
	rows, err := s.pool.Query(ctx, `
		SELECT sf.id, sf.sort_order, sf.caption, sf.send_as, a.filename, a.storage_key
		FROM submission_files sf JOIN assets a ON a.id = sf.asset_id
		WHERE sf.submission_id = $1
		ORDER BY sf.sort_order ASC
	`, subID)
	if err != nil {
		return nil, err
	}
	type fileMeta struct {
		sfID     uuid.UUID
		sortOrd  int
		caption  string
		sendAs   string
		filename string
		key      string
	}
	var files []fileMeta
	for rows.Next() {
		var f fileMeta
		if err := rows.Scan(&f.sfID, &f.sortOrd, &f.caption, &f.sendAs, &f.filename, &f.key); err == nil {
			files = append(files, f)
		}
	}
	rows.Close()

	for _, f := range files {
		_, _ = s.pool.Exec(ctx, `
			INSERT INTO deliveries (id, order_id, submission_id, submission_file_id, recipient_jid, sort_order, status)
			VALUES ($1,$2,$3,$4,$5,$6,'queued')
			ON CONFLICT (order_id, submission_id, submission_file_id, recipient_jid) DO NOTHING
		`, uuid.New(), orderID, subID, f.sfID, recipientJID, f.sortOrd)
	}

	// Resolve conversation & submission version once so every delivered file is logged into messages
	// (preventing AI from thinking a delivered file/revision is still in progress!).
	var orderConvIDPtr *uuid.UUID
	var orderCode, orderConvDev string
	var subVer int
	_ = s.pool.QueryRow(ctx, `
		SELECT o.conversation_id, o.order_code, COALESCE(cv.gateway_device_id, ''),
		       COALESCE((SELECT version FROM submissions WHERE id = $2), 1)
		FROM orders o
		LEFT JOIN conversations cv ON cv.id = o.conversation_id
		WHERE o.id = $1
	`, orderID, subID).Scan(&orderConvIDPtr, &orderCode, &orderConvDev, &subVer)
	var orderConvID uuid.UUID
	if orderConvIDPtr != nil {
		orderConvID = *orderConvIDPtr
	}

	// Process queued or retryable failed rows sequentially (NEVER resend sent_gateway/delivered/needs_reconciliation!)
	sentCount, failedCount, uncertainCount, queuedCount := 0, 0, 0, 0
	for _, f := range files {
		var dID uuid.UUID
		var dStatus string
		err := s.pool.QueryRow(ctx, `
			SELECT id, status FROM deliveries
			WHERE order_id=$1 AND submission_id=$2 AND submission_file_id=$3 AND recipient_jid=$4
		`, orderID, subID, f.sfID, recipientJID).Scan(&dID, &dStatus)
		if err != nil {
			continue
		}
		if dStatus == "sent_gateway" || dStatus == "delivered" {
			sentCount++
			continue
		}
		if dStatus == "needs_reconciliation" {
			uncertainCount++
			continue
		}

		// If gateway offline, leave queued cleanly for recovery (U14)
		if !s.gw.Status(ctx).Connected {
			queuedCount++
			continue
		}

		uploadRoot := s.cfg.UploadDir
		if uploadRoot == "" {
			uploadRoot = ".local/uploads"
		}
		var sendDev string
		_ = s.pool.QueryRow(ctx, `
			SELECT COALESCE(cv.gateway_device_id, '')
			FROM orders o
			LEFT JOIN conversations cv ON cv.id = o.conversation_id
			WHERE o.id = $1
		`, orderID).Scan(&sendDev)
		if live, ok := s.liveGOWA(); ok {
			sendDev = s.resolveLiveSendDevice(ctx, live, sendDev)
		}

		resp, sendErr := s.gw.SendFile(ctx, gateway.SendFileRequest{
			To:       recipientJID,
			DeviceID: sendDev,
			FilePath: filepath.Join(uploadRoot, f.key),
			Filename: f.filename,
			Caption:  f.caption,
			SendAs:   f.sendAs,
		})
		if sendErr != nil {
			if errors.Is(sendErr, gateway.ErrUncertainDelivery) {
				_, _ = s.pool.Exec(ctx, `UPDATE deliveries SET status='needs_reconciliation', attempts=attempts+1, last_error=$2, updated_at=NOW() WHERE id=$1`, dID, sendErr.Error())
				uncertainCount++
			} else {
				_, _ = s.pool.Exec(ctx, `UPDATE deliveries SET status='failed', attempts=attempts+1, last_error=$2, updated_at=NOW() WHERE id=$1`, dID, sendErr.Error())
				failedCount++
			}
			continue
		}

		_, _ = s.pool.Exec(ctx, `
			UPDATE deliveries SET status='sent_gateway', gateway_message_id=$2, attempts=attempts+1, last_error='', sent_at=NOW(), updated_at=NOW()
			WHERE id=$1
		`, dID, resp.GatewayMessageID)

		if orderConvID != uuid.Nil {
			now := time.Now().UTC()
			labelPrefix := fmt.Sprintf("[File Hasil v%d Terkirim: %s]", subVer, f.filename)
			if subVer >= 2 {
				labelPrefix = fmt.Sprintf("[File Revisi v%d Terkirim: %s]", subVer, f.filename)
			}
			msgBody := labelPrefix
			if capTxt := strings.TrimSpace(f.caption); capTxt != "" {
				msgBody = labelPrefix + "\n" + capTxt
			}
			contentType := "document"
			if f.sendAs == "media" {
				contentType = "image"
			}
			msgID := uuid.New()
			acct := sendDev
			if acct == "" {
				acct = orderConvDev
			}
			_, _ = s.pool.Exec(ctx, `
				INSERT INTO messages (id, conversation_id, gateway_account, gateway_message_id, direction, origin, content_type, body, delivery_status, sent_at)
				VALUES ($1, $2, $3, NULLIF($4, ''), 'outbound', 'owner_ui', $5, $6, 'sent', $7)
				ON CONFLICT (gateway_account, gateway_message_id) WHERE gateway_message_id IS NOT NULL DO NOTHING
			`, msgID, orderConvID, acct, resp.GatewayMessageID, contentType, msgBody, now)
			preview := msgBody
			if len([]rune(preview)) > 90 {
				preview = string([]rune(preview)[:90]) + "…"
			}
			_, _ = s.pool.Exec(ctx, `UPDATE conversations SET last_message_at=$2, last_message_preview=$3, updated_at=NOW() WHERE id=$1`, orderConvID, now, preview)
			if acct != "" && recipientJID != "" {
				upsertChatLastMessage(ctx, s.pool, chatLastMsgRow{
					DeviceID:    acct,
					ChatJID:     recipientJID,
					MessageID:   resp.GatewayMessageID,
					SenderName:  "Anda",
					IsFromMe:    true,
					Content:     msgBody,
					MediaType:   contentType,
					Filename:    f.filename,
					MessageTime: now,
				})
			}
			s.hub.BroadcastToRoles(ws.Event{Type: "inbox.message", Payload: map[string]any{
				"conversation_id": orderConvID, "message_id": msgID, "origin": "owner_ui", "body": msgBody,
			}}, "owner")
		}
		sentCount++
	}

	orderClosed := false
	if len(files) > 0 && sentCount == len(files) {
		tx, err := s.pool.Begin(ctx)
		if err == nil {
			_, _ = tx.Exec(ctx, `UPDATE orders SET status='closed', updated_at=NOW() WHERE id=$1 AND status<>'cancelled'`, orderID)
			s.releaseCommissionOnOrderClosedTx(ctx, tx, orderID)
			if tx.Commit(ctx) == nil {
				orderClosed = true
			}
		}
	}

	return map[string]any{
		"total_files":     len(files),
		"sent_count":      sentCount,
		"failed_count":    failedCount,
		"uncertain_count": uncertainCount,
		"queued_count":    queuedCount,
		"order_closed":    orderClosed,
	}, nil
}

func (s *Server) handleTriggerDeliver(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	orderID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	// Strictly block worker/affiliate from triggering delivery (U07 / DEL-01)
	if p.Role != "owner" {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "forbidden", "message": "Hanya owner/sistem yang boleh melepas hasil setelah lunas dan disetujui"})
		return
	}
	res, err := s.queueAndAttemptDelivery(r.Context(), orderID)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "message": "Syarat pengiriman belum terpenuhi (wajib disetujui owner & lunas)"})
		return
	}
	if closed, _ := res["order_closed"].(bool); closed {
		var bID uuid.UUID
		var oCode string
		_ = s.pool.QueryRow(r.Context(), `SELECT brand_id, order_code FROM orders WHERE id=$1`, orderID).Scan(&bID, &oCode)
		go s.sendOwnerPriorityQueueUpdate(context.Background(), bID, "", "Pesanan Selesai: "+oCode)
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleReconcileDelivery(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	dID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		Action string `json:"action"` // mark_sent | retry
	}
	if err := readJSON(r, &req); err != nil || (req.Action != "mark_sent" && req.Action != "retry") {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_action"})
		return
	}
	var orderID uuid.UUID
	if err := s.pool.QueryRow(r.Context(), `SELECT order_id FROM deliveries WHERE id=$1`, dID).Scan(&orderID); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	if req.Action == "mark_sent" {
		_, _ = s.pool.Exec(r.Context(), `UPDATE deliveries SET status='delivered', last_error='', updated_at=NOW() WHERE id=$1`, dID)
	} else {
		_, _ = s.pool.Exec(r.Context(), `UPDATE deliveries SET status='queued', updated_at=NOW() WHERE id=$1`, dID)
	}
	s.audit(r.Context(), actor, "delivery.reconciled", "delivery", dID.String(), map[string]any{"action": req.Action})
	res, err := s.queueAndAttemptDelivery(r.Context(), orderID)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"status": "reconciled", "note": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleListOrderDeliveries(w http.ResponseWriter, r *http.Request) {
	orderID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	rows, err := s.pool.Query(r.Context(), `
		SELECT d.id, d.submission_id, sf.sort_order, a.filename, d.status, d.gateway_message_id, d.attempts, d.last_error, d.sent_at
		FROM deliveries d
		JOIN submission_files sf ON sf.id = d.submission_file_id
		JOIN assets a ON a.id = sf.asset_id
		WHERE d.order_id = $1
		ORDER BY d.sort_order ASC
	`, orderID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()
	type item struct {
		ID               uuid.UUID  `json:"id"`
		SubmissionID     uuid.UUID  `json:"submission_id"`
		SortOrder        int        `json:"sort_order"`
		Filename         string     `json:"filename"`
		Status           string     `json:"status"`
		GatewayMessageID *string    `json:"gateway_message_id"`
		Attempts         int        `json:"attempts"`
		LastError        string     `json:"last_error"`
		SentAt           *time.Time `json:"sent_at"`
	}
	out := make([]item, 0)
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.ID, &it.SubmissionID, &it.SortOrder, &it.Filename, &it.Status, &it.GatewayMessageID, &it.Attempts, &it.LastError, &it.SentAt); err == nil {
			out = append(out, it)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleRequestOrderRevision(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	orderID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		Notes    string `json:"notes"`
		AddonFee int64  `json:"addon_fee"`
	}
	if err := readJSON(r, &req); err != nil || strings.TrimSpace(req.Notes) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "notes_required", "message": "Instruksi revisi wajib diisi"})
		return
	}
	notes := strings.TrimSpace(req.Notes)
	if req.AddonFee < 0 {
		req.AddonFee = 0
	}

	ctx := r.Context()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(ctx)

	var orderStatus string
	var paidAmt int64
	if err := tx.QueryRow(ctx, `SELECT status, paid_amount FROM orders WHERE id=$1 FOR UPDATE`, orderID).Scan(&orderStatus, &paidAmt); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "order_not_found"})
		return
	}
	if orderStatus == "cancelled" {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "order_cancelled", "message": "Pesanan sudah dibatalkan"})
		return
	}

	// Reopen order to active & clear approved submission so revised file goes through cleanly
	_, err = tx.Exec(ctx, `
		UPDATE orders
		SET status = 'active',
		    approved_submission_id = NULL,
		    updated_at = NOW()
		WHERE id = $1
	`, orderID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO assignments (id, order_id, executor_type, status, worker_id, worker_fee, category, required_skill, public_summary, hold_reason)
		VALUES ($1,$2,'owner','revision_requested',$3,0,'internal','owner','Revisi pesanan',$4)
		ON CONFLICT (order_id) DO UPDATE SET
			status = 'revision_requested',
			hold_reason = $4,
			updated_at = NOW()
	`, uuid.New(), orderID, actor.UserID, notes)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "assignment_error"})
		return
	}

	var addonInv string
	var addonInvID *uuid.UUID
	if req.AddonFee > 0 {
		invID := uuid.New()
		addonInvID = &invID
		addonInv = fmt.Sprintf("INV-ADD-%s", strings.ToUpper(invID.String()[:6]))
		_, err = tx.Exec(ctx, `
			INSERT INTO invoices (id, order_id, invoice_code, invoice_type, amount, currency, status, provider, payment_url, expires_at)
			VALUES ($1,$2,$3,'addon',$4,'IDR','pending',$5,$6,$7)
		`, invID, orderID, addonInv, req.AddonFee, s.cfg.PaymentProvider, fmt.Sprintf("http://127.0.0.1:%d/pay-sim/%s", s.cfg.Port, addonInv), time.Now().UTC().Add(48*time.Hour))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "invoice_error"})
			return
		}
		_, err = tx.Exec(ctx, `
			UPDATE orders
			SET net_amount = net_amount + $2,
			    remaining_amount = remaining_amount + $2,
			    payment_status = CASE WHEN paid_amount > 0 THEN 'dp_paid' ELSE 'unpaid' END,
			    updated_at = NOW()
			WHERE id = $1
		`, orderID, req.AddonFee)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
			return
		}
	}

	if err := tx.Commit(ctx); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
		return
	}
	s.audit(ctx, actor, "order.revision_requested", "order", orderID.String(), map[string]any{"notes": notes, "addon_fee": req.AddonFee, "addon_invoice": addonInv})
	resp := map[string]any{
		"status":        "revision_requested",
		"order_status":  "active",
		"addon_fee":     req.AddonFee,
		"addon_invoice": addonInv,
	}
	if addonInvID != nil {
		resp["addon_invoice_id"] = *addonInvID
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleOwnerCompleteOrder lets the Owner upload & finalize results in 1 step without self-QC bureaucracy.
// PRD delivery lock invariant is strictly preserved: if remaining_amount > 0 or not paid_full,
// files stay locked and a settlement invoice is automatically created/reused.
func (s *Server) handleOwnerCompleteOrder(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	orderID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		Notes string `json:"notes"`
		Files []struct {
			AssetID   uuid.UUID `json:"asset_id"`
			SortOrder int       `json:"sort_order"`
			Caption   string    `json:"caption"`
			SendAs    string    `json:"send_as"`
		} `json:"files"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	if len(req.Files) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "no_files", "message": "Minimal 1 file hasil harus dipilih"})
		return
	}
	if len(req.Files) > 20 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "too_many_files", "message": "Maksimal 20 file per paket hasil"})
		return
	}

	ctx := r.Context()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(ctx)

	var orderStatus, payStatus string
	var remAmt int64
	if err := tx.QueryRow(ctx, `SELECT status, payment_status, remaining_amount FROM orders WHERE id=$1 FOR UPDATE`, orderID).Scan(&orderStatus, &payStatus, &remAmt); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "order_not_found"})
		return
	}
	if orderStatus == "cancelled" {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "order_cancelled", "message": "Pesanan sudah dibatalkan"})
		return
	}

	for _, f := range req.Files {
		var belongs bool
		_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM assets WHERE id=$1 AND order_id=$2)`, f.AssetID, orderID).Scan(&belongs)
		if !belongs {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_asset", "message": "Ada file yang tidak termasuk dalam pesanan ini"})
			return
		}
	}

	// Upsert assignment as owner-executed & approved
	var assignID uuid.UUID
	err = tx.QueryRow(ctx, `
		INSERT INTO assignments (id, order_id, executor_type, status, worker_id, worker_fee, category, required_skill, public_summary)
		VALUES ($1,$2,'owner','approved',$3,0,'internal','owner','Dikerjakan langsung oleh owner')
		ON CONFLICT (order_id) DO UPDATE SET
			executor_type='owner', status='approved', worker_id=$3, worker_fee=0,
			category='internal', required_skill='owner', updated_at=NOW()
		RETURNING id
	`, uuid.New(), orderID, actor.UserID).Scan(&assignID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "assignment_error"})
		return
	}

	var briefVer int
	_ = tx.QueryRow(ctx, `SELECT COALESCE(MAX(version), 1) FROM order_briefs WHERE order_id=$1`, orderID).Scan(&briefVer)
	var nextVer int
	_ = tx.QueryRow(ctx, `SELECT COALESCE(MAX(version), 0) + 1 FROM submissions WHERE order_id=$1`, orderID).Scan(&nextVer)

	notes := strings.TrimSpace(req.Notes)
	if notes == "" {
		notes = "Diselesaikan langsung oleh owner"
	}
	subID := uuid.New()
	_, err = tx.Exec(ctx, `
		INSERT INTO submissions (id, order_id, assignment_id, version, brief_version, submitted_by, status, notes, submitted_at)
		VALUES ($1,$2,$3,$4,$5,$6,'approved',$7,NOW())
	`, subID, orderID, assignID, nextVer, briefVer, actor.UserID, notes)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "submission_error"})
		return
	}

	for idx, f := range req.Files {
		ordNum := f.SortOrder
		if ordNum <= 0 {
			ordNum = idx + 1
		}
		sendAs := f.SendAs
		if sendAs != "media" {
			sendAs = "document"
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO submission_files (id, submission_id, asset_id, sort_order, caption, send_as)
			VALUES ($1,$2,$3,$4,$5,$6)
		`, uuid.New(), subID, f.AssetID, ordNum, f.Caption, sendAs); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "submission_file_error"})
			return
		}
	}

	_, _ = tx.Exec(ctx, `
		INSERT INTO reviews (id, order_id, submission_id, reviewer_id, decision, notes)
		VALUES ($1,$2,$3,$4,'approved',$5)
	`, uuid.New(), orderID, subID, actor.UserID, notes)
	_, _ = tx.Exec(ctx, `UPDATE orders SET approved_submission_id=$2, updated_at=NOW() WHERE id=$1`, orderID, subID)

	if remAmt > 0 || payStatus != "paid_full" {
		var exID uuid.UUID
		var exCode string
		err := tx.QueryRow(ctx, `
			SELECT id, invoice_code FROM invoices
			WHERE order_id=$1 AND invoice_type IN ('settlement','addon') AND amount=$2 AND status IN ('created','pending')
			ORDER BY created_at DESC LIMIT 1
		`, orderID, remAmt).Scan(&exID, &exCode)
		if err != nil && remAmt > 0 {
			exID = uuid.New()
			exCode = fmt.Sprintf("INV-SET-%s", strings.ToUpper(exID.String()[:6]))
			_, _ = tx.Exec(ctx, `
				INSERT INTO invoices (id, order_id, invoice_code, invoice_type, amount, currency, status, provider, payment_url, expires_at)
				VALUES ($1,$2,$3,'settlement',$4,'IDR','pending',$5,$6,$7)
			`, exID, orderID, exCode, remAmt, s.cfg.PaymentProvider, fmt.Sprintf("http://127.0.0.1:%d/pay-sim/%s", s.cfg.Port, exCode), time.Now().UTC().Add(48*time.Hour))
		}
		if err := tx.Commit(ctx); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
			return
		}
		s.audit(ctx, actor, "order.owner_completed_awaiting_settlement", "order", orderID.String(), map[string]any{"version": nextVer, "remaining": remAmt, "settlement_invoice": exCode})
		writeJSON(w, http.StatusOK, map[string]any{
			"status":                "approved",
			"version":               nextVer,
			"delivery_locked":       true,
			"remaining_amount":      remAmt,
			"settlement_invoice":    exCode,
			"settlement_invoice_id": exID,
		})
		return
	}

	if err := tx.Commit(ctx); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
		return
	}
	s.audit(ctx, actor, "order.owner_completed", "order", orderID.String(), map[string]any{"version": nextVer})
	delivRes, derr := s.queueAndAttemptDelivery(ctx, orderID)
	if derr != nil {
		writeJSON(w, http.StatusOK, map[string]any{"status": "approved", "version": nextVer, "delivery_locked": false, "delivery_error": derr.Error()})
		return
	}
	if closed, _ := delivRes["order_closed"].(bool); closed {
		var bID uuid.UUID
		var oCode string
		_ = s.pool.QueryRow(ctx, `SELECT brand_id, order_code FROM orders WHERE id=$1`, orderID).Scan(&bID, &oCode)
		go s.sendOwnerPriorityQueueUpdate(context.Background(), bID, "", "Pesanan Selesai: "+oCode)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":          "approved",
		"version":         nextVer,
		"delivery_locked": false,
		"delivery":        delivRes,
	})
}
