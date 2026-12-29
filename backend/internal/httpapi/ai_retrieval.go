package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
)

type matchedSkillMeta struct {
	ID             uuid.UUID `json:"id"`
	Name           string    `json:"name"`
	Category       string    `json:"category"`
	ActivationMode string    `json:"activation_mode"`
	Reason         string    `json:"reason"`
}

type matchedKnowledgeMeta struct {
	ID       uuid.UUID `json:"id"`
	Title    string    `json:"title"`
	Category string    `json:"category"`
	Score    int       `json:"score"`
}

type matchedMemoryMeta struct {
	ID     uuid.UUID `json:"id"`
	Key    string    `json:"key"`
	Value  string    `json:"value"`
	Source string    `json:"source"`
}

type matchedExampleMeta struct {
	ID          uuid.UUID `json:"id"`
	UserMessage string    `json:"user_message"`
	IdealReply  string    `json:"ideal_reply"`
	Score       int       `json:"score"`
}

type agentRetrievalResult struct {
	SkillSnips       []string               `json:"-"`
	KnowledgeSnips   []string               `json:"-"`
	CustomerMemories []string               `json:"-"`
	TrainingExamples []ai.TrainingPair      `json:"-"`
	MatchedSkills    []matchedSkillMeta     `json:"matched_skills"`
	MatchedKnowledge []matchedKnowledgeMeta `json:"matched_knowledge"`
	MatchedMemories  []matchedMemoryMeta    `json:"matched_memories"`
	MatchedExamples  []matchedExampleMeta   `json:"matched_examples"`
}

var idStopwords = map[string]bool{
	"yang": true, "dan": true, "atau": true, "di": true, "ke": true, "dari": true,
	"untuk": true, "pada": true, "ini": true, "itu": true, "kak": true, "kakak": true,
	"saya": true, "aku": true, "kami": true, "kita": true, "anda": true, "nya": true,
	"ada": true, "bisa": true, "mau": true, "ingin": true, "ya": true, "dong": true,
	"nih": true, "sih": true, "juga": true, "tidak": true, "gak": true, "nggak": true,
	"aja": true, "saja": true, "dengan": true, "apa": true, "bagaimana": true, "berapa": true,
}

func tokenizeQuery(text string) []string {
	lower := strings.ToLower(text)
	var cur strings.Builder
	seen := make(map[string]bool)
	tokens := make([]string, 0, 16)
	flush := func() {
		if cur.Len() == 0 {
			return
		}
		tok := cur.String()
		cur.Reset()
		if utf8.RuneCountInString(tok) < 2 || idStopwords[tok] || seen[tok] {
			return
		}
		seen[tok] = true
		tokens = append(tokens, tok)
	}
	for _, r := range lower {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return tokens
}

func countTokenHits(haystack string, tokens []string) int {
	if haystack == "" || len(tokens) == 0 {
		return 0
	}
	low := strings.ToLower(haystack)
	hits := 0
	for _, tok := range tokens {
		if strings.Contains(low, tok) {
			hits++
		}
	}
	return hits
}

var forbiddenMemoryKeyRe = []string{
	"bayar", "payment", "paid", "lunas", "dp", "saldo", "balance", "invoice",
	"refund", "komisi", "commission", "rekening", "transfer", "price", "harga",
	"status_order", "approved", "qc", "file", "deliver", "kirim", "password", "token", "key",
}

func isSafeMemoryKey(rawKey string) (string, bool) {
	k := strings.ToLower(strings.TrimSpace(rawKey))
	k = strings.ReplaceAll(k, " ", "_")
	if k == "" || utf8.RuneCountInString(k) > 40 {
		return "", false
	}
	for _, bad := range forbiddenMemoryKeyRe {
		if strings.Contains(k, bad) {
			return "", false
		}
	}
	var cleaned strings.Builder
	for _, r := range k {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			cleaned.WriteRune(r)
		}
	}
	res := cleaned.String()
	if res == "" {
		return "", false
	}
	return res, true
}

func (s *Server) applyAutoMemories(ctx context.Context, agentID uuid.UUID, waJID, custName string, updates []ai.MemoryUpdate) []ai.MemoryUpdate {
	if agentID == uuid.Nil || strings.TrimSpace(waJID) == "" || len(updates) == 0 {
		return nil
	}
	applied := make([]ai.MemoryUpdate, 0, 2)
	for _, u := range updates {
		if len(applied) >= 2 {
			break
		}
		key, ok := isSafeMemoryKey(u.Key)
		if !ok {
			continue
		}
		val := strings.Join(strings.Fields(u.Value), " ")
		if val == "" {
			continue
		}
		runes := []rune(val)
		if len(runes) > 140 {
			val = string(runes[:140])
		}
		_, err := s.pool.Exec(ctx, `
			INSERT INTO ai_agent_memories (id, agent_id, customer_wa_jid, customer_name, memory_key, memory_value, source, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, 'auto', NOW())
			ON CONFLICT (agent_id, customer_wa_jid, memory_key) DO UPDATE SET
				customer_name = CASE WHEN EXCLUDED.customer_name <> '' THEN EXCLUDED.customer_name ELSE ai_agent_memories.customer_name END,
				memory_value = EXCLUDED.memory_value,
				source = 'auto',
				updated_at = NOW()
		`, uuid.New(), agentID, strings.TrimSpace(waJID), strings.TrimSpace(custName), key, val)
		if err == nil {
			applied = append(applied, ai.MemoryUpdate{Key: key, Value: val})
		}
	}
	return applied
}

func (s *Server) retrieveAgentContext(ctx context.Context, agentID uuid.UUID, waJID, queryText string, recentHistory []string) agentRetrievalResult {
	return s.retrieveAgentContextWithOptions(ctx, agentID, waJID, queryText, recentHistory, false)
}

func (s *Server) retrieveAgentContextWithOptions(ctx context.Context, agentID uuid.UUID, waJID, queryText string, recentHistory []string, includeArchivedMemories bool) agentRetrievalResult {
	out := agentRetrievalResult{
		SkillSnips:       make([]string, 0),
		KnowledgeSnips:   make([]string, 0),
		CustomerMemories: make([]string, 0),
		TrainingExamples: make([]ai.TrainingPair, 0),
		MatchedSkills:    make([]matchedSkillMeta, 0),
		MatchedKnowledge: make([]matchedKnowledgeMeta, 0),
		MatchedMemories:  make([]matchedMemoryMeta, 0),
		MatchedExamples:  make([]matchedExampleMeta, 0),
	}
	if agentID == uuid.Nil {
		return out
	}

	combinedQuery := queryText
	if len(recentHistory) > 0 {
		start := len(recentHistory) - 2
		if start < 0 {
			start = 0
		}
		combinedQuery = strings.Join(append([]string{queryText}, recentHistory[start:]...), " ")
	}
	qLow := strings.ToLower(combinedQuery)
	tokens := tokenizeQuery(combinedQuery)

	// 1. Skills: always include 'always' skills; pick top-3 'triggered' skills by keyword/name/category match.
	type skillRow struct {
		id       uuid.UUID
		name     string
		cat      string
		mode     string
		priority int
		keywords []string
		instr    string
		sampleQA json.RawMessage
		score    int
		reason   string
	}
	alwaysSkills := make([]skillRow, 0)
	trigSkills := make([]skillRow, 0)
	if rows, err := s.pool.Query(ctx, `
		SELECT id, name, category, activation_mode, priority, trigger_keywords, instructions, sample_qa
		FROM ai_skills
		WHERE agent_id = $1 AND is_active = TRUE
		ORDER BY priority DESC, LOWER(name) ASC
	`, agentID); err == nil {
		for rows.Next() {
			var sr skillRow
			if rows.Scan(&sr.id, &sr.name, &sr.cat, &sr.mode, &sr.priority, &sr.keywords, &sr.instr, &sr.sampleQA) != nil {
				continue
			}
			if sr.mode == "always" {
				sr.reason = "Selalu aktif"
				alwaysSkills = append(alwaysSkills, sr)
				continue
			}
			score := 0
			matchedKW := make([]string, 0)
			for _, kw := range sr.keywords {
				k := strings.ToLower(strings.TrimSpace(kw))
				if k != "" && strings.Contains(qLow, k) {
					score += 10
					matchedKW = append(matchedKW, kw)
				}
			}
			score += countTokenHits(sr.name+" "+sr.cat, tokens) * 3
			if score > 0 {
				sr.score = score
				if len(matchedKW) > 0 {
					sr.reason = "Pemicu: " + strings.Join(matchedKW, ", ")
				} else {
					sr.reason = "Topik cocok"
				}
				trigSkills = append(trigSkills, sr)
			}
		}
		rows.Close()
	}
	sort.SliceStable(trigSkills, func(i, j int) bool {
		if trigSkills[i].score != trigSkills[j].score {
			return trigSkills[i].score > trigSkills[j].score
		}
		return trigSkills[i].priority > trigSkills[j].priority
	})
	if len(trigSkills) > 3 {
		trigSkills = trigSkills[:3]
	}

	selectedSkills := append(alwaysSkills, trigSkills...)
	matchedSkillIDs := make(map[uuid.UUID]bool, len(selectedSkills))
	for _, sr := range selectedSkills {
		matchedSkillIDs[sr.id] = true
		snip := fmt.Sprintf("[Skill: %s | %s]\n%s", sr.name, sr.cat, strings.TrimSpace(sr.instr))
		var qaList []struct {
			User      string `json:"user"`
			Assistant string `json:"assistant"`
		}
		if len(sr.sampleQA) > 0 && json.Unmarshal(sr.sampleQA, &qaList) == nil && len(qaList) > 0 {
			for i, qa := range qaList {
				if i >= 2 || (strings.TrimSpace(qa.User) == "" && strings.TrimSpace(qa.Assistant) == "") {
					continue
				}
				snip += fmt.Sprintf("\nContoh: Pelanggan: %q -> Admin: %q", qa.User, qa.Assistant)
			}
		}
		out.SkillSnips = append(out.SkillSnips, snip)
		out.MatchedSkills = append(out.MatchedSkills, matchedSkillMeta{
			ID: sr.id, Name: sr.name, Category: sr.cat, ActivationMode: sr.mode, Reason: sr.reason,
		})
	}

	// 2. Knowledge Base: top-6 weighted token match (fallback up to 3 items when total active <= 3).
	type kbRow struct {
		id      uuid.UUID
		title   string
		cat     string
		tags    []string
		content string
		score   int
	}
	allKB := make([]kbRow, 0)
	if rows, err := s.pool.Query(ctx, `
		SELECT id, title, category, tags, content
		FROM ai_knowledge_items
		WHERE agent_id = $1 AND is_active = TRUE
		ORDER BY updated_at DESC
		LIMIT 300
	`, agentID); err == nil {
		for rows.Next() {
			var kr kbRow
			if rows.Scan(&kr.id, &kr.title, &kr.cat, &kr.tags, &kr.content) != nil {
				continue
			}
			tagStr := strings.Join(kr.tags, " ")
			kr.score = countTokenHits(kr.title, tokens)*3 + countTokenHits(tagStr, tokens)*3 + countTokenHits(kr.cat, tokens)*2 + countTokenHits(kr.content, tokens)
			allKB = append(allKB, kr)
		}
		rows.Close()
	}
	sort.SliceStable(allKB, func(i, j int) bool {
		return allKB[i].score > allKB[j].score
	})
	pickedKB := make([]kbRow, 0, 6)
	for _, kr := range allKB {
		if kr.score > 0 {
			pickedKB = append(pickedKB, kr)
			if len(pickedKB) >= 6 {
				break
			}
		}
	}
	if len(pickedKB) == 0 && len(allKB) > 0 && len(allKB) <= 3 {
		pickedKB = allKB
	}
	for _, kr := range pickedKB {
		out.KnowledgeSnips = append(out.KnowledgeSnips, fmt.Sprintf("[%s | %s]: %s", kr.title, kr.cat, strings.TrimSpace(kr.content)))
		out.MatchedKnowledge = append(out.MatchedKnowledge, matchedKnowledgeMeta{
			ID: kr.id, Title: kr.title, Category: kr.cat, Score: kr.score,
		})
	}

	// 3. Customer Memory (strictly scoped to agent_id + customer_wa_jid; excludes archived unless recall active).
	if strings.TrimSpace(waJID) != "" {
		memSQL := `
			SELECT id, memory_key, memory_value, source
			FROM ai_agent_memories
			WHERE agent_id = $1 AND customer_wa_jid = $2 AND archived_at IS NULL
			ORDER BY updated_at DESC
			LIMIT 10
		`
		if includeArchivedMemories {
			memSQL = `
				SELECT id, memory_key, memory_value, source
				FROM ai_agent_memories
				WHERE agent_id = $1 AND customer_wa_jid = $2
				ORDER BY updated_at DESC
				LIMIT 10
			`
		}
		if rows, err := s.pool.Query(ctx, memSQL, agentID, strings.TrimSpace(waJID)); err == nil {
			for rows.Next() {
				var mm matchedMemoryMeta
				if rows.Scan(&mm.ID, &mm.Key, &mm.Value, &mm.Source) == nil {
					out.CustomerMemories = append(out.CustomerMemories, fmt.Sprintf("%s: %s", mm.Key, mm.Value))
					out.MatchedMemories = append(out.MatchedMemories, mm)
				}
			}
			rows.Close()
		}
	}

	// 4. Training Examples (few-shot Q&A): top-4 by token match + matching skill_id.
	type exRow struct {
		id      uuid.UUID
		skillID *uuid.UUID
		userMsg string
		ideal   string
		score   int
	}
	allEx := make([]exRow, 0)
	if rows, err := s.pool.Query(ctx, `
		SELECT id, skill_id, user_message, ideal_reply
		FROM ai_training_examples
		WHERE agent_id = $1 AND is_active = TRUE
		ORDER BY updated_at DESC
		LIMIT 200
	`, agentID); err == nil {
		for rows.Next() {
			var er exRow
			if rows.Scan(&er.id, &er.skillID, &er.userMsg, &er.ideal) != nil {
				continue
			}
			er.score = countTokenHits(er.userMsg, tokens) * 2
			if er.skillID != nil && matchedSkillIDs[*er.skillID] {
				er.score += 3
			}
			allEx = append(allEx, er)
		}
		rows.Close()
	}
	sort.SliceStable(allEx, func(i, j int) bool {
		return allEx[i].score > allEx[j].score
	})
	pickedEx := make([]exRow, 0, 4)
	for _, er := range allEx {
		if er.score > 0 {
			pickedEx = append(pickedEx, er)
			if len(pickedEx) >= 4 {
				break
			}
		}
	}
	if len(pickedEx) == 0 && len(allEx) > 0 && len(allEx) <= 2 {
		pickedEx = allEx
	}
	for _, er := range pickedEx {
		out.TrainingExamples = append(out.TrainingExamples, ai.TrainingPair{User: er.userMsg, Assistant: er.ideal})
		out.MatchedExamples = append(out.MatchedExamples, matchedExampleMeta{
			ID: er.id, UserMessage: er.userMsg, IdealReply: er.ideal, Score: er.score,
		})
	}

	return out
}
