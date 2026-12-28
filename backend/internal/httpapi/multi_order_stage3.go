package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/projekgowa/app/internal/ai"
)

type stage3OrderSnapshot struct {
	ID                  uuid.UUID
	BrandID             uuid.UUID
	CustomerID          uuid.UUID
	ConversationID      *uuid.UUID
	OrderCode           string
	ClientOrderNumber   int
	GroupID             *uuid.UUID
	GroupCode           string
	GroupPosition       int
	ServiceID           *uuid.UUID
	ServiceName         string
	Title               string
	Topic               string
	Description         string
	PageCount           *int
	SpecialInstructions string
	DeadlineAt          *time.Time
	Status              string
	PaymentStatus       string
	NetAmount           int64
	PaidAmount          int64
	RemainingAmount     int64
	MissingFields       []string
	Version             int
}

func (o stage3OrderSnapshot) DisplayLabel() string {
	svc := o.ServiceName
	if svc == "" {
		svc = o.Title
	}
	return formatClientOrderLabel(o.ClientOrderNumber, svc, o.Topic)
}

type stage3CatalogService struct {
	ID        uuid.UUID
	Code      string
	Name      string
	Category  string
	BasePrice int64
	Unit      string
	DurDays   int
}

type stage3Result struct {
	Handled        bool
	ReplyText      string
	Intent         string
	CreatedOrders  []stage3OrderSnapshot
	UpdatedOrders  []stage3OrderSnapshot
	ListOrderIDs   []uuid.UUID
	PlanID         uuid.UUID
	ReplyDelivered bool
	TokensIn       int
	TokensOut      int
	AICalls        int
}

var (
	stage3QtyWordMap = map[string]int{
		"satu": 1, "se": 1, "1": 1,
		"dua": 2, "2": 2,
		"tiga": 3, "3": 3,
		"empat": 4, "4": 4,
		"lima": 5, "5": 5,
		"enam": 6, "6": 6,
		"tujuh": 7, "7": 7,
		"delapan": 8, "8": 8,
		"sembilan": 9, "9": 9,
		"sepuluh": 10, "10": 10,
	}
	stage3OrderNumRefRe    = regexp.MustCompile(`(?i)\b(?:orderan|order|pesanan(?:\s+nomor|\s+no\.?)?)\s*0*(\d+)\b`)
	stage3PageSpecRe       = regexp.MustCompile(`(?i)\b(\d+)\s*(?:halaman|hlm|hal)\b`)
	stage3EachPageRe       = regexp.MustCompile(`(?i)(makalah|artikel|jurnal|ppt|presentasi|proposal|cjr|cbr|parafrase)[a-z]*\s+(?:nya\s+)?(?:masing[- ]masing|tiap)?\s*(\d+)(?:\s*(?:halaman|hlm|hal))?`)
	stage3CorrectionQtyRe  = regexp.MustCompile(`(?i)(?:\beh\b|\brallat\b|\bralat\b|\bjadinya\b|\bganti\s+jadi\b|\bbukan\b)[^.\n]{0,20}\b(satu|dua|tiga|empat|lima|\d+)\s*(?:saja|aja)\b`)
	stage3SpecCountRe      = regexp.MustCompile(`(?i)\b\d+\s*(?:halaman|hlm|hal|bab|referensi|ref|jurnal\s+(?:ref|referensi|rujukan)|salinan|copy|rangkap|kata|slide|menit)\b`)
	stage3MultiOrderVerbRe = regexp.MustCompile(`(?i)\b(pesan|order|mau pesan|mau order|bikin|buat|joki|tambah|sekalian pesan|sekalian order)\b`)
	stage3CreateQtyPairRe  = regexp.MustCompile(`(?i)\b(satu|dua|tiga|empat|lima|enam|tujuh|delapan|sembilan|sepuluh|\d+)\s+(makalah|artikel|ppt|presentasi|review jurnal|cjr|review buku|cbr|pembuatan jurnal|jurnal|proposal|parafrase|cek ithenticate|ithenticate|video animasi|animasi|desain grafis)\b`)
	stage3SplitSvcQtyRe    = regexp.MustCompile(`(?i)\b(makalah|artikel|ppt|presentasi|review jurnal|cjr|review buku|cbr|pembuatan jurnal|jurnal|proposal|parafrase|cek ithenticate|ithenticate)\b[^\n]{0,20}\n+\s*(satu|dua|tiga|empat|lima|\d+)\s*(?:ya|aja|saja|dong|kak|buah)?\b`)
	stage3OneTopicPairRe   = regexp.MustCompile(`(?i)\b(?:satu|1|yg\s+pertama|yang\s+pertama|pertama|satu\s+lagi|yg\s+kedua|yang\s+kedua|kedua)\s+(?:nya\s+|tentang\s+|topik\s+)?([a-zA-Z0-9\s]{3,40}?)(?:[.,\n]|$|\bdan\b|\bsatu\b|\bdua\b)`)
	stage3PositionalPageRe = regexp.MustCompile(`(?i)\b(?:yang\s+)?(pertama|kedua|ketiga|keempat|kelima)\s+(?:jadi\s+)?(\d+)\s*(?:halaman|hlm|hal)\b`)
	stage3PriceAskRe       = regexp.MustCompile(`(?i)\b(berapa\s+harga|harganya\s+berapa|totalnya\s+berapa|biayanya\s+berapa|kena\s+berapa|kalau\s+.*berapa)\b`)
	stage3AmbiguousVerRe   = regexp.MustCompile(`(?i)\b(buat|bikin)\s+(dua|2|tiga|3)\s+versi\b`)
	stage3SameTopicSepRe   = regexp.MustCompile(`(?i)(topik\w*\s+sama|sama\s+topik|tugas\w*\s+terpisah|dipisah|terpisah)`)
	stage3CancelVerbRe     = regexp.MustCompile(`(?i)\b(batalkan|batal\s+orderan|batal\s+order|batal\s+pesanan|cancel\s+orderan|cancel\s+order|hapus\s+orderan)\b`)
	stage3EachWordPos      = map[string]int{"pertama": 1, "kedua": 2, "ketiga": 3, "keempat": 4, "kelima": 5}
)

func (s *Server) loadStage3Catalog(ctx context.Context, brandID uuid.UUID) []stage3CatalogService {
	rows, err := s.pool.Query(ctx, `
		SELECT id, code, name, category, base_price, unit, duration_days
		FROM services WHERE brand_id = $1 AND is_active = TRUE
		ORDER BY length(name) DESC, created_at ASC
	`, brandID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := make([]stage3CatalogService, 0)
	for rows.Next() {
		var c stage3CatalogService
		if rows.Scan(&c.ID, &c.Code, &c.Name, &c.Category, &c.BasePrice, &c.Unit, &c.DurDays) == nil {
			out = append(out, c)
		}
	}
	return out
}

func matchStage3CatalogByKeyword(catalog []stage3CatalogService, kw string) (stage3CatalogService, bool) {
	low := strings.ToLower(strings.TrimSpace(kw))
	if low == "" {
		return stage3CatalogService{}, false
	}
	// Exact name match first
	for _, c := range catalog {
		if strings.ToLower(strings.TrimSpace(c.Name)) == low {
			return c, true
		}
	}
	// Canonical code map next (prevents generic legacy names from shadowing canonical TKT-* services)
	codeMap := map[string]string{
		"makalah":              "TKT-MAKALAH",
		"artikel":              "TKT-ARTIKEL",
		"jurnal":               "TKT-JURNAL",
		"pembuatan jurnal":     "TKT-JURNAL",
		"pencarian referensi":  "TKT-REF-S",
		"cari referensi":       "TKT-REF-S",
		"referensi jurnal":     "TKT-REF-S",
		"referensi skripsi":    "TKT-REF-S",
		"ppt":              "TKT-PPT",
		"presentasi":       "TKT-PPT",
		"cjr":              "TKT-CJR",
		"review jurnal":    "TKT-CJR",
		"cbr":              "TKT-CBR",
		"review buku":      "TKT-CBR",
		"parafrase":        "PRF-20",
		"proposal":         "PROP-FULL-1X",
		"animasi":          "VID-ANIM-S",
		"video animasi":    "VID-ANIM-S",
		"desain grafis":    "DES-GRAFIS",
		"ithenticate":      "CEK-ITHENTICATE",
		"cek ithenticate":  "CEK-ITHENTICATE",
		"turnitin":         "CEK-TURNITIN",
	}
	if code, ok := codeMap[low]; ok {
		for _, c := range catalog {
			if strings.EqualFold(c.Code, code) {
				return c, true
			}
		}
		if code == "TKT-JURNAL" {
			for _, c := range catalog {
				if strings.EqualFold(c.Code, "TKT-ARTIKEL") {
					return c, true
				}
			}
		}
	}
	// Fallback substring match
	for _, c := range catalog {
		cn := strings.ToLower(c.Name)
		if strings.Contains(cn, low) || strings.Contains(low, cn) {
			return c, true
		}
	}
	return stage3CatalogService{}, false
}

func (s *Server) loadAuthorizedClientOrders(ctx context.Context, brandID, custID uuid.UUID, includeClosed bool) ([]stage3OrderSnapshot, map[uuid.UUID]stage3OrderSnapshot) {
	byID := make(map[uuid.UUID]stage3OrderSnapshot)
	if s.pool == nil || brandID == uuid.Nil || custID == uuid.Nil {
		return nil, byID
	}
	cond := "o.status <> 'cancelled'"
	if !includeClosed {
		cond = "o.status NOT IN ('cancelled', 'closed')"
	}
	rows, err := s.pool.Query(ctx, `
		SELECT o.id, o.brand_id, o.customer_id, o.conversation_id, o.order_code,
		       COALESCE(o.client_order_number, 0), o.group_id, COALESCE(og.group_code, ''), COALESCE(o.group_position, 1),
		       o.service_id, COALESCE(sv.name, ''), o.title, COALESCE(o.topic, ''), COALESCE(o.description, ''),
		       o.page_count, COALESCE(o.special_instructions, ''), o.deadline_at,
		       o.status, o.payment_status, o.net_amount, o.paid_amount, o.remaining_amount,
		       COALESCE(o.missing_fields, '[]'::jsonb), COALESCE(o.version, 1)
		FROM orders o
		LEFT JOIN services sv ON sv.id = o.service_id
		LEFT JOIN order_groups og ON og.id = o.group_id
		WHERE o.brand_id = $1 AND o.customer_id = $2 AND `+cond+`
		ORDER BY COALESCE(o.client_order_number, 0) ASC, o.created_at ASC
	`, brandID, custID)
	if err != nil {
		return nil, byID
	}
	defer rows.Close()
	out := make([]stage3OrderSnapshot, 0)
	for rows.Next() {
		var o stage3OrderSnapshot
		var rawMiss []byte
		if rows.Scan(
			&o.ID, &o.BrandID, &o.CustomerID, &o.ConversationID, &o.OrderCode,
			&o.ClientOrderNumber, &o.GroupID, &o.GroupCode, &o.GroupPosition,
			&o.ServiceID, &o.ServiceName, &o.Title, &o.Topic, &o.Description,
			&o.PageCount, &o.SpecialInstructions, &o.DeadlineAt,
			&o.Status, &o.PaymentStatus, &o.NetAmount, &o.PaidAmount, &o.RemainingAmount,
			&rawMiss, &o.Version,
		) == nil {
			_ = json.Unmarshal(rawMiss, &o.MissingFields)
			out = append(out, o)
			byID[o.ID] = o
		}
	}
	return out, byID
}

func (s *Server) loadLastDisplayedOrderList(ctx context.Context, brandID, custID, convID uuid.UUID, quotedGWIDs []string) []uuid.UUID {
	for _, qid := range quotedGWIDs {
		qid = strings.TrimSpace(qid)
		if qid == "" {
			continue
		}
		var raw []byte
		if s.pool.QueryRow(ctx, `
			SELECT order_ids FROM conversation_order_lists
			WHERE brand_id = $1 AND customer_id = $2 AND conversation_id = $3 AND gateway_message_id = $4
			ORDER BY created_at DESC LIMIT 1
		`, brandID, custID, convID, qid).Scan(&raw) == nil {
			var ids []uuid.UUID
			if json.Unmarshal(raw, &ids) == nil && len(ids) > 0 {
				return ids
			}
		}
	}
	var raw []byte
	if s.pool.QueryRow(ctx, `
		SELECT order_ids FROM conversation_order_lists
		WHERE brand_id = $1 AND customer_id = $2 AND conversation_id = $3
		ORDER BY created_at DESC LIMIT 1
	`, brandID, custID, convID).Scan(&raw) == nil {
		var ids []uuid.UUID
		if json.Unmarshal(raw, &ids) == nil && len(ids) > 0 {
			return ids
		}
	}
	return nil
}

func (s *Server) recordDisplayedOrderList(ctx context.Context, brandID, convID, custID uuid.UUID, gwMsgID string, orderIDs []uuid.UUID) {
	if s.pool == nil || len(orderIDs) == 0 || convID == uuid.Nil {
		return
	}
	raw, _ := json.Marshal(orderIDs)
	_, _ = s.pool.Exec(ctx, `
		INSERT INTO conversation_order_lists (id, brand_id, conversation_id, customer_id, gateway_message_id, order_ids)
		VALUES ($1,$2,$3,$4,$5,$6)
	`, uuid.New(), brandID, convID, custID, strings.TrimSpace(gwMsgID), raw)
}

func recordOrderChangeHistoryTx(ctx context.Context, tx pgx.Tx, brandID, orderID uuid.UUID, convID *uuid.UUID, actionType, srcRef string, before, after map[string]any, note string) {
	bb, _ := json.Marshal(before)
	ab, _ := json.Marshal(after)
	_, _ = tx.Exec(ctx, `
		INSERT INTO order_change_history (id, brand_id, order_id, conversation_id, action_type, source_message_ref, before_snapshot, after_snapshot, note)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
	`, uuid.New(), brandID, orderID, convID, actionType, srcRef, bb, ab, note)
}

func (s *Server) computeOrderMissingFields(topic string, pageCount *int, deadlineAt *time.Time) []string {
	miss := make([]string, 0, 3)
	if strings.TrimSpace(topic) == "" {
		miss = append(miss, "topik")
	}
	if pageCount == nil || *pageCount <= 0 {
		miss = append(miss, "halaman")
	}
	if deadlineAt == nil {
		miss = append(miss, "deadline")
	}
	return miss
}

func (s *Server) resolveRelativeDateWIB(text string, baseTime time.Time) (time.Time, string, bool) {
	loc := s.cfg.Location
	if loc == nil {
		loc = time.FixedZone("WIB", 7*3600)
	}
	base := baseTime.In(loc)
	low := strings.ToLower(text)
	switch {
	case strings.Contains(low, "lusa"):
		d := time.Date(base.Year(), base.Month(), base.Day(), 23, 59, 0, 0, loc).AddDate(0, 0, 2)
		return d.UTC(), d.Format("2006-01-02"), true
	case strings.Contains(low, "besok"):
		d := time.Date(base.Year(), base.Month(), base.Day(), 23, 59, 0, 0, loc).AddDate(0, 0, 1)
		return d.UTC(), d.Format("2006-01-02"), true
	case strings.Contains(low, "hari ini"):
		d := time.Date(base.Year(), base.Month(), base.Day(), 23, 59, 0, 0, loc)
		return d.UTC(), d.Format("2006-01-02"), true
	}
	if m := regexp.MustCompile(`\b(\d{4}-\d{2}-\d{2})\b`).FindStringSubmatch(low); len(m) == 2 {
		if t, err := time.ParseInLocation("2006-01-02", m[1], loc); err == nil {
			d := time.Date(t.Year(), t.Month(), t.Day(), 23, 59, 0, 0, loc)
			return d.UTC(), m[1], true
		}
	}
	return time.Time{}, "", false
}

func formatDeadlineID(t *time.Time, loc *time.Location) string {
	if t == nil {
		return ""
	}
	if loc == nil {
		loc = time.FixedZone("WIB", 7*3600)
	}
	lt := t.In(loc)
	months := []string{"", "Jan", "Feb", "Mar", "Apr", "Mei", "Jun", "Jul", "Agu", "Sep", "Okt", "Nov", "Des"}
	return fmt.Sprintf("%d %s %d", lt.Day(), months[lt.Month()], lt.Year())
}

func resolveOrderRefByToken(ref string, byID map[uuid.UUID]stage3OrderSnapshot, byClientNum map[int]stage3OrderSnapshot, lastList []uuid.UUID) (stage3OrderSnapshot, bool) {
	r := strings.TrimSpace(ref)
	if r == "" {
		return stage3OrderSnapshot{}, false
	}
	if id, err := uuid.Parse(r); err == nil {
		if o, ok := byID[id]; ok {
			return o, true
		}
		return stage3OrderSnapshot{}, false
	}
	if strings.HasPrefix(strings.ToLower(r), "list:") {
		if idx, err := strconv.Atoi(strings.TrimPrefix(strings.ToLower(r), "list:")); err == nil && idx >= 1 && idx <= len(lastList) {
			if o, ok := byID[lastList[idx-1]]; ok {
				return o, true
			}
		}
		return stage3OrderSnapshot{}, false
	}
	if m := stage3OrderNumRefRe.FindStringSubmatch(r); len(m) == 2 {
		if num, err := strconv.Atoi(m[1]); err == nil {
			if o, ok := byClientNum[num]; ok {
				return o, true
			}
		}
		return stage3OrderSnapshot{}, false
	}
	low := strings.ToLower(r)
	for word, pos := range stage3EachWordPos {
		if strings.Contains(low, word) && pos >= 1 && pos <= len(lastList) {
			if o, ok := byID[lastList[pos-1]]; ok {
				return o, true
			}
		}
	}
	return stage3OrderSnapshot{}, false
}

func (s *Server) buildPlanLocally(
	ctx context.Context,
	brandID, custID, convID uuid.UUID,
	batchText string,
	baseTime time.Time,
	quotedGWIDs []string,
	activeOrders []stage3OrderSnapshot,
	allOrders []stage3OrderSnapshot,
	catalog []stage3CatalogService,
	lastList []uuid.UUID,
) (ai.MultiOrderPlan, bool) {
	plan := ai.MultiOrderPlan{Actions: []ai.MultiOrderAction{}, PendingActions: []ai.PendingActionSpec{}}
	trimmed := strings.TrimSpace(batchText)
	low := strings.ToLower(trimmed)
	if trimmed == "" {
		return plan, false
	}

	byID := make(map[uuid.UUID]stage3OrderSnapshot, len(allOrders))
	byNum := make(map[int]stage3OrderSnapshot, len(allOrders))
	for _, o := range allOrders {
		byID[o.ID] = o
		if o.ClientOrderNumber > 0 {
			byNum[o.ClientOrderNumber] = o
		}
	}

	// 1. Check active pending clarification first (e.g., AI asked "Manajemen atau Ekonomi?" -> client replies "Ekonomi").
	var clarID uuid.UUID
	var clarIntent string
	var clarPropRaw, clarCandsRaw []byte
	if err := s.pool.QueryRow(ctx, `
		SELECT id, action_intent, proposed_fields, candidate_order_ids
		FROM conversation_pending_clarifications
		WHERE brand_id = $1 AND customer_id = $2 AND conversation_id = $3 AND status = 'pending'
		  AND action_intent <> 'attachment_target'
		ORDER BY created_at DESC LIMIT 1
	`, brandID, custID, convID).Scan(&clarID, &clarIntent, &clarPropRaw, &clarCandsRaw); err == nil {
		var proposed ai.OrderFields
		var candIDs []uuid.UUID
		_ = json.Unmarshal(clarPropRaw, &proposed)
		_ = json.Unmarshal(clarCandsRaw, &candIDs)
		matched := make([]stage3OrderSnapshot, 0)
		// Match by Orderan XX number / positional list ref first
		if m := stage3OrderNumRefRe.FindStringSubmatch(low); len(m) == 2 {
			if n, perr := strconv.Atoi(m[1]); perr == nil {
				for _, cid := range candIDs {
					if o, ok := byID[cid]; ok && o.ClientOrderNumber == n {
						matched = append(matched, o)
					}
				}
			}
		}
		if len(matched) == 0 {
			for _, cid := range candIDs {
				o, ok := byID[cid]
				if !ok {
					continue
				}
				tl := strings.ToLower(o.Topic)
				sl := strings.ToLower(o.ServiceName)
				if (tl != "" && (strings.Contains(low, tl) || strings.Contains(tl, strings.Trim(low, ".!?, ")))) ||
					(sl != "" && strings.Contains(low, sl) && len(strings.Fields(low)) <= 3) {
					matched = append(matched, o)
				}
			}
		}
		if len(matched) == 1 {
			plan.Actions = append(plan.Actions, ai.MultiOrderAction{
				Intent:    clarIntent,
				TargetRef: matched[0].ID.String(),
				Fields:    proposed,
				Note:      "resolve_pending:" + clarID.String(),
			})
			return plan, true
		}
		// Ambiguous reply to pending clarification -> ask again without touching DB!
		if len(matched) == 0 && len(candIDs) >= 2 && len([]rune(trimmed)) <= 40 {
			names := make([]string, 0, len(candIDs))
			refs := make([]string, 0, len(candIDs))
			for _, cid := range candIDs {
				if o, ok := byID[cid]; ok {
					names = append(names, o.DisplayLabel())
					refs = append(refs, cid.String())
				}
			}
			plan.RequiresClarification = true
			plan.PendingActions = append(plan.PendingActions, ai.PendingActionSpec{
				Intent:        clarIntent,
				Proposed:      proposed,
				CandidateRefs: refs,
				Question:      fmt.Sprintf("Maaf Kak, biar tidak salah ubah, yang dimaksud yang mana ya: %s?", strings.Join(names, " atau ")),
			})
			plan.ReplyPlan.Question = plan.PendingActions[0].Question
			return plan, true
		}
	}

	// 2. Price-only inquiry ("Kalau dua makalah berapa harganya?") -> 0 drafts!
	if stage3PriceAskRe.MatchString(low) && !strings.Contains(low, "sekalian pesan") && !strings.Contains(low, "sekalian order") {
		if matches := stage3CreateQtyPairRe.FindAllStringSubmatch(stripNegatedServiceMentions(low), -1); len(matches) > 0 {
			total := int64(0)
			parts := make([]string, 0, len(matches))
			for _, m := range matches {
				qty := stage3QtyWordMap[m[1]]
				if qty == 0 {
					qty, _ = strconv.Atoi(m[1])
				}
				if qty <= 0 {
					continue
				}
				if svc, ok := matchStage3CatalogByKeyword(catalog, m[2]); ok {
					sub := svc.BasePrice * int64(qty)
					total += sub
					parts = append(parts, fmt.Sprintf("%d %s (%s)", qty, svc.Name, formatRupiahID(sub)))
				}
			}
			if total > 0 {
				plan.Actions = append(plan.Actions, ai.MultiOrderAction{Intent: "GENERAL_QUESTION"})
				plan.ReplyPlan.DirectMsg = fmt.Sprintf("Untuk %s, estimasi totalnya %s ya, Kak 😊 Kalau mau langsung kami buatkan ordernya, kabari saja.", strings.Join(parts, " + "), formatRupiahID(total))
				return plan, true
			}
		}
	}

	// 3. Ambiguous "Buat dua versi, ya." -> CLARIFICATION_REQUIRED (0 drafts)
	if stage3AmbiguousVerRe.MatchString(low) && !stage3SameTopicSepRe.MatchString(low) {
		plan.RequiresClarification = true
		plan.Actions = append(plan.Actions, ai.MultiOrderAction{Intent: "CLARIFICATION_REQUIRED"})
		plan.ReplyPlan.Question = "Biar tidak salah catat, dua versi itu maksudnya dua pekerjaan terpisah atau dua versi dari satu pekerjaan yang sama, Kak?"
		return plan, true
	}

	// 4. Explicit cancellation ("Batalkan Orderan 02" / "Cancel pesanan nomor 2")
	if stage3CancelVerbRe.MatchString(low) {
		if m := stage3OrderNumRefRe.FindStringSubmatch(low); len(m) == 2 {
			if n, err := strconv.Atoi(m[1]); err == nil {
				if o, ok := byNum[n]; ok {
					plan.Actions = append(plan.Actions, ai.MultiOrderAction{
						Intent:    "CANCEL_ORDER",
						TargetRef: o.ID.String(),
					})
					return plan, true
				}
			}
		}
	}

	// 5. Incremental detail completion on existing open drafts (no CREATE keyword!)
	openDrafts := make([]stage3OrderSnapshot, 0)
	for _, o := range activeOrders {
		if o.Status == "draft" {
			openDrafts = append(openDrafts, o)
		}
	}
	hasCreateVerb := stage3MultiOrderVerbRe.MatchString(low)
	// Strip specification numbers so "15 halaman, 3 bab, 10 referensi, cetak 2 salinan" never counts as multiple orders.
	cleanForQty := stage3SpecCountRe.ReplaceAllString(stripNegatedServiceMentions(low), " ")
	createMatches := stage3CreateQtyPairRe.FindAllStringSubmatch(cleanForQty, -1)
	if len(createMatches) == 0 && hasCreateVerb {
		for _, sm := range stage3SplitSvcQtyRe.FindAllStringSubmatch(cleanForQty, -1) {
			// Normalize into [full, qty, service] shape to share the exact creation path!
			createMatches = append(createMatches, []string{sm[0], sm[2], sm[1]})
		}
	}

	// 5a. Check self-correction inside the same batch (e.g. "dua makalah\neh, satu saja").
	correctedQty := 0
	if cm := stage3CorrectionQtyRe.FindStringSubmatch(low); len(cm) == 2 {
		if q := stage3QtyWordMap[cm[1]]; q > 0 {
			correctedQty = q
		} else {
			correctedQty, _ = strconv.Atoi(cm[1])
		}
	}

	// 5b. Multi-intent: update existing order AND create a new one in the same message
	// e.g. "Makalah ekonomi jadi 15 halaman ya, sekalian pesan satu artikel lagi."
	if strings.Contains(low, "sekalian") && len(createMatches) > 0 && len(activeOrders) > 0 {
		// Split update clause before "sekalian"
		idx := strings.Index(low, "sekalian")
		updClause := strings.TrimSpace(trimmed[:idx])
		if pm := stage3PageSpecRe.FindStringSubmatch(updClause); len(pm) == 2 {
			pages, _ := strconv.Atoi(pm[1])
			cands := matchOrdersByClause(updClause, activeOrders, lastList)
			if len(cands) == 1 {
				plan.Actions = append(plan.Actions, ai.MultiOrderAction{
					Intent:    "UPDATE_ORDER",
					TargetRef: cands[0].ID.String(),
					Fields:    ai.OrderFields{Pages: &pages},
				})
			} else if len(cands) > 1 {
				refs := make([]string, 0, len(cands))
				labels := make([]string, 0, len(cands))
				for _, c := range cands {
					refs = append(refs, c.ID.String())
					labels = append(labels, c.DisplayLabel())
				}
				plan.RequiresClarification = true
				plan.PendingActions = append(plan.PendingActions, ai.PendingActionSpec{
					Intent:        "UPDATE_ORDER",
					Proposed:      ai.OrderFields{Pages: &pages},
					CandidateRefs: refs,
					Question:      fmt.Sprintf("Yang jadi %d halaman yang mana, Kak: %s?", pages, strings.Join(labels, " atau ")),
				})
			}
		}
		// Add CREATE_ORDER from after "sekalian"
		afterClause := stage3SpecCountRe.ReplaceAllString(stripNegatedServiceMentions(low[idx:]), " ")
		if am := stage3CreateQtyPairRe.FindAllStringSubmatch(afterClause, -1); len(am) > 0 {
			tmpIdx := 0
			for _, m := range am {
				qty := stage3QtyWordMap[m[1]]
				if qty == 0 {
					qty, _ = strconv.Atoi(m[1])
				}
				if svc, ok := matchStage3CatalogByKeyword(catalog, m[2]); ok {
					for i := 0; i < qty; i++ {
						tmpIdx++
						plan.Actions = append(plan.Actions, ai.MultiOrderAction{
							Intent:       "CREATE_ORDER",
							TemporaryRef: fmt.Sprintf("n%d", tmpIdx),
							Fields:       ai.OrderFields{Service: svc.Name},
						})
					}
				}
			}
		}
		if len(plan.Actions) > 0 {
			return plan, true
		}
	}

	// 5c. Explicit CREATE_ORDER for multi-order requests (qty >= 2 OR multiple services OR explicit single order with rich specs)
	totalCreateCount := 0
	for _, m := range createMatches {
		q := stage3QtyWordMap[m[1]]
		if q == 0 {
			q, _ = strconv.Atoi(m[1])
		}
		totalCreateCount += q
	}
	if len(createMatches) == 1 && correctedQty > 0 {
		totalCreateCount = correctedQty
	}
	hasRichSpecs := stage3SpecCountRe.MatchString(low) && len(createMatches) >= 1 && (hasCreateVerb || strings.Contains(low, "cetak") || strings.Contains(low, "referensi") || strings.Contains(low, "bab"))
	shouldStage3Create := totalCreateCount >= 2 || len(createMatches) >= 2 || (totalCreateCount == 1 && (hasRichSpecs || correctedQty == 1 || stage3SameTopicSepRe.MatchString(low)))
	if shouldStage3Create {
		deadlineUTC, deadlineDate, hasDeadline := s.resolveRelativeDateWIB(trimmed, baseTime)
		_ = deadlineUTC
		var singlePages *int
		var specParts []string
		if pm := stage3PageSpecRe.FindStringSubmatch(low); len(pm) == 2 && totalCreateCount == 1 {
			p, _ := strconv.Atoi(pm[1])
			singlePages = &p
		}
		if totalCreateCount == 1 {
			for _, sm := range stage3SpecCountRe.FindAllString(trimmed, -1) {
				specParts = append(specParts, sm)
			}
		}
		// Extract inline topics if client wrote e.g. "dua makalah topiknya manajemen dan ekonomi" or "satu manajemen, satu ekonomi"
		topicsBySvc := extractInlineTopics(trimmed)
		tmpIdx := 0
		for mi, m := range createMatches {
			qty := stage3QtyWordMap[m[1]]
			if qty == 0 {
				qty, _ = strconv.Atoi(m[1])
			}
			if mi == 0 && len(createMatches) == 1 && correctedQty > 0 {
				qty = correctedQty
			}
			svc, ok := matchStage3CatalogByKeyword(catalog, m[2])
			if !ok {
				continue
			}
			svcKey := strings.ToLower(m[2])
			for i := 0; i < qty; i++ {
				tmpIdx++
				f := ai.OrderFields{Service: svc.Name}
				if i < len(topicsBySvc[svcKey]) {
					f.Topic = topicsBySvc[svcKey][i]
				} else if i < len(topicsBySvc["_generic"]) {
					f.Topic = topicsBySvc["_generic"][i]
				}
				if totalCreateCount == 1 && singlePages != nil {
					f.Pages = singlePages
				}
				if totalCreateCount == 1 && len(specParts) > 0 {
					f.SpecialInstructions = strings.Join(specParts, ", ")
				}
				if hasDeadline {
					f.DeadlineDate = deadlineDate
				}
				plan.Actions = append(plan.Actions, ai.MultiOrderAction{
					Intent:       "CREATE_ORDER",
					TemporaryRef: fmt.Sprintf("a%d", tmpIdx),
					Fields:       f,
				})
			}
		}
		if len(plan.Actions) > 0 {
			return plan, true
		}
	}

	// 6. Positional page updates + shared deadline ("yang pertama 10 halaman, yang kedua 15 halaman, besok semua")
	posMatches := stage3PositionalPageRe.FindAllStringSubmatch(low, -1)
	if len(posMatches) > 0 && len(activeOrders) > 0 {
		refList := lastList
		if len(refList) == 0 {
			for _, o := range activeOrders {
				refList = append(refList, o.ID)
			}
		}
		_, dlDate, hasDL := s.resolveRelativeDateWIB(trimmed, baseTime)
		touched := make(map[uuid.UUID]bool)
		for _, pm := range posMatches {
			pos := stage3EachWordPos[pm[1]]
			pages, _ := strconv.Atoi(pm[2])
			if pos >= 1 && pos <= len(refList) {
				tid := refList[pos-1]
				if _, ok := byID[tid]; ok {
					f := ai.OrderFields{Pages: &pages}
					if hasDL {
						f.DeadlineDate = dlDate
					}
					plan.Actions = append(plan.Actions, ai.MultiOrderAction{
						Intent:    "UPDATE_ORDER",
						TargetRef: tid.String(),
						Fields:    f,
					})
					touched[tid] = true
				}
			}
		}
		if hasDL && (strings.Contains(low, "semua") || strings.Contains(low, "keduanya") || strings.Contains(low, "dua-duanya")) {
			for _, tid := range refList {
				if !touched[tid] {
					if _, ok := byID[tid]; ok {
						plan.Actions = append(plan.Actions, ai.MultiOrderAction{
							Intent:    "UPDATE_ORDER",
							TargetRef: tid.String(),
							Fields:    ai.OrderFields{DeadlineDate: dlDate},
						})
					}
				}
			}
		}
		if len(plan.Actions) > 0 {
			return plan, true
		}
	}

	// 7. Sequential topic completion ("Satu manajemen, satu ekonomi") when open drafts miss topics
	if len(openDrafts) >= 2 && strings.Contains(low, "satu ") && !hasCreateVerb {
		topics := make([]string, 0)
		for _, m := range stage3OneTopicPairRe.FindAllStringSubmatch(trimmed, -1) {
			t := strings.TrimSpace(strings.Trim(m[1], ".,!? "))
			if t != "" {
				topics = append(topics, titleCaseSimple(t))
			}
		}
		needTopic := make([]stage3OrderSnapshot, 0)
		for _, d := range openDrafts {
			if strings.TrimSpace(d.Topic) == "" {
				needTopic = append(needTopic, d)
			}
		}
		if len(topics) >= 1 && len(needTopic) >= 1 {
			_, dlDate, hasDL := s.resolveRelativeDateWIB(trimmed, baseTime)
			for i := 0; i < len(topics) && i < len(needTopic); i++ {
				f := ai.OrderFields{Topic: topics[i]}
				if hasDL {
					f.DeadlineDate = dlDate
				}
				plan.Actions = append(plan.Actions, ai.MultiOrderAction{
					Intent:    "COMPLETE_ORDER_DETAILS",
					TargetRef: needTopic[i].ID.String(),
					Fields:    f,
				})
			}
			if len(plan.Actions) > 0 {
				return plan, true
			}
		}
	}

	// 8. Service-grouped topic + deadline completion ("Makalahnya manajemen dan ekonomi. Artikel kesehatan. Besok semua.")
	if len(openDrafts) >= 2 && !hasCreateVerb && (strings.Contains(low, "makalahnya") || strings.Contains(low, "artikel") || strings.Contains(low, "besok semua") || strings.Contains(low, "keduanya")) {
		_, dlDate, hasDL := s.resolveRelativeDateWIB(trimmed, baseTime)
		handledAny := false
		// 8a. "Makalahnya manajemen dan ekonomi. Artikel kesehatan."
		topicUpdates := extractServiceTopicFills(trimmed, openDrafts)
		for oid, f := range topicUpdates {
			if hasDL {
				f.DeadlineDate = dlDate
			}
			plan.Actions = append(plan.Actions, ai.MultiOrderAction{
				Intent:    "COMPLETE_ORDER_DETAILS",
				TargetRef: oid.String(),
				Fields:    f,
			})
			handledAny = true
		}
		// 8b. "Makalahnya masing-masing 10, artikel 5"
		if !handledAny {
			if eachM := stage3EachPageRe.FindAllStringSubmatch(low, -1); len(eachM) > 0 {
				for _, em := range eachM {
					svcKw := em[1]
					pages, _ := strconv.Atoi(em[2])
					if pages <= 0 || pages > 500 {
						continue
					}
					for _, d := range openDrafts {
						if strings.Contains(strings.ToLower(d.ServiceName), svcKw) {
							f := ai.OrderFields{Pages: &pages}
							if hasDL {
								f.DeadlineDate = dlDate
							}
							plan.Actions = append(plan.Actions, ai.MultiOrderAction{
								Intent:    "COMPLETE_ORDER_DETAILS",
								TargetRef: d.ID.String(),
								Fields:    f,
							})
							handledAny = true
						}
					}
				}
			}
		}
		// 8c. "Keduanya besok" / "dua-duanya besok" / "semuanya besok"
		if !handledAny && hasDL && (strings.Contains(low, "keduanya") || strings.Contains(low, "dua-duanya") || strings.Contains(low, "semuanya")) {
			targets := selectActiveScopeOrders(openDrafts, activeOrders, lastList)
			for _, o := range targets {
				plan.Actions = append(plan.Actions, ai.MultiOrderAction{
					Intent:    "UPDATE_ORDER",
					TargetRef: o.ID.String(),
					Fields:    ai.OrderFields{DeadlineDate: dlDate},
				})
				handledAny = true
			}
		}
		if handledAny {
			return plan, true
		}
	}

	// 9. Single update targeting Orderan XX, positional "yang kedua", topic, OR ambiguous "Yang tadi jadi 20 halaman ya"
	if pm := stage3PageSpecRe.FindStringSubmatch(low); len(pm) == 2 && !hasCreateVerb && len(activeOrders) > 0 {
		pages, _ := strconv.Atoi(pm[1])
		_, dlDate, hasDL := s.resolveRelativeDateWIB(trimmed, baseTime)
		f := ai.OrderFields{Pages: &pages}
		if hasDL {
			f.DeadlineDate = dlDate
		}
		// Explicit Orderan XX or positional ref
		if m := stage3OrderNumRefRe.FindStringSubmatch(low); len(m) == 2 {
			if n, err := strconv.Atoi(m[1]); err == nil {
				if o, ok := byNum[n]; ok {
					plan.Actions = append(plan.Actions, ai.MultiOrderAction{
						Intent:    "UPDATE_ORDER",
						TargetRef: o.ID.String(),
						Fields:    f,
					})
					return plan, true
				}
			}
		}
		cands := matchOrdersByClause(low, activeOrders, lastList)
		if len(cands) == 1 {
			plan.Actions = append(plan.Actions, ai.MultiOrderAction{
				Intent:    "UPDATE_ORDER",
				TargetRef: cands[0].ID.String(),
				Fields:    f,
			})
			return plan, true
		}
		if len(cands) > 1 {
			refs := make([]string, 0, len(cands))
			labels := make([]string, 0, len(cands))
			for _, c := range cands {
				refs = append(refs, c.ID.String())
				labels = append(labels, c.DisplayLabel())
			}
			q := fmt.Sprintf("Yang jadi %d halaman yang mana, Kak: %s?", pages, strings.Join(labels, " atau "))
			plan.RequiresClarification = true
			plan.PendingActions = append(plan.PendingActions, ai.PendingActionSpec{
				Intent:        "UPDATE_ORDER",
				Proposed:      f,
				CandidateRefs: refs,
				Question:      q,
			})
			plan.ReplyPlan.Question = q
			return plan, true
		}
	}

	// 10. Explicit "Orderan 02" / "yang kedua" status inquiry or multi-order status check
	if len(activeOrders) >= 2 && (strings.Contains(low, "status") || strings.Contains(low, "cek ") || strings.Contains(low, "progres") || strings.Contains(low, "progress") || stage3OrderNumRefRe.MatchString(low)) {
		if m := stage3OrderNumRefRe.FindStringSubmatch(low); len(m) == 2 {
			if n, err := strconv.Atoi(m[1]); err == nil {
				if o, ok := byNum[n]; ok {
					plan.Actions = append(plan.Actions, ai.MultiOrderAction{Intent: "CHECK_ORDER_STATUS", TargetRef: o.ID.String()})
					return plan, true
				}
			}
		}
		for word, pos := range stage3EachWordPos {
			if strings.Contains(low, "yang "+word) && pos >= 1 && pos <= len(lastList) {
				if o, ok := byID[lastList[pos-1]]; ok {
					plan.Actions = append(plan.Actions, ai.MultiOrderAction{Intent: "CHECK_ORDER_STATUS", TargetRef: o.ID.String()})
					return plan, true
				}
			}
		}
	}

	return plan, false
}

func selectActiveScopeOrders(openDrafts, activeOrders []stage3OrderSnapshot, lastList []uuid.UUID) []stage3OrderSnapshot {
	if len(lastList) > 0 {
		byID := make(map[uuid.UUID]stage3OrderSnapshot, len(activeOrders))
		for _, o := range activeOrders {
			byID[o.ID] = o
		}
		out := make([]stage3OrderSnapshot, 0, len(lastList))
		for _, id := range lastList {
			if o, ok := byID[id]; ok {
				out = append(out, o)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if len(openDrafts) > 0 {
		return openDrafts
	}
	return activeOrders
}

func matchOrdersByClause(clause string, activeOrders []stage3OrderSnapshot, lastList []uuid.UUID) []stage3OrderSnapshot {
	low := strings.ToLower(strings.TrimSpace(clause))
	byID := make(map[uuid.UUID]stage3OrderSnapshot, len(activeOrders))
	byNum := make(map[int]stage3OrderSnapshot, len(activeOrders))
	for _, o := range activeOrders {
		byID[o.ID] = o
		if o.ClientOrderNumber > 0 {
			byNum[o.ClientOrderNumber] = o
		}
	}
	if m := stage3OrderNumRefRe.FindStringSubmatch(low); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil {
			if o, ok := byNum[n]; ok {
				return []stage3OrderSnapshot{o}
			}
		}
	}
	for word, pos := range stage3EachWordPos {
		if strings.Contains(low, "yang "+word) && pos >= 1 && pos <= len(lastList) {
			if o, ok := byID[lastList[pos-1]]; ok {
				return []stage3OrderSnapshot{o}
			}
		}
	}
	// Topic match (strongest semantic selector)
	topicHits := make([]stage3OrderSnapshot, 0)
	for _, o := range activeOrders {
		tl := strings.ToLower(strings.TrimSpace(o.Topic))
		if tl != "" && strings.Contains(low, tl) {
			topicHits = append(topicHits, o)
		}
	}
	if len(topicHits) > 0 {
		return topicHits
	}
	// Service name match
	svcHits := make([]stage3OrderSnapshot, 0)
	for _, o := range activeOrders {
		sl := strings.ToLower(strings.TrimSpace(o.ServiceName))
		if sl != "" && strings.Contains(low, sl) {
			svcHits = append(svcHits, o)
		}
	}
	if len(svcHits) > 0 {
		return svcHits
	}
	// Ambiguous pronouns like "yang tadi"
	if strings.Contains(low, "yang tadi") || strings.Contains(low, "tadi") {
		if len(lastList) > 0 {
			scoped := make([]stage3OrderSnapshot, 0, len(lastList))
			for _, id := range lastList {
				if o, ok := byID[id]; ok {
					scoped = append(scoped, o)
				}
			}
			if len(scoped) > 0 {
				return scoped
			}
		}
		return activeOrders
	}
	return nil
}

func extractInlineTopics(msg string) map[string][]string {
	out := make(map[string][]string)
	// Handle "satu manajemen, satu ekonomi"
	for _, m := range stage3OneTopicPairRe.FindAllStringSubmatch(msg, -1) {
		t := strings.TrimSpace(strings.Trim(m[1], ".,!? "))
		if t != "" && !strings.Contains(strings.ToLower(t), "makalah") && !strings.Contains(strings.ToLower(t), "artikel") && !strings.Contains(strings.ToLower(t), "sama") && !strings.Contains(strings.ToLower(t), "terpisah") {
			out["_generic"] = append(out["_generic"], titleCaseSimple(t))
		}
	}
	return out
}

func extractServiceTopicFills(msg string, openDrafts []stage3OrderSnapshot) map[uuid.UUID]ai.OrderFields {
	out := make(map[uuid.UUID]ai.OrderFields)
	// Split sentences by '.' or '\n'
	segs := regexp.MustCompile(`[.\n]+`).Split(msg, -1)
	stopWords := map[string]bool{"besok": true, "lusa": true, "semua": true, "semuanya": true, "hari": true, "ini": true, "keduanya": true, "masing": true}
	for _, seg := range segs {
		s := strings.TrimSpace(seg)
		if s == "" {
			continue
		}
		low := strings.ToLower(s)
		matchedSvc := ""
		rest := ""
		for _, kw := range []string{"makalahnya", "makalah", "artikelnya", "artikel", "pptnya", "ppt", "proposalnya", "proposal"} {
			if strings.HasPrefix(low, kw+" ") {
				matchedSvc = strings.TrimSuffix(kw, "nya")
				rest = strings.TrimSpace(s[len(kw):])
				break
			}
		}
		if matchedSvc == "" || rest == "" {
			continue
		}
		if stopWords[strings.ToLower(rest)] {
			continue
		}
		parts := regexp.MustCompile(`(?i)\s+(?:dan|,)\s+|,\s*`).Split(rest, -1)
		topics := make([]string, 0, len(parts))
		for _, p := range parts {
			t := strings.TrimSpace(strings.Trim(p, ".,!? "))
			if t != "" && !stopWords[strings.ToLower(t)] {
				topics = append(topics, titleCaseSimple(t))
			}
		}
		if len(topics) == 0 {
			continue
		}
		ti := 0
		for _, d := range openDrafts {
			if ti >= len(topics) {
				break
			}
			if strings.Contains(strings.ToLower(d.ServiceName), matchedSvc) && strings.TrimSpace(d.Topic) == "" {
				out[d.ID] = ai.OrderFields{Topic: topics[ti]}
				ti++
			}
		}
	}
	return out
}

func titleCaseSimple(s string) string {
	words := strings.Fields(strings.TrimSpace(s))
	for i, w := range words {
		if len(w) > 0 {
			words[i] = strings.ToUpper(w[:1]) + strings.ToLower(w[1:])
		}
	}
	return strings.Join(words, " ")
}

// tryHandleStage3MultiOrderTurn executes Stage 3 multi-order management for a debounced batch.
// Uses local deterministic planning first (0 AI tokens) and falls back to ONE live SumoPod call only when needed.
func (s *Server) tryHandleStage3MultiOrderTurn(
	ctx context.Context,
	brandID, convID, custID uuid.UUID,
	deviceID, waJID, custName string,
	batch debouncedBatch,
	autoSend bool,
) (stage3Result, error) {
	var res stage3Result
	if s.pool == nil || brandID == uuid.Nil || convID == uuid.Nil || custID == uuid.Nil {
		return res, nil
	}
	if ctx.Err() != nil {
		return res, context.Canceled
	}

	catalog := s.loadStage3Catalog(ctx, brandID)
	activeOrders, _ := s.loadAuthorizedClientOrders(ctx, brandID, custID, false)
	allOrders, allByID := s.loadAuthorizedClientOrders(ctx, brandID, custID, true)
	lastList := s.loadLastDisplayedOrderList(ctx, brandID, custID, convID, batch.QuotedGatewayIDs)

	baseTime := time.Now().UTC()
	if len(batch.Messages) > 0 && !batch.Messages[0].ReceivedAt.IsZero() {
		baseTime = batch.Messages[0].ReceivedAt
	}

	// Yield to Stage 1 out-of-stock guard when client asks solely for a deactivated service.
	if len(activeOrders) == 0 {
		if _, _, _, _, inactMatched := s.matchInactiveBrandServiceForMessage(ctx, brandID, batch.CombinedBody); inactMatched {
			if _, _, _, _, _, activeOK := s.matchBrandServiceForMessage(ctx, brandID, batch.CombinedBody); !activeOK {
				return res, nil
			}
		}
	}

	plan, matched := s.buildPlanLocally(ctx, brandID, custID, convID, batch.CombinedBody, baseTime, batch.QuotedGatewayIDs, activeOrders, allOrders, catalog, lastList)
	if !matched {
		return res, nil
	}

	byNum := make(map[int]stage3OrderSnapshot, len(allOrders))
	for _, o := range allOrders {
		if o.ClientOrderNumber > 0 {
			byNum[o.ClientOrderNumber] = o
		}
	}

	// Stable batch idempotency key so retries never duplicate orders or replies!
	batchKey := makeDebounceKey(deviceID, convID) + ":" + batch.BatchID.String()
	if len(batch.Messages) > 0 && strings.TrimSpace(batch.Messages[0].GatewayMessageID) != "" {
		batchKey = makeDebounceKey(deviceID, convID) + ":msg:" + strings.TrimSpace(batch.Messages[0].GatewayMessageID)
	}
	srcRefs := make([]string, 0, len(batch.Messages))
	for _, m := range batch.Messages {
		if strings.TrimSpace(m.GatewayMessageID) != "" {
			srcRefs = append(srcRefs, strings.TrimSpace(m.GatewayMessageID))
		}
	}
	srcRefsJSON, _ := json.Marshal(srcRefs)
	planJSON, _ := json.Marshal(plan)

	planID := uuid.New()
	var existingExecRaw []byte
	var existingReply, existingReplyStatus string
	err := s.pool.QueryRow(ctx, `
		INSERT INTO ai_batch_action_plans (id, brand_id, conversation_id, customer_id, batch_key, source_message_refs, plan_json, executed_actions, reply_status)
		VALUES ($1,$2,$3,$4,$5,$6,$7,'{}'::jsonb,'pending')
		ON CONFLICT (batch_key) DO NOTHING
		RETURNING id
	`, planID, brandID, convID, custID, batchKey, srcRefsJSON, planJSON).Scan(&planID)
	if err != nil {
		// Already persisted (retry or duplicate worker) — load existing state!
		if qerr := s.pool.QueryRow(ctx, `
			SELECT id, executed_actions, reply_text, reply_status
			FROM ai_batch_action_plans WHERE batch_key = $1
		`, batchKey).Scan(&planID, &existingExecRaw, &existingReply, &existingReplyStatus); qerr != nil {
			return res, qerr
		}
		if existingReplyStatus == "sent" {
			res.Handled = true
			res.PlanID = planID
			res.ReplyText = existingReply
			res.ReplyDelivered = true
			return res, nil
		}
	}

	executed := make(map[string]any)
	if len(existingExecRaw) > 0 {
		_ = json.Unmarshal(existingExecRaw, &executed)
	}

	// Determine if this batch creates >= 2 orders -> group them under one order_groups record!
	createCount := 0
	for _, a := range plan.Actions {
		if a.Intent == "CREATE_ORDER" {
			createCount++
		}
	}
	var groupID *uuid.UUID
	var groupPos int

	loc := s.cfg.Location
	if loc == nil {
		loc = time.FixedZone("WIB", 7*3600)
	}

	created := make([]stage3OrderSnapshot, 0)
	updated := make([]stage3OrderSnapshot, 0)
	cancelled := make([]stage3OrderSnapshot, 0)
	cancelErrors := make([]string, 0)
	checked := make([]stage3OrderSnapshot, 0)
	listIDs := make([]uuid.UUID, 0)

	saveExec := func() {
		eb, _ := json.Marshal(executed)
		_, _ = s.pool.Exec(ctx, `UPDATE ai_batch_action_plans SET executed_actions = $2, updated_at = NOW() WHERE id = $1`, planID, eb)
	}

	// Execute actions transactionally with optimistic version checks & atomic numbering.
	for i, act := range plan.Actions {
		if ctx.Err() != nil {
			return res, context.Canceled
		}
		actKey := fmt.Sprintf("act_%d", i)
		if prevRaw, done := executed[actKey]; done {
			if prevMap, ok := prevRaw.(map[string]any); ok {
				if oidStr, ok := prevMap["order_id"].(string); ok {
					if oid, perr := uuid.Parse(oidStr); perr == nil {
						if o, ok2 := allByID[oid]; ok2 {
							listIDs = append(listIDs, o.ID)
							if act.Intent == "CREATE_ORDER" {
								created = append(created, o)
							} else {
								updated = append(updated, o)
							}
						}
					}
				}
			}
			continue
		}

		switch act.Intent {
		case "CREATE_ORDER":
			svc, ok := matchStage3CatalogByKeyword(catalog, act.Fields.Service)
			if !ok {
				continue
			}
			tx, terr := s.pool.Begin(ctx)
			if terr != nil {
				return res, terr
			}
			if createCount >= 2 && groupID == nil {
				gid := uuid.New()
				gcode := fmt.Sprintf("GRP-%d-%s", time.Now().Year(), strings.ToUpper(gid.String()[:6]))
				if _, gerr := tx.Exec(ctx, `
					INSERT INTO order_groups (id, brand_id, customer_id, conversation_id, group_code, label, source_batch_id)
					VALUES ($1,$2,$3,$4,$5,$6,$7)
				`, gid, brandID, custID, convID, gcode, fmt.Sprintf("Grup %d pesanan", createCount), batch.BatchID); gerr != nil {
					_ = tx.Rollback(ctx)
					return res, gerr
				}
				groupID = &gid
			}
			groupPos++
			num, nerr := allocateClientOrderNumberTx(ctx, tx, brandID, custID)
			if nerr != nil {
				_ = tx.Rollback(ctx)
				return res, nerr
			}
			oid := uuid.New()
			var seq int64
			_ = tx.QueryRow(ctx, `SELECT COUNT(*) + 1 FROM orders WHERE brand_id = $1`, brandID).Scan(&seq)
			ordCode := fmt.Sprintf("ORD-%d-%03d-%s", time.Now().Year(), seq, strings.ToUpper(oid.String()[:4]))
			var dlPtr *time.Time
			if act.Fields.DeadlineDate != "" {
				if t, perr := time.ParseInLocation("2006-01-02", act.Fields.DeadlineDate, loc); perr == nil {
					du := time.Date(t.Year(), t.Month(), t.Day(), 23, 59, 0, 0, loc).UTC()
					dlPtr = &du
				}
			}
			topic := strings.TrimSpace(act.Fields.Topic)
			miss := s.computeOrderMissingFields(topic, act.Fields.Pages, dlPtr)
			missB, _ := json.Marshal(miss)
			title := svc.Name
			if topic != "" {
				title = svc.Name + " " + topic
			}
			srcRef := strings.Join(srcRefs, ",")
			if _, ierr := tx.Exec(ctx, `
				INSERT INTO orders (
					id, brand_id, conversation_id, order_code, customer_id, service_id, title,
					status, payment_status, total_amount, discount_amount, net_amount,
					dp_percent, dp_amount, paid_amount, remaining_amount, deadline_at,
					latest_source, agent_stage, client_order_number, group_id, group_position,
					topic, description, page_count, special_instructions, missing_fields, source_message_ref, version
				) VALUES (
					$1,$2,$3,$4,$5,$6,$7,
					'draft','unpaid',$8,0,$8,
					0,0,0,$8,$9,
					'whatsapp',$10,$11,$12,$13,
					$14,$15,$16,$17,$18,$19,1
				)
			`, oid, brandID, convID, ordCode, custID, svc.ID, title, svc.BasePrice, dlPtr, StageSapaanAwal, num, groupID, groupPos, topic, act.Fields.Description, act.Fields.Pages, act.Fields.SpecialInstructions, missB, srcRef); ierr != nil {
				_ = tx.Rollback(ctx)
				return res, ierr
			}
			recordOrderChangeHistoryTx(ctx, tx, brandID, oid, &convID, "CREATE_ORDER", srcRef, nil, map[string]any{
				"client_order_number": num, "service": svc.Name, "topic": topic, "pages": act.Fields.Pages,
				"deadline_date": act.Fields.DeadlineDate, "special_instructions": act.Fields.SpecialInstructions,
			}, "Dibuat dari pesan WhatsApp")
			if cerr := tx.Commit(ctx); cerr != nil {
				return res, cerr
			}
			snap := stage3OrderSnapshot{
				ID: oid, BrandID: brandID, CustomerID: custID, ConversationID: &convID,
				OrderCode: ordCode, ClientOrderNumber: num, GroupID: groupID, GroupPosition: groupPos,
				ServiceID: &svc.ID, ServiceName: svc.Name, Title: title, Topic: topic,
				PageCount: act.Fields.Pages, SpecialInstructions: act.Fields.SpecialInstructions,
				DeadlineAt: dlPtr, Status: "draft", PaymentStatus: "unpaid", NetAmount: svc.BasePrice,
				RemainingAmount: svc.BasePrice, MissingFields: miss, Version: 1,
			}
			created = append(created, snap)
			listIDs = append(listIDs, oid)
			allByID[oid] = snap
			byNum[num] = snap
			executed[actKey] = map[string]any{"order_id": oid.String(), "action": "CREATE_ORDER"}
			saveExec()

		case "COMPLETE_ORDER_DETAILS", "UPDATE_ORDER":
			target, ok := resolveOrderRefByToken(act.TargetRef, allByID, byNum, lastList)
			if !ok {
				continue
			}
			tx, terr := s.pool.Begin(ctx)
			if terr != nil {
				return res, terr
			}
			var curVer int
			var curTopic, curDesc, curSpec, curSvcName, curStatus string
			var curPages *int
			var curDL *time.Time
			if err := tx.QueryRow(ctx, `
				SELECT o.version, COALESCE(o.topic,''), COALESCE(o.description,''), o.page_count,
				       COALESCE(o.special_instructions,''), o.deadline_at, COALESCE(sv.name, o.title), o.status
				FROM orders o LEFT JOIN services sv ON sv.id = o.service_id
				WHERE o.id = $1 AND o.brand_id = $2 AND o.customer_id = $3
				FOR UPDATE OF o
			`, target.ID, brandID, custID).Scan(&curVer, &curTopic, &curDesc, &curPages, &curSpec, &curDL, &curSvcName, &curStatus); err != nil {
				_ = tx.Rollback(ctx)
				continue
			}
			if curStatus == "closed" || curStatus == "cancelled" {
				_ = tx.Rollback(ctx)
				continue
			}
			before := map[string]any{"topic": curTopic, "page_count": curPages, "deadline_at": curDL, "special_instructions": curSpec}
			newTopic, newDesc, newPages, newSpec, newDL := curTopic, curDesc, curPages, curSpec, curDL
			if strings.TrimSpace(act.Fields.Topic) != "" {
				newTopic = strings.TrimSpace(act.Fields.Topic)
			}
			if strings.TrimSpace(act.Fields.Description) != "" {
				newDesc = strings.TrimSpace(act.Fields.Description)
			}
			if act.Fields.Pages != nil && *act.Fields.Pages > 0 {
				p := *act.Fields.Pages
				newPages = &p
			}
			if strings.TrimSpace(act.Fields.SpecialInstructions) != "" {
				newSpec = strings.TrimSpace(act.Fields.SpecialInstructions)
			}
			if act.Fields.DeadlineDate != "" {
				if t, perr := time.ParseInLocation("2006-01-02", act.Fields.DeadlineDate, loc); perr == nil {
					du := time.Date(t.Year(), t.Month(), t.Day(), 23, 59, 0, 0, loc).UTC()
					newDL = &du
				}
			}
			miss := s.computeOrderMissingFields(newTopic, newPages, newDL)
			missB, _ := json.Marshal(miss)
			newTitle := curSvcName
			if newTopic != "" {
				newTitle = curSvcName + " " + newTopic
			}
			tag, uerr := tx.Exec(ctx, `
				UPDATE orders
				SET topic = $2, description = $3, page_count = $4, special_instructions = $5,
				    deadline_at = $6, title = $7, missing_fields = $8, version = version + 1, updated_at = NOW()
				WHERE id = $1 AND version = $9
			`, target.ID, newTopic, newDesc, newPages, newSpec, newDL, newTitle, missB, curVer)
			if uerr != nil || tag.RowsAffected() == 0 {
				_ = tx.Rollback(ctx)
				continue
			}
			after := map[string]any{"topic": newTopic, "page_count": newPages, "deadline_at": newDL, "special_instructions": newSpec}
			recordOrderChangeHistoryTx(ctx, tx, brandID, target.ID, &convID, act.Intent, strings.Join(srcRefs, ","), before, after, "Diperbarui dari pesan WhatsApp")
			if strings.HasPrefix(act.Note, "resolve_pending:") {
				if cid, perr := uuid.Parse(strings.TrimPrefix(act.Note, "resolve_pending:")); perr == nil {
					resIDsB, _ := json.Marshal([]uuid.UUID{target.ID})
					_, _ = tx.Exec(ctx, `
						UPDATE conversation_pending_clarifications
						SET status = 'resolved', resolved_order_ids = $2, updated_at = NOW()
						WHERE id = $1 AND status = 'pending'
					`, cid, resIDsB)
				}
			}
			if cerr := tx.Commit(ctx); cerr != nil {
				return res, cerr
			}
			target.Topic = newTopic
			target.PageCount = newPages
			target.DeadlineAt = newDL
			target.Title = newTitle
			target.MissingFields = miss
			target.Version = curVer + 1
			updated = append(updated, target)
			listIDs = append(listIDs, target.ID)
			allByID[target.ID] = target
			executed[actKey] = map[string]any{"order_id": target.ID.String(), "action": act.Intent}
			saveExec()

		case "CANCEL_ORDER":
			target, ok := resolveOrderRefByToken(act.TargetRef, allByID, byNum, lastList)
			if !ok {
				continue
			}
			if target.Status == "closed" || target.PaymentStatus == "paid_full" || target.PaymentStatus == "dp_paid" {
				cancelErrors = append(cancelErrors, fmt.Sprintf("%s tidak bisa dibatalkan otomatis karena sudah diproses/dibayar.", target.DisplayLabel()))
				executed[actKey] = map[string]any{"order_id": target.ID.String(), "action": "CANCEL_REJECTED"}
				saveExec()
				continue
			}
			tx, terr := s.pool.Begin(ctx)
			if terr == nil {
				if _, uerr := tx.Exec(ctx, `UPDATE orders SET status='cancelled', version=version+1, updated_at=NOW() WHERE id=$1 AND brand_id=$2 AND customer_id=$3`, target.ID, brandID, custID); uerr == nil {
					recordOrderChangeHistoryTx(ctx, tx, brandID, target.ID, &convID, "CANCEL_ORDER", strings.Join(srcRefs, ","),
						map[string]any{"status": target.Status}, map[string]any{"status": "cancelled"}, "Dibatalkan atas permintaan klien")
					_ = tx.Commit(ctx)
					target.Status = "cancelled"
					cancelled = append(cancelled, target)
					executed[actKey] = map[string]any{"order_id": target.ID.String(), "action": "CANCEL_ORDER"}
					saveExec()
				} else {
					_ = tx.Rollback(ctx)
				}
			}

		case "CHECK_ORDER_STATUS":
			target, ok := resolveOrderRefByToken(act.TargetRef, allByID, byNum, lastList)
			if ok {
				checked = append(checked, target)
				listIDs = append(listIDs, target.ID)
			}
		}
	}

	// Persist any new pending clarifications so short follow-up replies resolve deterministically.
	for _, pa := range plan.PendingActions {
		propB, _ := json.Marshal(pa.Proposed)
		candIDs := make([]uuid.UUID, 0, len(pa.CandidateRefs))
		for _, cr := range pa.CandidateRefs {
			if id, err := uuid.Parse(cr); err == nil {
				candIDs = append(candIDs, id)
			}
		}
		candB, _ := json.Marshal(candIDs)
		_, _ = s.pool.Exec(ctx, `
			INSERT INTO conversation_pending_clarifications (id, brand_id, conversation_id, customer_id, action_intent, proposed_fields, candidate_order_ids, question_text, source_message_ref, status)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'pending')
		`, uuid.New(), brandID, convID, custID, pa.Intent, propB, candB, pa.Question, strings.Join(srcRefs, ","))
	}

	// Compose ONE concise, natural, leak-free reply from actual committed DB outcomes.
	reply := s.composeStage3Reply(plan, created, updated, cancelled, cancelErrors, checked, loc)
	reply = formatClientSafeReply(ctx, s, reply, custName)
	_, _ = s.pool.Exec(ctx, `UPDATE ai_batch_action_plans SET reply_text = $2, updated_at = NOW() WHERE id = $1`, planID, reply)

	res.Handled = true
	res.PlanID = planID
	res.ReplyText = reply
	res.CreatedOrders = created
	res.UpdatedOrders = updated
	res.ListOrderIDs = listIDs
	if len(created) > 0 && len(updated) > 0 {
		res.Intent = "stage3_multi_intent"
	} else if len(created) > 0 {
		res.Intent = "stage3_orders_created"
	} else if len(updated) > 0 {
		res.Intent = "stage3_orders_updated"
	} else if len(cancelled) > 0 || len(cancelErrors) > 0 {
		res.Intent = "stage3_order_cancel"
	} else if len(checked) > 0 {
		res.Intent = "stage3_order_status"
	} else if plan.RequiresClarification {
		res.Intent = "stage3_clarification_required"
	} else {
		res.Intent = "stage3_general_question"
	}

	if autoSend && reply != "" {
		if ctx.Err() != nil {
			return res, context.Canceled
		}
		gwMsgID, serr := s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
		if serr != nil {
			_, _ = s.pool.Exec(ctx, `
				UPDATE ai_batch_action_plans
				SET reply_status = 'failed', reply_attempts = reply_attempts + 1, last_error = $2, updated_at = NOW()
				WHERE id = $1
			`, planID, serr.Error())
			slog.Warn("stage3.reply_send_failed", "plan_id", planID, "conversation_id", convID, "err", serr)
			return res, nil // DO NOT fail/rollback already committed orders; reply can be retried cleanly!
		}
		res.ReplyDelivered = true
		_, _ = s.pool.Exec(ctx, `
			UPDATE ai_batch_action_plans
			SET reply_status = 'sent', reply_gateway_id = $2, reply_attempts = reply_attempts + 1, updated_at = NOW()
			WHERE id = $1
		`, planID, gwMsgID)
		if len(listIDs) >= 2 {
			s.recordDisplayedOrderList(ctx, brandID, convID, custID, gwMsgID, listIDs)
		}
	} else {
		_, _ = s.pool.Exec(ctx, `UPDATE ai_batch_action_plans SET reply_status = 'skipped', updated_at = NOW() WHERE id = $1`, planID)
		if len(listIDs) >= 2 {
			s.recordDisplayedOrderList(ctx, brandID, convID, custID, "", listIDs)
		}
	}
	return res, nil
}

func (s *Server) composeStage3Reply(
	plan ai.MultiOrderPlan,
	created, updated, cancelled []stage3OrderSnapshot,
	cancelErrors []string,
	checked []stage3OrderSnapshot,
	loc *time.Location,
) string {
	if strings.TrimSpace(plan.ReplyPlan.DirectMsg) != "" && len(created) == 0 && len(updated) == 0 && len(cancelled) == 0 && len(checked) == 0 {
		return plan.ReplyPlan.DirectMsg
	}

	var sections []string
	if len(created) > 0 {
		if len(created) == 1 && len(updated) == 0 {
			o := created[0]
			var details []string
			if o.PageCount != nil && *o.PageCount > 0 {
				details = append(details, fmt.Sprintf("%d halaman", *o.PageCount))
			}
			if o.SpecialInstructions != "" {
				details = append(details, o.SpecialInstructions)
			}
			if o.DeadlineAt != nil {
				details = append(details, "deadline "+formatDeadlineID(o.DeadlineAt, loc))
			}
			line := fmt.Sprintf("Siap, Kak! Saya catat **%s**", o.DisplayLabel())
			if len(details) > 0 {
				line += " (" + strings.Join(details, ", ") + ")"
			}
			line += "."
			sections = append(sections, line)
		} else {
			lines := make([]string, 0, len(created))
			for _, o := range created {
				ln := o.DisplayLabel()
				extras := make([]string, 0, 2)
				if o.PageCount != nil && *o.PageCount > 0 {
					extras = append(extras, fmt.Sprintf("%d hlm", *o.PageCount))
				}
				if o.DeadlineAt != nil {
					extras = append(extras, formatDeadlineID(o.DeadlineAt, loc))
				}
				if len(extras) > 0 {
					ln += " (" + strings.Join(extras, ", ") + ")"
				}
				lines = append(lines, ln)
			}
			sections = append(sections, fmt.Sprintf("Siap, Kak! Saya catat %d pesanan:\n\n%s", len(created), strings.Join(lines, "\n")))
		}
	}

	if len(updated) > 0 {
		if len(updated) == 1 {
			o := updated[0]
			parts := make([]string, 0, 3)
			if o.PageCount != nil && *o.PageCount > 0 {
				parts = append(parts, fmt.Sprintf("%d halaman", *o.PageCount))
			}
			if o.DeadlineAt != nil {
				parts = append(parts, "deadline "+formatDeadlineID(o.DeadlineAt, loc))
			}
			if len(parts) > 0 {
				sections = append(sections, fmt.Sprintf("Siap, Kak! %s sudah saya perbarui (%s).", o.DisplayLabel(), strings.Join(parts, ", ")))
			} else {
				sections = append(sections, fmt.Sprintf("Siap, Kak! %s sudah saya perbarui.", o.DisplayLabel()))
			}
		} else {
			lines := make([]string, 0, len(updated))
			for _, o := range updated {
				parts := make([]string, 0, 2)
				if o.PageCount != nil && *o.PageCount > 0 {
					parts = append(parts, fmt.Sprintf("%d halaman", *o.PageCount))
				}
				if o.DeadlineAt != nil {
					parts = append(parts, formatDeadlineID(o.DeadlineAt, loc))
				}
				ln := o.DisplayLabel()
				if len(parts) > 0 {
					ln += " — " + strings.Join(parts, ", ")
				}
				lines = append(lines, ln)
			}
			sections = append(sections, fmt.Sprintf("Siap, Kak! Saya perbarui:\n\n%s", strings.Join(lines, "\n")))
		}
	}

	if len(cancelled) > 0 {
		for _, o := range cancelled {
			sections = append(sections, fmt.Sprintf("Baik, Kak. %s sudah kami batalkan ya.", o.DisplayLabel()))
		}
	}
	if len(cancelErrors) > 0 {
		sections = append(sections, strings.Join(cancelErrors, "\n"))
	}
	if len(checked) > 0 {
		lines := make([]string, 0, len(checked))
		for _, o := range checked {
			st := "Dalam konsultasi"
			switch o.Status {
			case "active":
				st = "Sedang diproses"
			case "closed":
				st = "Selesai"
			case "cancelled":
				st = "Dibatalkan"
			case "awaiting_initial_payment":
				st = "Menunggu pembayaran"
			}
			lines = append(lines, fmt.Sprintf("%s — %s", o.DisplayLabel(), st))
		}
		sections = append(sections, strings.Join(lines, "\n"))
	}

	// Append focused follow-up question for missing details or pending clarification.
	if len(plan.PendingActions) > 0 && strings.TrimSpace(plan.PendingActions[0].Question) != "" {
		sections = append(sections, plan.PendingActions[0].Question)
	} else if strings.TrimSpace(plan.ReplyPlan.Question) != "" {
		sections = append(sections, plan.ReplyPlan.Question)
	} else if len(created) > 0 || len(updated) > 0 {
		target := created
		if len(target) == 0 {
			target = updated
		}
		needTopic, needPages, needDL := false, false, false
		for _, o := range target {
			for _, m := range o.MissingFields {
				switch m {
				case "topik":
					needTopic = true
				case "halaman":
					needPages = true
				case "deadline":
					needDL = true
				}
			}
		}
		qs := make([]string, 0, 3)
		if needTopic {
			if len(target) == 1 {
				qs = append(qs, "topiknya apa")
			} else {
				qs = append(qs, "topik masing-masing apa")
			}
		}
		if needPages {
			qs = append(qs, "berapa halaman")
		}
		if needDL {
			qs = append(qs, "deadline-nya kapan")
		}
		if len(qs) > 0 {
			sections = append(sections, fmt.Sprintf("Untuk melengkapinya, boleh info %s, Kak?", strings.Join(qs, ", ")))
		}
	}

	return strings.TrimSpace(strings.Join(sections, "\n\n"))
}

// retryFailedBatchReplies retries ONLY outbound WhatsApp delivery for plans whose DB mutations already succeeded.
func (s *Server) retryFailedBatchReplies(ctx context.Context) int {
	if s.pool == nil {
		return 0
	}
	rows, err := s.pool.Query(ctx, `
		SELECT p.id, p.brand_id, p.conversation_id, p.customer_id, p.reply_text,
		       COALESCE(cv.gateway_device_id, ''), COALESCE(c.wa_jid, ''), COALESCE(c.name, '')
		FROM ai_batch_action_plans p
		JOIN conversations cv ON cv.id = p.conversation_id
		JOIN customers c ON c.id = p.customer_id
		WHERE p.reply_status = 'failed' AND p.reply_attempts < 3 AND p.reply_text <> ''
		ORDER BY p.updated_at ASC
		LIMIT 10
	`)
	if err != nil {
		return 0
	}
	defer rows.Close()
	type retryRow struct {
		id, brandID, convID, custID uuid.UUID
		text, dev, jid, name        string
	}
	items := make([]retryRow, 0)
	for rows.Next() {
		var it retryRow
		if rows.Scan(&it.id, &it.brandID, &it.convID, &it.custID, &it.text, &it.dev, &it.jid, &it.name) == nil {
			items = append(items, it)
		}
	}
	sent := 0
	for _, it := range items {
		safe := formatClientSafeReply(ctx, s, it.text, it.name)
		gwMsgID, serr := s.sendOutboundStageText(ctx, it.brandID, it.convID, it.dev, it.jid, safe, "ai")
		if serr != nil {
			_, _ = s.pool.Exec(ctx, `
				UPDATE ai_batch_action_plans SET reply_attempts = reply_attempts + 1, last_error = $2, updated_at = NOW() WHERE id = $1
			`, it.id, serr.Error())
			continue
		}
		_, _ = s.pool.Exec(ctx, `
			UPDATE ai_batch_action_plans SET reply_status = 'sent', reply_gateway_id = $2, reply_attempts = reply_attempts + 1, updated_at = NOW() WHERE id = $1
		`, it.id, gwMsgID)
		sent++
	}
	return sent
}
