package httpapi

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestConvertImageToWebP(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 1600, 900))
	for y := 0; y < 900; y++ {
		for x := 0; x < 1600; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 180, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}

	out, ok := convertImageToWebP(context.Background(), buf.Bytes())
	if !ok {
		t.Fatalf("expected WebP conversion to succeed (cwebp or ffmpeg should be installed)")
	}
	if !isWebPMagic(out) {
		t.Fatalf("expected valid RIFF/WEBP header, got %q", out[:min(12, len(out))])
	}
	if len(out) >= buf.Len() {
		t.Fatalf("expected WebP (%d bytes) to be smaller than PNG (%d bytes)", len(out), buf.Len())
	}

	// Small image should stay WebP and keep its dimensions
	small := image.NewRGBA(image.Rect(0, 0, 200, 150))
	var sbuf bytes.Buffer
	if err := png.Encode(&sbuf, small); err != nil {
		t.Fatalf("encode small png: %v", err)
	}
	sout, sok := convertImageToWebP(context.Background(), sbuf.Bytes())
	if !sok || !isWebPMagic(sout) {
		t.Fatalf("expected small PNG conversion to succeed")
	}
}

func TestPruneMediaCacheEvictsOldest(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	files := []struct {
		name string
		size int
		age  time.Duration
	}{
		{"old.webp", 1000, 3 * time.Hour},
		{"mid.webp", 1000, 2 * time.Hour},
		{"new.webp", 1000, 1 * time.Hour},
	}
	for _, f := range files {
		p := filepath.Join(dir, f.name)
		if err := os.WriteFile(p, bytes.Repeat([]byte("a"), f.size), 0o600); err != nil {
			t.Fatalf("write %s: %v", f.name, err)
		}
		mt := now.Add(-f.age)
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatalf("chtimes %s: %v", f.name, err)
		}
	}

	removed, total := pruneMediaCache(dir, 2000)
	if removed != 1 || total != 2000 {
		t.Fatalf("expected removed=1 total=2000, got removed=%d total=%d", removed, total)
	}
	if _, err := os.Stat(filepath.Join(dir, "old.webp")); !os.IsNotExist(err) {
		t.Fatalf("expected old.webp to be evicted")
	}
	if _, err := os.Stat(filepath.Join(dir, "new.webp")); err != nil {
		t.Fatalf("expected new.webp to remain")
	}
}

func TestNormalizeGowaStaticPath(t *testing.T) {
	rel, ok := normalizeGowaStaticPath(`statics\media\12345\2026-12-27/foo.jfif`, "")
	if !ok || rel != "/statics/media/12345/2026-12-27/foo.jfif" {
		t.Fatalf("unexpected normalized path: ok=%v rel=%q", ok, rel)
	}
	rel2, ok2 := normalizeGowaStaticPath(`statics\bad`, "http://127.0.0.1:3001/statics/media/a/b.webp")
	if !ok2 || rel2 != "/statics/media/a/b.webp" {
		t.Fatalf("expected file_url preference, got ok=%v rel=%q", ok2, rel2)
	}
	if _, ok3 := normalizeGowaStaticPath(`statics\..\..\secret`, ""); ok3 {
		t.Fatalf("expected path traversal to be rejected")
	}
}

func TestConvertImageToWebPRejectsNonImages(t *testing.T) {
	pdfBytes := []byte("%PDF-1.7\n1 0 obj\n<< /Type /Catalog >>\nendobj\n")
	outPDF, okPDF := convertImageToWebP(context.Background(), pdfBytes)
	if okPDF {
		t.Fatalf("expected PDF bytes to be rejected from WebP compression")
	}
	if !bytes.Equal(outPDF, pdfBytes) {
		t.Fatalf("expected PDF bytes to remain unmodified")
	}

	mp4Bytes := []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'm', 'p', '4', '2', 0x00, 0x00, 0x00, 0x00}
	outMP4, okMP4 := convertImageToWebP(context.Background(), mp4Bytes)
	if okMP4 {
		t.Fatalf("expected MP4 bytes to be rejected from WebP compression")
	}
	if !bytes.Equal(outMP4, mp4Bytes) {
		t.Fatalf("expected MP4 bytes to remain unmodified")
	}
}

func TestSanitizeDownloadFilenameAndHeader(t *testing.T) {
	if got := sanitizeDownloadFilename(`../../evil"file;name.pdf`, ""); got != `evilfilename.pdf` {
		t.Fatalf("unexpected sanitized filename: %q", got)
	}
	if got := sanitizeDownloadFilename("", `statics\media\123\uu-no-1-tahun-2024 (1).pdf`); got != "uu-no-1-tahun-2024 (1).pdf" {
		t.Fatalf("unexpected fallback filename: %q", got)
	}
	hdr := formatContentDisposition("attachment", "Laporan Revisi (Final).pdf")
	expected := `attachment; filename="Laporan Revisi (Final).pdf"; filename*=UTF-8''Laporan%20Revisi%20%28Final%29.pdf`
	if hdr != expected {
		t.Fatalf("unexpected Content-Disposition:\ngot:  %s\nwant: %s", hdr, expected)
	}
}

func TestEnsureGowaSendableImageConvertsWebPToPNG(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 240, 180))
	for y := 0; y < 180; y++ {
		for x := 0; x < 240; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 200, A: 255})
		}
	}
	var pbuf bytes.Buffer
	if err := png.Encode(&pbuf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	webpBytes, ok := convertImageToWebP(context.Background(), pbuf.Bytes())
	if !ok || !isWebPMagic(webpBytes) {
		t.Fatalf("expected PNG->WebP conversion to succeed")
	}

	outBytes, outName, outMIME, err := ensureGowaSendableImage(context.Background(), webpBytes, "qris-pay.webp")
	if err != nil {
		t.Fatalf("ensureGowaSendableImage failed: %v", err)
	}
	if outMIME != "image/png" && outMIME != "image/jpeg" {
		t.Fatalf("expected image/png or image/jpeg, got %q", outMIME)
	}
	if outName != "qris-pay.png" && outName != "qris-pay.jpg" {
		t.Fatalf("unexpected output filename: %q", outName)
	}
	if len(outBytes) < 8 || (outMIME == "image/png" && string(outBytes[:4]) != "\x89PNG") {
		t.Fatalf("output bytes do not match declared MIME %q", outMIME)
	}
}
