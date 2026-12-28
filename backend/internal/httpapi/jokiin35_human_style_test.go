package httpapi

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/uuid"
)

func TestJokiin35HumanNaturalStyle(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()
	brandID := uuid.MustParse("00000000-0000-4000-8000-000000000101")

	var agentID uuid.UUID
	createdAgent := false
	if err := pool.QueryRow(ctx, `SELECT id FROM ai_agents WHERE brand_id=$1 AND is_active=TRUE ORDER BY created_at ASC LIMIT 1`, brandID).Scan(&agentID); err != nil {
		agentID = uuid.New()
		if _, err := pool.Exec(ctx, `INSERT INTO ai_agents (id, brand_id, name, personality, is_active) VALUES ($1,$2,'Test Akademik Agent','Base personality',TRUE)`, agentID, brandID); err != nil {
			t.Fatalf("insert test agent: %v", err)
		}
		createdAgent = true
	}

	var origPersonality string
	_ = pool.QueryRow(ctx, `SELECT personality FROM ai_agents WHERE id=$1`, agentID).Scan(&origPersonality)

	var createdOldSkill bool
	var oldSkillID uuid.UUID
	var origSkillInstr, origSkillQA string
	if err := pool.QueryRow(ctx, `SELECT id, instructions, sample_qa::text FROM ai_skills WHERE agent_id=$1 AND LOWER(name)=LOWER('Gaya Bicara & Sapaan Awal') LIMIT 1`, agentID).Scan(&oldSkillID, &origSkillInstr, &origSkillQA); err != nil {
		oldSkillID = uuid.New()
		_, err = pool.Exec(ctx, `
			INSERT INTO ai_skills (id, agent_id, name, category, activation_mode, priority, trigger_keywords, instructions, sample_qa, is_active)
			VALUES ($1,$2,'Gaya Bicara & Sapaan Awal','sapaan','always',100,ARRAY['halo'],'Lama','[]'::jsonb,TRUE)
		`, oldSkillID, agentID)
		if err != nil {
			t.Fatalf("insert baseline skill: %v", err)
		}
		createdOldSkill = true
	}

	var preV1, preV2, preV3 int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*)::int FROM ai_training_examples WHERE agent_id=$1 AND source='real_chat_curated'`, agentID).Scan(&preV1)
	_ = pool.QueryRow(ctx, `SELECT COUNT(*)::int FROM ai_training_examples WHERE agent_id=$1 AND source='real_chat_curated_v2'`, agentID).Scan(&preV2)
	_ = pool.QueryRow(ctx, `SELECT COUNT(*)::int FROM ai_training_examples WHERE agent_id=$1 AND source='real_chat_human_v3'`, agentID).Scan(&preV3)

	t.Cleanup(func() {
		if preV3 == 0 {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_training_examples WHERE agent_id=$1 AND source='real_chat_human_v3'`, agentID)
		}
		if preV2 == 0 {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_training_examples WHERE agent_id=$1 AND source='real_chat_curated_v2'`, agentID)
		}
		if preV1 == 0 {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_training_examples WHERE agent_id=$1 AND source='real_chat_curated'`, agentID)
		}
		if createdOldSkill {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_skills WHERE id=$1`, oldSkillID)
		} else {
			_, _ = pool.Exec(ctx, `UPDATE ai_skills SET instructions=$2, sample_qa=$3::jsonb WHERE id=$1`, oldSkillID, origSkillInstr, origSkillQA)
		}
		if createdAgent {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_agents WHERE id=$1`, agentID)
		} else {
			_, _ = pool.Exec(ctx, `UPDATE ai_agents SET personality=$2 WHERE id=$1`, agentID, origPersonality)
		}
	})

	// Run 0020 -> 0021 -> 0022 (run 0022 TWICE for idempotency).
	for _, mig := range []string{
		"0020_jokiin35_real_chat_training_examples.sql",
		"0021_jokiin35_100pct_knowledge_skills_and_qa.sql",
		"0022_jokiin35_human_natural_style_enrichment.sql",
		"0022_jokiin35_human_natural_style_enrichment.sql",
	} {
		migSQL, err := os.ReadFile(filepath.Join("..", "..", "migrations", mig))
		if err != nil {
			t.Fatalf("read migration %s: %v", mig, err)
		}
		if _, err := pool.Exec(ctx, string(migSQL)); err != nil {
			t.Fatalf("execute migration %s: %v", mig, err)
		}
	}

	// Verify exact counts per source.
	counts := map[string]int{}
	cRows, err := pool.Query(ctx, `
		SELECT source, COUNT(*)::int
		FROM ai_training_examples
		WHERE agent_id=$1 AND is_active=TRUE
		  AND source IN ('real_chat_curated','real_chat_curated_v2','real_chat_human_v3')
		GROUP BY source
	`, agentID)
	if err != nil {
		t.Fatalf("count sources: %v", err)
	}
	for cRows.Next() {
		var src string
		var cnt int
		if err := cRows.Scan(&src, &cnt); err != nil {
			t.Fatalf("scan count: %v", err)
		}
		counts[src] = cnt
	}
	cRows.Close()
	if counts["real_chat_curated"] != 50 || counts["real_chat_curated_v2"] != 30 || counts["real_chat_human_v3"] != 30 {
		t.Fatalf("unexpected source counts: %+v", counts)
	}

	// Anti-robot, zero-corporate, zero-em-dash, zero-PII, and avg length audit across all 110 rows.
	banned := []string{
		"sepadan", "mencakup", "tersebut", "sederhananya",
		"dengan senang hati", "jangan ragu", "tentu saja", "semoga membantu", "owner",
	}
	phoneRe := regexp.MustCompile(`\b(?:\+?62|0)8\d{7,12}\b`)
	emailRe := regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	urlRe := regexp.MustCompile(`https?://\S+`)

	rows, err := pool.Query(ctx, `
		SELECT source, user_message, ideal_reply, skill_id
		FROM ai_training_examples
		WHERE agent_id=$1 AND is_active=TRUE
		  AND source IN ('real_chat_curated','real_chat_curated_v2','real_chat_human_v3')
	`, agentID)
	if err != nil {
		t.Fatalf("query 110 rows: %v", err)
	}
	defer rows.Close()

	nonListCount, nonListRunes := 0, 0
	for rows.Next() {
		var src, usr, reply string
		var skillID *uuid.UUID
		if err := rows.Scan(&src, &usr, &reply, &skillID); err != nil {
			t.Fatalf("scan row: %v", err)
		}
		if skillID != nil {
			t.Fatalf("expected NULL skill_id for %s / %q", src, usr)
		}
		low := strings.ToLower(reply)
		for _, bw := range banned {
			if strings.Contains(low, bw) {
				t.Fatalf("banned corporate/AI word %q found in [%s] %q -> %q", bw, src, usr, reply)
			}
		}
		if strings.Contains(reply, "—") {
			t.Fatalf("em-dash found in [%s] %q -> %q", src, usr, reply)
		}
		if phoneRe.MatchString(usr) || phoneRe.MatchString(reply) ||
			emailRe.MatchString(usr) || emailRe.MatchString(reply) ||
			urlRe.MatchString(usr) || urlRe.MatchString(reply) {
			t.Fatalf("PII/URL found in [%s] %q -> %q", src, usr, reply)
		}
		if !strings.Contains(reply, "\n1. ") {
			nonListCount++
			nonListRunes += utf8.RuneCountInString(reply)
		}
	}
	avgLen := float64(nonListRunes) / float64(nonListCount)
	t.Logf("Non-list avg reply length across %d curated Q&A rows: %.1f chars", nonListCount, avgLen)
	if avgLen > 115.0 {
		t.Fatalf("non-list avg reply length %.1f exceeds 115 chars target", avgLen)
	}

	// Verify personality & Gaya Bicara skill updated.
	var personality string
	_ = pool.QueryRow(ctx, `SELECT personality FROM ai_agents WHERE id=$1`, agentID).Scan(&personality)
	if !strings.Contains(personality, "DNA ADMIN MANUSIA ASLI") {
		t.Fatalf("expected DNA ADMIN MANUSIA ASLI in personality, got %q", personality)
	}
	var sampleQACount int
	_ = pool.QueryRow(ctx, `SELECT jsonb_array_length(sample_qa) FROM ai_skills WHERE id=$1`, oldSkillID).Scan(&sampleQACount)
	if sampleQACount != 3 {
		t.Fatalf("expected 3 sample_qa items in Gaya Bicara skill, got %d", sampleQACount)
	}

	// Verify "P" is always covered via Gaya Bicara skill sample_qa (tokenizeQuery skips 1-char tokens).
	pRet := srv.retrieveAgentContext(ctx, agentID, "6281234567890@s.whatsapp.net", "P", nil)
	foundPSnip := false
	for _, sn := range pRet.SkillSnips {
		if strings.Contains(sn, `"P"`) && strings.Contains(sn, "Halo Kak, ada yang bisa kami bantu?") {
			foundPSnip = true
			break
		}
	}
	if !foundPSnip {
		t.Fatalf("expected always skill snip to include single-letter 'P' example; got=%+v", pRet.SkillSnips)
	}

	// Verify retrieveAgentContext for 6 micro-chat scenarios.
	microCases := []struct {
		query   string
		wantSub string
	}{
		{"Permisi kak, masih ada?", "masih ready"},
		{"Bentar ya kak lagi cari filenya", "ditunggu ya"},
		{"Kaaakkk tolong deadline besok jam 8", "tenang kak"},
		{"Maaf ya kak banyak nanya", "aman banget kak"},
		{"Mantap kak hasilnya rapi banget", "sama-sama kak"},
		{"Pembayarannya bisa dicicil dua kali nggak kak?", "2 tahap"},
	}
	for _, tc := range microCases {
		ret := srv.retrieveAgentContext(ctx, agentID, "6281234567890@s.whatsapp.net", tc.query, nil)
		found := false
		for _, ex := range ret.MatchedExamples {
			if strings.Contains(strings.ToLower(ex.IdealReply), tc.wantSub) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("micro-chat %q missed %q; got=%+v", tc.query, tc.wantSub, ret.MatchedExamples)
		}
	}
}
