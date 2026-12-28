package httpapi

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestJokiin35Full100PctKnowledgeSkillsAndQA(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()
	brandID := uuid.MustParse("00000000-0000-4000-8000-000000000101")

	var agentID uuid.UUID
	createdAgent := false
	if err := pool.QueryRow(ctx, `SELECT id FROM ai_agents WHERE brand_id=$1 AND is_active=TRUE ORDER BY created_at ASC LIMIT 1`, brandID).Scan(&agentID); err != nil {
		agentID = uuid.New()
		if _, err := pool.Exec(ctx, `INSERT INTO ai_agents (id, brand_id, name, is_active) VALUES ($1,$2,'Test Akademik Agent',TRUE)`, agentID, brandID); err != nil {
			t.Fatalf("insert test agent: %v", err)
		}
		createdAgent = true
	}

	// Ensure baseline legacy rows exist to verify conflict updates cleanly.
	var createdOldKB, createdOldSkill bool
	var oldKBID, oldSkillID uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM ai_knowledge_items WHERE agent_id=$1 AND LOWER(title)=LOWER('Panduan Layanan & Gaya Komunikasi Akademik') LIMIT 1`, agentID).Scan(&oldKBID); err != nil {
		oldKBID = uuid.New()
		_, err = pool.Exec(ctx, `
			INSERT INTO ai_knowledge_items (id, agent_id, title, category, tags, content, source_type, is_active)
			VALUES ($1,$2,'Panduan Layanan & Gaya Komunikasi Akademik','faq',ARRAY['sapaan','layanan','katalog'],'Untuk layanan dengan harga mulai dari atau kebutuhan khusus/nego, sampaikan tim akan mengonfirmasi.','manual',TRUE)
		`, oldKBID, agentID)
		if err != nil {
			t.Fatalf("insert baseline KB: %v", err)
		}
		createdOldKB = true
	}
	if err := pool.QueryRow(ctx, `SELECT id FROM ai_skills WHERE agent_id=$1 AND LOWER(name)=LOWER('Gaya Bicara & Sapaan Awal') LIMIT 1`, agentID).Scan(&oldSkillID); err != nil {
		oldSkillID = uuid.New()
		_, err = pool.Exec(ctx, `
			INSERT INTO ai_skills (id, agent_id, name, category, activation_mode, priority, trigger_keywords, instructions, sample_qa, is_active)
			VALUES ($1,$2,'Gaya Bicara & Sapaan Awal','sapaan','always',100,ARRAY['halo'],'Lama','[{"user":"Halo admin, saya mau joki artikel.","assistant":"Ada detail tugasnya, Kak?"}]'::jsonb,TRUE)
		`, oldSkillID, agentID)
		if err != nil {
			t.Fatalf("insert baseline skill: %v", err)
		}
		createdOldSkill = true
	}

	var preQAV1, preQAV2 int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*)::int FROM ai_training_examples WHERE agent_id=$1 AND source='real_chat_curated'`, agentID).Scan(&preQAV1)
	_ = pool.QueryRow(ctx, `SELECT COUNT(*)::int FROM ai_training_examples WHERE agent_id=$1 AND source='real_chat_curated_v2'`, agentID).Scan(&preQAV2)

	newKBTitles := []string{
		"Kebijakan Revisi, Relayout, Ganti Judul, & Troubleshooting File",
		"Layanan Custom di Luar Katalog & Batasan Teknis",
		"Panduan Teknis Video Animasi, VO, & Media Pembelajaran",
		"FAQ Turnitin, Cek AI (GPTZero), Parafrase, & Ketentuan Referensi",
		"Kebijakan Trust, DP 20–30%, Metode QRIS, Privasi Portofolio, & Operasional",
	}
	newSkillNames := []string{
		"Penanganan Revisi, Batasan Scope, & Komplain File",
		"Penanganan Trust, Penolakan Nego, & Layanan Custom",
	}

	t.Cleanup(func() {
		if preQAV2 == 0 {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_training_examples WHERE agent_id=$1 AND source='real_chat_curated_v2'`, agentID)
		}
		if preQAV1 == 0 {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_training_examples WHERE agent_id=$1 AND source='real_chat_curated'`, agentID)
		}
		for _, title := range newKBTitles {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_knowledge_items WHERE agent_id=$1 AND title=$2`, agentID, title)
		}
		for _, name := range newSkillNames {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_skills WHERE agent_id=$1 AND name=$2`, agentID, name)
		}
		if createdOldKB {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_knowledge_items WHERE id=$1`, oldKBID)
		}
		if createdOldSkill {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_skills WHERE id=$1`, oldSkillID)
		}
		if createdAgent {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_agents WHERE id=$1`, agentID)
		}
	})

	// Run migrations 0019, 0020, and 0021 (0021 run TWICE for idempotency).
	for _, mig := range []string{
		"0019_jurnal_catalog_and_knowledge.sql",
		"0020_jokiin35_real_chat_training_examples.sql",
		"0021_jokiin35_100pct_knowledge_skills_and_qa.sql",
		"0021_jokiin35_100pct_knowledge_skills_and_qa.sql",
	} {
		migSQL, err := os.ReadFile(filepath.Join("..", "..", "migrations", mig))
		if err != nil {
			t.Fatalf("read migration %s: %v", mig, err)
		}
		if _, err := pool.Exec(ctx, string(migSQL)); err != nil {
			t.Fatalf("execute migration %s: %v", mig, err)
		}
	}

	// Verify 30 real_chat_curated_v2 Q&A rows with NULL skill_id, active, zero PII/URL/owner.
	rows, err := pool.Query(ctx, `
		SELECT user_message, ideal_reply, skill_id, is_active
		FROM ai_training_examples
		WHERE agent_id=$1 AND source='real_chat_curated_v2'
	`, agentID)
	if err != nil {
		t.Fatalf("query real_chat_curated_v2: %v", err)
	}
	defer rows.Close()

	phoneRe := regexp.MustCompile(`\b(?:\+?62|0)8\d{7,12}\b`)
	emailRe := regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	urlRe := regexp.MustCompile(`https?://\S+`)
	v2Count := 0
	for rows.Next() {
		var usr, reply string
		var skillID *uuid.UUID
		var active bool
		if err := rows.Scan(&usr, &reply, &skillID, &active); err != nil {
			t.Fatalf("scan v2 row: %v", err)
		}
		v2Count++
		if !active || skillID != nil {
			t.Fatalf("bad v2 row flags active=%v skillID=%v usr=%q", active, skillID, usr)
		}
		if strings.Contains(strings.ToLower(reply), "owner") {
			t.Fatalf("v2 reply must use 'tim', not 'owner': %q", reply)
		}
		if phoneRe.MatchString(usr) || phoneRe.MatchString(reply) ||
			emailRe.MatchString(usr) || emailRe.MatchString(reply) ||
			urlRe.MatchString(usr) || urlRe.MatchString(reply) {
			t.Fatalf("PII/URL detected in v2 row usr=%q reply=%q", usr, reply)
		}
	}
	if v2Count != 30 {
		t.Fatalf("expected exactly 30 real_chat_curated_v2 rows, got %d", v2Count)
	}

	// Verify all 5 new KB items exist and are active.
	for _, title := range newKBTitles {
		var active bool
		if err := pool.QueryRow(ctx, `SELECT is_active FROM ai_knowledge_items WHERE agent_id=$1 AND title=$2`, agentID, title).Scan(&active); err != nil || !active {
			t.Fatalf("expected active KB %q, err=%v active=%v", title, err, active)
		}
	}

	// Verify legacy KB conflict fixed.
	var updatedKB string
	if err := pool.QueryRow(ctx, `SELECT content FROM ai_knowledge_items WHERE id=$1`, oldKBID).Scan(&updatedKB); err != nil {
		t.Fatalf("read updated legacy KB: %v", err)
	}
	if strings.Contains(updatedKB, "kebutuhan khusus/nego") || !strings.Contains(updatedKB, "tolak dengan sopan") {
		t.Fatalf("legacy KB conflict not fixed: %q", updatedKB)
	}

	// Verify legacy skill sample_qa conflict fixed.
	var updatedSampleQA string
	if err := pool.QueryRow(ctx, `SELECT sample_qa::text FROM ai_skills WHERE id=$1`, oldSkillID).Scan(&updatedSampleQA); err != nil {
		t.Fatalf("read updated legacy skill: %v", err)
	}
	if strings.Contains(updatedSampleQA, "Ada detail tugasnya") || !strings.Contains(updatedSampleQA, "form pemesanannya") {
		t.Fatalf("legacy skill sample_qa conflict not fixed: %q", updatedSampleQA)
	}

	// Verify 2 new triggered skills exist and are active.
	for _, name := range newSkillNames {
		var mode string
		var active bool
		if err := pool.QueryRow(ctx, `SELECT activation_mode, is_active FROM ai_skills WHERE agent_id=$1 AND name=$2`, agentID, name).Scan(&mode, &active); err != nil || !active || mode != "triggered" {
			t.Fatalf("expected active triggered skill %q, err=%v mode=%q active=%v", name, err, mode, active)
		}
	}

	// Verify retrieveAgentContext across 8 real Jokiin35 scenarios.
	scenarios := []struct {
		query     string
		wantKB    string
		wantSkill string
		wantQA    string
	}{
		{
			query:     "Maaf kak ini amanah kan, boleh bayar tanpa DP?",
			wantKB:    "Kebijakan Trust, DP 20–30%",
			wantSkill: "Penanganan Trust, Penolakan Nego",
			wantQA:    "amanah",
		},
		{
			query:  "Bisa bayar lewat DANA, OVO, atau BCA nggak kak?",
			wantKB: "Kebijakan Trust, DP 20–30%",
			wantQA: "qris",
		},
		{
			query:     "File Word-nya kok berantakan jadi landscape pas dibuka di HP kak?",
			wantKB:    "Kebijakan Revisi, Relayout",
			wantSkill: "Penanganan Revisi, Batasan Scope",
			wantQA:    "laptop",
		},
		{
			query:     "Bisa buat game edukasi pakai Scratch nggak kak?",
			wantKB:    "Layanan Custom di Luar Katalog",
			wantSkill: "Penanganan Trust, Penolakan Nego",
			wantQA:    "scratch",
		},
		{
			query:  "Untuk video animasi kalau biar hemat durasi VO-nya dicepetin atau naskah dipotong?",
			wantKB: "Panduan Teknis Video Animasi",
			wantQA: "efisiensikan",
		},
		{
			query:  "Bedanya cek AI GPTZero sama Turnitin no repo apa ya kak?",
			wantKB: "FAQ Turnitin, Cek AI (GPTZero)",
			wantQA: "gptzero",
		},
		{
			query:     "Kemarin order Bab 1, bisa sekalian minta lanjutin sampai Bab 5 di revisi ini?",
			wantKB:    "Kebijakan Revisi, Relayout",
			wantSkill: "Penanganan Revisi, Batasan Scope",
			wantQA:    "bab 1",
		},
		{
			query:  "Bisa ketemuan COD nggak kak, lokasinya di mana?",
			wantKB: "Kebijakan Trust, DP 20–30%",
			wantQA: "100% online",
		},
	}

	for _, sc := range scenarios {
		ret := srv.retrieveAgentContext(ctx, agentID, "6281234567890@s.whatsapp.net", sc.query, nil)
		if sc.wantKB != "" {
			ok := false
			for _, kb := range ret.MatchedKnowledge {
				if strings.Contains(kb.Title, sc.wantKB) {
					ok = true
					break
				}
			}
			if !ok {
				t.Fatalf("query %q missing KB %q; got=%+v", sc.query, sc.wantKB, ret.MatchedKnowledge)
			}
		}
		if sc.wantSkill != "" {
			ok := false
			for _, sk := range ret.MatchedSkills {
				if strings.Contains(sk.Name, sc.wantSkill) {
					ok = true
					break
				}
			}
			if !ok {
				t.Fatalf("query %q missing Skill %q; got=%+v", sc.query, sc.wantSkill, ret.MatchedSkills)
			}
		}
		if sc.wantQA != "" {
			ok := false
			for _, ex := range ret.MatchedExamples {
				if strings.Contains(strings.ToLower(ex.IdealReply), strings.ToLower(sc.wantQA)) {
					ok = true
					break
				}
			}
			if !ok {
				t.Fatalf("query %q missing QA containing %q; got=%+v", sc.query, sc.wantQA, ret.MatchedExamples)
			}
		}
	}
}
