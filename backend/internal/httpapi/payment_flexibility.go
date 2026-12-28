package httpapi

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// clientPaymentOverride describes a client's request to pay full upfront or a custom DP nominal.
type clientPaymentOverride struct {
	Kind             string // "" | "full" | "custom_dp" | "dp_too_low"
	RequestedAmount  int64
	RequestedPercent int
	RawMatch         string
}

var (
	payOverrideFullRe = regexp.MustCompile(`(?i)\b(?:langsung\s+lunas|bayar\s+lunas|lunas\s+(?:aja|saja|langsung|sekalian|di\s*awal)|mau\s+lunas|pengen\s+lunas|tf\s+lunas|transfer\s+lunas|bayar\s+(?:semua|penuh|full|100\s*%)|langsung\s+(?:full|bayar\s+semua|bayar\s+penuh|bayar\s+100\s*%)|full\s+(?:aja|saja|payment)|sekalian\s+lunas|lunasin\s+(?:aja|saja|langsung|sekalian)|lunas\s+100\s*%)\b`)
	payHypotheticalRe = regexp.MustCompile(`(?i)\b(?:apakah\s+(?:harus|wajib)|harus\s+(?:langsung\s+)?lunas|wajib\s+(?:langsung\s+)?lunas|harus\s+dp|wajib\s+dp|kudu\s+lunas|mesti\s+lunas)\b`)
	payDPContextRe    = regexp.MustCompile(`(?i)\b(?:dp|uang\s+muka|bayar|tf|transfer|kirim\s+qris|setengah|separuh|1/2)\b`)
	payDPPercentRe    = regexp.MustCompile(`(?i)\b(?:dp(?:-nya|nya)?|bayar|tf|transfer)\b[^.\n]{0,30}?(\d{1,3})\s*(?:%|persen\b)`)
	payDPHalfRe       = regexp.MustCompile(`(?i)\b(?:(?:dp|bayar|tf|transfer)\b[^.\n]{0,25}?(?:setengah(?:nya)?|separuh(?:nya)?|1/2)|(?:setengah(?:nya)?|separuh(?:nya)?)\s+(?:aja|saja|dulu|langsung))\b`)
	payDPMoneyAfterRe = regexp.MustCompile(`(?i)\b(?:dp(?:-nya|nya)?|bayar|tf|transfer|awal|dulu)\b[^.\n]{0,45}?(` + moneyTokenPattern + `)`)
	payDPMoneyFullRe  = regexp.MustCompile(`(?i)` + moneyTokenPattern)
	payPastTenseRe    = regexp.MustCompile(`(?i)\b(?:sudah|udah|sdh|baru|telah|barusan)\s+(?:di\s*)?(?:bayar|tf|transfer|lunas|kirim|masuk)\b`)
)

func roundPaymentToThousand(v int64) int64 {
	if v <= 0 {
		return 0
	}
	return ((v + 500) / 1000) * 1000
}

// parseClientPaymentOverride inspects a client message during DP approval or payment wait
// to detect requests for full upfront payment ("lunas aja") or a custom DP ("DP setengahnya 40k", "DP 50%").
// Never triggers on past-tense payment reports ("sudah bayar lunas") or hypothetical policy questions ("apakah harus lunas?").
func parseClientPaymentOverride(msg string, netAmount, minDPAmount int64) clientPaymentOverride {
	var out clientPaymentOverride
	if netAmount <= 0 {
		return out
	}
	trimmed := strings.TrimSpace(msg)
	if trimmed == "" {
		return out
	}
	// Never confuse past-tense payment reports with a request to change invoice nominal.
	if isPaymentReportMessage(trimmed, false) || payPastTenseRe.MatchString(trimmed) {
		return out
	}
	// Ignore pure policy questions asking whether full payment / DP is mandatory.
	if payHypotheticalRe.MatchString(trimmed) && strings.Contains(trimmed, "?") {
		return out
	}

	// Check 1: Explicit full upfront payment intent.
	if m := payOverrideFullRe.FindString(trimmed); m != "" {
		// Guard against negative phrasing like "gak langsung lunas" / "belum bisa lunas"
		low := strings.ToLower(trimmed)
		if strings.Contains(low, "gak langsung lunas") || strings.Contains(low, "ga langsung lunas") ||
			strings.Contains(low, "nggak langsung lunas") || strings.Contains(low, "tidak langsung lunas") ||
			strings.Contains(low, "belum bisa lunas") || strings.Contains(low, "belum lunas") ||
			strings.Contains(low, "jangan lunas") {
			return out
		}
		return clientPaymentOverride{
			Kind:             "full",
			RequestedAmount:  netAmount,
			RequestedPercent: 100,
			RawMatch:         strings.TrimSpace(m),
		}
	}

	// Check 2: Custom DP nominal, percentage, or half-fraction (must have DP/payment intent context).
	if !payDPContextRe.MatchString(trimmed) {
		return out
	}

	// Priority A: Explicit money token in DP/payment context (explicit nominal wins over "setengahnya").
	var reqAmt int64
	var rawMatch string
	if m := payDPMoneyAfterRe.FindStringSubmatch(trimmed); len(m) == 2 {
		val := parseIndonesianMoneyToken(m[1])
		if val >= 1000 {
			reqAmt = val
			rawMatch = strings.TrimSpace(m[0])
		}
	}
	if reqAmt == 0 && strings.Contains(strings.ToLower(trimmed), "dp") {
		for _, tok := range payDPMoneyFullRe.FindAllString(trimmed, 4) {
			val := parseIndonesianMoneyToken(tok)
			if val >= 1000 {
				reqAmt = val
				rawMatch = strings.TrimSpace(tok)
				break
			}
		}
	}

	// Priority B: Explicit percentage (e.g. "DP 50%", "bayar 60 persen").
	if reqAmt == 0 {
		if m := payDPPercentRe.FindStringSubmatch(trimmed); len(m) == 2 {
			if pct, err := strconv.Atoi(m[1]); err == nil && pct > 0 && pct <= 100 {
				if pct == 100 {
					return clientPaymentOverride{
						Kind:             "full",
						RequestedAmount:  netAmount,
						RequestedPercent: 100,
						RawMatch:         strings.TrimSpace(m[0]),
					}
				}
				reqAmt = roundPaymentToThousand(netAmount * int64(pct) / 100)
				if reqAmt > netAmount {
					reqAmt = netAmount
				}
				rawMatch = strings.TrimSpace(m[0])
			}
		}
	}

	// Priority C: Half/fraction words ("DP setengahnya", "DP separuh", "DP 1/2", "setengahnya aja").
	if reqAmt == 0 {
		if m := payDPHalfRe.FindString(trimmed); m != "" {
			reqAmt = roundPaymentToThousand(netAmount / 2)
			if reqAmt > netAmount {
				reqAmt = netAmount
			}
			rawMatch = strings.TrimSpace(m)
		}
	}

	if reqAmt <= 0 {
		return out
	}

	// Reject custom requests below minimum offered DP.
	if minDPAmount > 0 && reqAmt < minDPAmount {
		return clientPaymentOverride{
			Kind:            "dp_too_low",
			RequestedAmount: reqAmt,
			RawMatch:        rawMatch,
		}
	}

	// Treat nominal >= netAmount as full upfront payment.
	if reqAmt >= netAmount {
		return clientPaymentOverride{
			Kind:             "full",
			RequestedAmount:  netAmount,
			RequestedPercent: 100,
			RawMatch:         rawMatch,
		}
	}

	pct := int(math.Round(float64(reqAmt) * 100.0 / float64(netAmount)))
	if pct < 1 {
		pct = 1
	} else if pct > 99 {
		pct = 99
	}
	return clientPaymentOverride{
		Kind:             "custom_dp",
		RequestedAmount:  reqAmt,
		RequestedPercent: pct,
		RawMatch:         rawMatch,
	}
}
