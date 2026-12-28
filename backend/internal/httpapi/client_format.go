package httpapi

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	clientLeakParenCodeRe = regexp.MustCompile(`\s*\((?:ORD|GROUP|GRP|INV)-[A-Za-z0-9\-_]+\)`)
	clientLeakBareCodeRe  = regexp.MustCompile(`\b(?:ORD|GROUP|GRP|INV)-[A-Za-z0-9\-_]{3,}\b`)
	clientLeakUUIDRe      = regexp.MustCompile(`\b[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\b`)
	clientLeakTempRefRe   = regexp.MustCompile(`(?i)\[?\s*temporary_ref\s*[:=]\s*[A-Za-z0-9_\-]+\s*\]?`)
	clientLeakRawErrRe    = regexp.MustCompile(`(?i)(?:SQLSTATE\s+[0-9A-Z]{5}|\bpgx:|\bpq:|\bERROR:\s+[a-z_]+|\bconstraint\s+"[^"]+")`)
	clientLeakTechKeyRe   = regexp.MustCompile(`\b(?:client_order_number|group_position|source_message_ref|batch_key|pending_actions|group_id|order_id|invoice_id|customer_id|conversation_id)\b`)
	clientMultiDashRe     = regexp.MustCompile(`\s{2,}[—–-]\s*$`)
)

// formatClientOrderNumber formats permanent client order numbers using at least two digits
// (Orderan 01 .. Orderan 99, then Orderan 100, Orderan 101, ...).
func formatClientOrderNumber(num int) string {
	if num <= 0 {
		return ""
	}
	if num < 100 {
		return fmt.Sprintf("Orderan %02d", num)
	}
	return fmt.Sprintf("Orderan %d", num)
}

// formatClientOrderLabel builds a human-friendly client label like "Orderan 01 — Makalah Manajemen".
func formatClientOrderLabel(num int, serviceName, topic string) string {
	svc := strings.TrimSpace(serviceName)
	top := strings.TrimSpace(topic)
	desc := svc
	if top != "" {
		lowSvc := strings.ToLower(svc)
		lowTop := strings.ToLower(top)
		switch {
		case svc == "":
			desc = top
		case strings.HasPrefix(lowTop, lowSvc):
			desc = top
		case strings.Contains(lowSvc, lowTop):
			desc = svc
		default:
			desc = svc + " " + top
		}
	}
	numLabel := formatClientOrderNumber(num)
	if numLabel == "" {
		return desc
	}
	if desc == "" {
		return numLabel
	}
	return fmt.Sprintf("%s — %s", numLabel, desc)
}

// allocateClientOrderNumberTx atomically increments and returns the next permanent order number
// strictly scoped to (brand_id, customer_id). Never reuses cancelled/closed order numbers.
func allocateClientOrderNumberTx(ctx context.Context, tx pgx.Tx, brandID, customerID uuid.UUID) (int, error) {
	if brandID == uuid.Nil || customerID == uuid.Nil {
		return 0, fmt.Errorf("brand_id and customer_id required for client order numbering")
	}
	var next int
	err := tx.QueryRow(ctx, `
		INSERT INTO customer_order_counters (brand_id, customer_id, last_number, updated_at)
		VALUES ($1, $2, 1, NOW())
		ON CONFLICT (brand_id, customer_id)
		DO UPDATE SET last_number = customer_order_counters.last_number + 1, updated_at = NOW()
		RETURNING last_number
	`, brandID, customerID).Scan(&next)
	return next, err
}

// allocateClientOrderNumberPool atomically increments and returns the next permanent order number using pool.
func allocateClientOrderNumberPool(ctx context.Context, pool *pgxpool.Pool, brandID, customerID uuid.UUID) (int, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	n, err := allocateClientOrderNumberTx(ctx, tx, brandID, customerID)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return n, nil
}

// formatClientSafeReply is the single canonical sanitizer applied to every outbound WhatsApp message
// to guarantee zero leaks of internal IDs, technical field names, owner phone, profile names, or raw errors.
func formatClientSafeReply(ctx context.Context, s *Server, reply, custName string) string {
	out := strings.TrimSpace(reply)
	if out == "" {
		return ""
	}
	if clientLeakRawErrRe.MatchString(out) {
		return "Maaf, Kak, saat ini terjadi kendala teknis sementara. Pesan Kakak tetap aman — silakan coba sebentar lagi atau tunggu balasan tim kami ya 🙏"
	}
	out = clientLeakParenCodeRe.ReplaceAllString(out, "")
	out = clientLeakBareCodeRe.ReplaceAllString(out, "")
	out = clientLeakUUIDRe.ReplaceAllString(out, "")
	out = clientLeakTempRefRe.ReplaceAllString(out, "")
	out = clientLeakTechKeyRe.ReplaceAllString(out, "")
	out = clientMultiDashRe.ReplaceAllString(out, "")
	out = strings.ReplaceAll(out, " ()", "")
	out = strings.ReplaceAll(out, "()", "")
	if s != nil {
		out = sanitizeReplyNoOwnerNumber(ctx, s, out)
	}
	out = sanitizeNoProfileName(out, custName)
	out = formatListSpacing(out)
	return strings.TrimSpace(out)
}
