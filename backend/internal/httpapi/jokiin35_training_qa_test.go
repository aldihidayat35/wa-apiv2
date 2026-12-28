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

func TestJokiin35RealChatTrainingExamples(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()
	brandID := uuid.MustParse("00000000-0000-4000-8000-000000000101")

	var agentID uuid.UUID
	createdAgent := false
	if err := pool.QueryRow(ctx, `SELECT id FROM ai_agents WHERE brand_id=$1 AND is_active=TRUE ORDER BY created_at ASC LIMIT 1`, brandID).Scan(&agentID); err != nil {
		agentID = uuid.New()
		if _, err := pool.Exec(ctx, `INSERT INTO ai_agents (id, brand_id, name, system_prompt, is_active) VALUES ($1,$2,'Test Akademik Agent','Test prompt',TRUE)`, agentID, brandID); err != nil {
			t.Fatalf("insert test agent: %v", err)
		}
		createdAgent = true
	}

	var preCount int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*)::int FROM ai_training_examples WHERE agent_id=$1 AND source='real_chat_curated'`, agentID).Scan(&preCount)

	t.Cleanup(func() {
		if preCount == 0 {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_training_examples WHERE agent_id=$1 AND source='real_chat_curated'`, agentID)
		}
		if createdAgent {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_agents WHERE id=$1`, agentID)
		}
	})

	migPath := filepath.Join("..", "..", "migrations", "0020_jokiin35_real_chat_training_examples.sql")
	migSQL, err := os.ReadFile(migPath)
	if err != nil {
		t.Fatalf("read migration 0020: %v", err)
	}
	for run := 1; run <= 2; run++ {
		if _, err := pool.Exec(ctx, string(migSQL)); err != nil {
			t.Fatalf("execute migration 0020 run %d: %v", run, err)
		}
	}

	rows, err := pool.Query(ctx, `
		SELECT user_message, ideal_reply, skill_id, is_active
		FROM ai_training_examples
		WHERE agent_id=$1 AND source='real_chat_curated'
	`, agentID)
	if err != nil {
		t.Fatalf("query real_chat_curated rows: %v", err)
	}
	defer rows.Close()

	phoneRe := regexp.MustCompile(`\b(?:\+?62|0)8\d{7,12}\b`)
	emailRe := regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	urlRe := regexp.MustCompile(`https?://\S+`)

	count := 0
	for rows.Next() {
		var usr, reply string
		var skillID *uuid.UUID
		var active bool
		if err := rows.Scan(&usr, &reply, &skillID, &active); err != nil {
			t.Fatalf("scan row: %v", err)
		}
		count++
		if !active {
			t.Fatalf("expected active row for %q", usr)
		}
		if skillID != nil {
			t.Fatalf("expected NULL skill_id to avoid retrieval score bias for %q, got %v", usr, *skillID)
		}
		if strings.Contains(strings.ToLower(reply), "owner") {
			t.Fatalf("ideal_reply must say 'tim' instead of 'owner' for %q: %q", usr, reply)
		}
		if phoneRe.MatchString(usr) || phoneRe.MatchString(reply) ||
			emailRe.MatchString(usr) || emailRe.MatchString(reply) ||
			urlRe.MatchString(usr) || urlRe.MatchString(reply) {
			t.Fatalf("PII/URL detected in QA row usr=%q reply=%q", usr, reply)
		}
	}
	if count != 50 {
		t.Fatalf("expected exactly 50 real_chat_curated rows, got %d", count)
	}

	// Verify retrieveAgentContext surfaces the right curated Q&A across 6 real queries.
	retCases := []struct {
		query    string
		wantSub  string
		desc     string
	}{
		{"harga pembuatan jurnal ilmiah berapa kak", "65.000", "jurnal = artikel"},
		{"mau tukar template jurnal pakai free revisi bisa?", "relayout", "relayout != free revisi"},
		{"bisa kurang nggak kak harganya nego dikit", "belum bisa nego", "tolak nego sopan"},
		{"ada portofolio contoh hasil sebelumnya kak?", "private client", "privasi portofolio"},
		{"bisa rapikan dokumen daftar isi sama mendeley?", "kirim filenya", "custom rapikan"},
		{"video animasi 5 menit berapa harganya kak?", "250.000", "animasi 5 menit"},
	}
	for _, tc := range retCases {
		res := srv.retrieveAgentContext(ctx, agentID, "6281234567890@s.whatsapp.net", tc.query, nil)
		found := false
		for _, ex := range res.MatchedExamples {
			if strings.Contains(strings.ToLower(ex.IdealReply), strings.ToLower(tc.wantSub)) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("retrieveAgentContext(%q) [%s] missed %q; got=%+v", tc.query, tc.desc, tc.wantSub, res.MatchedExamples)
		}
	}
}
