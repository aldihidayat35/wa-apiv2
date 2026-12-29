package httpapi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClosingChatAndUpfrontToneHelpers(t *testing.T) {
	// Closing ack recognition
	for _, s := range []string{"Ok kk", "Iy kk", "siap kk", "iyaa kak", "noted kak", "aman kk"} {
		reply, ok := isTinyEmojiOrThanksAck(s)
		if !ok || reply != "Siap Kak 🙏" {
			t.Errorf("isTinyEmojiOrThanksAck(%q) = (%q, %v), want ('Siap Kak 🙏', true)", s, reply, ok)
		}
		if strings.Contains(strings.ToLower(reply), "terima kasih") {
			t.Errorf("closing ack reply must NOT contain 'terima kasih': %q", reply)
		}
	}
	if reply, ok := isTinyEmojiOrThanksAck("Makasih kak"); !ok || !strings.Contains(reply, "Sama-sama") {
		t.Errorf("expected Sama-sama for thanks, got (%q, %v)", reply, ok)
	}

	// Non-question vs question statements
	if !isPriorOutboundNonQuestionStatement("Bisa Kak, revisinya aman selesai hari ini paling lambat malam ya Kak") {
		t.Errorf("expected revision ETA statement to be non-question")
	}
	if isPriorOutboundNonQuestionStatement("Untuk deadlinenya kira-kira kapan, Kak?") {
		t.Errorf("expected deadline question NOT to be non-question")
	}
	if isPriorOutboundNonQuestionStatement("Mau lanjut DP sekarang?") {
		t.Errorf("expected DP question NOT to be non-question")
	}

	// Prior closing detection + anti-ping-pong sequence (exact chat 9179 repro)
	if !isPriorOutboundClosingAck("Siap Kak, kami revisi ya 🙏") {
		t.Errorf("expected 'Siap Kak, kami revisi ya 🙏' to be closing ack")
	}
	if !isPriorOutboundClosingAck("🙏") {
		t.Errorf("expected '🙏' to be closing ack")
	}

	r1, send1, _ := resolveClosingAckReply("Ok kk", "Bisa Kak, revisinya aman selesai hari ini paling lambat malam ya Kak", "Siap Kak 🙏")
	if !send1 || r1 != "Siap Kak, kami revisi ya 🙏" {
		t.Errorf("turn 1 closing got (%q, %v), want ('Siap Kak, kami revisi ya 🙏', true)", r1, send1)
	}
	r2, send2, _ := resolveClosingAckReply("Iy kk", r1, "Siap Kak 🙏")
	if !send2 || r2 != "🙏" {
		t.Errorf("turn 2 closing got (%q, %v), want ('🙏', true)", r2, send2)
	}
	r3, send3, _ := resolveClosingAckReply("Ok kk", r2, "Siap Kak 🙏")
	if send3 || r3 != "" {
		t.Errorf("turn 3 closing must end silently, got (%q, %v)", r3, send3)
	}
}

func TestClosingChatMigration0032Idempotent(t *testing.T) {
	_, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()

	migPath := filepath.Join("..", "..", "migrations", "0032_closing_chat_etiquette_and_upfront_payment_tone.sql")
	sqlBytes, err := os.ReadFile(migPath)
	if err != nil {
		t.Fatalf("read migration 0032: %v", err)
	}
	for i := 0; i < 2; i++ {
		if _, err := pool.Exec(ctx, string(sqlBytes)); err != nil {
			t.Fatalf("apply migration 0032 run %d failed: %v", i+1, err)
		}
	}
	var badCount int
	_ = pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM ai_training_examples
		WHERE is_active = TRUE
		  AND ideal_reply ILIKE '%lunas di awal%'
	`).Scan(&badCount)
	if badCount != 0 {
		t.Fatalf("expected 0 active Q&A mentioning 'lunas di awal' after migration 0032, got %d", badCount)
	}
}
