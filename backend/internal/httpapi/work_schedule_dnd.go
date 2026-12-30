package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/gateway"
	"github.com/projekgowa/app/internal/ws"
)

const (
	ownerDNDSettingsKey       = "owner_work_dnd"
	defaultDNDWakeupMinutes   = 30
	deadlineSourceClient      = "client"
	deadlineSourceCatalogDef  = "catalog_default"
	maxDNDDurationHours       = 48
	minDNDDurationMinutes     = 15
	maxDNDQuickDurationMinute = 1440
)

type ownerDNDState struct {
	Enabled         bool       `json:"enabled"`
	StartAt         *time.Time `json:"start_at,omitempty"`
	EndAt           *time.Time `json:"end_at,omitempty"`
	Reason          string     `json:"reason,omitempty"`
	WakeupMinutes   int        `json:"wakeup_minutes"`
	WakeupCallSent  bool       `json:"wakeup_call_sent"`
	WakeupCalledAt  *time.Time `json:"wakeup_called_at,omitempty"`
	WakeupCallID    string     `json:"wakeup_call_id,omitempty"`
	WakeupLastError string     `json:"wakeup_last_error,omitempty"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type ownerDNDDTO struct {
	Enabled           bool       `json:"enabled"`
	ActiveNow         bool       `json:"active_now"`
	Scheduled         bool       `json:"scheduled"`
	StartAt           *time.Time `json:"start_at,omitempty"`
	EndAt             *time.Time `json:"end_at,omitempty"`
	WakeupAt          *time.Time `json:"wakeup_at,omitempty"`
	Reason            string     `json:"reason,omitempty"`
	WakeupMinutes     int        `json:"wakeup_minutes"`
	WakeupCallSent    bool       `json:"wakeup_call_sent"`
	WakeupCalledAt    *time.Time `json:"wakeup_called_at,omitempty"`
	WakeupCallID      string     `json:"wakeup_call_id,omitempty"`
	WakeupLastError   string     `json:"wakeup_last_error,omitempty"`
	Timezone          string     `json:"timezone"`
	ServerNow         time.Time  `json:"server_now"`
	ActiveOrdersCount int        `json:"active_orders_count"`
}

var (
	dndClockRe      = regexp.MustCompile(`^([01]?\d|2[0-3]):([0-5]\d)$`)
	dlDaysRe        = regexp.MustCompile(`(?i)(\d{1,2})\s*hari`)
	dlHoursRe       = regexp.MustCompile(`(?i)(\d{1,2})\s*jam`)
	dlClockHintRe   = regexp.MustCompile(`(?i)(?:jam|pukul|pkl\.?)\s*([01]?\d|2[0-3])(?:[:.](\d{2}))?`)
	dlDateSlashRe   = regexp.MustCompile(`(?i)\b([0-3]?\d)[/\-]([01]?\d)(?:[/\-](20\d{2}))?\b`)
	indonesianDays  = [...]string{"Minggu", "Senin", "Selasa", "Rabu", "Kamis", "Jumat", "Sabtu"}
	indonesianMons  = [...]string{"", "Jan", "Feb", "Mar", "Apr", "Mei", "Jun", "Jul", "Agu", "Sep", "Okt", "Nov", "Des"}
)

func (s *Server) dndNow() time.Time {
	if s.dndNowFn != nil {
		return s.dndNowFn().UTC()
	}
	return time.Now().UTC()
}

func (s *Server) businessLocation() *time.Location {
	if s.cfg != nil && s.cfg.Location != nil {
		return s.cfg.Location
	}
	loc, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		return time.FixedZone("WIB", 7*3600)
	}
	return loc
}

func (s *Server) businessTZLabel(loc *time.Location) string {
	if loc == nil {
		loc = s.businessLocation()
	}
	name, offset := time.Now().In(loc).Zone()
	if name == "WIB" || offset == 7*3600 {
		return "WIB"
	}
	if name == "WITA" || offset == 8*3600 {
		return "WITA"
	}
	if name == "WIT" || offset == 9*3600 {
		return "WIT"
	}
	if name != "" {
		return name
	}
	return "WIB"
}

func formatIndoDateTime(t time.Time, loc *time.Location, includeDay bool) string {
	local := t.In(loc)
	dayName := indonesianDays[int(local.Weekday())]
	mon := indonesianMons[int(local.Month())]
	tz := "WIB"
	if name, off := local.Zone(); name != "" {
		if off == 7*3600 {
			tz = "WIB"
		} else if off == 8*3600 {
			tz = "WITA"
		} else if off == 9*3600 {
			tz = "WIT"
		} else {
			tz = name
		}
	}
	if includeDay {
		return fmt.Sprintf("%s, %d %s %d %02d:%02d %s", dayName, local.Day(), mon, local.Year(), local.Hour(), local.Minute(), tz)
	}
	return fmt.Sprintf("%d %s %02d:%02d %s", local.Day(), mon, local.Hour(), local.Minute(), tz)
}

func (s *Server) loadOwnerDNDState(ctx context.Context) ownerDNDState {
	st := ownerDNDState{WakeupMinutes: defaultDNDWakeupMinutes}
	if s.pool == nil {
		return st
	}
	var raw []byte
	if err := s.pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key = $1`, ownerDNDSettingsKey).Scan(&raw); err != nil || len(raw) == 0 {
		return st
	}
	_ = json.Unmarshal(raw, &st)
	if st.WakeupMinutes <= 0 {
		st.WakeupMinutes = defaultDNDWakeupMinutes
	} else if st.WakeupMinutes < 5 {
		st.WakeupMinutes = 5
	} else if st.WakeupMinutes > 120 {
		st.WakeupMinutes = 120
	}
	return st
}

func (s *Server) saveOwnerDNDState(ctx context.Context, st ownerDNDState) error {
	if s.pool == nil {
		return nil
	}
	if st.WakeupMinutes <= 0 {
		st.WakeupMinutes = defaultDNDWakeupMinutes
	}
	st.UpdatedAt = s.dndNow()
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_at)
		VALUES ($1, $2::jsonb, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
	`, ownerDNDSettingsKey, string(b))
	if err == nil && s.hub != nil {
		s.hub.BroadcastToRoles(ws.Event{
			Type: "dnd.updated",
			Payload: map[string]any{
				"enabled": st.Enabled,
				"ts":      st.UpdatedAt.UnixMilli(),
			},
		}, "owner")
	}
	return err
}

func (s *Server) resolveEffectiveDND(ctx context.Context, now time.Time) (st ownerDNDState, activeNow bool, scheduled bool) {
	st = s.loadOwnerDNDState(ctx)
	if !st.Enabled || st.EndAt == nil {
		return st, false, false
	}
	if !now.Before(*st.EndAt) {
		st.Enabled = false
		_ = s.saveOwnerDNDState(ctx, st)
		return st, false, false
	}
	start := now
	if st.StartAt != nil {
		start = *st.StartAt
	}
	activeNow = !now.Before(start) && now.Before(*st.EndAt)
	scheduled = now.Before(start) && start.Before(*st.EndAt)
	return st, activeNow, scheduled
}

func (s *Server) buildOwnerDNDDTO(ctx context.Context) ownerDNDDTO {
	now := s.dndNow()
	loc := s.businessLocation()
	st, activeNow, scheduled := s.resolveEffectiveDND(ctx, now)
	var wakeupAt *time.Time
	if st.Enabled && st.EndAt != nil {
		start := now
		if st.StartAt != nil {
			start = *st.StartAt
		}
		wakeMin := st.WakeupMinutes
		if wakeMin <= 0 {
			wakeMin = defaultDNDWakeupMinutes
		}
		if st.EndAt.Sub(start) >= time.Duration(wakeMin)*time.Minute {
			w := st.EndAt.Add(-time.Duration(wakeMin) * time.Minute).UTC()
			wakeupAt = &w
		}
	}
	activeCount := 0
	if s.pool != nil {
		_ = s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM orders WHERE status = 'active' AND is_recorded = TRUE`).Scan(&activeCount)
	}
	return ownerDNDDTO{
		Enabled:           st.Enabled,
		ActiveNow:         activeNow,
		Scheduled:         scheduled,
		StartAt:           st.StartAt,
		EndAt:             st.EndAt,
		WakeupAt:          wakeupAt,
		Reason:            st.Reason,
		WakeupMinutes:     st.WakeupMinutes,
		WakeupCallSent:    st.WakeupCallSent,
		WakeupCalledAt:    st.WakeupCalledAt,
		WakeupCallID:      st.WakeupCallID,
		WakeupLastError:   st.WakeupLastError,
		Timezone:          s.businessTZLabel(loc),
		ServerNow:         now,
		ActiveOrdersCount: activeCount,
	}
}

func parseDNDClockOnDay(raw string, day time.Time, loc *time.Location) (h, m int, isClock bool, fullTime time.Time, ok bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, 0, false, time.Time{}, false
	}
	if match := dndClockRe.FindStringSubmatch(s); len(match) == 3 {
		h, _ = strconv.Atoi(match[1])
		m, _ = strconv.Atoi(match[2])
		ft := time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, loc)
		return h, m, true, ft, true
	}
	if ts, err := time.Parse(time.RFC3339, s); err == nil {
		return 0, 0, false, ts.UTC(), true
	}
	return 0, 0, false, time.Time{}, false
}

func (s *Server) handleGetOwnerDND(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.buildOwnerDNDDTO(r.Context()))
}

func (s *Server) handleUpdateOwnerDND(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	var req struct {
		Enabled         bool   `json:"enabled"`
		DurationMinutes *int   `json:"duration_minutes"`
		StartTime       string `json:"start_time"`
		EndTime         string `json:"end_time"`
		Reason          string `json:"reason"`
		WakeupMinutes   *int   `json:"wakeup_minutes"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json", "message": "Format JSON tidak valid"})
		return
	}

	ctx := r.Context()
	if !req.Enabled {
		st := s.loadOwnerDNDState(ctx)
		st.Enabled = false
		st.StartAt = nil
		st.EndAt = nil
		st.WakeupCallSent = false
		st.WakeupCalledAt = nil
		st.WakeupCallID = ""
		st.WakeupLastError = ""
		if err := s.saveOwnerDNDState(ctx, st); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": "Gagal menyimpan status DND"})
			return
		}
		s.audit(ctx, actor, "owner.dnd_disabled", "app_settings", ownerDNDSettingsKey, nil)
		writeJSON(w, http.StatusOK, s.buildOwnerDNDDTO(ctx))
		return
	}

	now := s.dndNow()
	loc := s.businessLocation()
	localNow := now.In(loc)

	wakeMin := defaultDNDWakeupMinutes
	if req.WakeupMinutes != nil {
		wakeMin = *req.WakeupMinutes
	}
	if wakeMin < 5 {
		wakeMin = 5
	} else if wakeMin > 120 {
		wakeMin = 120
	}

	var startUTC, endUTC time.Time
	if req.DurationMinutes != nil && *req.DurationMinutes > 0 {
		dur := *req.DurationMinutes
		if dur < minDNDDurationMinutes || dur > maxDNDQuickDurationMinute {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_duration", "message": "Durasi DND harus antara 15 menit sampai 24 jam"})
			return
		}
		startUTC = now
		endUTC = now.Add(time.Duration(dur) * time.Minute)
	} else {
		_, _, endIsClock, parsedEnd, endOK := parseDNDClockOnDay(req.EndTime, localNow, loc)
		if !endOK {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_end_time", "message": "Jam selesai DND wajib diisi (format HH:MM)"})
			return
		}
		startLocal := localNow
		startIsClock := false
		if strings.TrimSpace(req.StartTime) != "" {
			_, _, sc, parsedStart, startOK := parseDNDClockOnDay(req.StartTime, localNow, loc)
			if !startOK {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_start_time", "message": "Format jam mulai DND tidak valid (gunakan HH:MM)"})
				return
			}
			startIsClock = sc
			startLocal = parsedStart.In(loc)
		}
		endLocal := parsedEnd.In(loc)

		if endIsClock && startIsClock {
			if !endLocal.After(startLocal) {
				endLocal = endLocal.Add(24 * time.Hour)
			}
			if !endLocal.After(localNow) {
				startLocal = startLocal.Add(24 * time.Hour)
				endLocal = endLocal.Add(24 * time.Hour)
			}
		} else if endIsClock {
			if !endLocal.After(startLocal) {
				endLocal = endLocal.Add(24 * time.Hour)
			}
		}
		startUTC = startLocal.UTC()
		endUTC = endLocal.UTC()
	}

	if !endUTC.After(now) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "end_in_past", "message": "Jam selesai DND harus di masa depan"})
		return
	}
	if endUTC.Sub(startUTC) > maxDNDDurationHours*time.Hour {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "duration_too_long", "message": "Durasi DND maksimal 48 jam"})
		return
	}

	reason := truncateOwnerCallRunes(req.Reason, 120)
	st := ownerDNDState{
		Enabled:         true,
		StartAt:         &startUTC,
		EndAt:           &endUTC,
		Reason:          reason,
		WakeupMinutes:   wakeMin,
		WakeupCallSent:  false,
		WakeupCalledAt:  nil,
		WakeupCallID:    "",
		WakeupLastError: "",
	}
	if err := s.saveOwnerDNDState(ctx, st); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": "Gagal menyimpan mode DND"})
		return
	}
	s.audit(ctx, actor, "owner.dnd_enabled", "app_settings", ownerDNDSettingsKey, map[string]any{
		"start_at":       startUTC,
		"end_at":         endUTC,
		"wakeup_minutes": wakeMin,
		"reason":         reason,
	})
	writeJSON(w, http.StatusOK, s.buildOwnerDNDDTO(ctx))
}

func (s *Server) buildWorkDNDContextForAI(ctx context.Context) *ai.WorkDNDInfo {
	now := s.dndNow()
	loc := s.businessLocation()
	info := &ai.WorkDNDInfo{
		NowLocal:        formatIndoDateTime(now, loc, true),
		Timezone:        s.businessTZLabel(loc),
		DNDActiveOrSoon: false,
	}
	st, activeNow, scheduled := s.resolveEffectiveDND(ctx, now)
	if (activeNow || scheduled) && st.EndAt != nil {
		start := now
		if st.StartAt != nil {
			start = *st.StartAt
		}
		info.DNDActiveOrSoon = true
		info.DNDActiveNow = activeNow
		info.DNDStartLocal = formatIndoDateTime(start, loc, true)
		info.DNDEndLocal = formatIndoDateTime(*st.EndAt, loc, true)
		info.EarliestAfterDND = formatIndoDateTime(*st.EndAt, loc, true)
	}
	return info
}

func (s *Server) sendOwnerWATextDirect(ctx context.Context, brandID *uuid.UUID, preferredDev, ownerPhone, message string) (usedDev, msgID string, err error) {
	ownerPhone = normalizeOwnerWAPhone(ownerPhone)
	if ownerPhone == "" {
		return "", "", fmt.Errorf("nomor WA owner belum diatur")
	}
	ownerJID := ownerPhone + "@s.whatsapp.net"
	dev := strings.TrimSpace(preferredDev)
	if dev == "" && brandID != nil && *brandID != uuid.Nil {
		if devs := s.listDeviceIDsForBrand(ctx, *brandID); len(devs) > 0 {
			dev = devs[0]
		}
	}
	if dev == "" && s.pool != nil {
		_ = s.pool.QueryRow(ctx, `SELECT device_id FROM brand_devices ORDER BY device_id ASC LIMIT 1`).Scan(&dev)
	}
	if live, ok := s.liveGOWA(); ok {
		dev = s.resolveLiveSendDevice(ctx, live, dev)
		code, raw, serr := live.ProxyJSON(ctx, http.MethodPost, "/send/message", dev, map[string]any{
			"phone":   ownerJID,
			"message": message,
		})
		if serr != nil {
			return dev, "", serr
		}
		if code < 200 || code >= 300 {
			return dev, "", errString(string(raw))
		}
		var parsed struct {
			Results struct {
				MessageID string `json:"message_id"`
			} `json:"results"`
		}
		_ = json.Unmarshal(raw, &parsed)
		return dev, parsed.Results.MessageID, nil
	}
	if dev == "" && s.cfg != nil {
		dev = s.cfg.GowaDeviceID
	}
	resp, serr := s.gw.SendText(ctx, gateway.SendTextRequest{To: ownerJID, Body: message})
	if serr != nil {
		return dev, "", serr
	}
	return dev, resp.GatewayMessageID, nil
}

// processOwnerDNDWatchdog auto-expires finished DND windows and triggers the single WA wake-up call
// plus priority queue & pending-items summary exactly wakeup_minutes (default 30) before EndAt.
func (s *Server) processOwnerDNDWatchdog(ctx context.Context) bool {
	s.dndMu.Lock()
	defer s.dndMu.Unlock()
	if s.pool == nil {
		return false
	}

	now := s.dndNow()
	st, _, _ := s.resolveEffectiveDND(ctx, now)
	if !st.Enabled || st.EndAt == nil || st.WakeupCallSent {
		return false
	}
	start := now
	if st.StartAt != nil {
		start = *st.StartAt
	}
	wakeMin := st.WakeupMinutes
	if wakeMin <= 0 {
		wakeMin = defaultDNDWakeupMinutes
	}
	if st.EndAt.Sub(start) < time.Duration(wakeMin)*time.Minute {
		return false
	}
	wakeupAt := st.EndAt.Add(-time.Duration(wakeMin) * time.Minute)
	if now.Before(wakeupAt) || !now.Before(*st.EndAt) {
		return false
	}

	// Mark sent immediately BEFORE calling WA to guarantee idempotency across concurrent ticks.
	st.WakeupCallSent = true
	if err := s.saveOwnerDNDState(ctx, st); err != nil {
		slog.Warn("dnd.wakeup_mark_failed", "err", err)
		return false
	}

	gcfg := s.loadGlobalSettings(ctx)
	ownerPhone := normalizeOwnerWAPhone(gcfg.OwnerWANumber)
	if ownerPhone == "" {
		st.WakeupLastError = "Nomor WhatsApp Owner belum diatur di Pengaturan Global."
		_ = s.saveOwnerDNDState(ctx, st)
		return true
	}

	loc := s.businessLocation()
	endLocal := formatIndoDateTime(*st.EndAt, loc, false)

	var pendingDP, pendingRev, pendingEsc int
	_ = s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM dp_verification_requests WHERE status = 'pending'`).Scan(&pendingDP)
	_ = s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM revision_approval_requests WHERE status = 'pending'`).Scan(&pendingRev)
	_ = s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM ai_escalations WHERE status = 'sent' AND resolved_at IS NULL`).Scan(&pendingEsc)

	queueBlock, _ := s.buildOwnerPriorityQueueBlock(ctx)
	var msg strings.Builder
	msg.WriteString(fmt.Sprintf("⏰ *PENGINGAT SIAP KERJA (%d MENIT LAGI DND BERAKHIR)*\n\n", wakeMin))
	msg.WriteString(fmt.Sprintf("• Mode DND berakhir: *%s*\n", endLocal))
	if st.Reason != "" {
		msg.WriteString(fmt.Sprintf("• Catatan: %s\n", st.Reason))
	}
	msg.WriteString(fmt.Sprintf("• Menunggu cek Anda: *%d* verifikasi bayar • *%d* revisi • *%d* eskalasi AI\n\n", pendingDP, pendingRev, pendingEsc))
	msg.WriteString(queueBlock)

	var defaultBrand *uuid.UUID
	var bID uuid.UUID
	if s.pool.QueryRow(ctx, `SELECT id FROM brands WHERE is_default = TRUE LIMIT 1`).Scan(&bID) == nil {
		defaultBrand = &bID
	}
	dev := s.resolveOwnerCallDevice(ctx, "", defaultBrand)
	if _, _, werr := s.sendOwnerWATextDirect(ctx, defaultBrand, dev, ownerPhone, msg.String()); werr != nil {
		slog.Warn("dnd.wakeup_summary_send_failed", "err", werr)
	}

	callID, callErr := s.invokeOwnerCallStart(ctx, dev, ownerPhone, false)
	calledAt := now
	st.WakeupCalledAt = &calledAt
	if callErr != nil {
		st.WakeupLastError = callErr.Error()
		slog.Warn("dnd.wakeup_call_failed", "owner_phone_tail", phoneTail(ownerPhone), "err", callErr)
	} else {
		st.WakeupCallID = callID
		st.WakeupLastError = ""
		slog.Info("dnd.wakeup_call_initiated", "owner_phone_tail", phoneTail(ownerPhone), "call_id", callID, "end_at", st.EndAt.Format(time.RFC3339))
		s.scheduleAutoHangup(dev, callID, gcfg.OwnerCallRingSeconds)
		if s.hub != nil {
			s.hub.BroadcastToRoles(ws.Event{
				Type: "owner.call_started",
				Payload: map[string]any{
					"device_id":    dev,
					"call_id":      callID,
					"source":       "dnd_wakeup",
					"ring_seconds": gcfg.OwnerCallRingSeconds,
				},
			}, "owner")
		}
	}
	_ = s.saveOwnerDNDState(ctx, st)

	if defaultBrand != nil {
		s.notifyOwnersEscalation(ctx, *defaultBrand,
			fmt.Sprintf("Pengingat %d Menit Sebelum DND Berakhir", wakeMin),
			fmt.Sprintf("DND berakhir %s • %d verifikasi bayar, %d revisi, %d eskalasi menunggu.", endLocal, pendingDP, pendingRev, pendingEsc),
			"dnd-wakeup-"+st.EndAt.Format("200601021504"))
	}
	return true
}

func (s *Server) parseIndonesianDeadlineText(raw string, baseNow time.Time) (time.Time, bool) {
	text := strings.ToLower(strings.TrimSpace(raw))
	if text == "" {
		return time.Time{}, false
	}
	loc := s.businessLocation()
	localNow := baseNow.In(loc)

	hasClock := false
	hour, minute := 17, 0
	if m := dlClockHintRe.FindStringSubmatch(text); len(m) >= 2 {
		if h, err := strconv.Atoi(m[1]); err == nil {
			hour = h
			minute = 0
			if len(m) >= 3 && m[2] != "" {
				if mn, err2 := strconv.Atoi(m[2]); err2 == nil {
					minute = mn
				}
			}
			hasClock = true
		}
	}
	if strings.Contains(text, "malam") && hasClock && hour >= 1 && hour <= 11 {
		hour += 12
	}
	if strings.Contains(text, "sore") && hasClock && hour >= 1 && hour <= 7 {
		hour += 12
	}
	if strings.Contains(text, "siang") && hasClock && hour >= 1 && hour <= 4 {
		hour += 12
	}

	if strings.Contains(text, "lusa") {
		d := localNow.AddDate(0, 0, 2)
		return time.Date(d.Year(), d.Month(), d.Day(), hour, minute, 0, 0, loc).UTC(), true
	}
	if strings.Contains(text, "besok") {
		d := localNow.AddDate(0, 0, 1)
		return time.Date(d.Year(), d.Month(), d.Day(), hour, minute, 0, 0, loc).UTC(), true
	}
	if strings.Contains(text, "hari ini") || strings.Contains(text, "malam ini") || strings.Contains(text, "sore ini") {
		if !hasClock {
			if strings.Contains(text, "malam ini") {
				hour = 21
			} else if strings.Contains(text, "sore ini") {
				hour = 17
			}
		}
		res := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), hour, minute, 0, 0, loc)
		if !res.After(localNow) {
			res = localNow.Add(3 * time.Hour)
		}
		return res.UTC(), true
	}
	if m := dlDateSlashRe.FindStringSubmatch(text); len(m) >= 3 {
		day, err1 := strconv.Atoi(m[1])
		mon, err2 := strconv.Atoi(m[2])
		yr := localNow.Year()
		if len(m) >= 4 && m[3] != "" {
			if y, err3 := strconv.Atoi(m[3]); err3 == nil {
				yr = y
			}
		}
		if err1 == nil && err2 == nil && day >= 1 && day <= 31 && mon >= 1 && mon <= 12 {
			res := time.Date(yr, time.Month(mon), day, hour, minute, 0, 0, loc)
			if res.Before(localNow.Add(-24*time.Hour)) && (len(m) < 4 || m[3] == "") {
				res = res.AddDate(1, 0, 0)
			}
			return res.UTC(), true
		}
	}
	if m := dlDaysRe.FindStringSubmatch(text); len(m) == 2 {
		if days, err := strconv.Atoi(m[1]); err == nil && days > 0 && days <= 90 {
			return baseNow.Add(time.Duration(days) * 24 * time.Hour).UTC(), true
		}
	}
	if m := dlHoursRe.FindStringSubmatch(text); len(m) == 2 {
		if hrs, err := strconv.Atoi(m[1]); err == nil && hrs > 0 && hrs <= 168 {
			return baseNow.Add(time.Duration(hrs) * time.Hour).UTC(), true
		}
	}
	if hasClock {
		res := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), hour, minute, 0, 0, loc)
		if !res.After(localNow) {
			res = res.AddDate(0, 0, 1)
		}
		return res.UTC(), true
	}
	return time.Time{}, false
}

// ensureOrderDeadlineAt guarantees an active order has deadline_at populated (preferring client deadline,
// otherwise falling back to services.duration_days, shifting out of any active/scheduled DND window).
func (s *Server) ensureOrderDeadlineAt(ctx context.Context, orderID uuid.UUID) (*time.Time, bool) {
	if s.pool == nil || orderID == uuid.Nil {
		return nil, false
	}
	var (
		existingDL *time.Time
		rawForm    []byte
		durDays    int
	)
	err := s.pool.QueryRow(ctx, `
		SELECT o.deadline_at, COALESCE(o.form_data, '{}'::jsonb), COALESCE(s.duration_days, 1)
		FROM orders o
		LEFT JOIN services s ON s.id = o.service_id
		WHERE o.id = $1
	`, orderID).Scan(&existingDL, &rawForm, &durDays)
	if err != nil {
		return nil, false
	}
	if existingDL != nil {
		formMap := map[string]string{}
		_ = json.Unmarshal(rawForm, &formMap)
		return existingDL, formMap["_deadline_source"] == deadlineSourceCatalogDef
	}

	now := s.dndNow()
	formMap := map[string]string{}
	_ = json.Unmarshal(rawForm, &formMap)
	var candidate string
	for _, k := range []string{"deadline", "tenggat", "batas_waktu", "waktu_pengumpulan"} {
		if v := strings.TrimSpace(formMap[k]); v != "" {
			candidate = v
			break
		}
	}

	var computed time.Time
	source := deadlineSourceCatalogDef
	if parsed, ok := s.parseIndonesianDeadlineText(candidate, now); ok {
		computed = parsed
		source = deadlineSourceClient
	} else {
		if durDays <= 0 {
			durDays = 1
		}
		computed = now.Add(time.Duration(durDays) * 24 * time.Hour).UTC()
	}

	// If the computed default deadline lands inside active/scheduled DND, push it to the end of DND.
	if source == deadlineSourceCatalogDef {
		st, activeNow, scheduled := s.resolveEffectiveDND(ctx, now)
		if (activeNow || scheduled) && st.EndAt != nil {
			start := now
			if st.StartAt != nil {
				start = *st.StartAt
			}
			if !computed.Before(start) && computed.Before(*st.EndAt) {
				computed = st.EndAt.UTC()
			}
		}
	}

	_, _ = s.pool.Exec(ctx, `
		UPDATE orders
		SET deadline_at = $2,
		    form_data = COALESCE(form_data, '{}'::jsonb) || jsonb_build_object('_deadline_source', $3::text),
		    updated_at = NOW()
		WHERE id = $1 AND deadline_at IS NULL
	`, orderID, computed, source)
	return &computed, source == deadlineSourceCatalogDef
}

func formatRelativeDeadlineID(dl, now time.Time) string {
	diff := dl.Sub(now)
	if diff <= 0 {
		over := -diff
		if over < time.Hour {
			return fmt.Sprintf("lewat %d mnt", maxInt(1, int(over.Minutes())))
		}
		if over < 24*time.Hour {
			return fmt.Sprintf("lewat %d jam", int(over.Hours()))
		}
		return fmt.Sprintf("lewat %d hari", int(over.Hours()/24))
	}
	if diff < time.Hour {
		return fmt.Sprintf("%d mnt lagi", maxInt(1, int(diff.Minutes())))
	}
	if diff < 24*time.Hour {
		return fmt.Sprintf("%d jam lagi", int(diff.Hours()))
	}
	days := int(diff.Hours() / 24)
	hrs := int(diff.Hours()) % 24
	if hrs > 0 && days < 3 {
		return fmt.Sprintf("%d hari %d jam lagi", days, hrs)
	}
	return fmt.Sprintf("%d hari lagi", days)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// buildOwnerPriorityQueueBlock returns a WA-formatted list of all active recorded orders
// ordered by nearest deadline first (using catalog duration_days as fallback).
func (s *Server) buildOwnerPriorityQueueBlock(ctx context.Context) (string, int) {
	if s.pool == nil {
		return "", 0
	}
	now := s.dndNow()
	loc := s.businessLocation()
	rows, err := s.pool.Query(ctx, `
		SELECT o.order_code, o.title, COALESCE(c.name, ''), COALESCE(c.phone, ''),
		       COALESCE(o.deadline_at, o.created_at + make_interval(days => GREATEST(COALESCE(s.duration_days, 1), 1))) AS eff_dl,
		       (o.deadline_at IS NULL OR COALESCE(o.form_data->>'_deadline_source', '') = 'catalog_default') AS is_default_dl
		FROM orders o
		LEFT JOIN customers c ON c.id = o.customer_id
		LEFT JOIN services s ON s.id = o.service_id
		WHERE o.status = 'active' AND o.is_recorded = TRUE
		ORDER BY eff_dl ASC, o.created_at ASC
		LIMIT 20
	`)
	if err != nil {
		slog.Warn("priority_queue.query_failed", "err", err)
		return "", 0
	}
	defer rows.Close()

	type item struct {
		code      string
		title     string
		custName  string
		custPhone string
		dl        time.Time
		isDefault bool
	}
	items := make([]item, 0)
	for rows.Next() {
		var it item
		if rows.Scan(&it.code, &it.title, &it.custName, &it.custPhone, &it.dl, &it.isDefault) == nil {
			items = append(items, it)
		}
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("📋 *PRIORITAS DEADLINE PESANAN AKTIF (%d)*\n", len(items)))
	if len(items) == 0 {
		b.WriteString("✅ Semua pesanan aktif sudah selesai! Antrean saat ini kosong.")
		return b.String(), 0
	}

	for i, it := range items {
		diff := it.dl.Sub(now)
		badge := "🟢"
		if diff <= 6*time.Hour {
			badge = "🔴"
		} else if diff <= 24*time.Hour {
			badge = "🟡"
		}
		clientLbl := strings.TrimSpace(it.custName)
		if clientLbl == "" {
			clientLbl = strings.TrimSpace(it.custPhone)
		}
		if clientLbl == "" {
			clientLbl = "Klien"
		}
		defTag := ""
		if it.isDefault {
			defTag = " (default katalog)"
		}
		b.WriteString(fmt.Sprintf("%d. %s *%s* — %s\n   • %s • %s (%s)%s\n",
			i+1, badge, it.code, truncateOwnerCallRunes(it.title, 48),
			clientLbl, formatIndoDateTime(it.dl, loc, false), formatRelativeDeadlineID(it.dl, now), defTag))
	}
	return strings.TrimRight(b.String(), "\n"), len(items)
}

func (s *Server) sendOwnerPriorityQueueUpdate(ctx context.Context, brandID uuid.UUID, preferredDev, headline string) {
	if s.pool == nil {
		return
	}
	gcfg := s.loadGlobalSettings(ctx)
	ownerPhone := normalizeOwnerWAPhone(gcfg.OwnerWANumber)
	if ownerPhone == "" {
		return
	}
	queueBlock, _ := s.buildOwnerPriorityQueueBlock(ctx)
	if queueBlock == "" {
		return
	}
	msg := fmt.Sprintf("🔄 *UPDATE ANTREAN PESANAN* — %s\n\n%s", strings.TrimSpace(headline), queueBlock)
	var bPtr *uuid.UUID
	if brandID != uuid.Nil {
		b := brandID
		bPtr = &b
	}
	if _, _, err := s.sendOwnerWATextDirect(ctx, bPtr, preferredDev, ownerPhone, msg); err != nil {
		slog.Warn("priority_queue.owner_send_failed", "headline", headline, "err", err)
	}
}
