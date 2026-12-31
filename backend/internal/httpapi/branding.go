package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/ws"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const brandingSettingsKey = "app_branding"

var (
	hexColorRe     = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
	viteAssetJSRe  = regexp.MustCompile(`index-[A-Za-z0-9_-]+\.js`)
	htmlTitleTagRe = regexp.MustCompile(`(?is)<title>.*?</title>`)
)

type appBrandingDTO struct {
	AppName           string `json:"app_name"`
	ShortName         string `json:"short_name"`
	WorkspaceName     string `json:"workspace_name"`
	ThemeColor        string `json:"theme_color"`
	BackgroundColor   string `json:"background_color"`
	HasLogo           bool   `json:"has_logo"`
	LogoVersion       int64  `json:"logo_version"`
	LogoURL           string `json:"logo_url"`
	FaviconURL        string `json:"favicon_url"`
	AppleTouchIconURL string `json:"apple_touch_icon_url"`
	UpdatedAt         string `json:"updated_at,omitempty"`
}

func (s *Server) brandingDir() string {
	base := strings.TrimSpace(s.cfg.UploadDir)
	if base == "" {
		base = ".local/uploads"
	}
	return filepath.Join(base, "branding")
}

func truncateRunesSimple(s string, max int) string {
	s = strings.TrimSpace(s)
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}

func (s *Server) defaultAppBranding() appBrandingDTO {
	name := strings.TrimSpace(s.cfg.AppName)
	if name == "" {
		name = "Ping!"
	}
	wsName := strings.TrimSpace(s.cfg.WorkspaceName)
	if wsName == "" {
		wsName = "Bisnis Jasa WA"
	}
	return appBrandingDTO{
		AppName:         name,
		ShortName:       truncateRunesSimple(name, 12),
		WorkspaceName:   wsName,
		ThemeColor:      "#B8F2C6",
		BackgroundColor: "#FFFBF2",
		HasLogo:         false,
		LogoVersion:     1,
	}
}

func (s *Server) populateBrandingURLs(b *appBrandingDTO) {
	if b.LogoVersion <= 0 {
		b.LogoVersion = 1
	}
	ver := strconv.FormatInt(b.LogoVersion, 10)
	if b.HasLogo {
		b.LogoURL = "/api/v1/branding/logo?v=" + ver
	} else {
		b.LogoURL = ""
	}
	b.FaviconURL = "/api/v1/branding/icon/32?v=" + ver
	b.AppleTouchIconURL = "/api/v1/branding/icon/180?v=" + ver
}

func (s *Server) loadAppBranding(ctx context.Context) appBrandingDTO {
	cfg := s.defaultAppBranding()
	if s.pool != nil {
		var raw []byte
		if err := s.pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key = $1`, brandingSettingsKey).Scan(&raw); err == nil && len(raw) > 0 {
			_ = json.Unmarshal(raw, &cfg)
		}
	}
	if strings.TrimSpace(cfg.AppName) == "" {
		cfg.AppName = s.defaultAppBranding().AppName
	}
	if strings.TrimSpace(cfg.ShortName) == "" {
		cfg.ShortName = truncateRunesSimple(cfg.AppName, 12)
	}
	if strings.TrimSpace(cfg.WorkspaceName) == "" {
		cfg.WorkspaceName = s.defaultAppBranding().WorkspaceName
	}
	if !hexColorRe.MatchString(strings.TrimSpace(cfg.ThemeColor)) {
		cfg.ThemeColor = "#B8F2C6"
	} else {
		cfg.ThemeColor = strings.ToUpper(strings.TrimSpace(cfg.ThemeColor))
	}
	if !hexColorRe.MatchString(strings.TrimSpace(cfg.BackgroundColor)) {
		cfg.BackgroundColor = "#FFFBF2"
	} else {
		cfg.BackgroundColor = strings.ToUpper(strings.TrimSpace(cfg.BackgroundColor))
	}
	if cfg.HasLogo {
		if _, err := os.Stat(filepath.Join(s.brandingDir(), "logo.png")); err != nil {
			cfg.HasLogo = false
		}
	}
	s.populateBrandingURLs(&cfg)
	return cfg
}

func parseHexColor(hexStr string, fallback color.RGBA) color.RGBA {
	s := strings.TrimPrefix(strings.TrimSpace(hexStr), "#")
	if len(s) != 6 {
		return fallback
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return fallback
	}
	return color.RGBA{
		R: uint8((v >> 16) & 0xff),
		G: uint8((v >> 8) & 0xff),
		B: uint8(v & 0xff),
		A: 255,
	}
}

func renderSquareIconPNG(src image.Image, size int, bg color.RGBA, opaqueBg bool, fillRatio float64) ([]byte, error) {
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	if opaqueBg {
		draw.Draw(dst, dst.Bounds(), &image.Uniform{C: bg}, image.Point{}, draw.Src)
	}
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw > 0 && sh > 0 {
		maxDim := float64(size) * fillRatio
		scale := math.Min(maxDim/float64(sw), maxDim/float64(sh))
		dw := int(math.Round(float64(sw) * scale))
		dh := int(math.Round(float64(sh) * scale))
		if dw < 1 {
			dw = 1
		}
		if dh < 1 {
			dh = 1
		}
		ox := (size - dw) / 2
		oy := (size - dh) / 2
		dstRect := image.Rect(ox, oy, ox+dw, oy+dh)
		xdraw.CatmullRom.Scale(dst, dstRect, src, sb, xdraw.Over, nil)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func renderScaledLogoPNG(src image.Image, maxDim int) ([]byte, error) {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= maxDim && sh <= maxDim {
		var buf bytes.Buffer
		if err := png.Encode(&buf, src); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	}
	scale := math.Min(float64(maxDim)/float64(sw), float64(maxDim)/float64(sh))
	dw := int(math.Round(float64(sw) * scale))
	dh := int(math.Round(float64(sh) * scale))
	if dw < 1 {
		dw = 1
	}
	if dh < 1 {
		dh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, sb, xdraw.Over, nil)
	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// renderDefaultIconPNG generates a crisp Mint Pop geometric chat-bubble icon in pure Go
// so mobile home screens (Android maskable & iOS 180x180) look sharp even before custom logo upload.
func renderDefaultIconPNG(size int, themeCol, bgCol color.RGBA, opaqueBg, maskable bool) ([]byte, error) {
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	ink := color.RGBA{R: 16, G: 16, B: 15, A: 255}
	lemon := color.RGBA{R: 255, G: 229, B: 127, A: 255}

	if opaqueBg {
		draw.Draw(dst, dst.Bounds(), &image.Uniform{C: themeCol}, image.Point{}, draw.Src)
	}

	cx := float64(size) / 2
	cy := float64(size) / 2
	scale := 0.84
	if maskable {
		scale = 0.64
	}
	cardHalf := (float64(size) * scale) / 2
	cardRadius := cardHalf * 0.34
	border := math.Max(1.5, float64(size)*0.032)

	// Draw rounded square card (hard pop shadow + bgCol fill + ink border)
	drawRoundedRect := func(x0, y0, x1, y1, r float64, col color.RGBA) {
		ix0 := int(math.Max(0, math.Floor(x0)))
		iy0 := int(math.Max(0, math.Floor(y0)))
		ix1 := int(math.Min(float64(size-1), math.Ceil(x1)))
		iy1 := int(math.Min(float64(size-1), math.Ceil(y1)))
		for y := iy0; y <= iy1; y++ {
			for x := ix0; x <= ix1; x++ {
				px := float64(x) + 0.5
				py := float64(y) + 0.5
				dx := 0.0
				if px < x0+r {
					dx = (x0 + r) - px
				} else if px > x1-r {
					dx = px - (x1 - r)
				}
				dy := 0.0
				if py < y0+r {
					dy = (y0 + r) - py
				} else if py > y1-r {
					dy = py - (y1 - r)
				}
				if dx*dx+dy*dy <= r*r {
					dst.SetRGBA(x, y, col)
				}
			}
		}
	}

	if !opaqueBg {
		// Rounded full tile for transparent favicon
		drawRoundedRect(0, 0, float64(size), float64(size), float64(size)*0.22, ink)
		drawRoundedRect(border*0.8, border*0.8, float64(size)-border*0.8, float64(size)-border*0.8, float64(size)*0.19, themeCol)
	}

	shadow := math.Max(1, float64(size)*0.03)
	// Hard offset shadow
	drawRoundedRect(cx-cardHalf+shadow, cy-cardHalf+shadow, cx+cardHalf+shadow, cy+cardHalf+shadow, cardRadius, ink)
	// Card outline + cream fill
	drawRoundedRect(cx-cardHalf, cy-cardHalf, cx+cardHalf, cy+cardHalf, cardRadius, ink)
	drawRoundedRect(cx-cardHalf+border, cy-cardHalf+border, cx+cardHalf-border, cy+cardHalf-border, math.Max(1, cardRadius-border), bgCol)

	// Inner chat bubble accent
	bx0 := cx - cardHalf*0.52
	by0 := cy - cardHalf*0.44
	bx1 := cx + cardHalf*0.52
	by1 := cy + cardHalf*0.26
	br := cardHalf * 0.20
	drawRoundedRect(bx0, by0, bx1, by1, br, ink)
	// Three tiny dots inside chat bubble
	dotR := math.Max(1.0, cardHalf*0.09)
	dotY := (by0 + by1) / 2
	for _, off := range []float64{-0.26, 0.0, 0.26} {
		dcx := cx + cardHalf*off
		drawRoundedRect(dcx-dotR, dotY-dotR, dcx+dotR, dotY+dotR, dotR, lemon)
	}
	// Small bubble tail triangle (bottom-left)
	tailTop := by1 - border*0.5
	tailH := cardHalf * 0.24
	for y := int(math.Floor(tailTop)); y <= int(math.Ceil(tailTop+tailH)); y++ {
		if y < 0 || y >= size {
			continue
		}
		prog := (float64(y) - tailTop) / tailH
		lx := bx0 + cardHalf*0.18
		rx := lx + (cardHalf*0.26)*(1-prog)
		for x := int(math.Floor(lx)); x <= int(math.Ceil(rx)); x++ {
			if x >= 0 && x < size {
				dst.SetRGBA(x, y, ink)
			}
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *Server) saveBrandingLogoVariants(rawBytes []byte, themeHex, bgHex string) error {
	src, _, err := image.Decode(bytes.NewReader(rawBytes))
	if err != nil {
		return fmt.Errorf("format gambar tidak didukung (gunakan PNG, JPG, GIF, atau WebP): %w", err)
	}
	dir := s.brandingDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	logoPNG, err := renderScaledLogoPNG(src, 1024)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "logo.png"), logoPNG, 0o644); err != nil {
		return err
	}

	themeCol := parseHexColor(themeHex, color.RGBA{R: 184, G: 242, B: 198, A: 255})
	bgCol := parseHexColor(bgHex, color.RGBA{R: 255, G: 251, B: 242, A: 255})

	type variantSpec struct {
		name      string
		size      int
		bg        color.RGBA
		opaque    bool
		fillRatio float64
	}
	specs := []variantSpec{
		{"icon-32.png", 32, bgCol, false, 0.92},
		{"icon-64.png", 64, bgCol, false, 0.92},
		{"icon-180.png", 180, themeCol, true, 0.78},
		{"icon-192.png", 192, bgCol, true, 0.84},
		{"icon-512.png", 512, bgCol, true, 0.84},
		{"icon-maskable-192.png", 192, themeCol, true, 0.68},
		{"icon-maskable-512.png", 512, themeCol, true, 0.68},
	}
	for _, sp := range specs {
		data, err := renderSquareIconPNG(src, sp.size, sp.bg, sp.opaque, sp.fillRatio)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, sp.name), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) handleGetBranding(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	writeJSON(w, http.StatusOK, s.loadAppBranding(r.Context()))
}

func (s *Server) handleUpdateBranding(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	ctx := r.Context()
	curr := s.loadAppBranding(ctx)
	prevTheme := curr.ThemeColor
	prevBg := curr.BackgroundColor

	var (
		appName       = curr.AppName
		shortName     = curr.ShortName
		workspaceName = curr.WorkspaceName
		themeColor    = curr.ThemeColor
		bgColor       = curr.BackgroundColor
		removeLogo    bool
		uploadedBytes []byte
	)

	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(6 << 20); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_form", "message": "Ukuran file maksimal 5 MB."})
			return
		}
		if v := strings.TrimSpace(r.FormValue("app_name")); v != "" {
			appName = v
		}
		if _, hasShort := r.MultipartForm.Value["short_name"]; hasShort {
			shortName = strings.TrimSpace(r.FormValue("short_name"))
		}
		if v := strings.TrimSpace(r.FormValue("workspace_name")); v != "" {
			workspaceName = v
		}
		if v := strings.TrimSpace(r.FormValue("theme_color")); v != "" {
			themeColor = v
		}
		if v := strings.TrimSpace(r.FormValue("background_color")); v != "" {
			bgColor = v
		}
		removeLogo = strings.EqualFold(strings.TrimSpace(r.FormValue("remove_logo")), "true")
		if f, _, ferr := r.FormFile("logo"); ferr == nil {
			defer f.Close()
			raw, rerr := io.ReadAll(io.LimitReader(f, (5<<20)+1))
			if rerr != nil || len(raw) > 5<<20 {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "file_too_large", "message": "Ukuran logo maksimal 5 MB."})
				return
			}
			uploadedBytes = raw
		}
	} else {
		var body struct {
			AppName         *string `json:"app_name"`
			ShortName       *string `json:"short_name"`
			WorkspaceName   *string `json:"workspace_name"`
			ThemeColor      *string `json:"theme_color"`
			BackgroundColor *string `json:"background_color"`
			RemoveLogo      bool    `json:"remove_logo"`
		}
		if err := readJSON(r, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
			return
		}
		if body.AppName != nil {
			appName = strings.TrimSpace(*body.AppName)
		}
		if body.ShortName != nil {
			shortName = strings.TrimSpace(*body.ShortName)
		}
		if body.WorkspaceName != nil {
			workspaceName = strings.TrimSpace(*body.WorkspaceName)
		}
		if body.ThemeColor != nil {
			themeColor = strings.TrimSpace(*body.ThemeColor)
		}
		if body.BackgroundColor != nil {
			bgColor = strings.TrimSpace(*body.BackgroundColor)
		}
		removeLogo = body.RemoveLogo
	}

	appName = truncateRunesSimple(appName, 40)
	if appName == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_name", "message": "Nama aplikasi wajib diisi."})
		return
	}
	if shortName == "" {
		shortName = truncateRunesSimple(appName, 12)
	} else {
		shortName = truncateRunesSimple(shortName, 16)
	}
	workspaceName = truncateRunesSimple(workspaceName, 80)
	if workspaceName == "" {
		workspaceName = "WhatsApp Business Workspace"
	}
	if !hexColorRe.MatchString(themeColor) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_theme_color", "message": "Warna tema harus format hex (#RRGGBB)."})
		return
	}
	if !hexColorRe.MatchString(bgColor) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_bg_color", "message": "Warna latar harus format hex (#RRGGBB)."})
		return
	}
	themeColor = strings.ToUpper(themeColor)
	bgColor = strings.ToUpper(bgColor)

	hasLogo := curr.HasLogo
	logoVer := curr.LogoVersion
	if logoVer <= 0 {
		logoVer = 1
	}

	if removeLogo {
		_ = os.RemoveAll(s.brandingDir())
		hasLogo = false
		logoVer = time.Now().Unix()
	}
	if len(uploadedBytes) > 0 {
		if err := s.saveBrandingLogoVariants(uploadedBytes, themeColor, bgColor); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_image", "message": err.Error()})
			return
		}
		hasLogo = true
		logoVer = time.Now().Unix()
	} else if hasLogo && (themeColor != prevTheme || bgColor != prevBg) {
		if existingRaw, err := os.ReadFile(filepath.Join(s.brandingDir(), "logo.png")); err == nil && len(existingRaw) > 0 {
			if err := s.saveBrandingLogoVariants(existingRaw, themeColor, bgColor); err != nil {
				slog.Warn("branding.regen_icons_failed", "err", err)
			} else {
				logoVer = time.Now().Unix()
			}
		}
	}

	if logoVer == curr.LogoVersion && (appName != curr.AppName || shortName != curr.ShortName || themeColor != prevTheme || bgColor != prevBg) {
		logoVer = time.Now().Unix()
	}

	next := appBrandingDTO{
		AppName:         appName,
		ShortName:       shortName,
		WorkspaceName:   workspaceName,
		ThemeColor:      themeColor,
		BackgroundColor: bgColor,
		HasLogo:         hasLogo,
		LogoVersion:     logoVer,
		UpdatedAt:       time.Now().UTC().Format(time.RFC3339),
	}
	s.populateBrandingURLs(&next)

	b, _ := json.Marshal(next)
	_, err := s.pool.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_by, updated_at)
		VALUES ($1, $2, $3, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_by = EXCLUDED.updated_by, updated_at = NOW()
	`, brandingSettingsKey, b, actor.UserID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}

	s.audit(ctx, actor, "settings.branding_updated", "settings", brandingSettingsKey, map[string]any{
		"app_name": next.AppName,
		"has_logo": next.HasLogo,
	})
	if s.hub != nil {
		s.hub.BroadcastToRoles(ws.Event{Type: "branding.updated", Payload: next}, "owner", "worker", "affiliate")
	}
	writeJSON(w, http.StatusOK, next)
}

func (s *Server) handleGetBrandingLogo(w http.ResponseWriter, r *http.Request) {
	p := filepath.Join(s.brandingDir(), "logo.png")
	data, err := os.ReadFile(p)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "no_logo"})
		return
	}
	w.Header().Set("Content-Type", "image/png")
	if r.URL.Query().Get("v") != "" {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	_, _ = w.Write(data)
}

func (s *Server) serveIconVariant(w http.ResponseWriter, r *http.Request, variant string) {
	type iconSpec struct {
		file     string
		size     int
		opaque   bool
		maskable bool
	}
	specs := map[string]iconSpec{
		"32":           {"icon-32.png", 32, false, false},
		"64":           {"icon-64.png", 64, false, false},
		"180":          {"icon-180.png", 180, true, false},
		"192":          {"icon-192.png", 192, true, false},
		"512":          {"icon-512.png", 512, true, false},
		"maskable-192": {"icon-maskable-192.png", 192, true, true},
		"maskable-512": {"icon-maskable-512.png", 512, true, true},
	}
	sp, ok := specs[variant]
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "invalid_variant"})
		return
	}

	b := s.loadAppBranding(r.Context())
	if b.HasLogo {
		if data, err := os.ReadFile(filepath.Join(s.brandingDir(), sp.file)); err == nil && len(data) > 0 {
			w.Header().Set("Content-Type", "image/png")
			if r.URL.Query().Get("v") != "" {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			_, _ = w.Write(data)
			return
		}
	}

	themeCol := parseHexColor(b.ThemeColor, color.RGBA{R: 184, G: 242, B: 198, A: 255})
	bgCol := parseHexColor(b.BackgroundColor, color.RGBA{R: 255, G: 251, B: 242, A: 255})
	data, err := renderDefaultIconPNG(sp.size, themeCol, bgCol, sp.opaque, sp.maskable)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	if r.URL.Query().Get("v") != "" {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	_, _ = w.Write(data)
}

func (s *Server) handleGetBrandingIcon(w http.ResponseWriter, r *http.Request) {
	s.serveIconVariant(w, r, chi.URLParam(r, "variant"))
}

func (s *Server) handleFavicon(w http.ResponseWriter, r *http.Request) {
	s.serveIconVariant(w, r, "32")
}

func (s *Server) handleAppleTouchIcon(w http.ResponseWriter, r *http.Request) {
	s.serveIconVariant(w, r, "180")
}

func (s *Server) handleWebManifest(w http.ResponseWriter, r *http.Request) {
	b := s.loadAppBranding(r.Context())
	ver := strconv.FormatInt(b.LogoVersion, 10)
	manifest := map[string]any{
		"id":               "/",
		"name":             b.AppName,
		"short_name":       b.ShortName,
		"description":      b.AppName + " · " + b.WorkspaceName,
		"start_url":        "/inbox",
		"scope":            "/",
		"display":          "standalone",
		"display_override": []string{"standalone", "minimal-ui"},
		"orientation":      "portrait-primary",
		"theme_color":      b.BackgroundColor,
		"background_color": b.BackgroundColor,
		"icons": []map[string]string{
			{"src": "/api/v1/branding/icon/192?v=" + ver, "sizes": "192x192", "type": "image/png", "purpose": "any"},
			{"src": "/api/v1/branding/icon/512?v=" + ver, "sizes": "512x512", "type": "image/png", "purpose": "any"},
			{"src": "/api/v1/branding/icon/maskable-192?v=" + ver, "sizes": "192x192", "type": "image/png", "purpose": "maskable"},
			{"src": "/api/v1/branding/icon/maskable-512?v=" + ver, "sizes": "512x512", "type": "image/png", "purpose": "maskable"},
		},
	}
	w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	_ = json.NewEncoder(w).Encode(manifest)
}

func (s *Server) currentBuildTag(ctx context.Context) string {
	b := s.loadAppBranding(ctx)
	jsTag := "dev"
	if s.cfg.StaticDir != "" {
		if raw, err := os.ReadFile(filepath.Join(s.cfg.StaticDir, "index.html")); err == nil {
			if m := viteAssetJSRe.FindString(string(raw)); m != "" {
				jsTag = m
			}
		}
	}
	return fmt.Sprintf("ping-%s-v%d", jsTag, b.LogoVersion)
}

func (s *Server) handleServiceWorker(w http.ResponseWriter, r *http.Request) {
	b := s.loadAppBranding(r.Context())
	cacheName := s.currentBuildTag(r.Context())
	appNameSafe := html.EscapeString(b.AppName)

	swJS := fmt.Sprintf(`/* Dynamic Service Worker - auto-versioned for smooth mobile updates */
const CACHE_NAME = %q;

self.addEventListener('install', (event) => {
  self.skipWaiting();
});

self.addEventListener('activate', (event) => {
  event.waitUntil((async () => {
    const keys = await caches.keys();
    await Promise.all(keys.filter((k) => k !== CACHE_NAME).map((k) => caches.delete(k)));
    await self.clients.claim();
    const clients = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
    for (const c of clients) {
      c.postMessage({ type: 'PWA_ACTIVATED', version: CACHE_NAME });
    }
  })());
});

self.addEventListener('message', (event) => {
  if (event.data && event.data.type === 'SKIP_WAITING') {
    self.skipWaiting();
  }
});

self.addEventListener('fetch', (event) => {
  const req = event.request;
  if (req.method !== 'GET') return;
  const url = new URL(req.url);
  if (url.origin !== self.location.origin) return;

  // Always bypass SW for live API, WebSocket, webhooks, manifest, and sw.js
  if (
    url.pathname.startsWith('/api/') ||
    url.pathname.startsWith('/hooks/') ||
    url.pathname.startsWith('/ws') ||
    url.pathname === '/manifest.webmanifest' ||
    url.pathname === '/sw.js'
  ) {
    return;
  }

  // Network-first (no-store) for HTML navigations so mobile always loads latest deploy
  if (req.mode === 'navigate') {
    event.respondWith(
      fetch(req, { cache: 'no-store' }).catch(
        () =>
          new Response(
            '<!doctype html><html lang="id"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=1,viewport-fit=cover"><title>%s · Offline</title></head><body style="font-family:sans-serif;background:#FFFBF2;color:#10100F;padding:32px;text-align:center;"><h2>Tidak Ada Koneksi</h2><p>Periksa jaringan internet Anda lalu muat ulang halaman.</p><button onclick="location.reload()" style="padding:10px 18px;border:2px solid #10100F;background:#B8F2C6;border-radius:10px;font-weight:bold;">Muat Ulang</button></body></html>',
            { status: 503, headers: { 'Content-Type': 'text/html; charset=utf-8' } }
          )
      )
    );
    return;
  }

  // Hashed Vite assets are immutable per build hash
  if (url.pathname.startsWith('/assets/')) {
    event.respondWith((async () => {
      const cache = await caches.open(CACHE_NAME);
      const hit = await cache.match(req);
      if (hit) return hit;
      const resp = await fetch(req);
      if (resp && resp.ok) {
        cache.put(req, resp.clone());
      }
      return resp;
    })());
  }
});
`, cacheName, appNameSafe)

	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Service-Worker-Allowed", "/")
	_, _ = w.Write([]byte(swJS))
}

func (s *Server) renderDynamicIndexHTML(ctx context.Context, rawHTML string) string {
	b := s.loadAppBranding(ctx)
	ver := strconv.FormatInt(b.LogoVersion, 10)
	title := html.EscapeString(b.AppName + " · " + b.WorkspaceName)
	appEsc := html.EscapeString(b.AppName)
	statusBarEsc := html.EscapeString(b.BackgroundColor)

	headTags := strings.Join([]string{
		fmt.Sprintf(`<meta name="theme-color" content="%s" />`, statusBarEsc),
		`<meta name="apple-mobile-web-app-capable" content="yes" />`,
		`<meta name="mobile-web-app-capable" content="yes" />`,
		`<meta name="apple-mobile-web-app-status-bar-style" content="default" />`,
		fmt.Sprintf(`<meta name="apple-mobile-web-app-title" content="%s" />`, appEsc),
		fmt.Sprintf(`<link rel="manifest" href="/manifest.webmanifest?v=%s" />`, ver),
		fmt.Sprintf(`<link rel="icon" type="image/png" sizes="32x32" href="/api/v1/branding/icon/32?v=%s" />`, ver),
		fmt.Sprintf(`<link rel="icon" type="image/png" sizes="64x64" href="/api/v1/branding/icon/64?v=%s" />`, ver),
		fmt.Sprintf(`<link rel="apple-touch-icon" sizes="180x180" href="/api/v1/branding/icon/180?v=%s" />`, ver),
	}, "\n    ")

	out := rawHTML
	if htmlTitleTagRe.MatchString(out) {
		out = htmlTitleTagRe.ReplaceAllString(out, "<title>"+title+"</title>")
	}
	const placeholder = "<!-- BRANDING_HEAD_PLACEHOLDER -->"
	if strings.Contains(out, placeholder) {
		out = strings.Replace(out, placeholder, headTags, 1)
	} else if idx := strings.Index(strings.ToLower(out), "</head>"); idx >= 0 {
		out = out[:idx] + "    " + headTags + "\n  " + out[idx:]
	}
	return out
}
