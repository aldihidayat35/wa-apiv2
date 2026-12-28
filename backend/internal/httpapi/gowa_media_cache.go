package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"golang.org/x/image/webp"
)

const (
	chatMediaMaxBytes      = 25 * 1024 * 1024  // 25 MB max per media item
	chatMediaCacheMaxBytes = 250 * 1024 * 1024 // 250 MB rolling cache cap
	chatMediaMaxWidth      = 1280
	chatMediaWebPQuality   = 78
)

type mediaFlight struct {
	done chan struct{}
	path string
	mime string
	err  error
}

func (s *Server) chatMediaCacheDir() string {
	return filepath.Join(filepath.Dir(s.cfg.UploadDir), "chat_media_cache")
}

func chatMediaCacheKey(deviceID, msgID string) string {
	sum := sha256.Sum256([]byte(deviceID + ":" + msgID))
	return hex.EncodeToString(sum[:16])
}

func isWebPMagic(data []byte) bool {
	return len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP"
}

func isRasterImageMIME(mime string) bool {
	switch strings.ToLower(strings.TrimSpace(strings.Split(mime, ";")[0])) {
	case "image/jpeg", "image/png", "image/gif", "image/bmp", "image/tiff":
		return true
	default:
		return false
	}
}

func normalizeGowaStaticPath(filePath, fileURL string) (string, bool) {
	raw := strings.TrimSpace(filePath)
	if ustr := strings.TrimSpace(fileURL); ustr != "" {
		if u, err := url.Parse(ustr); err == nil && strings.HasPrefix(u.Path, "/statics/") {
			raw = u.Path
		}
	}
	if raw == "" {
		return "", false
	}
	rel := strings.ReplaceAll(raw, "\\", "/")
	if !strings.HasPrefix(rel, "/") {
		rel = "/" + rel
	}
	if !strings.HasPrefix(rel, "/statics/") || strings.Contains(rel, "..") || strings.Contains(rel, "://") {
		return "", false
	}
	return rel, true
}

func findCWebP() string {
	if p, err := exec.LookPath("cwebp"); err == nil && p != "" {
		return p
	}
	candidates := []string{
		`C:\Users\USER\AppData\Local\Microsoft\WinGet\Packages\Google.Libwebp_Microsoft.Winget.Source_8wekyb3d8bbwe\libwebp-1.6.0-windows-x64\bin\cwebp.exe`,
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

func findDWebP() string {
	if p, err := exec.LookPath("dwebp"); err == nil && p != "" {
		return p
	}
	candidates := []string{
		`C:\Users\USER\AppData\Local\Microsoft\WinGet\Packages\Google.Libwebp_Microsoft.Winget.Source_8wekyb3d8bbwe\libwebp-1.6.0-windows-x64\bin\dwebp.exe`,
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

func findFFmpeg() string {
	if p, err := exec.LookPath("ffmpeg"); err == nil && p != "" {
		return p
	}
	candidates := []string{
		`C:\Users\USER\AppData\Local\Microsoft\WinGet\Links\ffmpeg.exe`,
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

func detectImageExt(data []byte, fallback string) string {
	mime := http.DetectContentType(data)
	switch {
	case isWebPMagic(data):
		return ".webp"
	case strings.Contains(mime, "jpeg"):
		return ".jpg"
	case strings.Contains(mime, "png"):
		return ".png"
	case strings.Contains(mime, "gif"):
		return ".gif"
	default:
		if fallback != "" {
			return fallback
		}
		return ".bin"
	}
}

// convertImageToWebP converts ONLY raster image bytes (PNG/JPEG/GIF/BMP/TIFF) into WebP
// (quality=78, downscale only to maxWidth=1280). Non-image files (PDF, DOCX, MP4, audio, etc.)
// are strictly never compressed and are returned unmodified with ok=false.
func convertImageToWebP(ctx context.Context, raw []byte) ([]byte, bool) {
	if isWebPMagic(raw) {
		return raw, true
	}
	if len(raw) == 0 {
		return raw, false
	}
	if !isRasterImageMIME(http.DetectContentType(raw)) {
		return raw, false
	}

	width := 0
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(raw)); err == nil {
		width = cfg.Width
	}

	tmpDir, err := os.MkdirTemp("", "ping-webp-*")
	if err != nil {
		return raw, false
	}
	defer os.RemoveAll(tmpDir)

	inExt := detectImageExt(raw, ".img")
	inPath := filepath.Join(tmpDir, "in"+inExt)
	outPath := filepath.Join(tmpDir, "out.webp")
	if err := os.WriteFile(inPath, raw, 0o600); err != nil {
		return raw, false
	}

	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	// Prefer cwebp for static images (skip animated GIF to preserve animation via ffmpeg)
	if inExt != ".gif" {
		if cwebp := findCWebP(); cwebp != "" {
			args := []string{"-quiet", "-q", fmt.Sprintf("%d", chatMediaWebPQuality)}
			if width > chatMediaMaxWidth {
				args = append(args, "-resize", fmt.Sprintf("%d", chatMediaMaxWidth), "0")
			}
			args = append(args, inPath, "-o", outPath)
			if err := exec.CommandContext(cctx, cwebp, args...).Run(); err == nil {
				if out, rerr := os.ReadFile(outPath); rerr == nil && isWebPMagic(out) {
					return out, true
				}
			}
		}
	}

	// Fallback to ffmpeg (also handles animated GIFs -> animated WebP cleanly)
	if ffmpeg := findFFmpeg(); ffmpeg != "" {
		vf := fmt.Sprintf("scale='min(%d,iw)':-2", chatMediaMaxWidth)
		args := []string{"-y", "-loglevel", "error", "-i", inPath, "-vf", vf, "-c:v", "libwebp", "-quality", fmt.Sprintf("%d", chatMediaWebPQuality), outPath}
		if err := exec.CommandContext(cctx, ffmpeg, args...).Run(); err == nil {
			if out, rerr := os.ReadFile(outPath); rerr == nil && isWebPMagic(out) {
				return out, true
			}
		}
	}

	return raw, false
}

var multipartQuoteEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`)

func createMultipartFileWithMIME(mw *multipart.Writer, fieldName, filename, contentType string) (io.Writer, error) {
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`,
		multipartQuoteEscaper.Replace(fieldName),
		multipartQuoteEscaper.Replace(filename)))
	h.Set("Content-Type", contentType)
	return mw.CreatePart(h)
}

func replaceExt(filename, newExt string) string {
	clean := sanitizeDownloadFilename(filename, "image"+newExt)
	stem := strings.TrimSuffix(clean, filepath.Ext(clean))
	if stem == "" {
		stem = "image"
	}
	return stem + newExt
}

// ensureGowaSendableImage guarantees image bytes sent to GOWA /send/image are strictly
// JPEG or PNG with matching extension and MIME type (GOWA rejects WebP on /send/image).
// On-disk WebP storage in template_media/ remains untouched.
func ensureGowaSendableImage(ctx context.Context, raw []byte, filename string) ([]byte, string, string, error) {
	if len(raw) == 0 {
		return nil, "", "", fmt.Errorf("file gambar kosong")
	}
	mime := strings.ToLower(strings.Split(http.DetectContentType(raw), ";")[0])
	if mime == "image/jpeg" {
		ext := strings.ToLower(filepath.Ext(filename))
		if ext != ".jpeg" {
			ext = ".jpg"
		}
		return raw, replaceExt(filename, ext), "image/jpeg", nil
	}
	if mime == "image/png" {
		return raw, replaceExt(filename, ".png"), "image/png", nil
	}
	if !isWebPMagic(raw) && !isRasterImageMIME(mime) {
		return nil, "", "", fmt.Errorf("format gambar tidak didukung (%s). Gunakan JPG, PNG, WebP, atau GIF", mime)
	}

	tmpDir, err := os.MkdirTemp("", "ping-sendimg-*")
	if err != nil {
		return nil, "", "", fmt.Errorf("gagal menyiapkan folder konversi gambar: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	inExt := detectImageExt(raw, ".img")
	inPath := filepath.Join(tmpDir, "in"+inExt)
	outPath := filepath.Join(tmpDir, "out.png")
	if err := os.WriteFile(inPath, raw, 0o600); err != nil {
		return nil, "", "", fmt.Errorf("gagal menulis gambar sementara: %w", err)
	}

	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	var pngBytes []byte
	if isWebPMagic(raw) {
		// Decode WebP in pure Go first so VPS environments without dwebp/ffmpeg still send banner images cleanly.
		if decoded, werr := webp.Decode(bytes.NewReader(raw)); werr == nil {
			var pbuf bytes.Buffer
			if perr := png.Encode(&pbuf, decoded); perr == nil && pbuf.Len() > 0 {
				pngBytes = pbuf.Bytes()
			}
		}
		if len(pngBytes) == 0 {
			if dwebp := findDWebP(); dwebp != "" {
				if err := exec.CommandContext(cctx, dwebp, "-quiet", inPath, "-o", outPath).Run(); err == nil {
					if out, rerr := os.ReadFile(outPath); rerr == nil && strings.HasPrefix(http.DetectContentType(out), "image/png") {
						pngBytes = out
					}
				}
			}
		}
	}
	if len(pngBytes) == 0 {
		if ffmpeg := findFFmpeg(); ffmpeg != "" {
			args := []string{"-y", "-loglevel", "error", "-i", inPath, "-frames:v", "1", outPath}
			if err := exec.CommandContext(cctx, ffmpeg, args...).Run(); err == nil {
				if out, rerr := os.ReadFile(outPath); rerr == nil && strings.HasPrefix(http.DetectContentType(out), "image/png") {
					pngBytes = out
				}
			}
		}
	}
	if len(pngBytes) == 0 {
		return nil, "", "", fmt.Errorf("gagal mengonversi gambar ke PNG/JPEG untuk dikirim ke WhatsApp (pastikan dwebp atau ffmpeg tersedia)")
	}

	// If decoded PNG exceeds 2 MB, flatten onto white canvas and encode as JPEG (q88)
	if len(pngBytes) > 2*1024*1024 {
		if decoded, derr := png.Decode(bytes.NewReader(pngBytes)); derr == nil {
			b := decoded.Bounds()
			rgba := image.NewRGBA(b)
			draw.Draw(rgba, b, image.White, image.Point{}, draw.Src)
			draw.Draw(rgba, b, decoded, b.Min, draw.Over)
			var jbuf bytes.Buffer
			if jerr := jpeg.Encode(&jbuf, rgba, &jpeg.Options{Quality: 88}); jerr == nil && jbuf.Len() > 0 {
				return jbuf.Bytes(), replaceExt(filename, ".jpg"), "image/jpeg", nil
			}
		}
	}

	return pngBytes, replaceExt(filename, ".png"), "image/png", nil
}

func pruneMediaCache(dir string, maxBytes int64) (int, int64) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, 0
	}
	type fileEntry struct {
		path    string
		size    int64
		modTime time.Time
	}
	files := make([]fileEntry, 0, len(entries))
	var total int64
	for _, e := range entries {
		if e.IsDir() || strings.HasSuffix(e.Name(), ".tmp") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, fileEntry{
			path:    filepath.Join(dir, e.Name()),
			size:    info.Size(),
			modTime: info.ModTime(),
		})
		total += info.Size()
	}
	if total <= maxBytes {
		return 0, total
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].modTime.Before(files[j].modTime)
	})
	removed := 0
	for _, f := range files {
		if total <= maxBytes {
			break
		}
		if err := os.Remove(f.path); err == nil {
			total -= f.size
			removed++
		}
	}
	return removed, total
}

func (s *Server) maybePruneMediaCache(dir string) {
	now := time.Now().Unix()
	last := s.lastMediaPrune.Load()
	if now-last < 60 {
		return
	}
	if !s.lastMediaPrune.CompareAndSwap(last, now) {
		return
	}
	go pruneMediaCache(dir, chatMediaCacheMaxBytes)
}

func writeFileAtomic(dst string, data []byte) error {
	tmp := dst + fmt.Sprintf(".%d.tmp", time.Now().UnixNano())
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (s *Server) serveCachedFile(w http.ResponseWriter, r *http.Request, path, mime, cacheHeader string) {
	data, err := os.ReadFile(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if mime == "" {
		mime = http.DetectContentType(data)
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Media-Cache", cacheHeader)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleGowaMessageInlineMedia(w http.ResponseWriter, r *http.Request) {
	live, ok := s.liveGOWA()
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_live_mode"})
		return
	}
	msgID := strings.TrimSpace(chi.URLParam(r, "message_id"))
	phone := strings.TrimSpace(r.URL.Query().Get("phone"))
	mediaType := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("type")))
	dev := s.deviceParam(r)
	if msgID == "" || phone == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing_params"})
		return
	}
	if mediaType != "" && mediaType != "image" && mediaType != "sticker" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unsupported_media_type"})
		return
	}

	cacheDir := s.chatMediaCacheDir()
	key := chatMediaCacheKey(dev, msgID)
	webpPath := filepath.Join(cacheDir, key+".webp")
	origPath := filepath.Join(cacheDir, key+".orig")

	if _, err := os.Stat(webpPath); err == nil {
		now := time.Now()
		_ = os.Chtimes(webpPath, now, now)
		s.serveCachedFile(w, r, webpPath, "image/webp", "hit")
		return
	}
	if _, err := os.Stat(origPath); err == nil {
		now := time.Now()
		_ = os.Chtimes(origPath, now, now)
		s.serveCachedFile(w, r, origPath, "", "hit-orig")
		return
	}

	flightKey := dev + ":" + msgID
	s.mediaMu.Lock()
	if f, exists := s.mediaInflight[flightKey]; exists {
		s.mediaMu.Unlock()
		<-f.done
		if f.err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "media_unavailable", "message": f.err.Error()})
			return
		}
		s.serveCachedFile(w, r, f.path, f.mime, "coalesced")
		return
	}
	f := &mediaFlight{done: make(chan struct{})}
	s.mediaInflight[flightKey] = f
	s.mediaMu.Unlock()

	defer func() {
		s.mediaMu.Lock()
		delete(s.mediaInflight, flightKey)
		s.mediaMu.Unlock()
		close(f.done)
	}()

	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		f.err = err
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "cache_init_failed"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	endpoint := fmt.Sprintf("/message/%s/download?phone=%s", url.PathEscape(msgID), url.QueryEscape(phone))
	code, rawJSON, err := live.ProxyJSON(ctx, http.MethodGet, endpoint, dev, nil)
	if err != nil || code < 200 || code >= 300 {
		f.err = fmt.Errorf("gowa download status %d: %v", code, err)
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "gowa_download_failed"})
		return
	}

	var parsed struct {
		Results struct {
			FilePath string `json:"file_path"`
			FileURL  string `json:"file_url"`
		} `json:"results"`
	}
	if err := json.Unmarshal(rawJSON, &parsed); err != nil {
		f.err = fmt.Errorf("invalid json from gowa")
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "media_not_found"})
		return
	}

	rel, okPath := normalizeGowaStaticPath(parsed.Results.FilePath, parsed.Results.FileURL)
	if !okPath {
		f.err = fmt.Errorf("invalid media path: %q", parsed.Results.FilePath)
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_media_path"})
		return
	}

	resp, err := live.ProxyStream(ctx, rel, dev)
	if err != nil {
		f.err = err
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "media_stream_failed"})
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		f.err = fmt.Errorf("upstream status %d", resp.StatusCode)
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "media_upstream_failed"})
		return
	}

	rawBytes, err := io.ReadAll(io.LimitReader(resp.Body, chatMediaMaxBytes+1))
	if err != nil || len(rawBytes) == 0 || len(rawBytes) > chatMediaMaxBytes {
		f.err = fmt.Errorf("invalid media payload size")
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "media_too_large"})
		return
	}

	// Strictly only cache/compress image payloads (never PDF/DOCX/MP4/audio).
	detectedMIME := http.DetectContentType(rawBytes)
	if !isWebPMagic(rawBytes) && !isRasterImageMIME(detectedMIME) {
		f.err = fmt.Errorf("non-image media type: %s", detectedMIME)
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]any{"error": "unsupported_media_type"})
		return
	}

	webpBytes, okWebP := convertImageToWebP(ctx, rawBytes)
	if okWebP {
		if err := writeFileAtomic(webpPath, webpBytes); err != nil {
			f.err = err
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "cache_write_failed"})
			return
		}
		f.path = webpPath
		f.mime = "image/webp"
		s.maybePruneMediaCache(cacheDir)
		s.serveCachedFile(w, r, webpPath, "image/webp", "miss-webp")
		return
	}

	if err := writeFileAtomic(origPath, rawBytes); err != nil {
		f.err = err
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "cache_write_failed"})
		return
	}
	mime := http.DetectContentType(rawBytes)
	f.path = origPath
	f.mime = mime
	s.maybePruneMediaCache(cacheDir)
	s.serveCachedFile(w, r, origPath, mime, "miss-orig")
}
