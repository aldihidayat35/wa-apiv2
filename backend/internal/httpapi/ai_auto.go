package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
	"github.com/projekgowa/app/internal/ws"
)

func (s *Server) loadAIServiceCatalog(ctx context.Context, brandID ...uuid.UUID) []string {
	var rows interface {
		Next() bool
		Scan(...any) error
		Close()
	}
	var err error
	if len(brandID) > 0 && brandID[0] != uuid.Nil {
		rows, err = s.pool.Query(ctx, `
			SELECT name, category, unit, base_price, is_fixed_price, description, is_active, COALESCE(inactive_reason, '') FROM services
			WHERE brand_id = $1
			ORDER BY is_active DESC, category ASC, created_at ASC, name ASC LIMIT 60
		`, brandID[0])
	} else {
		rows, err = s.pool.Query(ctx, `
			SELECT name, category, unit, base_price, is_fixed_price, description, is_active, COALESCE(inactive_reason, '') FROM services
			ORDER BY is_active DESC, category ASC, created_at ASC, name ASC LIMIT 60
		`)
	}
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var name, cat, unit, desc, inactiveReason string
		var price int64
		var isFixed, isActive bool
		if rows.Scan(&name, &cat, &unit, &price, &isFixed, &desc, &isActive, &inactiveReason) == nil {
			if !isActive {
				reasonPart := ""
				if strings.TrimSpace(inactiveReason) != "" {
					reasonPart = " (Alasan: " + strings.TrimSpace(inactiveReason) + ")"
				}
				out = append(out, fmt.Sprintf("[STOK KOSONG / NONAKTIF - JANGAN TERIMA ORDER BARU] [%s] %s — SEDANG KOSONG SEMENTARA%s", cat, name, reasonPart))
				continue
			}
			priceText := formatRupiahID(price) + "/" + unit
			flexNote := ""
			if !isFixed {
				priceText = "mulai dari " + priceText
				flexNote = " [HARGA FLEKSIBEL - WAJIB CEK HARGA & DP KE TIM/OWNER SEBELUM DEAL]"
			}
			if desc != "" {
				out = append(out, fmt.Sprintf("[%s] %s — %s (%s)%s", cat, name, priceText, desc, flexNote))
			} else {
				out = append(out, fmt.Sprintf("[%s] %s — %s%s", cat, name, priceText, flexNote))
			}
		}
	}
	return out
}

func (s *Server) loadAIPublishedKnowledge(ctx context.Context) []string {
	rows, err := s.pool.Query(ctx, `
		SELECT title, content FROM policy_versions
		WHERE status = 'published' ORDER BY published_at DESC LIMIT 6
	`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var title, content string
		if rows.Scan(&title, &content) == nil {
			out = append(out, title+": "+content)
		}
	}
	return out
}

func (s *Server) processDebouncedInboundBatch(ctx context.Context, batch debouncedBatch) error {
	convID := batch.ConvID
	deviceID := batch.DeviceID
	combinedInbound := strings.TrimSpace(batch.CombinedBody)
	if combinedInbound == "" && len(batch.AttachmentRefs) == 0 && len(batch.QuotedGatewayIDs) == 0 {
		return nil
	}

	isSuperseded := func() bool {
		return ctx.Err() != nil || s.hasNewerPendingDebounce(ctx, batch.BufferKey, batch.BatchID)
	}
	if isSuperseded() {
		return context.Canceled
	}

	eff := s.loadEffectiveAIConfig(ctx)
	if !eff.GlobalEnabled {
		return nil
	}

	var custID uuid.UUID
	var custName, custPhone, waJID, aiMode string
	var chatVersion int64
	err := s.pool.QueryRow(ctx, `
		SELECT cv.customer_id, c.name, c.phone, c.wa_jid, cv.ai_mode, cv.chat_version
		FROM conversations cv
		JOIN customers c ON c.id = cv.customer_id
		WHERE cv.id = $1
	`, convID).Scan(&custID, &custName, &custPhone, &waJID, &aiMode, &chatVersion)
	if err != nil {
		return err
	}
	if strings.HasSuffix(waJID, "@g.us") || (aiMode != "auto" && aiMode != "copilot") {
		if batch.TraceID != uuid.Nil {
			s.finishAITrace(ctx, batch.TraceID, "cancelled", "", "Mode AI manual atau grup")
		}
		return nil
	}

	// Build exclusion set so buffered batch messages are NEVER duplicated inside history_messages / recent_history.
	excludeGWIDs := make(map[string]bool, len(batch.Messages))
	for _, m := range batch.Messages {
		if id := strings.TrimSpace(m.GatewayMessageID); id != "" {
			excludeGWIDs[id] = true
		}
	}

	// Customer-scoped active order codes strictly within this brand (never leak across customers/brands).
	convBrandID, _ := s.resolveBrandForDevice(ctx, deviceID)
	traceID := batch.TraceID
	if traceID == uuid.Nil {
		traceID = s.startAITrace(ctx, aiTraceStartParams{
			BrandID:        convBrandID,
			DeviceID:       deviceID,
			ConversationID: convID,
			CustomerName:   custName,
			CustomerPhone:  custPhone,
			WAJID:          waJID,
			Kind:           "chat_reply",
			Title:          "Membalas chat " + custName + " · " + truncateTraceText(combinedInbound, 48),
			InputPreview:   combinedInbound,
		})
	} else {
		s.traceSetMeta(ctx, traceID, func(d *aiLiveTraceDTO) {
			d.CustomerName = custName
			d.CustomerPhone = custPhone
			d.WAJID = waJID
			if strings.TrimSpace(combinedInbound) != "" {
				d.Title = "Membalas chat " + custName + " · " + truncateTraceText(combinedInbound, 48)
				d.InputPreview = truncateTraceText(combinedInbound, 500)
			} else {
				d.Title = "Memproses lampiran · " + custName
			}
		})
	}
	defer func() {
		if ctx.Err() == context.Canceled {
			s.finishAITrace(context.Background(), traceID, "cancelled", "", "Pesan baru masuk saat AI memproses; digabung ulang")
		} else {
			s.finishAITrace(ctx, traceID, "completed", "", "")
		}
	}()
	// Silently expire any stale (>24h inactive) unrecorded drafts and soft-reset AI context BEFORE reading state/history.
	_ = s.expireStaleOrderDrafts(ctx, &convID)
	codes := make([]string, 0)
	if orows, oerr := s.pool.Query(ctx, `
		SELECT order_code FROM orders
		WHERE brand_id = $1 AND customer_id = $2 AND status IN ('draft','awaiting_initial_payment','active')
		ORDER BY created_at DESC
	`, convBrandID, custID); oerr == nil {
		for orows.Next() {
			var c string
			if orows.Scan(&c) == nil {
				codes = append(codes, c)
			}
		}
		orows.Close()
	}

	lastInboundMsgID := strings.TrimSpace(batch.LastGatewayMsgID)
	if lastInboundMsgID == "" {
		_ = s.pool.QueryRow(ctx, `
			SELECT COALESCE(gateway_message_id, '') FROM messages
			WHERE conversation_id = $1 AND direction = 'inbound'
			ORDER BY sent_at DESC LIMIT 1
		`, convID).Scan(&lastInboundMsgID)
	}

	if isSuperseded() {
		return context.Canceled
	}

	// Post-delivery revision flow: quota explanation -> forward details to Owner WA (ACC / TOLAK) -> auto-record on ACC.
	if revRes, revHandled := s.tryHandleClientRevisionTurn(ctx, convBrandID, convID, custID, deviceID, waJID, custName, combinedInbound, aiMode == "auto"); revHandled {
		if aiMode == "copilot" && strings.TrimSpace(revRes.ReplyText) != "" {
			runID := uuid.New()
			rOut := ai.StructuredResponse{
				Intent:     revRes.Intent,
				DraftReply: revRes.ReplyText,
				ModelID:    "revision-engine",
			}
			sb, _ := json.Marshal(rOut)
			_, _ = s.pool.Exec(ctx, `
				INSERT INTO ai_runs (id, brand_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, status)
				VALUES ($1,$2,$3,$4,'revision-engine','revision-v1',$5,$6,$7,'drafted')
			`, runID, convBrandID, convID, chatVersion, revRes.Intent, revRes.ReplyText, sb)
			s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
				"event": "ai.draft", "device_id": deviceID, "chat_jid": waJID, "ai_run_id": runID,
			}}, "owner")
		}
		return nil
	}

	if isSuperseded() {
		return context.Canceled
	}

	// Check pending payment status upfront so image-only payment proofs (DP/lunas/settlement) trigger Vision proof analysis cleanly.
	awaitingPay, expectedPayAmt := s.hasPendingPaymentOrderForConv(ctx, convBrandID, convID)
	var preloadedWaitedAtts []chatAttachmentRow
	var preloadedProof *paymentProofAlertPayload
	preloadedAttsDone := false
	if awaitingPay || isPaymentReportMessage(combinedInbound, false) {
		payRawAtts := s.loadAttachmentsForBatch(ctx, convBrandID, convID, batch, combinedInbound)
		if len(payRawAtts) > 0 {
			waited, ready, _, werr := s.waitForBatchAttachments(ctx, convBrandID, convID, payRawAtts, s.attachmentWaitLimit(), isSuperseded)
			if werr != nil {
				return werr
			}
			if ready {
				preloadedWaitedAtts, preloadedProof = s.applySmartImageGateAndVision(ctx, convBrandID, convID, custID, deviceID, waJID, combinedInbound, waited, awaitingPay, expectedPayAmt)
				preloadedAttsDone = true
			}
		}
	}

	// Settlement / addon payment report -> alert Owner WA (Pelunasan) with proof image & Vision data for Reply ACC & auto-delivery.
	if setRes, setHandled := s.tryHandleClientSettlementPaymentReport(ctx, convBrandID, convID, custID, deviceID, waJID, custName, combinedInbound, aiMode == "auto", preloadedProof); setHandled {
		if aiMode == "copilot" && strings.TrimSpace(setRes.ReplyText) != "" {
			runID := uuid.New()
			sOut := ai.StructuredResponse{
				Intent:     setRes.Intent,
				DraftReply: setRes.ReplyText,
				ModelID:    "settlement-engine",
			}
			sb, _ := json.Marshal(sOut)
			_, _ = s.pool.Exec(ctx, `
				INSERT INTO ai_runs (id, brand_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, status)
				VALUES ($1,$2,$3,$4,'settlement-engine','settlement-v1',$5,$6,$7,'drafted')
			`, runID, convBrandID, convID, chatVersion, setRes.Intent, setRes.ReplyText, sb)
			s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
				"event": "ai.draft", "device_id": deviceID, "chat_jid": waJID, "ai_run_id": runID,
			}}, "owner")
		}
		return nil
	}

	if isSuperseded() {
		return context.Canceled
	}

	// 0-token fast-path BEFORE Stage 3 / Stage 1: if a client asks about order progress/status
	// (e.g. from a newly connected WA session) and has ZERO orders recorded in Ping! DB for this brand,
	// NEVER let Stage 1 treat a mentioned service word ("makalah", "ppt") as a brand-new order.
	// Stay silent to the client (do NOT send holding reply), escalate straight to Owner WA, and keep ai_mode='auto'.
	if isOrderStatusInquiry(combinedInbound) {
		var totalOrdCount int
		_ = s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM orders WHERE brand_id = $1 AND customer_id = $2`, convBrandID, custID).Scan(&totalOrdCount)
		if totalOrdCount == 0 {
			if isSuperseded() {
				return context.Canceled
			}
			runID := uuid.New()
			sOut := ai.StructuredResponse{
				Intent:              "unknown_info_fastpath",
				CandidateOrderCodes: codes,
				DraftReply:          "",
				NeedsEscalation:     true,
				EscalationReason:    "unknown_info",
				EscalationQuestion:  "Klien menanyakan progres pesanan yang belum tercatat di sistem Ping!. Mohon dicek langsung.",
				ModelID:             "unknown-fastpath",
			}
			sb, _ := json.Marshal(sOut)
			cid := convID
			rid := runID
			_, _ = s.pool.Exec(ctx, `
				INSERT INTO ai_runs (id, brand_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, status)
				VALUES ($1,$2,$3,$4,'unknown-fastpath','unknown-fastpath-v2','unknown_info_fastpath','',$5,'escalated_owner')
			`, runID, convBrandID, convID, chatVersion, sb)
			go func() {
				ectx, ecancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer ecancel()
				_, _ = s.triggerAIEscalation(ectx, escalationParams{
					BrandID:        convBrandID,
					ConversationID: &cid,
					AIRunID:        &rid,
					DeviceID:       deviceID,
					CustomerName:   custName,
					CustomerPhone:  custPhone,
					CustomerWAJID:  waJID,
					ClientMessage:  combinedInbound,
					IdempotencyKey: "esc:" + convBrandID.String() + ":" + convID.String() + ":" + runID.String() + ":unknown_info",
					ReasonCategory: "unknown_info",
					Summary:        "Klien menanyakan progres pesanan yang belum tercatat di sistem Ping!",
					Question:       "Mohon cek progres pesanan klien ini, lalu reply pesan ini dengan jawaban/arahan Anda.",
				})
			}()
			return nil
		}
	}

	// Stage 4: Resolve pending multi-order attachment target clarification before handling new files.
	if resolved, clarReply := s.tryResolvePendingAttachmentClarification(ctx, convBrandID, convID, custID, combinedInbound); resolved && clarReply != "" {
		if isSuperseded() {
			return context.Canceled
		}
		runID := uuid.New()
		rOut := ai.StructuredResponse{
			Intent:              "resolve_attachment_target",
			CandidateOrderCodes: codes,
			DraftReply:          clarReply,
			ModelID:             "stage4-clarify-resolved",
		}
		rb, _ := json.Marshal(rOut)
		if aiMode == "auto" {
			if gwMsgID, serr := s.sendOutboundStageText(ctx, convBrandID, convID, deviceID, waJID, clarReply, "ai"); serr == nil {
				_, _ = s.pool.Exec(ctx, `
					INSERT INTO ai_runs (id, brand_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, status)
					VALUES ($1,$2,$3,$4,'stage4-clarify-resolved','stage4-v1','resolve_attachment_target',$5,$6,'sent')
				`, runID, convBrandID, convID, chatVersion, clarReply, rb)
				s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
					"event": "message", "device_id": deviceID, "chat_jid": waJID, "message_id": gwMsgID, "origin": "ai",
				}}, "owner")
			}
		} else {
			_, _ = s.pool.Exec(ctx, `
				INSERT INTO ai_runs (id, brand_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, status)
				VALUES ($1,$2,$3,$4,'stage4-clarify-resolved','stage4-v1','resolve_attachment_target',$5,$6,'drafted')
			`, runID, convBrandID, convID, chatVersion, clarReply, rb)
			s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
				"event": "ai.draft", "device_id": deviceID, "chat_jid": waJID, "ai_run_id": runID,
			}}, "owner")
		}
		return nil
	}

	// Stage 4: Resolve & wait for any chat attachments in this batch / quoted / recent 30m follow-up.
	var fileAnalysis fileAnalysisResult
	var waitedAtts []chatAttachmentRow
	if preloadedAttsDone {
		waitedAtts = preloadedWaitedAtts
	} else {
		rawAtts := s.loadAttachmentsForBatch(ctx, convBrandID, convID, batch, combinedInbound)
		if len(rawAtts) > 0 {
			wa, ready, pendingCnt, werr := s.waitForBatchAttachments(ctx, convBrandID, convID, rawAtts, s.attachmentWaitLimit(), isSuperseded)
			if werr != nil {
				return werr
			}
			if !ready && pendingCnt > 0 {
				var ackSentRecently bool
				_ = s.pool.QueryRow(ctx, `
					SELECT EXISTS(
						SELECT 1 FROM messages
						WHERE conversation_id=$1 AND origin='ai' AND body=$2 AND sent_at >= NOW() - interval '60 seconds'
					)
				`, convID, fileReadingAckMessage).Scan(&ackSentRecently)
				if ackSentRecently {
					return nil
				}
				holdingMsg := "File-nya sudah kami terima dan masih sedang dibaca ya, Kak. Sebentar ya 😊"
				runID := uuid.New()
				hOut := ai.StructuredResponse{
					Intent:              "attachment_still_reading",
					CandidateOrderCodes: codes,
					DraftReply:          holdingMsg,
					ModelID:             "stage4-file-pending",
				}
				hb, _ := json.Marshal(hOut)
				if aiMode == "auto" {
					if gwMsgID, serr := s.sendOutboundStageText(ctx, convBrandID, convID, deviceID, waJID, holdingMsg, "ai"); serr == nil {
						_, _ = s.pool.Exec(ctx, `
							INSERT INTO ai_runs (id, brand_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, status)
							VALUES ($1,$2,$3,$4,'stage4-file-pending','stage4-v1','attachment_still_reading',$5,$6,'sent')
						`, runID, convBrandID, convID, chatVersion, holdingMsg, hb)
						s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
							"event": "message", "device_id": deviceID, "chat_jid": waJID, "message_id": gwMsgID, "origin": "ai",
						}}, "owner")
					}
				} else {
					_, _ = s.pool.Exec(ctx, `
						INSERT INTO ai_runs (id, brand_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, status)
						VALUES ($1,$2,$3,$4,'stage4-file-pending','stage4-v1','attachment_still_reading',$5,$6,'drafted')
					`, runID, convBrandID, convID, chatVersion, holdingMsg, hb)
				}
				return nil
			}
			waitedAtts, preloadedProof = s.applySmartImageGateAndVision(ctx, convBrandID, convID, custID, deviceID, waJID, combinedInbound, wa, awaitingPay, expectedPayAmt)
		}
	}
	hasValidProof := hasValidPaymentProofPayload(preloadedProof)
	if len(waitedAtts) > 0 {
		fileAnalysis = s.analyzeBatchAttachments(ctx, convBrandID, convID, custID, combinedInbound, waitedAtts)

		// If a fresh payment-proof screenshot arrives while awaitingPay == false:
		// 1) First try proactive/reorder payment verification (e.g. returning client paid to old QRIS before invoice issued) -> send to Owner for Reply ACC!
		// 2) Only if it's a duplicate proof for an already-active order verified < 30m ago, fall through to tryHandleLatePaymentProofAfterACC.
		// NEVER fire for pure text follow-ups where preloadedProof only came from an older attachment.
		if preloadedProof != nil && !awaitingPay && batchContainsGatewayMessageID(batch, preloadedProof.SourceMsgID) {
			if pHandled, pReply, pErr := s.tryHandleProactivePaymentProof(ctx, convBrandID, convID, custID, deviceID, waJID, custName, combinedInbound, waitedAtts, preloadedProof, aiMode == "auto"); pErr != nil {
				slog.Warn("proactive_payment_proof.failed", "conv_id", convID, "err", pErr)
			} else if pHandled {
				runID := uuid.New()
				pOut := ai.StructuredResponse{
					Intent:     "payment_proof_owner_handoff",
					DraftReply: pReply,
					ModelID:    "proactive-payment-proof",
				}
				pb, _ := json.Marshal(pOut)
				st := "sent"
				if aiMode != "auto" {
					st = "drafted"
				}
				detail := "Bukti pembayaran diteruskan ke Owner WA & dibalas cek dulu ke klien"
				traceStatus := "completed"
				if strings.TrimSpace(pReply) == "" {
					detail = "Bukti pembayaran diteruskan ke Owner WA (ack sudah dikirim sebelumnya)"
					traceStatus = "silent"
				}
				_, _ = s.pool.Exec(ctx, `
					INSERT INTO ai_runs (id, brand_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, status, usage_purpose, usage_detail)
					VALUES ($1,$2,$3,$4,'proactive-payment-proof','v3','payment_proof_owner_handoff',$5,$6,$7,'payment_proof_owner_handoff',$8)
				`, runID, convBrandID, convID, chatVersion, pReply, pb, st, detail)
				s.traceStepStart(ctx, traceID, "owner_alert", "owner_alert", "Verifikasi Bukti Pembayaran", detail)
				s.traceStepUpdate(ctx, traceID, "owner_alert", "done", "Owner WA dinotifikasi")
				s.finishAITrace(ctx, traceID, traceStatus, pReply, "")
				s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
					"event": "order.updated", "device_id": deviceID, "chat_jid": waJID,
				}}, "owner")
				return nil
			}
			if handled, lateReply, _ := s.tryHandleLatePaymentProofAfterACC(ctx, convBrandID, convID, deviceID, waJID, preloadedProof, aiMode == "auto"); handled {
				runID := uuid.New()
				lOut := ai.StructuredResponse{
					Intent:     "late_payment_proof_ack",
					DraftReply: lateReply,
					ModelID:    "payment-proof-late-ack",
				}
				lb, _ := json.Marshal(lOut)
				st := "sent"
				if aiMode != "auto" {
					st = "drafted"
				}
				_, _ = s.pool.Exec(ctx, `
					INSERT INTO ai_runs (id, brand_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, status)
					VALUES ($1,$2,$3,$4,'payment-proof-late-ack','v1','late_payment_proof_ack',$5,$6,$7)
				`, runID, convBrandID, convID, chatVersion, lateReply, lb, st)
				return nil
			}
		}

		// Silent 0-token handoff to Owner WA when a fresh attachment cannot be read by AI
		// (video, audio/voice note, encrypted/corrupt/unsupported files). Never expose bot limitations to the client.
		if !hasValidProof {
			if unreadableAtts := findFreshUnreadableAttachments(batch, waitedAtts); len(unreadableAtts) > 0 {
				if isSuperseded() {
					return context.Canceled
				}
				parts := make([]string, 0, len(unreadableAtts))
				for _, ua := range unreadableAtts {
					lbl := formatUnreadableAttachmentLabel(ua)
					name := strings.TrimSpace(ua.Filename)
					reason := strings.TrimSpace(ua.ProcessingError)
					item := lbl
					if name != "" {
						item += " (" + name + ")"
					}
					if reason != "" {
						item += " — " + reason
					}
					parts = append(parts, item)
				}
				summary := strings.Join(parts, "; ")
				runID := uuid.New()
				uOut := ai.StructuredResponse{
					Intent:              "unreadable_attachment_escalated",
					CandidateOrderCodes: codes,
					DraftReply:          "",
					NeedsEscalation:     true,
					EscalationReason:    "unreadable_attachment",
					EscalationQuestion:  "Mohon cek langsung lampiran klien ini, lalu reply pesan ini dengan jawaban, estimasi harga, atau arahan Anda.",
					ModelID:             "unreadable-attachment-fastpath",
				}
				ub, _ := json.Marshal(uOut)
				_, _ = s.pool.Exec(ctx, `
					INSERT INTO ai_runs (id, brand_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, status, usage_purpose, usage_detail)
					VALUES ($1,$2,$3,$4,'unreadable-attachment-fastpath','unreadable-att-v1','unreadable_attachment_escalated','',$5,'escalated_owner','fastpath_0token','Lampiran tidak bisa dibaca AI — diteruskan ke Owner (0 token)')
				`, runID, convBrandID, convID, chatVersion, ub)
				cid := convID
				rid := runID
				var ordPtr *uuid.UUID
				var ordCode string
				if len(codes) > 0 {
					ordCode = codes[0]
					var oid uuid.UUID
					if qerr := s.pool.QueryRow(ctx, `SELECT id FROM orders WHERE order_code=$1 LIMIT 1`, ordCode).Scan(&oid); qerr == nil {
						ordPtr = &oid
					}
				}
				first := unreadableAtts[0]
				primaryMedia := &escalationMediaAttachment{
					DeviceID:         first.DeviceID,
					ChatJID:          waJID,
					GatewayMessageID: first.GatewayMessageID,
					SourcePath:       first.SourcePath,
					MediaType:        first.MediaType,
					DetectedKind:     first.DetectedKind,
					Filename:         first.Filename,
					MimeType:         first.MimeType,
					SizeBytes:        first.SizeBytes,
				}
				if primaryMedia.DeviceID == "" {
					primaryMedia.DeviceID = deviceID
				}
				slog.Info("unreadable_attachment.escalating_owner",
					"conversation_id", convID,
					"count", len(unreadableAtts),
					"kind", first.DetectedKind,
					"media_type", first.MediaType,
					"filename", first.Filename,
				)
				go func() {
					ectx, ecancel := context.WithTimeout(context.Background(), 35*time.Second)
					defer ecancel()
					_, _ = s.triggerAIEscalation(ectx, escalationParams{
						BrandID:         convBrandID,
						ConversationID:  &cid,
						OrderID:         ordPtr,
						OrderCode:       ordCode,
						AIRunID:         &rid,
						DeviceID:        deviceID,
						CustomerName:    custName,
						CustomerPhone:   custPhone,
						CustomerWAJID:   waJID,
						ClientMessage:   combinedInbound,
						IdempotencyKey:  "esc:" + convBrandID.String() + ":" + convID.String() + ":" + runID.String() + ":unreadable_attachment",
						ReasonCategory:  "unreadable_attachment",
						Summary:         summary,
						Question:        "Mohon cek langsung lampiran klien ini, lalu reply pesan ini dengan jawaban, estimasi harga, atau arahan Anda.",
						MediaAttachment: primaryMedia,
					})
				}()
				return nil
			}
		}

		if !hasValidProof && fileAnalysis.NeedsOrderClarification && strings.TrimSpace(fileAnalysis.ClarificationReply) != "" {
			if isSuperseded() {
				return context.Canceled
			}
			runID := uuid.New()
			cOut := ai.StructuredResponse{
				Intent:              "clarify_attachment_order",
				CandidateOrderCodes: codes,
				ClarificationNeeded: true,
				DraftReply:          fileAnalysis.ClarificationReply,
				ModelID:             "stage4-clarify",
			}
			cb, _ := json.Marshal(cOut)
			if aiMode == "auto" {
				if gwMsgID, serr := s.sendOutboundStageText(ctx, convBrandID, convID, deviceID, waJID, fileAnalysis.ClarificationReply, "ai"); serr == nil {
					_, _ = s.pool.Exec(ctx, `
						INSERT INTO ai_runs (id, brand_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, status)
						VALUES ($1,$2,$3,$4,'stage4-clarify','stage4-v1','clarify_attachment_order',$5,$6,'sent')
					`, runID, convBrandID, convID, chatVersion, fileAnalysis.ClarificationReply, cb)
					s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
						"event": "message", "device_id": deviceID, "chat_jid": waJID, "message_id": gwMsgID, "origin": "ai",
					}}, "owner")
				}
			} else {
				_, _ = s.pool.Exec(ctx, `
					INSERT INTO ai_runs (id, brand_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, status)
					VALUES ($1,$2,$3,$4,'stage4-clarify','stage4-v1','clarify_attachment_order',$5,$6,'drafted')
				`, runID, convBrandID, convID, chatVersion, fileAnalysis.ClarificationReply, cb)
			}
			return nil
		}

		// Do NOT short-circuit captionless documents/PDFs/images with a robotic
		// "bahan utama, contoh format, atau dokumen yang mau direvisi" reply.
		// Let the LLM read the extracted content and summarize naturally or ask briefly.
	}

	// Stage 3 Multi-Order Management (many orders in one chat, permanent Orderan XX numbering, groups, multi-intent, clarifications).
	// Skip Stage 3 & Stage 1 premature draft order creation when client is only consulting/sending files without order intent,
	// OR when client sends a generic task file ("Saya mau joki tugas ini kak") without naming a specific catalog service.
	skipOrderEngines := false
	if len(fileAnalysis.Attachments) > 0 {
		if fileAnalysis.Intent != "new_order" && fileAnalysis.Intent != "complete_order" {
			skipOrderEngines = true
		} else if fileAnalysis.Intent == "new_order" {
			_, _, _, _, _, svcMatched := s.matchBrandServiceForMessage(ctx, convBrandID, combinedInbound)
			if !svcMatched {
				skipOrderEngines = true
			}
		}
	}
	// Never skip Stage 1 when this conversation already has an active payment-stage order,
	// a pending multi-file quantity confirmation, an unpaid upfront-check draft receiving a document,
	// or a clear reorder / multi-file cue.
	var hasActivePaymentStage bool
	_ = s.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM orders
			WHERE brand_id = $1 AND conversation_id = $2
			  AND status NOT IN ('cancelled', 'closed')
			  AND (
			      agent_stage IN ('MENUNGGU_SETUJU_DP', 'MENUNGGU_BAYAR_DP', 'MENUNGGU_VERIFIKASI_OWNER')
			      OR COALESCE(last_question_type, '') = 'confirm_multi_qty'
			  )
		)
	`, convBrandID, convID).Scan(&hasActivePaymentStage)
	hasReorderCue := isAdditionalFileOrReorderCue(combinedInbound) || parseExplicitFileQuantity(combinedInbound) >= 2
	if !hasReorderCue && len(fileAnalysis.Attachments) > 0 {
		var hasOpenCheckDraft bool
		_ = s.pool.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM orders o
				LEFT JOIN services sv ON sv.id = o.service_id
				WHERE o.brand_id = $1 AND o.conversation_id = $2
				  AND o.status IN ('draft','awaiting_initial_payment')
				  AND COALESCE(o.payment_status,'unpaid') = 'unpaid'
				  AND (UPPER(COALESCE(sv.code,'')) LIKE 'CEK-%'
				       OR LOWER(COALESCE(sv.name, o.title, '')) LIKE '%turnitin%'
				       OR LOWER(COALESCE(sv.name, o.title, '')) LIKE '%ithenticate%'
				       OR LOWER(COALESCE(sv.name, o.title, '')) LIKE '%cek ai%'
				       OR LOWER(COALESCE(sv.name, o.title, '')) LIKE '%gptzero%')
			)
		`, convBrandID, convID).Scan(&hasOpenCheckDraft)
		if hasOpenCheckDraft {
			hasReorderCue = true
		}
	}
	if hasActivePaymentStage || hasValidProof || hasReorderCue {
		skipOrderEngines = false
	}
	// Reply cleanly (or close with 🙏 / silence) to brief acks & thanks messages
	// when an order is already DIPROSES OR the prior outbound reply was a non-question statement (e.g. revision ETA confirmation).
	if !hasActivePaymentStage && len(fileAnalysis.Attachments) == 0 {
		if ackReply, isAck := isTinyEmojiOrThanksAck(combinedInbound); isAck {
			var hasDiproses, hasPendingPreDiproses bool
			_ = s.pool.QueryRow(ctx, `
				SELECT EXISTS(
					SELECT 1 FROM orders
					WHERE brand_id = $1 AND customer_id = $2 AND status = 'active' AND COALESCE(agent_stage, '') = 'DIPROSES'
				)
			`, convBrandID, custID).Scan(&hasDiproses)
			_ = s.pool.QueryRow(ctx, `
				SELECT EXISTS(
					SELECT 1 FROM orders
					WHERE brand_id = $1 AND conversation_id = $2
					  AND status NOT IN ('cancelled', 'closed')
					  AND agent_stage IS NOT NULL AND agent_stage <> 'DIPROSES'
				)
			`, convBrandID, convID).Scan(&hasPendingPreDiproses)
			if !hasPendingPreDiproses {
				resetAt := s.loadConversationMemoryResetAt(ctx, convID)
				var prevOut string
				_ = s.pool.QueryRow(ctx, `
					SELECT COALESCE(body, '') FROM messages
					WHERE conversation_id = $1 AND direction = 'outbound'
					  AND ($2::timestamptz IS NULL OR sent_at >= $2)
					ORDER BY sent_at DESC LIMIT 1
				`, convID, resetAt).Scan(&prevOut)
				if hasDiproses || isPriorOutboundNonQuestionStatement(prevOut) {
					if isSuperseded() {
						return context.Canceled
					}
					finalReply, shouldSend, intentName := resolveClosingAckReply(combinedInbound, prevOut, ackReply)
					runID := uuid.New()
					if !shouldSend {
						_, _ = s.pool.Exec(ctx, `
							INSERT INTO ai_runs (id, brand_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, status, usage_purpose, usage_detail)
							VALUES ($1,$2,$3,$4,'ack-fastpath','ack-fastpath-v2','closing_chat_ended','','{}'::jsonb,'sent','fastpath_0token','Penutupan chat singkat (0 token · diakhiri)')
						`, runID, convBrandID, convID, chatVersion)
						return nil
					}
					sOut := ai.StructuredResponse{
						Intent:              intentName,
						CandidateOrderCodes: codes,
						DraftReply:          finalReply,
						ModelID:             "ack-fastpath",
					}
					sb, _ := json.Marshal(sOut)
					if aiMode == "auto" {
						if _, serr := s.sendOutboundStageText(ctx, convBrandID, convID, deviceID, waJID, finalReply, "ai"); serr == nil {
							_, _ = s.pool.Exec(ctx, `
								INSERT INTO ai_runs (id, brand_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, status, usage_purpose, usage_detail)
								VALUES ($1,$2,$3,$4,'ack-fastpath','ack-fastpath-v2',$5,$6,$7,'sent','fastpath_0token','Penutupan chat singkat (0 token)')
							`, runID, convBrandID, convID, chatVersion, intentName, finalReply, sb)
							return nil
						}
					} else {
						_, _ = s.pool.Exec(ctx, `
							INSERT INTO ai_runs (id, brand_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, status, usage_purpose, usage_detail)
							VALUES ($1,$2,$3,$4,'ack-fastpath','ack-fastpath-v2',$5,$6,$7,'drafted','fastpath_0token','Penutupan chat singkat (0 token)')
						`, runID, convBrandID, convID, chatVersion, intentName, finalReply, sb)
						s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
							"event": "ai.draft", "device_id": deviceID, "chat_jid": waJID, "ai_run_id": runID,
						}}, "owner")
						return nil
					}
				}
			}
		}
	}
	if !hasActivePaymentStage && len(fileAnalysis.Attachments) == 0 {
		inboundMsgID := ""
		if len(batch.Messages) > 0 {
			inboundMsgID = batch.Messages[len(batch.Messages)-1].GatewayMessageID
		}
		if handled, noteReply := s.tryHandleActiveOrderAdditionalInstruction(ctx, convBrandID, convID, custID, deviceID, waJID, custName, combinedInbound, inboundMsgID, aiMode == "auto"); handled {
			runID := uuid.New()
			nOut := ai.StructuredResponse{
				Intent:              "active_order_additional_instruction",
				CandidateOrderCodes: codes,
				DraftReply:          noteReply,
				ModelID:             "active-order-note",
			}
			nb, _ := json.Marshal(nOut)
			st := "sent"
			if aiMode != "auto" {
				st = "drafted"
			}
			_, _ = s.pool.Exec(ctx, `
				INSERT INTO ai_runs (id, brand_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, status)
				VALUES ($1,$2,$3,$4,'active-order-note','v1','active_order_additional_instruction',$5,$6,$7)
			`, runID, convBrandID, convID, chatVersion, noteReply, nb, st)
			if aiMode != "auto" {
				s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
					"event": "ai.draft", "device_id": deviceID, "chat_jid": waJID, "ai_run_id": runID,
				}}, "owner")
			}
			return nil
		}
	}
	if !skipOrderEngines && (!isPureConsultationNoOrderIntent(combinedInbound) || hasActivePaymentStage || hasValidProof) {
		if !hasValidProof {
			if s3Res, s3Err := s.tryHandleStage3MultiOrderTurn(ctx, convBrandID, convID, custID, deviceID, waJID, custName, batch, aiMode == "auto"); s3Err != nil {
				if ctx.Err() == context.Canceled {
					return context.Canceled
				}
				slog.Warn("stage3 multi-order failed", "conv_id", convID, "err", s3Err)
			} else if s3Res.Handled {
				if aiMode == "copilot" && strings.TrimSpace(s3Res.ReplyText) != "" {
					runID := uuid.New()
					s3Out := ai.StructuredResponse{
						Intent:     s3Res.Intent,
						DraftReply: s3Res.ReplyText,
						ModelID:    "stage3-engine",
					}
					sb, _ := json.Marshal(s3Out)
					_, _ = s.pool.Exec(ctx, `
						INSERT INTO ai_runs (id, brand_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, status)
						VALUES ($1,$2,$3,$4,'stage3-engine','stage3-v1',$5,$6,$7,'drafted')
					`, runID, convBrandID, convID, chatVersion, s3Res.Intent, s3Res.ReplyText, sb)
					s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
						"event": "ai.draft", "device_id": deviceID, "chat_jid": waJID, "ai_run_id": runID,
					}}, "owner")
				}
				return nil
			}
		}

		if isSuperseded() {
			return context.Canceled
		}

		// Stage 1 deterministic pipeline (Sapaan -> Form -> Gali Kebutuhan -> DP 20-30% -> QRIS -> Verifikasi Owner).
		var stage1Att *stageInboundAttachment
		if len(fileAnalysis.AIContexts) > 0 || preloadedProof != nil || len(waitedAtts) > 0 {
			stage1Att = &stageInboundAttachment{
				AIContexts:       fileAnalysis.AIContexts,
				PaymentProof:     preloadedProof,
				BatchAttachments: waitedAtts,
			}
			if preloadedProof != nil && strings.TrimSpace(preloadedProof.Filename) != "" {
				stage1Att.Filename = preloadedProof.Filename
			}
		}
		if s1Res, s1Err := s.runStage1Turn(ctx, convBrandID, convID, custID, deviceID, waJID, custName, lastInboundMsgID, combinedInbound, stage1Att, aiMode == "auto"); s1Err != nil {
			if ctx.Err() == context.Canceled {
				return context.Canceled
			}
			slog.Warn("stage1 pipeline failed", "conv_id", convID, "err", s1Err)
		} else if s1Res.Handled {
			if aiMode == "copilot" && strings.TrimSpace(s1Res.ReplyText) != "" {
				runID := uuid.New()
				s1Out := ai.StructuredResponse{
					Intent:     s1Res.Intent,
					DraftReply: s1Res.ReplyText,
					ModelID:    "stage1-engine",
				}
				sb, _ := json.Marshal(s1Out)
				_, _ = s.pool.Exec(ctx, `
					INSERT INTO ai_runs (id, brand_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, status)
					VALUES ($1,$2,$3,$4,'stage1-engine','stage1-v1',$5,$6,$7,'drafted')
				`, runID, convBrandID, convID, chatVersion, s1Res.Intent, s1Res.ReplyText, sb)
				s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
					"event": "ai.draft", "device_id": deviceID, "chat_jid": waJID, "ai_run_id": runID,
				}}, "owner")
			}
			return nil
		}
	}

	if isSuperseded() {
		return context.Canceled
	}

	// Instant 0-token fast-path for pure order status questions (e.g. "tugasnya sudah selesai kak?").
	// Uses the live order snapshot attached to this client's brand + phone number so AI never guesses or stalls.
	isStatusAsk := isOrderStatusInquiry(combinedInbound)
	isNewOrderAsk := isNewOrderInquiry(combinedInbound)
	includeClosedAll := isStatusAsk
	statusSnaps, fastOrderReply := s.buildClientOrderStatusContextFiltered(ctx, convBrandID, custID, includeClosedAll, isNewOrderAsk)
	if !isStatusAsk && !isNewOrderAsk {
		if ackReply, isAck := isTinyEmojiOrThanksAck(combinedInbound); isAck {
			var hasDiproses bool
			_ = s.pool.QueryRow(ctx, `
				SELECT EXISTS(
					SELECT 1 FROM orders
					WHERE brand_id = $1 AND customer_id = $2 AND status = 'active' AND COALESCE(agent_stage, '') = 'DIPROSES'
				)
			`, convBrandID, custID).Scan(&hasDiproses)
			resetAt := s.loadConversationMemoryResetAt(ctx, convID)
			var prevOut string
			_ = s.pool.QueryRow(ctx, `
				SELECT COALESCE(body, '') FROM messages
				WHERE conversation_id = $1 AND direction = 'outbound'
				  AND ($2::timestamptz IS NULL OR sent_at >= $2)
				ORDER BY sent_at DESC LIMIT 1
			`, convID, resetAt).Scan(&prevOut)
			if hasDiproses || isPriorOutboundNonQuestionStatement(prevOut) {
				if isSuperseded() {
					return context.Canceled
				}
				finalReply, shouldSend, intentName := resolveClosingAckReply(combinedInbound, prevOut, ackReply)
				runID := uuid.New()
				if !shouldSend {
					_, _ = s.pool.Exec(ctx, `
						INSERT INTO ai_runs (id, brand_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, status, usage_purpose, usage_detail)
						VALUES ($1,$2,$3,$4,'ack-fastpath','ack-fastpath-v2','closing_chat_ended','','{}'::jsonb,'sent','fastpath_0token','Penutupan chat singkat (0 token · diakhiri)')
					`, runID, convBrandID, convID, chatVersion)
					return nil
				}
				sOut := ai.StructuredResponse{
					Intent:              intentName,
					CandidateOrderCodes: codes,
					DraftReply:          finalReply,
					ModelID:             "ack-fastpath",
				}
				sb, _ := json.Marshal(sOut)
				if aiMode == "auto" {
					if _, serr := s.sendOutboundStageText(ctx, convBrandID, convID, deviceID, waJID, finalReply, "ai"); serr == nil {
						_, _ = s.pool.Exec(ctx, `
							INSERT INTO ai_runs (id, brand_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, status, usage_purpose, usage_detail)
							VALUES ($1,$2,$3,$4,'ack-fastpath','ack-fastpath-v2',$5,$6,$7,'sent','fastpath_0token','Penutupan chat singkat (0 token)')
						`, runID, convBrandID, convID, chatVersion, intentName, finalReply, sb)
						return nil
					}
				} else {
					_, _ = s.pool.Exec(ctx, `
						INSERT INTO ai_runs (id, brand_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, status, usage_purpose, usage_detail)
						VALUES ($1,$2,$3,$4,'ack-fastpath','ack-fastpath-v2',$5,$6,$7,'drafted','fastpath_0token','Penutupan chat singkat (0 token)')
					`, runID, convBrandID, convID, chatVersion, intentName, finalReply, sb)
					s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
						"event": "ai.draft", "device_id": deviceID, "chat_jid": waJID, "ai_run_id": runID,
					}}, "owner")
					return nil
				}
			}
		}
	}
	if isStatusAsk && fastOrderReply == "" && len(statusSnaps) == 0 {
		if isSuperseded() {
			return context.Canceled
		}
		runID := uuid.New()
		sOut := ai.StructuredResponse{
			Intent:              "unknown_info_fastpath",
			CandidateOrderCodes: codes,
			DraftReply:          "",
			NeedsEscalation:     true,
			EscalationReason:    "unknown_info",
			EscalationQuestion:  "Klien menanyakan progres pesanan yang belum tercatat di sistem Ping!. Mohon dicek langsung.",
			ModelID:             "unknown-fastpath",
		}
		sb, _ := json.Marshal(sOut)
		cid := convID
		rid := runID
		_, _ = s.pool.Exec(ctx, `
			INSERT INTO ai_runs (id, brand_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, status)
			VALUES ($1,$2,$3,$4,'unknown-fastpath','unknown-fastpath-v2','unknown_info_fastpath','',$5,'escalated_owner')
		`, runID, convBrandID, convID, chatVersion, sb)
		go func() {
			ectx, ecancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer ecancel()
			_, _ = s.triggerAIEscalation(ectx, escalationParams{
				BrandID:        convBrandID,
				ConversationID: &cid,
				AIRunID:        &rid,
				DeviceID:       deviceID,
				CustomerName:   custName,
				CustomerPhone:  custPhone,
				CustomerWAJID:  waJID,
				ClientMessage:  combinedInbound,
				IdempotencyKey: "esc:" + convBrandID.String() + ":" + convID.String() + ":" + runID.String() + ":unknown_info",
				ReasonCategory: "unknown_info",
				Summary:        "Klien menanyakan progres pesanan yang belum tercatat di sistem Ping!",
				Question:       "Mohon cek progres pesanan klien ini, lalu reply pesan ini dengan jawaban/arahan Anda.",
			})
		}()
		return nil
	}
	if isStatusAsk && fastOrderReply != "" {
		if isSuperseded() {
			return context.Canceled
		}
		reply := sanitizeNoProfileName(sanitizeReplyNoOwnerNumber(ctx, s, fastOrderReply), custName)
		runID := uuid.New()
		sOut := ai.StructuredResponse{
			Intent:              "order_status_fastpath",
			CandidateOrderCodes: codes,
			DraftReply:          reply,
			ModelID:             "status-fastpath",
		}
		sb, _ := json.Marshal(sOut)
		if aiMode == "auto" {
			if _, serr := s.sendOutboundStageText(ctx, convBrandID, convID, deviceID, waJID, reply, "ai"); serr == nil {
				_, _ = s.pool.Exec(ctx, `
					INSERT INTO ai_runs (id, brand_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, status)
					VALUES ($1,$2,$3,$4,'status-fastpath','status-snapshot-v1','order_status_fastpath',$5,$6,'sent')
				`, runID, convBrandID, convID, chatVersion, reply, sb)
				return nil
			}
		} else {
			_, _ = s.pool.Exec(ctx, `
				INSERT INTO ai_runs (id, brand_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, status)
				VALUES ($1,$2,$3,$4,'status-fastpath','status-snapshot-v1','order_status_fastpath',$5,$6,'drafted')
			`, runID, convBrandID, convID, chatVersion, reply, sb)
			s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
				"event": "ai.draft", "device_id": deviceID, "chat_jid": waJID, "ai_run_id": runID,
			}}, "owner")
			return nil
		}
	}

	histCtx := s.loadClientHistoryContextForMessage(ctx, convBrandID, custID, convID, combinedInbound, excludeGWIDs)
	// Build concise pre-batch history (up to last 6 prior turns) strictly from histCtx so batch messages never duplicate.
	history := make([]string, 0, 6)
	startIdx := len(histCtx.Messages) - 6
	if startIdx < 0 {
		startIdx = 0
	}
	for _, hm := range histCtx.Messages[startIdx:] {
		prefix := "Pelanggan: "
		if hm.Role == "admin" || hm.Role == "ai" {
			prefix = "Admin: "
		}
		history = append(history, prefix+hm.Body)
	}

	agent, _ := s.resolveAgentForDevice(ctx, deviceID)
	ret := s.retrieveAgentContextWithOptions(ctx, agent.ID, waJID, combinedInbound, history, histCtx.MemoryRecallActive)
	personality := strings.TrimSpace(agent.Personality)
	if personality == "" {
		personality = ai.DefaultGreetingSystemPrompt
	}
	if histCtx.MemoryRecallActive {
		personality += "\n\n[RECALL MEMORI AKTIF] Percakapan ini sebelumnya pernah di-reset memorinya, namun klien/admin secara eksplisit meminta menelusuri riwayat sebelumnya. Gunakan riwayat chat & order lama yang tersedia dengan akurat."
	}
	model := eff.Model
	if strings.TrimSpace(agent.ModelOverride) != "" {
		model = strings.TrimSpace(agent.ModelOverride)
	}
	var provider ai.Provider
	if eff.Mode == "live" && eff.BaseURL != "" && eff.APIKey != "" {
		provider = ai.NewSumoPodProvider(eff.BaseURL, eff.APIKey, model)
	} else {
		provider = ai.NewSimulatorProvider(model)
	}

	brandDisplayName, _ := s.loadBrandNameAndColor(ctx, convBrandID)
	var stage4Ctx map[string]any
	if len(fileAnalysis.Attachments) > 0 {
		stage4Ctx = map[string]any{
			"client_intent":       fileAnalysis.Intent,
			"conflict_detected":   fileAnalysis.ConflictDetected,
			"conflict_note":       fileAnalysis.ConflictNote,
			"pages_extracted":     fileAnalysis.TotalPagesExtracted,
			"pages_sent_to_model": fileAnalysis.TotalPagesSent,
		}
	}
	s.traceStepStart(ctx, traceID, "retrieval", "retrieval", "Muat Riwayat, Skill & Knowledge Base", "Agent: "+nonEmptyStr(agent.Name, "Default"))
	s.traceStepUpdate(ctx, traceID, "retrieval", "done", fmt.Sprintf("%d riwayat · %d skill · %d KB · %d file", len(histCtx.Messages), len(ret.SkillSnips), len(ret.KnowledgeSnips), len(fileAnalysis.AIContexts)))
	s.traceSetMeta(ctx, traceID, func(d *aiLiveTraceDTO) {
		d.ModelID = model
	})
	s.traceStepStart(ctx, traceID, "thinking", "thinking", "AI Thinking & Reasoning ("+model+")", "Menganalisis maksud klien & menyusun balasan")
	aiStart := time.Now()
	out, aiErr := provider.GenerateDraft(ctx, ai.Request{
		BrandName:           brandDisplayName,
		CustomerName:        custName,
		OmitProfileName:     true,
		MessageText:         combinedInbound,
		ActiveOrderCodes:    codes,
		ActiveOrderStatuses: statusSnaps,
		ActiveOrderCount:    len(codes),
		Attachments:         fileAnalysis.AIContexts,
		StageContext:        stage4Ctx,
		SkillSnips:          ret.SkillSnips,
		KnowledgeSnips:      ret.KnowledgeSnips,
		CustomerMemories:    ret.CustomerMemories,
		TrainingExamples:    ret.TrainingExamples,
		ServiceCatalog:      s.loadAIServiceCatalog(ctx, convBrandID),
		RecentHistory:       history,
		HistoryMessages:     histCtx.Messages,
		PastOrders:          histCtx.PastOrders,
		HistoryUnavailable:  histCtx.HistoryUnavailable,
		SystemPrompt:        personality,
		Temperature:         agent.Temperature,
		MaxTokens:           agent.MaxTokens,
		ReasoningEffort:     eff.ReasoningEffort,
		WorkDNDContext:      s.buildWorkDNDContextForAI(ctx),
	})
	if aiErr == nil && len(fileAnalysis.Attachments) > 0 {
		s.recordAttachmentModelMetrics(ctx, convBrandID, convID, fileAnalysis.Attachments, fileAnalysis.AIContexts, 1, out.TokensIn, out.TokensOut)
	}
	var agentIDPtr *uuid.UUID
	if agent.ID != uuid.Nil {
		aid := agent.ID
		agentIDPtr = &aid
	}
	runID := uuid.New()
	aiLatMS := int(time.Since(aiStart).Milliseconds())
	if aiErr != nil {
		if ctx.Err() == context.Canceled || isSuperseded() {
			s.traceStepUpdate(context.Background(), traceID, "thinking", "cancelled", "Dibatalkan karena pesan baru masuk")
			s.finishAITrace(context.Background(), traceID, "cancelled", "", "Pesan baru masuk saat AI berpikir; digabung ulang")
			return context.Canceled
		}
		s.traceStepUpdate(ctx, traceID, "thinking", "failed", aiErr.Error())
		s.finishAITrace(ctx, traceID, "failed", "", aiErr.Error())
		slog.Warn("inbound auto AI failed", "conv_id", convID, "wa_jid", waJID, "agent", agent.Name, "err", aiErr)
		_, _ = s.pool.Exec(ctx, `
			INSERT INTO ai_runs (id, brand_id, agent_id, conversation_id, chat_version, model_id, intent, status, error_message, usage_purpose, usage_detail, latency_ms)
			VALUES ($1,$2,$3,$4,$5,$6,'fallback_owner','failed',$7,$8,$9,$10)
		`, runID, convBrandID, agentIDPtr, convID, chatVersion, model, aiErr.Error(), "chat_auto_reply", "Gagal balas chat · "+custName, aiLatMS)
		return aiErr
	}
	s.traceStepUpdate(ctx, traceID, "thinking", "done", fmt.Sprintf("Intent: %s · %d→%d tok", out.Intent, out.TokensIn, out.TokensOut))
	s.traceSetMeta(ctx, traceID, func(d *aiLiveTraceDTO) {
		d.Intent = out.Intent
		d.ModelID = nonEmptyStr(out.ModelID, model)
		d.TokensIn += out.TokensIn
		d.TokensOut += out.TokensOut
		d.CostIDR += out.CostIDR
		d.ReasoningText = out.ReasoningContent
		d.Analysis = out.Analysis
		d.OutputPreview = truncateTraceText(out.DraftReply, 800)
	})

	// If a newer client message arrived while AI was thinking, discard this stale reply and re-merge!
	if isSuperseded() {
		_, _ = s.pool.Exec(context.Background(), `
			INSERT INTO ai_runs (id, brand_id, agent_id, conversation_id, chat_version, model_id, intent, status, error_message)
			VALUES ($1,$2,$3,$4,$5,$6,'superseded_debounce','cancelled','Pesan baru masuk saat AI memproses; digabung ulang')
		`, runID, convBrandID, agentIDPtr, convID, chatVersion, out.ModelID)
		return context.Canceled
	}

	// Stage 1 §1: Never greet with GOWA profile name, and never leak owner's internal WA number.
	// Global formatting rule: always put a blank line after any list before the next sentence.
	out.DraftReply = formatListSpacing(sanitizeNoProfileName(sanitizeReplyNoOwnerNumber(ctx, s, out.DraftReply), custName))

	// Safely persist benign auto-extracted customer memories scoped strictly to this Brand Agent.
	if agent.ID != uuid.Nil && len(out.MemoryUpdates) > 0 {
		s.applyAutoMemories(ctx, agent.ID, waJID, custName, out.MemoryUpdates)
	}

	usagePurpose := "chat_auto_reply"
	if aiMode == "copilot" {
		usagePurpose = "chat_copilot_draft"
	}
	usageDetail := trimRunesMax(fmt.Sprintf("Balas chat · %s (%s)", custName, out.Intent), 300)
	structBytes, _ := json.Marshal(out)
	_, err = s.pool.Exec(ctx, `
		INSERT INTO ai_runs (id, brand_id, agent_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, tokens_in, tokens_out, cost_idr, status, usage_purpose, usage_detail, latency_ms)
		VALUES ($1,$2,$3,$4,$5,$6,'v2',$7,$8,$9,$10,$11,$12,'drafted',$13,$14,$15)
	`, runID, convBrandID, agentIDPtr, convID, chatVersion, out.ModelID, out.Intent, out.DraftReply, structBytes, out.TokensIn, out.TokensOut, out.CostIDR, usagePurpose, usageDetail, aiLatMS)
	if err != nil {
		return err
	}

	// Page 4 PRD: Escalate to Owner's internal WhatsApp number if AI flags escalation (idempotent, never leaks to customer).
	gcfg := s.loadGlobalSettings(ctx)
	if escNeeded, escCat, escQ := shouldEscalateAIOutput(out, combinedInbound, gcfg.EscalationTriggers); escNeeded {
		isUnknownEsc := escCat == "unknown_info" || escCat == "fallback_owner" || escCat == "unreadable_attachment"
		if isUnknownEsc {
			out.DraftReply = ""
			_, _ = s.pool.Exec(ctx, `UPDATE ai_runs SET draft_reply='', status='escalated_owner' WHERE id=$1`, runID)
		}
		var ordPtr *uuid.UUID
		var ordCode string
		if len(codes) > 0 {
			ordCode = codes[0]
			var oid uuid.UUID
			if qerr := s.pool.QueryRow(ctx, `SELECT id FROM orders WHERE order_code=$1 LIMIT 1`, ordCode).Scan(&oid); qerr == nil {
				ordPtr = &oid
			}
		}
		cid := convID
		rid := runID
		summary := "Pelanggan " + custName + " meminta tindak lanjut: " + combinedInbound
		if isUnknownEsc {
			summary = "AI belum memiliki data untuk menjawab pesan klien ini"
		} else if len(summary) > 220 {
			summary = summary[:220] + "…"
		}
		idemKey := "esc:" + convBrandID.String() + ":" + convID.String() + ":" + time.Now().Format("2006010215") + ":" + escCat
		if isUnknownEsc {
			idemKey = "esc:" + convBrandID.String() + ":" + convID.String() + ":" + runID.String() + ":" + escCat
		}
		go func() {
			ectx, ecancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer ecancel()
			_, _ = s.triggerAIEscalation(ectx, escalationParams{
				BrandID:        convBrandID,
				ConversationID: &cid,
				OrderID:        ordPtr,
				OrderCode:      ordCode,
				AIRunID:        &rid,
				DeviceID:       deviceID,
				CustomerName:   custName,
				CustomerPhone:  custPhone,
				CustomerWAJID:  waJID,
				ClientMessage:  combinedInbound,
				IdempotencyKey: idemKey,
				ReasonCategory: escCat,
				Summary:        summary,
				Question:       escQ,
			})
		}()
		// Silent escalation for unknown_info / fallback_owner: do NOT send any holding message to client;
		// keep ai_mode='auto' and wait for Owner to reply to the escalation WA message.
		if isUnknownEsc {
			s.traceStepStart(ctx, traceID, "owner_alert", "owner_alert", "Eskalasi Senyap ke Owner WA", escCat+": "+escQ)
			s.traceStepUpdate(ctx, traceID, "owner_alert", "done", "Diteruskan ke Owner WA tanpa membalas klien")
			s.finishAITrace(ctx, traceID, "escalated", "", escCat+": "+escQ)
			return nil
		}
	}

	if aiMode == "copilot" {
		s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
			"event": "ai.draft", "device_id": deviceID, "chat_jid": waJID, "ai_run_id": runID,
		}}, "owner")
		return nil
	}

	// Re-check immediately before sending: if owner switched to manual, AI turned off, or newer message buffered, cancel stale reply!
	var curMode string
	var curVer int64
	if err := s.pool.QueryRow(ctx, `SELECT ai_mode, chat_version FROM conversations WHERE id = $1`, convID).Scan(&curMode, &curVer); err != nil {
		return err
	}
	if curMode != "auto" || curVer != chatVersion {
		_, _ = s.pool.Exec(ctx, `UPDATE ai_runs SET status='cancelled', error_message='Konteks chat berubah atau owner mengambil alih' WHERE id=$1`, runID)
		return nil
	}
	if !s.loadEffectiveAIConfig(ctx).GlobalEnabled {
		_, _ = s.pool.Exec(ctx, `UPDATE ai_runs SET status='cancelled', error_message='AI global dimatikan sebelum kirim' WHERE id=$1`, runID)
		return nil
	}
	if isSuperseded() {
		_, _ = s.pool.Exec(context.Background(), `UPDATE ai_runs SET status='cancelled', error_message='Pesan baru masuk sebelum kirim; digabung ulang' WHERE id=$1`, runID)
		return context.Canceled
	}

	dev := strings.TrimSpace(deviceID)
	var (
		gwMsgID string
		sendErr error
	)
	s.traceStepStart(ctx, traceID, "delivery", "delivery", "Kirim Balasan ke WhatsApp", "Menyiapkan pengiriman pesan")
	// Anti-fake-QRIS guard: if the LLM reply directs/promises QRIS payment (e.g.
	// "tinggal bayar Rp10.000-nya lewat QRIS yang dikirim ke sini"), emit 1 single Dynamic QRIS
	// image bubble using the reply as its caption instead of sending an empty text promise!
	if qid, qsent := s.emitQRISIfPaymentDirective(ctx, convBrandID, convID, custID, dev, waJID, out.DraftReply); qsent {
		gwMsgID = qid
		s.traceStepUpdate(ctx, traceID, "delivery", "done", "Terkirim 1 bubble QRIS dinamis + caption")
	} else {
		gwMsgID, sendErr = s.sendOutboundStageText(ctx, convBrandID, convID, dev, waJID, out.DraftReply, "ai")
		if sendErr == nil {
			s.traceStepUpdate(ctx, traceID, "delivery", "done", "Terkirim ke WhatsApp ("+gwMsgID+")")
		}
	}
	if sendErr != nil {
		if ctx.Err() == context.Canceled {
			s.traceStepUpdate(context.Background(), traceID, "delivery", "cancelled", "Dibatalkan saat kirim karena pesan baru")
			s.finishAITrace(context.Background(), traceID, "cancelled", "", "Dibatalkan saat kirim karena pesan baru")
			_, _ = s.pool.Exec(context.Background(), `UPDATE ai_runs SET status='cancelled', error_message='Dibatalkan saat kirim karena pesan baru' WHERE id=$1`, runID)
			return context.Canceled
		}
		s.traceStepUpdate(ctx, traceID, "delivery", "failed", sendErr.Error())
		s.finishAITrace(ctx, traceID, "failed", out.DraftReply, "Gagal kirim WA: "+sendErr.Error())
		slog.Warn("inbound auto AI send failed", "conv_id", convID, "wa_jid", waJID, "err", sendErr)
		_, _ = s.pool.Exec(ctx, `UPDATE ai_runs SET status='failed', error_message=$2 WHERE id=$1`, runID, sendErr.Error())
		return sendErr
	}
	s.finishAITrace(ctx, traceID, "completed", out.DraftReply, "")
	_, _ = s.pool.Exec(ctx, `UPDATE ai_runs SET status='sent' WHERE id=$1`, runID)
	s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
		"event": "message", "device_id": dev, "chat_jid": waJID, "message_id": gwMsgID, "origin": "ai",
	}}, "owner")
	return nil
}

var (
	aiPayDirectiveActionRe          = regexp.MustCompile(`(?i)\b(?:tinggal|silakan|silahkan|boleh\s+langsung|bisa\s+langsung|yuk\s+langsung|lanjut)\s+(?:bayar|pembayaran|payment|transfer|tf|dp|scan)\b`)
	aiPayViaQRISRe                  = regexp.MustCompile(`(?i)\b(?:bayar|pembayaran|payment|transfer|tf|dp)\b[^.\n]{0,50}?\b(?:lewat|via|pakai|pake|ke)\s+qris\b`)
	aiQRISSentHereRe                = regexp.MustCompile(`(?i)\b(?:lewat|via)\s+qris\b[^.\n]{0,35}?\b(?:yang\s+dikirim|di\s+sini|ini|sekarang)\b`)
	aiPayDirectiveMoneyAfterRe      = regexp.MustCompile(`(?i)\b(?:bayar|pembayaran(?:-nya|nya)?|di\s+awal|lunas(?:\s+di\s+awal)?|dp(?:-nya|nya)?|payment|transfer|tf|sebesar|nominal|pelunasan|total|cek(?:-nya|nya)?|biaya(?:-nya|nya)?|harga(?:-nya|nya)?)\b[^.\n]{0,60}?(` + moneyTokenPattern + `)`)
	aiPayDirectiveMoneyBeforeQRISRe = regexp.MustCompile(`(?i)(` + moneyTokenPattern + `)(?:-nya|nya)?\s*(?:lewat|via|ke|pakai|pake)\s+qris\b`)
	aiPayDirectiveFallbackMoneyRe   = regexp.MustCompile(`(?i)(` + moneyTokenPattern + `)`)
	aiMoneyRangeRe                  = regexp.MustCompile(`(?i)(?:rp\.?\s*)?\d[\d.,]*\s*(?:k|rb|ribu)?\s*(?:-|–|—|s/?d|sampai)\s*(?:rp\.?\s*)?\d[\d.,]*\s*(?:k|rb|ribu)?`)
	aiPostPaymentRe                 = regexp.MustCompile(`(?i)(?:kami\s+cek\s+dulu\s+pembayaran|sudah\s+terkonfirmasi|pembayaran[^\n.]{0,30}diterima|bukti\s+pembayaran[^\n.]{0,30}diterima|sudah\s+kami\s+terima\s+pembayaran|langsung\s+kami\s+proses|\bsudah\s+bayar\b|\bsudah\s+lunas\b)`)
)

func looksLikeQRISPromiseText(body string) bool {
	low := normalizeQRISSpelling(strings.ToLower(strings.TrimSpace(body)))
	if low == "" {
		return false
	}
	if aiPostPaymentRe.MatchString(low) {
		return false
	}

	directClaims := []string{
		"qris-nya langsung kami kirim",
		"qrisnya langsung kami kirim",
		"langsung kami kirim qris",
		"langsung kami kirimkan qris",
		"ini qris",
		"berikut qris",
		"kirim qris sekarang",
		"lewat qris yang dikirim",
		"via qris yang dikirim",
		"qris yang dikirim ke sini",
		"qris yang dikirim",
		"scan qris",
		"silakan payment di sini",
		"silahkan payment di sini",
		"payment di sini",
		"qris pembayarannya dikirim",
		"dikirim otomatis di chat ini",
		"qris sudah kami kirim",
		"qris-nya sudah dikirim",
		"qrisnya sudah dikirim",
		"qris-nya sudah kami kirim",
		"qrisnya sudah kami kirim",
	}
	for _, kw := range directClaims {
		if strings.Contains(low, kw) {
			return true
		}
	}

	// Evaluate sentence-by-sentence so a short confirmation question in sentence 1
	// (e.g. "Dapusnya di-exclude juga kan?") never suppresses a pay-now directive in sentence 2!
	conditionalPhrases := []string{
		"nanti setelah",
		"setelah file",
		"kalau cocok",
		"jika cocok",
		"kalau setuju",
		"kalau jadi",
		"mau lanjut dp",
		"mau langsung cek",
	}
	var seg strings.Builder
	checkSeg := func(s string, endedWithQ bool) bool {
		s = strings.TrimSpace(s)
		if s == "" || endedWithQ {
			return false
		}
		for _, cond := range conditionalPhrases {
			if strings.Contains(s, cond) {
				return false
			}
		}
		return aiPayDirectiveActionRe.MatchString(s) || aiPayViaQRISRe.MatchString(s) || aiQRISSentHereRe.MatchString(s)
	}
	for _, r := range low {
		if r == '\n' || r == '.' || r == '!' || r == '?' {
			if checkSeg(seg.String(), r == '?') {
				return true
			}
			seg.Reset()
			continue
		}
		seg.WriteRune(r)
	}
	if checkSeg(seg.String(), false) {
		return true
	}
	return false
}

func extractPaymentDirectiveAmount(body string) int64 {
	cleaned := aiMoneyRangeRe.ReplaceAllString(strings.TrimSpace(body), " ")
	if m := aiPayDirectiveMoneyAfterRe.FindStringSubmatch(cleaned); len(m) == 2 {
		if val := parseIndonesianMoneyToken(m[1]); val >= 1000 {
			return val
		}
	}
	if m := aiPayDirectiveMoneyBeforeQRISRe.FindStringSubmatch(cleaned); len(m) == 2 {
		if val := parseIndonesianMoneyToken(m[1]); val >= 1000 {
			return val
		}
	}
	if m := aiPayDirectiveFallbackMoneyRe.FindStringSubmatch(cleaned); len(m) == 2 {
		if val := parseIndonesianMoneyToken(m[1]); val >= 1000 {
			return val
		}
	}
	return 0
}

func (s *Server) emitQRISIfPaymentDirective(ctx context.Context, brandID, convID, custID uuid.UUID, deviceID, waJID, reply string) (string, bool) {
	if s.pool == nil || !looksLikeQRISPromiseText(reply) {
		return "", false
	}

	var (
		pOrdID           uuid.UUID
		pOrdCode         string
		pNet             int64
		pDP              int64
		pSentAt          *time.Time
		pSvcCode         string
		pSvcName         string
		brandPaySettings json.RawMessage
	)
	qerr := s.pool.QueryRow(ctx, `
		SELECT o.id, o.order_code, COALESCE(o.net_amount,0), COALESCE(o.dp_offered_amount, o.dp_amount, 0),
		       o.dp_qris_sent_at, COALESCE(sv.code,''), COALESCE(sv.name, o.title, ''), b.payment_settings
		FROM orders o
		LEFT JOIN services sv ON sv.id = o.service_id
		JOIN brands b ON b.id = o.brand_id
		WHERE o.brand_id = $1 AND o.conversation_id = $2
		  AND o.status IN ('draft','awaiting_initial_payment') AND COALESCE(o.payment_status,'unpaid') = 'unpaid'
		ORDER BY o.updated_at DESC LIMIT 1
	`, brandID, convID).Scan(&pOrdID, &pOrdCode, &pNet, &pDP, &pSentAt, &pSvcCode, &pSvcName, &brandPaySettings)
	found := qerr == nil && pOrdID != uuid.Nil
	if found && pSentAt != nil {
		return "", false
	}

	explicitAmt := extractPaymentDirectiveAmount(reply)
	lowReply := strings.ToLower(reply)
	var emitAmt int64
	var isFull bool

	// Fallback when a confirmed payment-directive / self-healing QRIS claim lacks an inline amount
	// and no unpaid draft exists yet (e.g. "QRIS pembayarannya dikirim otomatis di chat ini ya Kak").
	if !found && explicitAmt < 1000 {
		if _, mCode, mName, mPrice, _, matched := s.matchBrandServiceForMessage(ctx, brandID, reply); matched && mPrice >= 1000 && isUpfrontFullPaymentService(mCode, mName) {
			explicitAmt = mPrice
		} else {
			resetAt := s.loadConversationMemoryResetAt(ctx, convID)
			if mRows, merr := s.pool.Query(ctx, `
				SELECT COALESCE(body, '') FROM messages
				WHERE conversation_id = $1 AND direction IN ('inbound', 'outbound')
				  AND sent_at >= NOW() - interval '30 minutes'
				  AND ($2::timestamptz IS NULL OR sent_at >= $2)
				ORDER BY sent_at DESC LIMIT 6
			`, convID, resetAt); merr == nil {
				var recentTexts []string
				for mRows.Next() {
					var rb string
					if mRows.Scan(&rb) == nil && strings.TrimSpace(rb) != "" {
						recentTexts = append(recentTexts, rb)
					}
				}
				mRows.Close()
				for _, rb := range recentTexts {
					if _, mCode, mName, mPrice, _, matched := s.matchBrandServiceForMessage(ctx, brandID, rb); matched && mPrice >= 1000 && isUpfrontFullPaymentService(mCode, mName) {
						explicitAmt = mPrice
						if lowReply != "" && !strings.Contains(lowReply, strings.ToLower(mName)) {
							lowReply = lowReply + " " + strings.ToLower(mName)
						}
						break
					}
				}
			}
		}
	}

	if found {
		upfront := isUpfrontFullPaymentService(pSvcCode, pSvcName)
		if explicitAmt >= 1000 {
			emitAmt = explicitAmt
			if upfront && pNet > 0 && emitAmt > pNet {
				_, _ = s.pool.Exec(ctx, `
					UPDATE orders
					SET total_amount=$2, net_amount=$2, remaining_amount=GREATEST($2-paid_amount,0), updated_at=NOW()
					WHERE id=$1 AND payment_status='unpaid'
				`, pOrdID, emitAmt)
			}
			isFull = upfront || (pNet > 0 && emitAmt >= pNet) || strings.Contains(lowReply, "lunas")
		} else if pDP >= 1000 {
			emitAmt = pDP
			isFull = upfront || (pNet > 0 && emitAmt >= pNet)
		} else if pNet >= 1000 {
			dpAmt, _, _, needsOwner, _ := resolveDPForService(pSvcCode, pSvcName, pNet, brandPaySettings)
			if !needsOwner && dpAmt >= 1000 {
				emitAmt = dpAmt
				isFull = upfront || dpAmt >= pNet
			} else if upfront {
				emitAmt = pNet
				isFull = true
			}
		}
	} else if explicitAmt >= 1000 && custID != uuid.Nil {
		// Only block duplicates against UNPAID non-closed orders (a finished/paid order must NEVER block a quick reorder QRIS!).
		var recentUnpaidSent bool
		_ = s.pool.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM orders
				WHERE brand_id = $1 AND conversation_id = $2
				  AND status NOT IN ('closed', 'cancelled')
				  AND COALESCE(payment_status, 'unpaid') = 'unpaid'
				  AND dp_qris_sent_at IS NOT NULL
				  AND dp_qris_sent_at >= NOW() - interval '30 minutes'
			)
		`, brandID, convID).Scan(&recentUnpaidSent)
		if recentUnpaidSent {
			return "", false
		}

		// Try to attribute reorder to the client's most recent closed order's active service when price matches or cleanly divides explicitAmt.
		orderTitle := deriveCustomOrderTitle(reply)
		var matchedSvcPtr *uuid.UUID
		upfrontReorder := strings.Contains(lowReply, "lunas") || strings.Contains(lowReply, "turnitin") || strings.Contains(lowReply, "gptzero") || strings.Contains(lowReply, "cek ")
		if cSvcID, cSvcCode, cSvcName, cPrice, _, okClosed := s.loadRecentClosedCheckService(ctx, brandID, custID); okClosed && cPrice > 0 {
			if explicitAmt == cPrice {
				sid := cSvcID
				matchedSvcPtr = &sid
				orderTitle = cSvcName
				upfrontReorder = isUpfrontFullPaymentService(cSvcCode, cSvcName) || upfrontReorder
			} else if explicitAmt > cPrice && explicitAmt%cPrice == 0 && explicitAmt/cPrice <= 10 {
				sid := cSvcID
				matchedSvcPtr = &sid
				qty := explicitAmt / cPrice
				orderTitle = fmt.Sprintf("%s (%d file)", cSvcName, qty)
				upfrontReorder = isUpfrontFullPaymentService(cSvcCode, cSvcName) || upfrontReorder
			}
		}
		// For brand-new clients (no closed order), match catalog service directly from the reply text (or recent 30m chat).
		if matchedSvcPtr == nil {
			if mID, mCode, mName, mPrice, _, matched := s.matchBrandServiceForMessage(ctx, brandID, reply); matched && mPrice > 0 {
				if explicitAmt == mPrice {
					sid := mID
					matchedSvcPtr = &sid
					orderTitle = mName
					upfrontReorder = isUpfrontFullPaymentService(mCode, mName) || upfrontReorder
				} else if explicitAmt > mPrice && explicitAmt%mPrice == 0 && explicitAmt/mPrice <= 10 {
					sid := mID
					matchedSvcPtr = &sid
					qty := explicitAmt / mPrice
					orderTitle = fmt.Sprintf("%s (%d file)", mName, qty)
					upfrontReorder = isUpfrontFullPaymentService(mCode, mName) || upfrontReorder
				}
			}
		}
		if matchedSvcPtr == nil {
			resetAt := s.loadConversationMemoryResetAt(ctx, convID)
			if mRows, merr := s.pool.Query(ctx, `
				SELECT COALESCE(body, '') FROM messages
				WHERE conversation_id = $1 AND direction IN ('inbound', 'outbound')
				  AND sent_at >= NOW() - interval '30 minutes'
				  AND ($2::timestamptz IS NULL OR sent_at >= $2)
				ORDER BY sent_at DESC LIMIT 6
			`, convID, resetAt); merr == nil {
				var recentTexts []string
				for mRows.Next() {
					var rb string
					if mRows.Scan(&rb) == nil && strings.TrimSpace(rb) != "" {
						recentTexts = append(recentTexts, rb)
					}
				}
				mRows.Close()
				for _, rb := range recentTexts {
					if mID, mCode, mName, mPrice, _, matched := s.matchBrandServiceForMessage(ctx, brandID, rb); matched && mPrice > 0 {
						if explicitAmt == mPrice {
							sid := mID
							matchedSvcPtr = &sid
							orderTitle = mName
							upfrontReorder = isUpfrontFullPaymentService(mCode, mName) || upfrontReorder
							break
						} else if explicitAmt > mPrice && explicitAmt%mPrice == 0 && explicitAmt/mPrice <= 10 {
							sid := mID
							matchedSvcPtr = &sid
							qty := explicitAmt / mPrice
							orderTitle = fmt.Sprintf("%s (%d file)", mName, qty)
							upfrontReorder = isUpfrontFullPaymentService(mCode, mName) || upfrontReorder
							break
						}
					}
				}
			}
		}

		if newOID, newCode, _, uerr := s.upsertCustomOrderForDPOffer(ctx, brandID, convID, custID, orderTitle, explicitAmt, explicitAmt, reply); uerr == nil {
			if matchedSvcPtr != nil {
				_, _ = s.pool.Exec(ctx, `UPDATE orders SET service_id = $2, title = $3, updated_at = NOW() WHERE id = $1`, newOID, *matchedSvcPtr, orderTitle)
			}
			// Link any recent unlinked non-payment document uploaded in the last 30m to the new order.
			_, _ = s.pool.Exec(ctx, `
				UPDATE chat_attachments SET linked_order_id = $3, updated_at = NOW()
				WHERE brand_id = $1 AND conversation_id = $2
				  AND linked_order_id IS NULL
				  AND COALESCE(inferred_role, '') <> 'payment_proof'
				  AND (media_type = 'document' OR detected_kind IN ('docx','pdf','text'))
				  AND received_at >= NOW() - interval '30 minutes'
			`, brandID, convID, newOID)
			pOrdID = newOID
			pOrdCode = newCode
			emitAmt = explicitAmt
			isFull = upfrontReorder
		}
	}

	if pOrdID == uuid.Nil || emitAmt < 1000 {
		return "", false
	}
	qid, _, alreadySent, qsendErr := s.emitDPQRISWithCaptionOnce(ctx, brandID, convID, pOrdID, pOrdCode, deviceID, waJID, emitAmt, isFull, reply, false)
	if qsendErr == nil && !alreadySent {
		return qid, true
	}
	if qsendErr != nil {
		slog.Warn("ai_auto.qris_promise_guard_failed", "order_id", pOrdID, "err", qsendErr)
	}
	return "", false
}

type errString string

func (e errString) Error() string { return string(e) }

func isOrderStatusInquiry(msg string) bool {
	l := normalizeTypoText(strings.TrimSpace(msg))
	l = strings.Trim(l, ".!?,😊🙏 ")
	if l == "" || len([]rune(l)) > 120 {
		return false
	}
	// Never hijack explicit payment reports or new order requests
	for _, skip := range []string{"sudah bayar", "udah bayar", "sudah tf", "udah tf", "done bayar", "done tf", "mau order", "mau pesan", "ganti ke", "jadinya"} {
		if strings.Contains(l, skip) {
			return false
		}
	}
	for _, kw := range []string{
		"sudah selesai", "udah selesai", "sdh selesai", "apakah selesai",
		"sudah jadi", "udah jadi", "sdh jadi", "sudah siap", "udah siap",
		"belum selesai", "gimana tugas", "gimana progres", "gimana progress",
		"progresnya", "progressnya", "cek status", "status pesanan", "status order",
		"sampai mana", "sampe mana", "sudah beres", "udah beres",
		"kapan selesai", "kapan jadi", "progres ", "progress ",
	} {
		if strings.Contains(l, kw) {
			return true
		}
	}
	return false
}

func isNewOrderInquiry(msg string) bool {
	l := strings.ToLower(strings.TrimSpace(msg))
	for _, kw := range []string{"joki lagi", "order lagi", "pesan lagi", "mau joki", "mau order", "mau pesan", "layanan apa", "jasa apa", "daftar harga", "list layanan", "list jasa", "bisa joki"} {
		if strings.Contains(l, kw) {
			return true
		}
	}
	return false
}

// isTinyEmojiOrThanksAck catches tiny emoji-only messages or brief thanks/waiting acknowledgements
// during active DIPROSES orders so we reply cleanly in 0 tokens without repeating deadline promises.
func isTinyEmojiOrThanksAck(msg string) (string, bool) {
	trimmed := strings.TrimSpace(msg)
	if trimmed == "" || len([]rune(trimmed)) > 35 {
		return "", false
	}
	low := strings.ToLower(trimmed)
	if strings.Contains(low, "?") || isPaymentReportMessage(trimmed, false) || isOrderStatusInquiry(trimmed) || isNewOrderInquiry(trimmed) {
		return "", false
	}
	for _, skip := range []string{"revisi", "batal", "ubah", "ganti", "kapan", "gimana", "belum", "sudah", "udah", "tf", "transfer", "bayar", "done", "file", "deadline", "harga", "dp", "lunas"} {
		if strings.Contains(low, skip) {
			return "", false
		}
	}
	// Pure emoji / punctuation / whitespace check
	hasVisible := false
	onlyEmojiOrPunct := true
	for _, r := range trimmed {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\u200d' || r == '\ufe0f' || r == '\ufe0e' {
			continue
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			onlyEmojiOrPunct = false
			break
		}
		hasVisible = true
	}
	if hasVisible && onlyEmojiOrPunct {
		return "Siap Kak 🙏", true
	}

	clean := strings.Trim(low, ".!?,😊🙏👍👌❤️🙌✨🥰😁😄 ")
	clean = strings.Join(strings.Fields(clean), " ")
	if strings.Contains(clean, "makasih") || strings.Contains(clean, "terima kasih") || strings.Contains(clean, "terimakasih") || strings.Contains(clean, "thanks") || clean == "tq" || clean == "thx" || clean == "mks" || clean == "mksh" {
		return "Sama-sama, Kak 😊", true
	}
	for _, ack := range []string{
		"okey kak ditunggu yaa", "okey kak ditunggu ya", "okey kak ditunggu",
		"oke kak ditunggu yaa", "oke kak ditunggu ya", "oke kak ditunggu",
		"ok kak ditunggu yaa", "ok kak ditunggu ya", "ok kak ditunggu",
		"siap kak ditunggu yaa", "siap kak ditunggu ya", "siap kak ditunggu",
		"ditunggu ya kak", "ditunggu yaa kak", "ditunggu yaa", "ditunggu ya", "ditunggu",
		"siap kak", "siap kk", "siap min",
		"oke kak", "oke kk", "okey kak", "okey kk", "ok kak", "ok kk", "ok min", "oke min",
		"baik kak", "baik kk", "baik min",
		"iy kk", "iya kk", "iy kak", "iya kak", "iyaa kak", "iyaa kk", "y kk", "ya kk", "ya kak",
		"sip kk", "sip kak", "sipp kk", "sipp kak",
		"noted kak", "noted kk", "noted",
		"aman kak", "aman kk", "aman",
		"iy", "iya", "iyaa",
		"oke", "okey", "ok", "siap", "sip", "sipp", "baik",
	} {
		if clean == ack {
			return "Siap Kak 🙏", true
		}
	}
	return "", false
}

func isPureEmojiOrPunct(s string) bool {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return false
	}
	hasVisible := false
	for _, r := range trimmed {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\u200d' || r == '\ufe0f' || r == '\ufe0e' {
			continue
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return false
		}
		hasVisible = true
	}
	return hasVisible
}

func isPriorOutboundNonQuestionStatement(prevOut string) bool {
	trimmed := strings.TrimSpace(prevOut)
	if trimmed == "" || strings.Contains(trimmed, "?") {
		return false
	}
	low := strings.ToLower(trimmed)
	for _, offer := range []string{
		"mau lanjut dp", "kirim form", "isi form", "form pemesanan",
		"apakah ada tambahan", "ada tambahan lain", "kirimkan file", "kirim filenya",
		"kirim file", "boleh dikirim lagi", "kabari kami ya", "silakan scan qris",
	} {
		if strings.Contains(low, offer) {
			return false
		}
	}
	return true
}

func isPriorOutboundClosingAck(prevOut string) bool {
	trimmed := strings.TrimSpace(prevOut)
	if trimmed == "" || strings.Contains(trimmed, "?") {
		return false
	}
	if isPureEmojiOrPunct(trimmed) {
		return true
	}
	low := strings.ToLower(trimmed)
	for _, cue := range []string{
		"siap kak", "siap, kak", "sama-sama", "baik kak", "oke kak", "aman kak",
	} {
		if strings.HasPrefix(low, cue) && len([]rune(trimmed)) <= 45 {
			return true
		}
	}
	return len([]rune(trimmed)) <= 35 && isPriorOutboundNonQuestionStatement(trimmed)
}

func resolveClosingAckReply(inbound, prevOut, defaultAck string) (reply string, shouldSend bool, intent string) {
	if isPriorOutboundClosingAck(prevOut) {
		if strings.TrimSpace(prevOut) == "🙏" || isPureEmojiOrPunct(prevOut) || isPureEmojiOrPunct(inbound) {
			return "", false, "closing_chat_ended"
		}
		return "🙏", true, "closing_chat_emoji"
	}
	lowIn := strings.ToLower(inbound)
	isThanks := strings.Contains(lowIn, "makasih") || strings.Contains(lowIn, "terima kasih") || strings.Contains(lowIn, "terimakasih") || strings.Contains(lowIn, "thanks")
	if !isThanks && strings.Contains(strings.ToLower(prevOut), "revisi") {
		return "Siap Kak, kami revisi ya 🙏", true, "tiny_ack_fastpath"
	}
	return defaultAck, true, "tiny_ack_fastpath"
}

// buildClientOrderStatusContext builds compact, live status lines attached to (brandID, custID)
// plus an instant human-friendly reply for pure status questions (0 LLM tokens, <1s latency).
func (s *Server) buildClientOrderStatusContext(ctx context.Context, brandID, custID uuid.UUID) ([]string, string) {
	return s.buildClientOrderStatusContextFiltered(ctx, brandID, custID, true, false)
}

func (s *Server) buildClientOrderStatusContextFiltered(ctx context.Context, brandID, custID uuid.UUID, includeClosedAll, suppressClosed bool) ([]string, string) {
	if s.pool == nil || brandID == uuid.Nil || custID == uuid.Nil {
		return nil, ""
	}
	rows, err := s.pool.Query(ctx, `
		SELECT o.order_code, COALESCE(o.client_order_number, 0), o.title, o.status, o.payment_status, COALESCE(o.agent_stage, ''),
		       (o.approved_submission_id IS NOT NULL) AS file_ready,
		       o.paid_amount, o.remaining_amount, o.net_amount,
		       COALESCE(a.status, ''),
		       COALESCE(sub.version, 0),
		       (SELECT MAX(d.sent_at) FROM deliveries d WHERE d.order_id = o.id AND d.status IN ('sent_gateway','delivered')),
		       o.updated_at
		FROM orders o
		LEFT JOIN assignments a ON a.order_id = o.id
		LEFT JOIN submissions sub ON sub.id = o.approved_submission_id
		WHERE o.brand_id = $1 AND o.customer_id = $2 AND o.status <> 'cancelled'
		ORDER BY o.updated_at DESC
		LIMIT 5
	`, brandID, custID)
	if err != nil {
		return nil, ""
	}
	defer rows.Close()

	snaps := make([]string, 0, 5)
	var firstReply string
	for rows.Next() {
		var code, title, status, payStat, agentStage, assignStatus string
		var clientNum int
		var fileReady bool
		var paidAmt, remAmt, netAmt int64
		var subVer int
		var lastDelivAt *time.Time
		var updatedAt time.Time
		if rows.Scan(&code, &clientNum, &title, &status, &payStat, &agentStage, &fileReady, &paidAmt, &remAmt, &netAmt, &assignStatus, &subVer, &lastDelivAt, &updatedAt) != nil {
			continue
		}
		clientLabel := formatClientOrderLabel(clientNum, title, "")
		if clientLabel == "" {
			clientLabel = title
		}
		// Never volunteer old closed orders when client is asking to start a new order (prevents awkward CJR callbacks).
		if status == "closed" && assignStatus != "revision_requested" {
			if suppressClosed {
				continue
			}
			if !includeClosedAll && time.Since(updatedAt) > 10*time.Minute {
				continue
			}
		}
		var stageLabel, directReply string
		switch {
		case assignStatus == "revision_requested":
			stageLabel = "REVISI SEDANG DIPROSES (menunggu pengiriman file revisi baru)"
			directReply = fmt.Sprintf("Revisi untuk %s sedang kami proses ya, Kak. Begitu file revisinya selesai, langsung kami kirim ke WhatsApp 😊", clientLabel)
		case status == "closed":
			delivTime := ""
			if lastDelivAt != nil {
				delivTime = " (" + formatWIBTimestamp(*lastDelivAt) + ")"
			}
			if subVer >= 2 {
				stageLabel = fmt.Sprintf("SELESAI — FILE REVISI v%d SUDAH TERKIRIM%s", subVer, delivTime)
				directReply = fmt.Sprintf("File revisi v%d untuk %s sudah selesai dan sudah kami kirim ke WhatsApp ya, Kak 😊 Silakan dicek dulu, kalau ada kendala kabari kami.", subVer, clientLabel)
			} else {
				stageLabel = fmt.Sprintf("SELESAI — FILE HASIL SUDAH TERKIRIM%s", delivTime)
				directReply = fmt.Sprintf("%s sudah selesai dan file hasilnya sudah dikirim ya, Kak 😊 Ada revisi atau kebutuhan lain?", clientLabel)
			}
		case fileReady && remAmt > 0:
			stageLabel = fmt.Sprintf("TUGAS SUDAH SELESAI — FILE HASIL TERKUNCI MENUNGGU PELUNASAN %s", formatRupiahID(remAmt))
			directReply = fmt.Sprintf("Sudah selesai, Kak! 😊 File hasil untuk %s sudah siap dan terkunci sampai pelunasan sisa sebesar %s. Setelah lunas, file langsung kami kirim ke WhatsApp ya, Kak.", clientLabel, formatRupiahID(remAmt))
		case fileReady && remAmt <= 0:
			stageLabel = "TUGAS SUDAH SELESAI & LUNAS — SIAP/SEDANG DIKIRIM"
			directReply = fmt.Sprintf("Sudah selesai dan lunas, Kak! 😊 File hasil untuk %s sedang kami siapkan untuk dikirim ke WhatsApp ya, Kak.", clientLabel)
		case agentStage == StageMenungguVerifikasiOwner:
			stageLabel = "MENUNGGU VERIFIKASI PEMBAYARAN DP OLEH OWNER"
			directReply = fmt.Sprintf("Pembayaran DP untuk %s masih dicek tim kami ya, Kak. Nanti segera kami kabari begitu terkonfirmasi.", clientLabel)
		case payStat == "dp_paid" || payStat == "paid_full":
			stageLabel = "DALAM PENGERJAAN"
			directReply = fmt.Sprintf("%s sedang dalam tahap pengerjaan ya, Kak. Begitu selesai langsung kami kabari 😊", clientLabel)
		case status == "awaiting_initial_payment":
			stageLabel = fmt.Sprintf("MENUNGGU PEMBAYARAN AWAL/DP (%s)", formatRupiahID(remAmt))
			directReply = fmt.Sprintf("%s masih menunggu pembayaran DP/awal ya, Kak. Kalau sudah bayar, kabari kami saja.", clientLabel)
		default:
			stageLabel = "DRAFT / KONSULTASI AWAL"
		}
		snaps = append(snaps, fmt.Sprintf("%s | %s | STATUS: %s | total=%s terbayar=%s sisa=%s",
			clientLabel, title, stageLabel, formatRupiahID(netAmt), formatRupiahID(paidAmt), formatRupiahID(remAmt)))
		if firstReply == "" && directReply != "" {
			firstReply = directReply
		}
	}
	return snaps, firstReply
}
