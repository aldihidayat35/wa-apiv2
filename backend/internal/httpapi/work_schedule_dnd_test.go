package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
	"github.com/projekgowa/app/internal/auth"
)

func TestWorkScheduleDNDAndPriorityQueue(t *testing.T) {
	srv, pool, baseGW, _, _ := setupTestServer(t)
	recGW := &recordingTestGateway{WhatsAppGateway: baseGW}
	srv.gw = recGW
	ctx := context.Background()
	loc := srv.businessLocation()
	brandID := srv.ensureDefaultBrand(ctx)

	var prevGlobal, prevDND []byte
	hadGlobal := pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key='global_settings'`).Scan(&prevGlobal) == nil
	hadDND := pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key=$1`, ownerDNDSettingsKey).Scan(&prevDND) == nil

	ownerPhone := "6281277770099"
	ownerNorm := normalizeOwnerWAPhone(ownerPhone)
	gBytes, _ := json.Marshal(map[string]any{
		"owner_wa_number":        ownerPhone,
		"default_dp_percent":     25,
		"default_working_hours":  "Sen-Sab 08:00-21:00 WIB",
		"escalation_triggers":    []string{"complaint", "refund", "payment_dispute", "out_of_policy", "fallback_owner"},
		"escalation_max_retries": 0,
		"owner_call_enabled":     true,
		"owner_call_delay_minutes": 10,
		"owner_call_ring_seconds":  20,
	})
	_, _ = pool.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_at) VALUES ('global_settings', $1::jsonb, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
	`, string(gBytes))

	var ownerID uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE role='owner' AND is_active=TRUE ORDER BY created_at ASC LIMIT 1`).Scan(&ownerID); err != nil {
		t.Fatalf("find owner user: %v", err)
	}
	principal := &auth.Principal{UserID: ownerID, Role: "owner", FullName: "Owner Uji", Email: "owner-dnd@test.local"}

	dev := "dev-dnd-" + uuid.NewString()[:4]
	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, dev, brandID)

	svcID := uuid.New()
	_, err := pool.Exec(ctx, `
		INSERT INTO services (id, brand_id, code, name, category, skill_required, unit, base_price, duration_days, revision_limit, is_fixed_price, is_active)
		VALUES ($1,$2,$3,'Makalah Uji DND','Tugas & Karya Tulis','penulisan','dokumen',25000,2,1,TRUE,TRUE)
	`, svcID, brandID, "DND-MAK-"+uuid.NewString()[:4])
	if err != nil {
		t.Fatalf("insert test service: %v", err)
	}

	var convIDs, custIDs, orderIDs []uuid.UUID
	var escIDs []uuid.UUID
	var remIDs []uuid.UUID

	newCustomer := func(name string) (uuid.UUID, uuid.UUID, string) {
		phone := fmt.Sprintf("62814%08d", time.Now().UnixNano()%100000000)
		jid := phone + "@s.whatsapp.net"
		cid, cvid := uuid.New(), uuid.New()
		_, _ = pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed) VALUES ($1,$2,$3,$4,$5,'dn')`, cid, brandID, jid, phone, name)
		_, _ = pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode, chat_version) VALUES ($1,$2,$3,$4,'auto',1)`, cvid, brandID, dev, cid)
		custIDs = append(custIDs, cid)
		convIDs = append(convIDs, cvid)
		return cid, cvid, jid
	}

	t.Cleanup(func() {
		srv.dndNowFn = nil
		srv.ownerCallStartFn = nil
		srv.ownerCallHangupFn = nil
		for _, rid := range remIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM owner_call_reminders WHERE id=$1`, rid)
		}
		for _, eid := range escIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_escalations WHERE id=$1`, eid)
		}
		for _, oid := range orderIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM order_change_history WHERE order_id=$1`, oid)
			_, _ = pool.Exec(ctx, `DELETE FROM dp_verification_requests WHERE order_id=$1`, oid)
			_, _ = pool.Exec(ctx, `DELETE FROM payments WHERE order_id=$1`, oid)
			_, _ = pool.Exec(ctx, `DELETE FROM provider_events WHERE invoice_code IN (SELECT invoice_code FROM invoices WHERE order_id=$1)`, oid)
			_, _ = pool.Exec(ctx, `DELETE FROM assignments WHERE order_id=$1`, oid)
			_, _ = pool.Exec(ctx, `DELETE FROM invoices WHERE order_id=$1`, oid)
			_, _ = pool.Exec(ctx, `DELETE FROM order_briefs WHERE order_id=$1`, oid)
			_, _ = pool.Exec(ctx, `DELETE FROM quote_versions WHERE order_id=$1`, oid)
			_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE id=$1`, oid)
		}
		for _, cvid := range convIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM messages WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE id=$1`, cvid)
		}
		for _, cid := range custIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, cid)
		}
		_, _ = pool.Exec(ctx, `DELETE FROM brand_devices WHERE device_id=$1`, dev)
		_, _ = pool.Exec(ctx, `DELETE FROM services WHERE id=$1`, svcID)
		if hadGlobal {
			_, _ = pool.Exec(ctx, `UPDATE app_settings SET value=$1::jsonb WHERE key='global_settings'`, string(prevGlobal))
		} else {
			_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key='global_settings'`)
		}
		if hadDND {
			_, _ = pool.Exec(ctx, `UPDATE app_settings SET value=$1::jsonb WHERE key=$2`, string(prevDND), ownerDNDSettingsKey)
		} else {
			_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key=$1`, ownerDNDSettingsKey)
		}
	})

	putDND := func(body map[string]any) ownerDNDDTO {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPut, "/api/v1/settings/dnd", bytes.NewReader(b))
		req = req.WithContext(auth.WithPrincipal(req.Context(), principal))
		rec := httptest.NewRecorder()
		srv.handleUpdateOwnerDND(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT /settings/dnd status=%d body=%s", rec.Code, rec.Body.String())
		}
		var dto ownerDNDDTO
		if err := json.Unmarshal(rec.Body.Bytes(), &dto); err != nil {
			t.Fatalf("decode DND dto: %v", err)
		}
		return dto
	}

	// 1. Smart clock resolution: 01:00–06:00 set at 23:30 WIB -> scheduled for tomorrow 01:00–06:00, wakeup 05:30
	// Use 2026-12-26/27 so test orders naturally rank above any older leftover fixture orders in local test DB.
	baseNight := time.Date(2026, 12, 26, 23, 30, 0, 0, loc)
	srv.dndNowFn = func() time.Time { return baseNight.UTC() }
	dto := putDND(map[string]any{"enabled": true, "start_time": "01:00", "end_time": "06:00", "wakeup_minutes": 30})
	if !dto.Enabled || dto.ActiveNow || !dto.Scheduled || dto.StartAt == nil || dto.EndAt == nil || dto.WakeupAt == nil {
		t.Fatalf("expected scheduled DND for tomorrow, got %+v", dto)
	}
	if sL := dto.StartAt.In(loc); sL.Day() != 27 || sL.Hour() != 1 || sL.Minute() != 0 {
		t.Fatalf("expected start 27 Dec 01:00 WIB, got %s", sL)
	}
	if wL := dto.WakeupAt.In(loc); wL.Day() != 27 || wL.Hour() != 5 || wL.Minute() != 30 {
		t.Fatalf("expected wakeup 27 Dec 05:30 WIB, got %s", wL)
	}

	// Setting 01:00–06:00 at 01:15 WIB -> immediately active!
	inWindow := time.Date(2026, 12, 27, 1, 15, 0, 0, loc)
	srv.dndNowFn = func() time.Time { return inWindow.UTC() }
	dtoActive := putDND(map[string]any{"enabled": true, "start_time": "01:00", "end_time": "06:00", "wakeup_minutes": 30})
	if !dtoActive.Enabled || !dtoActive.ActiveNow || dtoActive.Scheduled {
		t.Fatalf("expected active_now=true when set during 01:15 WIB, got %+v", dtoActive)
	}

	// 2. AI Prompt DND Context
	aiInfo := srv.buildWorkDNDContextForAI(ctx)
	if !aiInfo.DNDActiveOrSoon || !strings.Contains(aiInfo.EarliestAfterDND, "06:00") {
		t.Fatalf("expected AI DND context active with 06:00, got %+v", aiInfo)
	}
	_ = (&ai.WorkDNDInfo{})

	// 3. Mute 10-min auto-call during active DND (leaves reminder pending, 0 calls)
	var callMu sync.Mutex
	callsPlaced := 0
	srv.ownerCallStartFn = func(ctx context.Context, deviceID, target string, testTone bool) (string, error) {
		callMu.Lock()
		callsPlaced++
		n := callsPlaced
		callMu.Unlock()
		return fmt.Sprintf("CALL-DND-%d", n), nil
	}
	srv.ownerCallHangupFn = func(ctx context.Context, deviceID, callID string) error { return nil }

	escID := uuid.New()
	escIDs = append(escIDs, escID)
	cEsc, cvEsc, _ := newCustomer("Klien Eskalasi DND")
	_ = cEsc
	_, _ = pool.Exec(ctx, `
		INSERT INTO ai_escalations (id, brand_id, conversation_id, idempotency_key, reason_category, summary, question, owner_phone_snapshot, status, sent_at)
		VALUES ($1,$2,$3,$4,'unknown_info','Tanya progres','Cek progres',$5,'sent',NOW())
	`, escID, brandID, cvEsc, "esc-dnd-"+uuid.NewString(), ownerNorm)

	remID := uuid.New()
	remIDs = append(remIDs, remID)
	_, _ = pool.Exec(ctx, `
		INSERT INTO owner_call_reminders (id, source_type, source_id, brand_id, conversation_id, owner_phone, device_id, notify_gateway_message_id, summary, sent_at, due_at, status)
		VALUES ($1,'ai_escalation',$2,$3,$4,$5,$6,'GW-REM-1','Tanya progres',NOW()-interval '15 min',NOW()-interval '5 min','pending')
	`, remID, escID, brandID, cvEsc, ownerNorm, dev)

	if got := srv.processDueOwnerCallReminders(ctx); got != 0 {
		t.Fatalf("expected 10-min auto-call muted during DND, got %d", got)
	}
	var remStatus string
	_ = pool.QueryRow(ctx, `SELECT status FROM owner_call_reminders WHERE id=$1`, remID).Scan(&remStatus)
	if remStatus != "pending" {
		t.Fatalf("expected reminder to remain 'pending' while DND muted, got %q", remStatus)
	}

	// 4. Default catalog deadline & Priority Queue sorting + Wake-up call 30m before DND ends
	c1, cv1, _ := newCustomer("Klien Urgent")
	c2, cv2, _ := newCustomer("Klien Default")
	ordUrgent := uuid.New()
	ordDefault := uuid.New()
	orderIDs = append(orderIDs, ordUrgent, ordDefault)
	urgentDL := inWindow.Add(3 * time.Hour).UTC()
	_, _ = pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, conversation_id, order_code, customer_id, service_id, title, status, payment_status, total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount, deadline_at, is_recorded)
		VALUES ($1,$2,$3,'ORD-URG-1',$4,$5,'Makalah Urgent','active','dp_paid',25000,0,25000,30,10000,10000,15000,$6,TRUE)
	`, ordUrgent, brandID, cv1, c1, svcID, urgentDL)
	_, _ = pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, conversation_id, order_code, customer_id, service_id, title, status, payment_status, total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount, deadline_at, is_recorded)
		VALUES ($1,$2,$3,'ORD-DEF-2',$4,$5,'Makalah Default','active','dp_paid',25000,0,25000,30,10000,10000,15000,NULL,TRUE)
	`, ordDefault, brandID, cv2, c2, svcID)

	dl, isDef := srv.ensureOrderDeadlineAt(ctx, ordDefault)
	if dl == nil || !isDef {
		t.Fatalf("expected catalog default deadline for ORD-DEF-2, got dl=%v isDef=%v", dl, isDef)
	}
	if expected := inWindow.Add(48 * time.Hour).UTC(); dl.Sub(expected).Abs() > time.Minute {
		t.Fatalf("expected default deadline ~48h ahead (%s), got %s", expected, *dl)
	}

	qBlock, activeCnt := srv.buildOwnerPriorityQueueBlock(ctx)
	if activeCnt < 2 || !strings.Contains(qBlock, "ORD-URG-1") || !strings.Contains(qBlock, "ORD-DEF-2") || !strings.Contains(qBlock, "(default katalog)") {
		t.Fatalf("unexpected priority queue block (cnt=%d):\n%s", activeCnt, qBlock)
	}
	if strings.Index(qBlock, "ORD-URG-1") > strings.Index(qBlock, "ORD-DEF-2") {
		t.Fatalf("expected ORD-URG-1 listed before ORD-DEF-2:\n%s", qBlock)
	}

	// At 05:25 WIB -> wakeup MUST NOT fire yet
	srv.dndNowFn = func() time.Time { return time.Date(2026, 12, 27, 5, 25, 0, 0, loc).UTC() }
	if fired := srv.processOwnerDNDWatchdog(ctx); fired {
		t.Fatalf("expected wakeup NOT to fire at 05:25 WIB")
	}

	// At 05:31 WIB -> wakeup MUST fire ONCE (1 WA voice call + 1 WA summary)
	recGW.reset()
	srv.dndNowFn = func() time.Time { return time.Date(2026, 12, 27, 5, 31, 0, 0, loc).UTC() }
	if fired := srv.processOwnerDNDWatchdog(ctx); !fired {
		t.Fatalf("expected wakeup to fire at 05:31 WIB")
	}
	if fired2 := srv.processOwnerDNDWatchdog(ctx); fired2 {
		t.Fatalf("expected wakeup idempotency (no second call at 05:31 WIB)")
	}
	callMu.Lock()
	gotCalls := callsPlaced
	callMu.Unlock()
	if gotCalls != 1 {
		t.Fatalf("expected exactly 1 wake-up call, got %d", gotCalls)
	}
	texts, _ := recGW.snapshot()
	foundWakeupMsg := false
	for _, m := range texts {
		if strings.Contains(m.To, ownerNorm) && strings.Contains(m.Body, "PENGINGAT SIAP KERJA") &&
			strings.Contains(m.Body, "ORD-URG-1") && strings.Contains(m.Body, "ORD-DEF-2") {
			foundWakeupMsg = true
			break
		}
	}
	if !foundWakeupMsg {
		t.Fatalf("expected wake-up WA summary to Owner with priority queue, got %+v", texts)
	}

	// Past 06:00 WIB -> auto-expires DND and unmutes 10-min auto-call!
	srv.dndNowFn = func() time.Time { return time.Date(2026, 12, 27, 6, 1, 0, 0, loc).UTC() }
	_, activeAfter, _ := srv.resolveEffectiveDND(ctx, srv.dndNow())
	if activeAfter {
		t.Fatalf("expected DND to auto-expire past 06:00 WIB")
	}
	if stAfter := srv.loadOwnerDNDState(ctx); stAfter.Enabled {
		t.Fatalf("expected stored DND enabled=false after auto-expiry")
	}
	if got := srv.processDueOwnerCallReminders(ctx); got < 1 {
		t.Fatalf("expected muted reminder to dial once DND ended, got %d", got)
	}
	var afterRemStatus string
	_ = pool.QueryRow(ctx, `SELECT status FROM owner_call_reminders WHERE id=$1`, remID).Scan(&afterRemStatus)
	if afterRemStatus != "called" {
		t.Fatalf("expected reminder %s status='called' after DND ended, got %q", remID, afterRemStatus)
	}

	// 5. Patching deadline & Cancelling active order trigger Owner priority queue WA updates
	recGW.reset()
	newDL := time.Date(2026, 12, 27, 10, 0, 0, 0, loc).UTC()
	pb, _ := json.Marshal(map[string]any{"deadline_at": newDL.Format(time.RFC3339)})
	pReq := httptest.NewRequest(http.MethodPatch, "/api/v1/orders/"+ordDefault.String(), bytes.NewReader(pb))
	pRctx := chi.NewRouteContext()
	pRctx.URLParams.Add("id", ordDefault.String())
	pReq = pReq.WithContext(context.WithValue(auth.WithPrincipal(pReq.Context(), principal), chi.RouteCtxKey, pRctx))
	pRec := httptest.NewRecorder()
	srv.handlePatchOrderDetails(pRec, pReq)
	if pRec.Code != http.StatusOK {
		t.Fatalf("PATCH deadline failed: %d %s", pRec.Code, pRec.Body.String())
	}
	texts, _ = recGW.snapshot()
	foundPatchUpdate := false
	for _, m := range texts {
		if strings.Contains(m.To, ownerNorm) && strings.Contains(m.Body, "Update Deadline: ORD-DEF-2") && strings.Contains(m.Body, "PRIORITAS DEADLINE") {
			foundPatchUpdate = true
			break
		}
	}
	if !foundPatchUpdate {
		t.Fatalf("expected Owner WA queue update after deadline patch, got %+v", texts)
	}

	recGW.reset()
	cb, _ := json.Marshal(map[string]any{"reason": "Uji batal", "notify_customer": false})
	cReq := httptest.NewRequest(http.MethodPost, "/api/v1/orders/"+ordUrgent.String()+"/cancel", bytes.NewReader(cb))
	cRctx := chi.NewRouteContext()
	cRctx.URLParams.Add("id", ordUrgent.String())
	cReq = cReq.WithContext(context.WithValue(auth.WithPrincipal(cReq.Context(), principal), chi.RouteCtxKey, cRctx))
	cRec := httptest.NewRecorder()
	srv.handleCancelOrder(cRec, cReq)
	if cRec.Code != http.StatusOK {
		t.Fatalf("POST cancel failed: %d %s", cRec.Code, cRec.Body.String())
	}
	texts, _ = recGW.snapshot()
	foundCancelUpdate := false
	for _, m := range texts {
		if strings.Contains(m.To, ownerNorm) && strings.Contains(m.Body, "Pesanan Dibatalkan: ORD-URG-1") && strings.Contains(m.Body, "PRIORITAS DEADLINE") {
			foundCancelUpdate = true
			break
		}
	}
	if !foundCancelUpdate {
		t.Fatalf("expected Owner WA queue update after cancel, got %+v", texts)
	}
}
