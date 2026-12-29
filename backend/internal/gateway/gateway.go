package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ErrUncertainDelivery signals the gateway timed out/dropped after accepting the request.
var ErrUncertainDelivery = errors.New("uncertain delivery status: reconcile before retrying")

type Status struct {
	Mode          string    `json:"mode"`
	Connected     bool      `json:"connected"`
	DeviceID      string    `json:"device_id"`
	DeviceLabel   string    `json:"device_label"`
	PhoneNumber   string    `json:"phone_number"`
	State         string    `json:"state"`
	LastSyncAt    time.Time `json:"last_sync_at"`
	LastError     string    `json:"last_error,omitempty"`
	BatteryPct    *int      `json:"battery_pct,omitempty"`
	SupportsMedia bool      `json:"supports_media"`
}

type SendTextRequest struct {
	To              string `json:"to"`
	Body            string `json:"body"`
	QuotedMessageID string `json:"quoted_message_id,omitempty"`
}

type SendTextResponse struct {
	GatewayMessageID string    `json:"gateway_message_id"`
	AcceptedAt       time.Time `json:"accepted_at"`
}

type SendFileRequest struct {
	To       string `json:"to"`
	DeviceID string `json:"device_id,omitempty"`
	FilePath string `json:"file_path"`
	Filename string `json:"filename"`
	Caption  string `json:"caption,omitempty"`
	SendAs   string `json:"send_as,omitempty"` // document | media
}

type WhatsAppGateway interface {
	Status(ctx context.Context) Status
	SendText(ctx context.Context, req SendTextRequest) (SendTextResponse, error)
	SendFile(ctx context.Context, req SendFileRequest) (SendTextResponse, error)
}

// SimulatorGateway isolates development and testing from real WhatsApp numbers.
type SimulatorGateway struct {
	mu           sync.RWMutex
	online       bool
	deviceID     string
	phoneNumber  string
	lastSyncAt   time.Time
	lastError    string
	seq          int64
	fileSeq      int
	fileOutcomes map[int]string // 1-based call index -> "fail" | "uncertain"
}

func NewSimulatorGateway(deviceID, phoneNumber string) *SimulatorGateway {
	if deviceID == "" {
		deviceID = "sim-main"
	}
	if phoneNumber == "" {
		phoneNumber = "+62 812-3456-7890"
	}
	return &SimulatorGateway{
		online:       true,
		deviceID:     deviceID,
		phoneNumber:  phoneNumber,
		lastSyncAt:   time.Now().UTC(),
		fileOutcomes: make(map[int]string),
	}
}

func (g *SimulatorGateway) SetFileOutcome(callIndex int, mode string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.fileOutcomes == nil {
		g.fileOutcomes = make(map[int]string)
	}
	g.fileOutcomes[callIndex] = mode
}

func (g *SimulatorGateway) ResetFileOutcomes() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.fileSeq = 0
	g.fileOutcomes = make(map[int]string)
}

func (g *SimulatorGateway) SetOnline(online bool, reason string) Status {
	g.mu.Lock()
	g.online = online
	if online {
		g.lastSyncAt = time.Now().UTC()
		g.lastError = ""
	} else {
		if reason == "" {
			reason = "Simulasi koneksi GOWA terputus"
		}
		g.lastError = reason
	}
	g.mu.Unlock()
	return g.Status(context.Background())
}

func (g *SimulatorGateway) Status(_ context.Context) Status {
	g.mu.RLock()
	defer g.mu.RUnlock()
	state := "logged_in"
	if !g.online {
		state = "disconnected"
	}
	return Status{
		Mode:          "simulator",
		Connected:     g.online,
		DeviceID:      g.deviceID,
		DeviceLabel:   "CS Utama (Simulasi)",
		PhoneNumber:   g.phoneNumber,
		State:         state,
		LastSyncAt:    g.lastSyncAt,
		LastError:     g.lastError,
		SupportsMedia: true,
	}
}

func (g *SimulatorGateway) SendText(_ context.Context, _ SendTextRequest) (SendTextResponse, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.online {
		return SendTextResponse{}, fmt.Errorf("gateway offline: %s", g.lastError)
	}
	g.seq++
	now := time.Now().UTC()
	g.lastSyncAt = now
	return SendTextResponse{
		GatewayMessageID: fmt.Sprintf("SIM-OUT-%d-%d", now.UnixNano(), g.seq),
		AcceptedAt:       now,
	}, nil
}

func (g *SimulatorGateway) SendFile(_ context.Context, _ SendFileRequest) (SendTextResponse, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.online {
		return SendTextResponse{}, fmt.Errorf("gateway offline: %s", g.lastError)
	}
	g.fileSeq++
	if mode, ok := g.fileOutcomes[g.fileSeq]; ok {
		if mode == "uncertain" {
			return SendTextResponse{}, ErrUncertainDelivery
		}
		if mode == "fail" {
			return SendTextResponse{}, fmt.Errorf("simulated file send failure on item #%d", g.fileSeq)
		}
	}
	g.seq++
	now := time.Now().UTC()
	g.lastSyncAt = now
	return SendTextResponse{
		GatewayMessageID: fmt.Sprintf("SIM-FILE-%d-%d", now.UnixNano(), g.seq),
		AcceptedAt:       now,
	}, nil
}

// LiveGOWAGateway communicates with an independent GOWA v10 REST server.
type LiveGOWAGateway struct {
	baseURL     string
	basicAuth   string
	deviceID    string
	phoneNumber string
	client      *http.Client
}

func NewLiveGOWAGateway(baseURL, basicAuth, deviceID, phoneNumber string) *LiveGOWAGateway {
	return &LiveGOWAGateway{
		baseURL:     strings.TrimRight(baseURL, "/"),
		basicAuth:   basicAuth,
		deviceID:    deviceID,
		phoneNumber: phoneNumber,
		client:      &http.Client{Timeout: 15 * time.Second},
	}
}

func (g *LiveGOWAGateway) BaseURL() string       { return g.baseURL }
func (g *LiveGOWAGateway) DefaultDevice() string { return g.deviceID }

func (g *LiveGOWAGateway) ApplyAuthHeaders(req *http.Request, deviceID string) {
	dev := strings.TrimSpace(deviceID)
	if dev == "" {
		dev = g.deviceID
	}
	if dev != "" {
		req.Header.Set("X-Device-Id", dev)
	}
	if g.basicAuth != "" {
		parts := strings.SplitN(g.basicAuth, ":", 2)
		if len(parts) == 2 {
			req.SetBasicAuth(parts[0], parts[1])
		}
	}
}

// ProxyJSON calls any GOWA JSON endpoint and returns status code + raw response body.
func (g *LiveGOWAGateway) ProxyJSON(ctx context.Context, method, path, deviceID string, body any) (int, []byte, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, g.baseURL+path, r)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	g.ApplyAuthHeaders(req, deviceID)
	resp, err := g.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	return resp.StatusCode, raw, err
}

// ProxyMultipart forwards a multipart/form-data payload directly to GOWA.
func (g *LiveGOWAGateway) ProxyMultipart(ctx context.Context, path, deviceID, contentType string, body io.Reader) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.baseURL+path, body)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", contentType)
	g.ApplyAuthHeaders(req, deviceID)
	resp, err := g.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	return resp.StatusCode, raw, err
}

// ProxyStream returns raw HTTP response for binary media/QR proxying.
func (g *LiveGOWAGateway) ProxyStream(ctx context.Context, path, deviceID string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.baseURL+path, nil)
	if err != nil {
		return nil, err
	}
	g.ApplyAuthHeaders(req, deviceID)
	return g.client.Do(req)
}

func (g *LiveGOWAGateway) Status(ctx context.Context) Status {
	code, raw, err := g.ProxyJSON(ctx, http.MethodGet, "/devices", "", nil)
	if err != nil {
		return Status{
			Mode: "live", Connected: false, DeviceID: g.deviceID,
			DeviceLabel: "GOWA Live", PhoneNumber: g.phoneNumber,
			State: "unreachable", LastError: err.Error(), LastSyncAt: time.Now().UTC(),
		}
	}
	if code < 200 || code >= 300 {
		return Status{
			Mode: "live", Connected: false, DeviceID: g.deviceID,
			DeviceLabel: "GOWA Live", PhoneNumber: g.phoneNumber,
			State: "error", LastError: fmt.Sprintf("HTTP %d", code), LastSyncAt: time.Now().UTC(),
		}
	}
	var parsed struct {
		Results struct {
			Data []struct {
				ID          string `json:"id"`
				PhoneNumber string `json:"phone_number"`
				DisplayName string `json:"display_name"`
				State       string `json:"state"`
				JID         string `json:"jid"`
			} `json:"data"`
		} `json:"results"`
	}
	_ = json.Unmarshal(raw, &parsed)
	for _, d := range parsed.Results.Data {
		if d.ID == g.deviceID || (g.deviceID == "" && d.State == "logged_in") {
			label := d.DisplayName
			if label == "" {
				label = d.ID
			}
			phone := d.PhoneNumber
			if phone == "" {
				phone = g.phoneNumber
			} else if !strings.HasPrefix(phone, "+") {
				phone = "+" + phone
			}
			return Status{
				Mode:          "live",
				Connected:     d.State == "logged_in" || d.State == "connected",
				DeviceID:      d.ID,
				DeviceLabel:   label,
				PhoneNumber:   phone,
				State:         d.State,
				LastSyncAt:    time.Now().UTC(),
				SupportsMedia: true,
			}
		}
	}
	if len(parsed.Results.Data) > 0 {
		d := parsed.Results.Data[0]
		label := d.DisplayName
		if label == "" {
			label = d.ID
		}
		return Status{
			Mode:          "live",
			Connected:     d.State == "logged_in" || d.State == "connected",
			DeviceID:      d.ID,
			DeviceLabel:   label,
			PhoneNumber:   d.PhoneNumber,
			State:         d.State,
			LastSyncAt:    time.Now().UTC(),
			SupportsMedia: true,
		}
	}
	return Status{
		Mode: "live", Connected: false, DeviceID: g.deviceID,
		DeviceLabel: "Belum ada sesi", PhoneNumber: "",
		State: "no_device", LastSyncAt: time.Now().UTC(), SupportsMedia: true,
	}
}

func (g *LiveGOWAGateway) SendText(ctx context.Context, r SendTextRequest) (SendTextResponse, error) {
	payload := map[string]any{
		"phone":   r.To,
		"message": r.Body,
	}
	if r.QuotedMessageID != "" {
		payload["reply_message_id"] = r.QuotedMessageID
	}
	code, raw, err := g.ProxyJSON(ctx, http.MethodPost, "/send/message", g.deviceID, payload)
	if err != nil {
		return SendTextResponse{}, err
	}
	if code < 200 || code >= 300 {
		return SendTextResponse{}, fmt.Errorf("GOWA send failed HTTP %d: %s", code, string(raw))
	}
	var parsed struct {
		Results struct {
			MessageID string `json:"message_id"`
		} `json:"results"`
	}
	_ = json.Unmarshal(raw, &parsed)
	return SendTextResponse{
		GatewayMessageID: parsed.Results.MessageID,
		AcceptedAt:       time.Now().UTC(),
	}, nil
}

func (g *LiveGOWAGateway) SendFile(ctx context.Context, r SendFileRequest) (SendTextResponse, error) {
	f, err := os.Open(r.FilePath)
	if err != nil {
		return SendTextResponse{}, fmt.Errorf("open file %s: %w", r.FilePath, err)
	}
	defer f.Close()

	ext := strings.ToLower(filepath.Ext(r.Filename))
	if ext == "" {
		ext = strings.ToLower(filepath.Ext(r.FilePath))
	}
	endpoint := "/send/file"
	fieldName := "file"
	if r.SendAs == "media" && (ext == ".png" || ext == ".jpg" || ext == ".jpeg") {
		endpoint = "/send/image"
		fieldName = "image"
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("phone", r.To)
	if strings.TrimSpace(r.Caption) != "" {
		_ = mw.WriteField("caption", r.Caption)
	}
	upName := r.Filename
	if upName == "" {
		upName = filepath.Base(r.FilePath)
	}
	part, err := mw.CreateFormFile(fieldName, upName)
	if err != nil {
		return SendTextResponse{}, fmt.Errorf("create multipart field: %w", err)
	}
	if _, err := io.Copy(part, f); err != nil {
		return SendTextResponse{}, fmt.Errorf("copy multipart file: %w", err)
	}
	if err := mw.Close(); err != nil {
		return SendTextResponse{}, fmt.Errorf("close multipart writer: %w", err)
	}

	dev := strings.TrimSpace(r.DeviceID)
	if dev == "" {
		dev = g.deviceID
	}
	code, raw, err := g.ProxyMultipart(ctx, endpoint, dev, mw.FormDataContentType(), &buf)
	if err != nil {
		return SendTextResponse{}, err
	}
	if code < 200 || code >= 300 {
		return SendTextResponse{}, fmt.Errorf("GOWA send file failed HTTP %d: %s", code, string(raw))
	}
	var parsed struct {
		Results struct {
			MessageID string `json:"message_id"`
		} `json:"results"`
	}
	_ = json.Unmarshal(raw, &parsed)
	return SendTextResponse{
		GatewayMessageID: parsed.Results.MessageID,
		AcceptedAt:       time.Now().UTC(),
	}, nil
}

type StartCallResponse struct {
	CallID string `json:"call_id"`
	State  string `json:"state"`
	Raw    string `json:"raw,omitempty"`
}

type CallStatusResponse struct {
	VoIPReady bool   `json:"voip_ready"`
	Active    bool   `json:"active"`
	CallID    string `json:"call_id,omitempty"`
	State     string `json:"state,omitempty"`
	Target    string `json:"target,omitempty"`
	Raw       string `json:"raw,omitempty"`
}

func (g *LiveGOWAGateway) StartCall(ctx context.Context, deviceID, target string, testTone bool) (StartCallResponse, error) {
	payload := map[string]any{
		"target":    strings.TrimSpace(target),
		"test_tone": testTone,
	}
	code, raw, err := g.ProxyJSON(ctx, http.MethodPost, "/call/start", deviceID, payload)
	if err != nil {
		return StartCallResponse{}, err
	}
	if code < 200 || code >= 300 {
		return StartCallResponse{}, fmt.Errorf("GOWA call/start failed HTTP %d: %s", code, string(raw))
	}
	var parsed struct {
		CallID  string `json:"call_id"`
		State   string `json:"state"`
		Results struct {
			CallID string `json:"call_id"`
			State  string `json:"state"`
		} `json:"results"`
	}
	_ = json.Unmarshal(raw, &parsed)
	callID := strings.TrimSpace(parsed.Results.CallID)
	if callID == "" {
		callID = strings.TrimSpace(parsed.CallID)
	}
	state := strings.TrimSpace(parsed.Results.State)
	if state == "" {
		state = strings.TrimSpace(parsed.State)
	}
	return StartCallResponse{
		CallID: callID,
		State:  state,
		Raw:    string(raw),
	}, nil
}

func (g *LiveGOWAGateway) HangupCall(ctx context.Context, deviceID, callID string) error {
	payload := map[string]any{
		"call_id": strings.TrimSpace(callID),
	}
	code, raw, err := g.ProxyJSON(ctx, http.MethodPost, "/call/hangup", deviceID, payload)
	if err != nil {
		return err
	}
	if code < 200 || code >= 300 {
		return fmt.Errorf("GOWA call/hangup failed HTTP %d: %s", code, string(raw))
	}
	return nil
}

func (g *LiveGOWAGateway) CallStatus(ctx context.Context, deviceID string) (CallStatusResponse, error) {
	code, raw, err := g.ProxyJSON(ctx, http.MethodGet, "/call/status", deviceID, nil)
	if err != nil {
		return CallStatusResponse{}, err
	}
	rawStr := string(raw)
	if code == http.StatusServiceUnavailable || code == http.StatusNotImplemented || code == http.StatusBadRequest || code == http.StatusNotFound {
		low := strings.ToLower(rawStr)
		if strings.Contains(low, "voip") || strings.Contains(low, "disabled") || strings.Contains(low, "not enabled") || strings.Contains(low, "not available") {
			return CallStatusResponse{VoIPReady: false, Raw: rawStr}, nil
		}
		return CallStatusResponse{}, fmt.Errorf("GOWA call/status failed HTTP %d: %s", code, rawStr)
	}
	if code < 200 || code >= 300 {
		return CallStatusResponse{}, fmt.Errorf("GOWA call/status failed HTTP %d: %s", code, rawStr)
	}
	var parsed struct {
		Active  bool   `json:"active"`
		CallID  string `json:"call_id"`
		State   string `json:"state"`
		Target  string `json:"target"`
		Results struct {
			Active bool   `json:"active"`
			CallID string `json:"call_id"`
			State  string `json:"state"`
			Target string `json:"target"`
		} `json:"results"`
	}
	_ = json.Unmarshal(raw, &parsed)
	callID := strings.TrimSpace(parsed.Results.CallID)
	if callID == "" {
		callID = strings.TrimSpace(parsed.CallID)
	}
	state := strings.TrimSpace(parsed.Results.State)
	if state == "" {
		state = strings.TrimSpace(parsed.State)
	}
	target := strings.TrimSpace(parsed.Results.Target)
	if target == "" {
		target = strings.TrimSpace(parsed.Target)
	}
	stLow := strings.ToLower(state)
	active := parsed.Results.Active || parsed.Active || (callID != "" && stLow != "" && stLow != "idle" && stLow != "ended" && stLow != "terminated")
	return CallStatusResponse{
		VoIPReady: true,
		Active:    active,
		CallID:    callID,
		State:     state,
		Target:    target,
		Raw:       rawStr,
	}, nil
}
