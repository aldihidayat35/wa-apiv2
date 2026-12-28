package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

const moneyTokenPattern = `(?:rp\.?\s*)?\d{1,3}(?:[.,]\d{3})+|\d+(?:[.,]\d+)?\s*(?:jt|juta|k|rb|ribu)\b|(?:rp\.?\s*)\d+(?:[.,]\d+)?`

var (
	customTotalPriceRe = regexp.MustCompile(`(?i)\b(?:biaya(?:nya)?|harga(?:nya)?|total(?:nya)?|tarif(?:nya)?)\s*(?:nya|sebesar|adalah|jadi|sekitar|:)?\s*(` + moneyTokenPattern + `)`)
	customDPNominalRe  = regexp.MustCompile(`(?i)\bdp(?:-nya|nya)?\s*(?:nya|sebesar|minimal|min|dulu|awal|sekitar|:)?\s*(` + moneyTokenPattern + `)`)
	customDPPercentRe  = regexp.MustCompile(`(?i)\bdp(?:-nya|nya)?\s*(?:nya|sebesar|minimal|min|dulu|awal|:)?\s*(\d{1,2})\s*%`)
	customFullPayRe    = regexp.MustCompile(`(?i)\b(?:lunas|full(?:\s+payment)?|bayar\s+penuh)\s*(?:nya|sebesar|langsung|dulu|:)?\s*(` + moneyTokenPattern + `)`)
	customMoneyAnyRe   = regexp.MustCompile(`(?i)` + moneyTokenPattern)
	customTitleUASRe   = regexp.MustCompile(`(?i)\b(tugas\s+uas|uas\s+[a-z0-9 ]{2,35}|makalah\s+[a-z0-9 ]{2,30}|proposal\s+[a-z0-9 ]{2,30}|artikel\s+[a-z0-9 ]{2,30}|skripsi\s+[a-z0-9 ]{2,30}|review\s+jurnal|cjr|cbr|presentasi|ppt)\b`)
	customTitleStopRe  = regexp.MustCompile(`(?i)\b(?:biaya|harga|total|tarif|dp|rp|yang|dan|dengan|sudah|belum|untuk|pada|atau|dari|karena|bisa|mau|kak|ya)\b.*$`)
)

// parseIndonesianMoneyToken converts Indonesian money shorthand ("100k", "10rb", "1,5jt", "Rp100.000", "100.000")
// into integer Rupiah. Returns 0 if invalid.
func parseIndonesianMoneyToken(raw string) int64 {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, "rp.")
	s = strings.TrimPrefix(s, "rp")
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}

	mult := int64(1)
	switch {
	case strings.HasSuffix(s, "juta"):
		mult = 1_000_000
		s = strings.TrimSpace(strings.TrimSuffix(s, "juta"))
	case strings.HasSuffix(s, "jt"):
		mult = 1_000_000
		s = strings.TrimSpace(strings.TrimSuffix(s, "jt"))
	case strings.HasSuffix(s, "ribu"):
		mult = 1_000
		s = strings.TrimSpace(strings.TrimSuffix(s, "ribu"))
	case strings.HasSuffix(s, "rb"):
		mult = 1_000
		s = strings.TrimSpace(strings.TrimSuffix(s, "rb"))
	case strings.HasSuffix(s, "k"):
		mult = 1_000
		s = strings.TrimSpace(strings.TrimSuffix(s, "k"))
	}

	if mult > 1 {
		s = strings.ReplaceAll(s, ",", ".")
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || f <= 0 {
			return 0
		}
		return int64(math.Round(f * float64(mult)))
	}

	// Plain Rupiah token: remove thousand separators ('.' or ',')
	digits := strings.ReplaceAll(strings.ReplaceAll(s, ".", ""), ",", "")
	if digits == "" {
		return 0
	}
	val, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || val <= 0 {
		return 0
	}
	return val
}

// parseCustomPriceAndDP extracts total price and DP nominal from one or more Indonesian text snippets
// (e.g. Owner reply guidance, polished AI quote, or recent outbound message).
func parseCustomPriceAndDP(texts ...string) (totalAmt int64, dpAmt int64, ok bool) {
	var pct int64
	for _, txt := range texts {
		t := strings.TrimSpace(txt)
		if t == "" {
			continue
		}
		if totalAmt == 0 {
			if m := customTotalPriceRe.FindStringSubmatch(t); len(m) == 2 {
				totalAmt = parseIndonesianMoneyToken(m[1])
			}
		}
		if dpAmt == 0 {
			if m := customDPNominalRe.FindStringSubmatch(t); len(m) == 2 {
				dpAmt = parseIndonesianMoneyToken(m[1])
			}
		}
		if pct == 0 {
			if m := customDPPercentRe.FindStringSubmatch(t); len(m) == 2 {
				if p, err := strconv.ParseInt(m[1], 10, 64); err == nil && p > 0 && p <= 100 {
					pct = p
				}
			}
		}
		if totalAmt == 0 && dpAmt == 0 {
			if m := customFullPayRe.FindStringSubmatch(t); len(m) == 2 {
				amt := parseIndonesianMoneyToken(m[1])
				if amt >= 1000 {
					totalAmt = amt
					dpAmt = amt
				}
			}
		}
	}

	// Compute DP from percentage if explicit DP nominal wasn't provided.
	if dpAmt == 0 && totalAmt >= 1000 && pct > 0 {
		dpAmt = int64(math.Round(float64(totalAmt) * float64(pct) / 100.0))
	}

	// Guard: only treat as valid pricing when DP is clearly present and >= Rp1.000.
	if dpAmt < 1000 {
		return 0, 0, false
	}
	if totalAmt < dpAmt {
		totalAmt = dpAmt
	}
	return totalAmt, dpAmt, true
}

// parseOwnerFlexiblePricing parses Owner's reply for a flexible-price service:
// - If Owner specifies both total & DP (e.g. "150k dp 50k" or "harga 150k dp 50k"), uses Owner's exact numbers (autoDP=false).
// - If Owner specifies "150k lunas" / "lunas 150k", uses full upfront payment (autoDP=false).
// - If Owner specifies ONLY a total price (e.g. "150k" or "Rp200.000"), auto-calculates a rounded 20–30% DP (autoDP=true).
func parseOwnerFlexiblePricing(ownerGuidance, polished string, paySettings json.RawMessage) (totalAmt int64, dpAmt int64, autoDP bool, ok bool) {
	raw := strings.TrimSpace(ownerGuidance)
	lowRaw := strings.ToLower(raw)

	// Extract explicit labeled total/dp from ownerGuidance or polished first.
	if raw != "" {
		if m := customTotalPriceRe.FindStringSubmatch(raw); len(m) == 2 {
			totalAmt = parseIndonesianMoneyToken(m[1])
		}
		if m := customDPNominalRe.FindStringSubmatch(raw); len(m) == 2 {
			dpAmt = parseIndonesianMoneyToken(m[1])
		}
		// Shorthand "150k dp 50k" (unlabeled leading total before "dp"): take first money token if it differs from dpAmt.
		if totalAmt == 0 {
			for _, tok := range customMoneyAnyRe.FindAllString(raw, 4) {
				val := parseIndonesianMoneyToken(tok)
				if val >= 1000 && val != dpAmt {
					totalAmt = val
					break
				}
			}
		}
		// Shorthand "150k lunas" / "lunas 150k"
		if dpAmt == 0 && (strings.Contains(lowRaw, "lunas") || strings.Contains(lowRaw, "full")) && totalAmt >= 1000 {
			return totalAmt, totalAmt, false, true
		}
		// Explicit DP percent in ownerGuidance (e.g. "150k dp 30%")
		if dpAmt == 0 && totalAmt >= 1000 {
			if m := customDPPercentRe.FindStringSubmatch(raw); len(m) == 2 {
				if p, err := strconv.ParseInt(m[1], 10, 64); err == nil && p > 0 && p <= 100 {
					dpAmt = int64(math.Round(float64(totalAmt) * float64(p) / 100.0))
					if dpAmt >= 1000 {
						return totalAmt, dpAmt, false, true
					}
				}
			}
		}
		if totalAmt >= 1000 && dpAmt >= 1000 {
			if totalAmt < dpAmt {
				totalAmt = dpAmt
			}
			return totalAmt, dpAmt, false, true
		}
	}

	// Fallback to existing labeled parser across both ownerGuidance and polished.
	if tot, dp, exactOK := parseCustomPriceAndDP(ownerGuidance, polished); exactOK && dp >= 1000 {
		if totalAmt > tot {
			tot = totalAmt
		}
		return tot, dp, false, true
	}

	// Total only (no DP mentioned) -> auto-calculate rounded 20–30% DP.
	if totalAmt < 1000 {
		return 0, 0, false, false
	}
	dp, _, needsDecision, _ := selectDPAmountInRange(totalAmt, paySettings)
	if needsDecision || dp <= 0 {
		dp = int64(math.Round(float64(totalAmt)*0.25/5000.0)) * 5000
		if dp < 1000 {
			dp = int64(math.Round(float64(totalAmt)*0.25/1000.0)) * 1000
		}
		if dp <= 0 || dp > totalAmt {
			dp = totalAmt
		}
	}
	return totalAmt, dp, true, true
}

// isOutboundDPOfferMessage verifies an outbound message is an ACTUAL price/DP offer
// (never a QRIS image caption, payment-check notice, payment confirmation, or completion status).
func isOutboundDPOfferMessage(body string) bool {
	low := strings.ToLower(strings.TrimSpace(body))
	if low == "" {
		return false
	}
	for _, reject := range []string{
		"ini qris",
		"pembayaran dp",
		"kami cek dulu pembayarannya",
		"sudah berhasil",
		"kami proses",
		"sudah selesai",
		"sudah lunas",
		"terkonfirmasi",
	} {
		if strings.Contains(low, reject) {
			return false
		}
	}
	hasQuoteCue := false
	for _, cue := range []string{"biaya", "harga", "total", "tarif", "dp", "lunas"} {
		if strings.Contains(low, cue) {
			hasQuoteCue = true
			break
		}
	}
	if !hasQuoteCue {
		return false
	}
	_, dpAmt, ok := parseCustomPriceAndDP(body)
	return ok && dpAmt >= 1000
}

func deriveCustomOrderTitle(texts ...string) string {
	for _, txt := range texts {
		t := strings.TrimSpace(txt)
		if t == "" {
			continue
		}
		if m := customTitleUASRe.FindStringSubmatch(t); len(m) == 2 {
			cand := strings.TrimSpace(customTitleStopRe.ReplaceAllString(strings.TrimSpace(m[1]), ""))
			cand = strings.Trim(cand, " -:,.!?")
			if len([]rune(cand)) >= 3 {
				rs := []rune(cand)
				if len(rs) > 60 {
					cand = strings.TrimSpace(string(rs[:60]))
				}
				return strings.ToUpper(cand[:1]) + cand[1:]
			}
		}
	}
	return "Tugas Custom"
}

// upsertCustomOrderForDPOffer creates or updates a custom Stage 1 order in MENUNGGU_SETUJU_DP
// with explicit Owner-approved total/DP pricing, links recent unlinked chat attachments,
// and ensures subsequent client approval triggers real Dynamic QRIS generation immediately.
func (s *Server) upsertCustomOrderForDPOffer(
	ctx context.Context,
	brandID, convID, custID uuid.UUID,
	title string,
	totalAmt, dpAmt int64,
	summaryHint string,
) (orderID uuid.UUID, orderCode string, clientOrderNum int, err error) {
	if s.pool == nil || brandID == uuid.Nil || convID == uuid.Nil || custID == uuid.Nil {
		return uuid.Nil, "", 0, fmt.Errorf("identitas order custom tidak lengkap")
	}
	if dpAmt < 1000 {
		return uuid.Nil, "", 0, fmt.Errorf("nominal DP custom tidak valid (%d)", dpAmt)
	}
	if totalAmt < dpAmt {
		totalAmt = dpAmt
	}
	cleanTitle := strings.TrimSpace(title)
	if cleanTitle == "" {
		cleanTitle = "Tugas Custom"
	}
	cleanSum := strings.TrimSpace(summaryHint)
	if len([]rune(cleanSum)) > 500 {
		cleanSum = strings.TrimSpace(string([]rune(cleanSum)[:500]))
	}
	dpPct := int(math.Round(float64(dpAmt) * 100.0 / float64(totalAmt)))
	if dpPct < 1 {
		dpPct = 1
	} else if dpPct > 100 {
		dpPct = 100
	}

	now := time.Now().UTC()
	var existingID uuid.UUID
	var existingCode string
	var existingNum int
	qerr := s.pool.QueryRow(ctx, `
		SELECT id, order_code, COALESCE(client_order_number, 0)
		FROM orders
		WHERE brand_id = $1 AND conversation_id = $2
		  AND status IN ('draft', 'awaiting_initial_payment')
		  AND agent_stage IS NOT NULL AND agent_stage <> $3
		ORDER BY updated_at DESC
		LIMIT 1
	`, brandID, convID, StageDiproses).Scan(&existingID, &existingCode, &existingNum)

	if qerr == nil && existingID != uuid.Nil {
		_, err = s.pool.Exec(ctx, `
			UPDATE orders
			SET total_amount = $2,
			    net_amount = $2,
			    remaining_amount = $2,
			    dp_percent = $3,
			    dp_amount = $4,
			    dp_offered_amount = $4,
			    dp_offered_at = $5,
			    dp_qris_sent_at = NULL,
			    agent_stage = $6,
			    last_question_type = 'confirm_dp',
			    summary_text = CASE WHEN $7 <> '' THEN $7 ELSE summary_text END,
			    updated_at = NOW()
			WHERE id = $1
		`, existingID, totalAmt, dpPct, dpAmt, now, StageMenungguSetujuDP, cleanSum)
		if err != nil {
			return uuid.Nil, "", 0, err
		}
		orderID = existingID
		orderCode = existingCode
		clientOrderNum = existingNum
	} else {
		newID := uuid.New()
		var seq int64
		_ = s.pool.QueryRow(ctx, `SELECT COUNT(*) + 1 FROM orders WHERE brand_id = $1`, brandID).Scan(&seq)
		newCode := fmt.Sprintf("ORD-%d-%03d-%s", time.Now().Year(), seq, strings.ToUpper(newID.String()[:3]))
		cNum, _ := allocateClientOrderNumberPool(ctx, s.pool, brandID, custID)
		var cNumPtr *int
		if cNum > 0 {
			cn := cNum
			cNumPtr = &cn
		}
		_, err = s.pool.Exec(ctx, `
			INSERT INTO orders (
				id, brand_id, conversation_id, order_code, client_order_number, customer_id, service_id,
				title, topic, status, payment_status,
				total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount,
				latest_source, agent_stage, last_question_type, summary_text, summary_version,
				dp_offered_amount, dp_offered_at
			) VALUES (
				$1,$2,$3,$4,$5,$6,NULL,
				$7,$7,'draft','unpaid',
				$8,0,$8,$9,$10,0,$8,
				'whatsapp',$11,'confirm_dp',$12,1,
				$10,$13
			)
		`, newID, brandID, convID, newCode, cNumPtr, custID, cleanTitle, totalAmt, dpPct, dpAmt, StageMenungguSetujuDP, cleanSum, now)
		if err != nil {
			return uuid.Nil, "", 0, err
		}
		orderID = newID
		orderCode = newCode
		clientOrderNum = cNum
	}

	_, _ = s.pool.Exec(ctx, `UPDATE conversations SET active_order_id = $2, updated_at = NOW() WHERE id = $1`, convID, orderID)
	_, _ = s.pool.Exec(ctx, `
		UPDATE chat_attachments
		SET linked_order_id = $1, updated_at = NOW()
		WHERE brand_id = $2 AND conversation_id = $3
		  AND linked_order_id IS NULL
		  AND received_at >= NOW() - interval '2 hours'
	`, orderID, brandID, convID)
	if _, liveGW := s.liveGOWA(); liveGW {
		s.triggerOrderSummaryIfEmptyAsync(orderID)
	}
	return orderID, orderCode, clientOrderNum, nil
}
