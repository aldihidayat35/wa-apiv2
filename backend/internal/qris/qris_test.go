package qris

import (
	"bytes"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const realGoPayQRISPath = `C:\Users\USER\.gemini\antigravity\brain\1fa40ce9-14b4-4b21-acc2-4ab5dff881ac\.user_uploaded\media_1798382334705_a2df37ce.jpg`

func makeSyntheticStaticQRIS() string {
	merchantInfo := "0014COM.GO-JEK.WWW01189360091431090227000215ID10254109022700303UMI"
	entries := []TLVEntry{
		{Tag: "00", Value: "01"},
		{Tag: "01", Value: "11"},
		{Tag: "26", Value: merchantInfo},
		{Tag: "51", Value: "0014ID.CO.QRIS.WWW0215ID10254109022700303UMI"},
		{Tag: "52", Value: "5999"},
		{Tag: "53", Value: "360"},
		{Tag: "58", Value: "ID"},
		{Tag: "59", Value: "PAYMENT DIGITAL & KREATIF"},
		{Tag: "60", Value: "JAKARTA"},
	}
	raw := serializeTLV(entries) + "6304"
	return raw + FormatCRC(CRC16CCITT([]byte(raw)))
}

func TestCRC16AndDynamicRewrite(t *testing.T) {
	// Standard CRC-16/CCITT-FALSE check vector ("123456789" -> 0x29B1)
	if got := CRC16CCITT([]byte("123456789")); got != 0x29B1 {
		t.Fatalf("CRC16CCITT(123456789) = 0x%04X, want 0x29B1", got)
	}

	staticPayload := makeSyntheticStaticQRIS()
	dyn, meta, err := GenerateDynamic(staticPayload, 150000)
	if err != nil {
		t.Fatalf("GenerateDynamic failed: %v", err)
	}
	if meta.PointOfInitiation != "12" {
		t.Fatalf("expected POI=12, got %q", meta.PointOfInitiation)
	}
	if meta.NMID != "ID1025410902270" {
		t.Fatalf("expected NMID=ID1025410902270, got %q", meta.NMID)
	}

	entries, err := ParseTLV(dyn)
	if err != nil {
		t.Fatalf("ParseTLV(dyn) failed: %v", err)
	}
	foundAmt := ""
	for _, e := range entries {
		if e.Tag == "54" {
			foundAmt = e.Value
		}
	}
	if foundAmt != "150000" {
		t.Fatalf("expected tag 54=150000, got %q", foundAmt)
	}
	if _, err := ValidateAndParse(dyn); err != nil {
		t.Fatalf("expected generated dynamic payload to pass CRC validation: %v", err)
	}
	if FormatRupiah(150000) != "Rp 150.000" {
		t.Fatalf("unexpected FormatRupiah: %q", FormatRupiah(150000))
	}
}

func TestRealGoPayQRISDecodeGenerateAndRoundTripScan(t *testing.T) {
	raw, err := os.ReadFile(realGoPayQRISPath)
	if err != nil {
		t.Skipf("real GoPay QRIS image not available: %v", err)
	}

	staticPayload, err := DecodeImage(raw)
	if err != nil {
		t.Fatalf("DecodeImage on real GoPay QRIS failed: %v", err)
	}
	meta, err := ValidateAndParse(staticPayload)
	if err != nil {
		t.Fatalf("ValidateAndParse on decoded GoPay QRIS failed: %v (payload=%q)", err, staticPayload)
	}
	t.Logf("Decoded GoPay QRIS: merchant=%q city=%q nmid=%q acquirer=%q poi=%q len=%d",
		meta.MerchantName, meta.MerchantCity, meta.NMID, meta.Acquirer, meta.PointOfInitiation, len(staticPayload))

	normMerchant := strings.Join(strings.Fields(strings.ToUpper(meta.MerchantName)), " ")
	if !strings.Contains(normMerchant, "PAYMENT DIGITAL") {
		t.Fatalf("expected merchant name to contain PAYMENT DIGITAL, got %q", meta.MerchantName)
	}
	if !strings.Contains(meta.NMID, "ID1025410902270") {
		t.Fatalf("expected NMID to contain ID1025410902270, got %q", meta.NMID)
	}

	for _, amt := range []int64{1000, 15000, 50000, 75000, 105000, 125000, 150000, 250000, 999999, 1500000} {
		dyn, dmeta, err := GenerateDynamic(staticPayload, amt)
		if err != nil {
			t.Fatalf("GenerateDynamic(%d) failed: %v", amt, err)
		}
		cardPNG, err := RenderCardPNG(dyn, dmeta, amt, "INV-DP-TEST · ORD-001")
		if err != nil {
			t.Fatalf("RenderCardPNG(%d) failed: %v", amt, err)
		}
		redecoded, err := DecodeImage(cardPNG)
		if err != nil {
			t.Fatalf("re-decode rendered PNG (%d) failed: %v", amt, err)
		}
		if redecoded != dyn {
			t.Fatalf("round-trip mismatch for %d:\nwant: %s\ngot:  %s", amt, dyn, redecoded)
		}
		if amt == 50000 {
			outPath := `C:\Users\USER\.gemini\antigravity\brain\36c358c3-dda6-43e9-b6e9-a2d065e1077d\scratch\qris-preview-50000.png`
			_ = os.MkdirAll(filepath.Dir(outPath), 0o700)
			if werr := os.WriteFile(outPath, cardPNG, 0o600); werr != nil {
				t.Logf("warning writing preview png: %v", werr)
			}
		}
	}
}

func TestRenderOfficialGoPayTemplateWithAmount(t *testing.T) {
	raw, err := os.ReadFile(realGoPayQRISPath)
	if err != nil {
		t.Skipf("official GoPay standee image not available: %v", err)
	}
	srcImg, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("decode template failed: %v", err)
	}
	box, ok := DetectQRBoundingBox(srcImg)
	if !ok {
		t.Fatalf("expected DetectQRBoundingBox to succeed on official GoPay standee")
	}
	t.Logf("Detected QR box: %v (%dx%d)", box, box.Dx(), box.Dy())
	if box.Dx() < 380 || box.Dx() > 450 {
		t.Fatalf("unexpected QR box width: %d", box.Dx())
	}

	staticPayload, err := DecodeImage(raw)
	if err != nil {
		t.Fatalf("DecodeImage failed: %v", err)
	}

	for _, amt := range []int64{50, 1000, 50000, 75000, 105000, 1500000} {
		dyn, dmeta, err := GenerateDynamic(staticPayload, amt)
		if err != nil {
			t.Fatalf("GenerateDynamic(%d) failed: %v", amt, err)
		}
		pngBytes, err := RenderTemplateCardPNG(raw, dyn, dmeta, amt)
		if err != nil {
			t.Fatalf("RenderTemplateCardPNG(%d) failed: %v", amt, err)
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(pngBytes))
		if err != nil {
			t.Fatalf("DecodeConfig rendered PNG (%d) failed: %v", amt, err)
		}
		if cfg.Width != srcImg.Bounds().Dx() || cfg.Height <= srcImg.Bounds().Dy() {
			t.Fatalf("expected height > %d with same width %d, got %dx%d", srcImg.Bounds().Dy(), srcImg.Bounds().Dx(), cfg.Width, cfg.Height)
		}
		redecoded, err := DecodeImage(pngBytes)
		if err != nil {
			t.Fatalf("DecodeImage rendered template PNG (%d) failed: %v", amt, err)
		}
		if redecoded != dyn {
			t.Fatalf("round-trip mismatch for %d", amt)
		}
		if amt == 50000 {
			outPath := `C:\Users\USER\.gemini\antigravity\brain\1fa40ce9-14b4-4b21-acc2-4ab5dff881ac\scratch\qris-gopay-template-50000.png`
			_ = os.MkdirAll(filepath.Dir(outPath), 0o700)
			if werr := os.WriteFile(outPath, pngBytes, 0o600); werr != nil {
				t.Fatalf("write sample preview failed: %v", werr)
			}
		}
	}
}
