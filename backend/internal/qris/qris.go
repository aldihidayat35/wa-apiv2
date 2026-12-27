package qris

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"strconv"
	"strings"

	"github.com/makiuchi-d/gozxing"
	zxqr "github.com/makiuchi-d/gozxing/qrcode"
	skipqr "github.com/skip2/go-qrcode"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	_ "golang.org/x/image/webp"
)

// TLVEntry represents one EMVCo Tag-Length-Value entry.
type TLVEntry struct {
	Tag   string
	Value string
}

// Meta holds human-readable metadata extracted from an EMVCo QRIS payload.
type Meta struct {
	MerchantName      string `json:"merchant_name"`
	MerchantCity      string `json:"merchant_city"`
	NMID              string `json:"nmid"`
	Acquirer          string `json:"acquirer"`
	Currency          string `json:"currency"`
	PointOfInitiation string `json:"point_of_initiation"`
}

// CRC16CCITT computes CRC-16/CCITT-FALSE (poly 0x1021, init 0xFFFF).
func CRC16CCITT(data []byte) uint16 {
	var crc uint16 = 0xFFFF
	for _, b := range data {
		crc ^= uint16(b) << 8
		for i := 0; i < 8; i++ {
			if (crc & 0x8000) != 0 {
				crc = (crc << 1) ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

// FormatCRC formats a CRC-16 checksum as 4 uppercase hex characters.
func FormatCRC(crc uint16) string {
	return fmt.Sprintf("%04X", crc)
}

// ParseTLV parses an EMVCo QRIS TLV payload strictly.
func ParseTLV(payload string) ([]TLVEntry, error) {
	s := strings.TrimSpace(payload)
	if len(s) < 8 {
		return nil, errors.New("payload QRIS terlalu pendek")
	}
	var out []TLVEntry
	for i := 0; i < len(s); {
		if i+4 > len(s) {
			return nil, fmt.Errorf("header TLV tidak lengkap pada posisi %d", i)
		}
		tag := s[i : i+2]
		lenStr := s[i+2 : i+4]
		if tag[0] < '0' || tag[0] > '9' || tag[1] < '0' || tag[1] > '9' {
			return nil, fmt.Errorf("tag TLV tidak valid %q pada posisi %d", tag, i)
		}
		length, err := strconv.Atoi(lenStr)
		if err != nil || length < 0 {
			return nil, fmt.Errorf("panjang TLV tidak valid %q untuk tag %s", lenStr, tag)
		}
		start := i + 4
		end := start + length
		if end > len(s) {
			return nil, fmt.Errorf("nilai TLV terpotong untuk tag %s (butuh %d byte)", tag, length)
		}
		out = append(out, TLVEntry{Tag: tag, Value: s[start:end]})
		i = end
	}
	return out, nil
}

func serializeTLV(entries []TLVEntry) string {
	var b strings.Builder
	for _, e := range entries {
		b.WriteString(e.Tag)
		fmt.Fprintf(&b, "%02d", len(e.Value))
		b.WriteString(e.Value)
	}
	return b.String()
}

// ValidateAndParse checks TLV integrity and CRC-16/CCITT-FALSE, then extracts merchant metadata.
func ValidateAndParse(payload string) (Meta, error) {
	s := strings.TrimSpace(payload)
	entries, err := ParseTLV(s)
	if err != nil {
		return Meta{}, err
	}
	if len(entries) == 0 || entries[0].Tag != "00" {
		return Meta{}, errors.New("payload QRIS harus diawali tag 00")
	}
	last := entries[len(entries)-1]
	if last.Tag != "63" || len(last.Value) != 4 {
		return Meta{}, errors.New("tag checksum CRC (63) tidak ditemukan atau tidak valid")
	}
	body := s[:len(s)-4]
	expected := FormatCRC(CRC16CCITT([]byte(body)))
	if !strings.EqualFold(last.Value, expected) {
		return Meta{}, fmt.Errorf("checksum CRC QRIS tidak cocok (got %s, want %s)", last.Value, expected)
	}

	var meta Meta
	for _, e := range entries {
		switch e.Tag {
		case "01":
			meta.PointOfInitiation = e.Value
		case "53":
			meta.Currency = e.Value
		case "59":
			meta.MerchantName = strings.TrimSpace(e.Value)
		case "60":
			meta.MerchantCity = strings.TrimSpace(e.Value)
		case "51":
			if subs, serr := ParseTLV(e.Value); serr == nil {
				for _, sub := range subs {
					switch sub.Tag {
					case "00":
						if meta.Acquirer == "" {
							meta.Acquirer = strings.TrimSpace(sub.Value)
						}
					case "02":
						if meta.NMID == "" {
							meta.NMID = strings.TrimSpace(sub.Value)
						}
					}
				}
			}
		default:
			tagNum, _ := strconv.Atoi(e.Tag)
			if tagNum >= 26 && tagNum <= 45 {
				if subs, serr := ParseTLV(e.Value); serr == nil {
					for _, sub := range subs {
						if sub.Tag == "00" && meta.Acquirer == "" {
							meta.Acquirer = strings.TrimSpace(sub.Value)
						}
						if sub.Tag == "02" && strings.HasPrefix(strings.ToUpper(sub.Value), "ID") && meta.NMID == "" {
							meta.NMID = strings.TrimSpace(sub.Value)
						}
					}
				}
			}
		}
	}
	return meta, nil
}

// GenerateDynamic converts a static (or existing) QRIS payload into a dynamic QRIS with a fixed IDR amount.
func GenerateDynamic(staticPayload string, amountIDR int64) (string, Meta, error) {
	if amountIDR < 1 {
		return "", Meta{}, errors.New("nominal QRIS minimal Rp1")
	}
	if _, err := ValidateAndParse(staticPayload); err != nil {
		return "", Meta{}, err
	}
	entries, err := ParseTLV(strings.TrimSpace(staticPayload))
	if err != nil {
		return "", Meta{}, err
	}

	amountStr := strconv.FormatInt(amountIDR, 10)
	rebuilt := make([]TLVEntry, 0, len(entries)+2)
	hasPOI := false
	hasAmount := false

	for _, e := range entries {
		if e.Tag == "54" || e.Tag == "63" {
			continue
		}
		if e.Tag == "01" {
			rebuilt = append(rebuilt, TLVEntry{Tag: "01", Value: "12"})
			hasPOI = true
			continue
		}
		if !hasAmount && e.Tag == "58" {
			rebuilt = append(rebuilt, TLVEntry{Tag: "54", Value: amountStr})
			hasAmount = true
		}
		rebuilt = append(rebuilt, e)
		if !hasAmount && e.Tag == "53" {
			rebuilt = append(rebuilt, TLVEntry{Tag: "54", Value: amountStr})
			hasAmount = true
		}
	}

	if !hasPOI {
		withPOI := make([]TLVEntry, 0, len(rebuilt)+1)
		for i, e := range rebuilt {
			withPOI = append(withPOI, e)
			if i == 0 && e.Tag == "00" {
				withPOI = append(withPOI, TLVEntry{Tag: "01", Value: "12"})
			}
		}
		rebuilt = withPOI
	}
	if !hasAmount {
		rebuilt = append(rebuilt, TLVEntry{Tag: "54", Value: amountStr})
	}

	withoutCRC := serializeTLV(rebuilt) + "6304"
	finalPayload := withoutCRC + FormatCRC(CRC16CCITT([]byte(withoutCRC)))
	meta, err := ValidateAndParse(finalPayload)
	if err != nil {
		return "", Meta{}, fmt.Errorf("validasi QRIS dinamis gagal: %w", err)
	}
	return finalPayload, meta, nil
}

func decodeSingleImage(img image.Image) (string, error) {
	bmp, err := gozxing.NewBinaryBitmapFromImage(img)
	if err != nil {
		return "", err
	}
	reader := zxqr.NewQRCodeReader()
	hints := map[gozxing.DecodeHintType]interface{}{
		gozxing.DecodeHintType_TRY_HARDER: true,
	}
	res, err := reader.Decode(bmp, hints)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(res.GetText()), nil
}

func cropSubImage(src image.Image, r image.Rectangle) image.Image {
	b := src.Bounds()
	clamped := r.Intersect(b)
	dst := image.NewRGBA(image.Rect(0, 0, clamped.Dx(), clamped.Dy()))
	draw.Draw(dst, dst.Bounds(), src, clamped.Min, draw.Src)
	return dst
}

// DecodeImage decodes a QR code string from JPEG, PNG, GIF, or WebP image bytes.
// Falls back to center crops for poster-style QRIS cards.
func DecodeImage(raw []byte) (string, error) {
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return "", fmt.Errorf("gagal membaca format gambar: %w", err)
	}
	if txt, derr := decodeSingleImage(img); derr == nil && txt != "" {
		return txt, nil
	}

	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	crops := []image.Rectangle{
		// Middle 75% x 65%
		image.Rect(b.Min.X+w/8, b.Min.Y+h/6, b.Min.X+w*7/8, b.Min.Y+h*5/6),
		// Square around center-upper/middle QRIS poster area
		image.Rect(b.Min.X+w/10, b.Min.Y+h/4, b.Min.X+w*9/10, b.Min.Y+h*4/5),
		// Wider central band
		image.Rect(b.Min.X+w/16, b.Min.Y+h/5, b.Min.X+w*15/16, b.Min.Y+h*4/5),
	}
	for _, rect := range crops {
		if txt, derr := decodeSingleImage(cropSubImage(img, rect)); derr == nil && txt != "" {
			return txt, nil
		}
	}
	return "", errors.New("kode QR tidak terdeteksi pada gambar — pastikan gambar jelas atau tempel string QRIS secara manual")
}

// FormatRupiah formats an integer amount as Indonesian Rupiah (e.g. "Rp 150.000").
func FormatRupiah(amount int64) string {
	neg := amount < 0
	if neg {
		amount = -amount
	}
	s := strconv.FormatInt(amount, 10)
	var out strings.Builder
	n := len(s)
	for i, ch := range s {
		if i > 0 && (n-i)%3 == 0 {
			out.WriteByte('.')
		}
		out.WriteRune(ch)
	}
	if neg {
		return "-Rp " + out.String()
	}
	return "Rp " + out.String()
}

func fillRect(dst *image.RGBA, x0, y0, x1, y1 int, col color.Color) {
	draw.Draw(dst, image.Rect(x0, y0, x1, y1), &image.Uniform{C: col}, image.Point{}, draw.Src)
}

func strokeRect(dst *image.RGBA, x0, y0, x1, y1, thickness int, col color.Color) {
	fillRect(dst, x0, y0, x1, y0+thickness, col)
	fillRect(dst, x0, y1-thickness, x1, y1, col)
	fillRect(dst, x0, y0, x0+thickness, y1, col)
	fillRect(dst, x1-thickness, y0, x1, y1, col)
}

func drawCenteredText(dst *image.RGBA, face font.Face, text string, centerX, baselineY int, col color.Color) {
	d := &font.Drawer{
		Dst:  dst,
		Src:  image.NewUniform(col),
		Face: face,
	}
	w := d.MeasureString(text).Ceil()
	d.Dot = fixed.P(centerX-w/2, baselineY)
	d.DrawString(text)
}

func wrapText(face font.Face, text string, maxWidth int) []string {
	words := strings.Fields(text)
	if len(words) == 0 {
		return nil
	}
	d := &font.Drawer{Face: face}
	var lines []string
	cur := words[0]
	for _, w := range words[1:] {
		cand := cur + " " + w
		if d.MeasureString(cand).Ceil() <= maxWidth {
			cur = cand
		} else {
			lines = append(lines, cur)
			cur = w
		}
	}
	lines = append(lines, cur)
	return lines
}

func renderVerifiedQRMatrix(dynamicPayload string, maxSize int, disableBorder bool) (*image.RGBA, int, error) {
	var (
		qrImg        *image.RGBA
		actualQRSize int
	)
	for _, lvl := range []skipqr.RecoveryLevel{skipqr.High, skipqr.Medium, skipqr.Highest, skipqr.Low} {
		qrObj, qerr := skipqr.New(dynamicPayload, lvl)
		if qerr != nil {
			continue
		}
		qrObj.DisableBorder = disableBorder
		bm := qrObj.Bitmap()
		modules := len(bm)
		if modules <= 0 {
			continue
		}
		scale := maxSize / modules
		if scale < 4 {
			scale = 4
		}
		sz := modules * scale
		cand := image.NewRGBA(image.Rect(0, 0, sz, sz))
		draw.Draw(cand, cand.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
		for row := 0; row < modules; row++ {
			for col := 0; col < modules; col++ {
				if bm[row][col] {
					x0 := col * scale
					y0 := row * scale
					fillRect(cand, x0, y0, x0+scale, y0+scale, color.Black)
				}
			}
		}
		// Pad a small white border when verifying borderless matrices so gozxing always detects finder patterns.
		verifyImg := cand
		if disableBorder {
			pad := scale * 4
			padded := image.NewRGBA(image.Rect(0, 0, sz+pad*2, sz+pad*2))
			draw.Draw(padded, padded.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
			draw.Draw(padded, image.Rect(pad, pad, pad+sz, pad+sz), cand, image.Point{}, draw.Src)
			verifyImg = padded
		}
		if decoded, derr := decodeSingleImage(verifyImg); derr == nil && decoded == dynamicPayload {
			qrImg = cand
			actualQRSize = sz
			break
		}
		if qrImg == nil {
			qrImg = cand
			actualQRSize = sz
		}
	}
	if qrImg == nil {
		return nil, 0, errors.New("gagal membuat QR code yang valid")
	}
	return qrImg, actualQRSize, nil
}

func isNeutralDark(c color.Color, maxVal, maxDiff uint32) bool {
	r, g, b, _ := c.RGBA()
	r8, g8, b8 := r>>8, g>>8, b>>8
	if r8 >= maxVal || g8 >= maxVal || b8 >= maxVal {
		return false
	}
	minC, maxC := r8, r8
	if g8 < minC {
		minC = g8
	}
	if b8 < minC {
		minC = b8
	}
	if g8 > maxC {
		maxC = g8
	}
	if b8 > maxC {
		maxC = b8
	}
	return (maxC - minC) < maxDiff
}

// DetectQRBoundingBox locates the central square QR code matrix inside an official QRIS standee image.
func DetectQRBoundingBox(img image.Image) (image.Rectangle, bool) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 120 || h < 120 {
		return image.Rectangle{}, false
	}

	yStart := b.Min.Y + h*18/100
	yEnd := b.Min.Y + h*86/100
	xStart := b.Min.X + w*4/100
	xEnd := b.Min.X + w*96/100
	minDarkPerRow := w * 14 / 100
	minSpan := w * 40 / 100

	type rowInfo struct {
		y      int
		active bool
		rx0    int
		rx1    int
	}
	rows := make([]rowInfo, 0, yEnd-yStart)
	for y := yStart; y < yEnd; y++ {
		dark := 0
		rx0, rx1 := xEnd, xStart
		for x := xStart; x < xEnd; x++ {
			if isNeutralDark(img.At(x, y), 75, 40) {
				dark++
				if x < rx0 {
					rx0 = x
				}
				if x > rx1 {
					rx1 = x
				}
			}
		}
		active := dark >= minDarkPerRow && (rx1-rx0) >= minSpan
		rows = append(rows, rowInfo{y: y, active: active, rx0: rx0, rx1: rx1})
	}

	// Longest vertical run allowing <= 2px internal gaps (between QR module rows).
	bestStart, bestEnd := -1, -1
	curStart, curEnd, gap := -1, -1, 0
	for i, ri := range rows {
		if ri.active {
			if curStart == -1 {
				curStart = i
			}
			curEnd = i
			gap = 0
		} else if curStart != -1 {
			gap++
			if gap > 2 {
				if (curEnd - curStart) > (bestEnd - bestStart) {
					bestStart, bestEnd = curStart, curEnd
				}
				curStart, curEnd, gap = -1, -1, 0
			}
		}
	}
	if curStart != -1 && (curEnd-curStart) > (bestEnd-bestStart) {
		bestStart, bestEnd = curStart, curEnd
	}
	if bestStart == -1 || bestEnd <= bestStart {
		return image.Rectangle{}, false
	}

	minY := rows[bestStart].y
	maxY := rows[bestEnd].y
	minX, maxX := xEnd, xStart
	for i := bestStart; i <= bestEnd; i++ {
		if !rows[i].active {
			continue
		}
		if rows[i].rx0 < minX {
			minX = rows[i].rx0
		}
		if rows[i].rx1 > maxX {
			maxX = rows[i].rx1
		}
	}

	bw := maxX - minX + 1
	bh := maxY - minY + 1
	if bw < w*40/100 || bw > w*92/100 || bh <= 0 {
		return image.Rectangle{}, false
	}
	ratio := bw * 100 / bh
	if ratio < 88 || ratio > 112 {
		return image.Rectangle{}, false
	}

	side := bw
	if bh > side {
		side = bh
	}
	cx := (minX + maxX + 1) / 2
	cy := (minY + maxY + 1) / 2
	rect := image.Rect(cx-side/2, cy-side/2, cx-side/2+side, cy-side/2+side).Intersect(b)
	return rect, true
}

// RenderTemplateCardPNG preserves an uploaded official QRIS standee image (such as GoPay QRIS/GPN),
// replaces only the QR code matrix with the dynamic EMVCo QR code, and inserts a clean white strip
// directly below the QR box displaying ONLY the formatted amount (e.g. "Rp 50.000").
func RenderTemplateCardPNG(templateRaw []byte, dynamicPayload string, _ Meta, amountIDR int64) ([]byte, error) {
	if _, err := ValidateAndParse(dynamicPayload); err != nil {
		return nil, err
	}
	src, _, err := image.Decode(bytes.NewReader(templateRaw))
	if err != nil {
		return nil, fmt.Errorf("gagal membaca gambar template QRIS: %w", err)
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()

	// Normalize to 0-origin RGBA for clean slicing and pixel writes.
	norm := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(norm, norm.Bounds(), src, b.Min, draw.Src)

	qrBox, ok := DetectQRBoundingBox(norm)
	if !ok {
		return nil, errors.New("kotak QR pada gambar template tidak terdeteksi")
	}

	// Find the clean white gap between qrBox.Max.Y and "SATU QRIS UNTUK SEMUA" below it.
	searchEnd := qrBox.Max.Y + h/10
	if searchEnd >= h {
		searchEnd = h - 1
	}
	textStartY := searchEnd
	for y := qrBox.Max.Y + 4; y <= searchEnd; y++ {
		darkCount := 0
		for x := qrBox.Min.X; x < qrBox.Max.X; x++ {
			if isNeutralDark(norm.At(x, y), 110, 45) {
				darkCount++
			}
		}
		if darkCount >= 6 {
			textStartY = y
			break
		}
	}
	splitY := (qrBox.Max.Y + textStartY) / 2
	if splitY <= qrBox.Max.Y {
		splitY = qrBox.Max.Y + 1
	}
	if splitY >= h-1 {
		splitY = h - 2
	}

	stripH := w * 70 / 600
	if stripH < 62 {
		stripH = 62
	}

	colWhite := color.RGBA{255, 255, 255, 255}
	colInk := color.RGBA{17, 17, 17, 255}

	canvas := image.NewRGBA(image.Rect(0, 0, w, h+stripH))
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{C: colWhite}, image.Point{}, draw.Src)

	// 1. Copy top part (0..splitY) unchanged.
	draw.Draw(canvas, image.Rect(0, 0, w, splitY), norm, image.Point{0, 0}, draw.Src)

	// 2. Seamlessly bridge outer left/right margins (no sawtooth tiling) while keeping center strip pure white.
	leftEdge := qrBox.Min.X - 10
	if leftEdge < 0 {
		leftEdge = 0
	}
	rightEdge := qrBox.Max.X + 10
	if rightEdge > w {
		rightEdge = w
	}

	isRed := func(c color.Color) bool {
		r, g, b, _ := c.RGBA()
		r8, g8, b8 := r>>8, g>>8, b>>8
		return r8 > 160 && g8 < 100 && b8 < 110
	}
	lerpColor := func(c0, c1 color.Color, t float64) color.RGBA {
		r0, g0, b0, _ := c0.RGBA()
		r1, g1, b1, _ := c1.RGBA()
		return color.RGBA{
			R: uint8((float64(r0>>8)*(1-t) + float64(r1>>8)*t)),
			G: uint8((float64(g0>>8)*(1-t) + float64(g1>>8)*t)),
			B: uint8((float64(b0>>8)*(1-t) + float64(b1>>8)*t)),
			A: 255,
		}
	}

	// Detect right-side red corner diagonal on the bottom section so we can continue it smoothly with ZERO kink/notch.
	topRow := splitY - 1
	if topRow < 0 {
		topRow = 0
	}
	findFirstRedX := func(row int) int {
		if row < 0 || row >= h {
			return -1
		}
		for x := rightEdge; x < w; x++ {
			if isRed(norm.At(x, row)) {
				return x
			}
		}
		return -1
	}
	botRedX0 := findFirstRedX(splitY)
	botRedSampleDist := 12
	if splitY+botRedSampleDist >= h {
		botRedSampleDist = h - 1 - splitY
	}
	botRedX1 := -1
	if botRedSampleDist > 2 {
		botRedX1 = findFirstRedX(splitY + botRedSampleDist)
	}
	hasStraightRedCorner := botRedX0 >= 0 && botRedX1 >= 0 && botRedX0 > botRedX1

	var redFill color.Color
	if hasStraightRedCorner {
		redFill = norm.At(w-1, splitY)
		// Clear the old disconnected red tip + its anti-alias pink JPEG fringe above splitY.
		isReddish := func(c color.Color) bool {
			r, g, b, _ := c.RGBA()
			r8, g8, b8 := int(r>>8), int(g>>8), int(b>>8)
			return r8 > g8+20 && r8 > b8+16
		}
		for y := topRow; y >= 0 && y >= qrBox.Min.Y; y-- {
			found := false
			for x := rightEdge; x < w; x++ {
				if isReddish(norm.At(x, y)) {
					canvas.Set(x, y, colWhite)
					found = true
				}
			}
			if !found {
				break
			}
		}
	}

	for dy := 0; dy < stripH; dy++ {
		t := float64(dy+1) / float64(stripH+1)
		// Left outer margin: smooth vertical blend of white/light-gray batik background
		for x := 0; x < leftEdge; x++ {
			canvas.Set(x, splitY+dy, lerpColor(norm.At(x, topRow), norm.At(x, splitY), t))
		}
		// Right outer margin: straight anti-aliased continuation of bottom red diagonal corner
		if hasStraightRedCorner && redFill != nil {
			slope := float64(botRedX0-botRedX1) / float64(botRedSampleDist)
			distAboveBottom := float64(stripH - dy)
			edgeXf := float64(botRedX0) + slope*distAboveBottom
			for x := rightEdge; x < w; x++ {
				fx := float64(x)
				if fx >= edgeXf+0.5 {
					canvas.Set(x, splitY+dy, redFill)
				} else if fx <= edgeXf-0.5 {
					canvas.Set(x, splitY+dy, colWhite)
				} else {
					cov := fx - (edgeXf - 0.5)
					canvas.Set(x, splitY+dy, lerpColor(colWhite, redFill, cov))
				}
			}
		} else {
			for x := rightEdge; x < w; x++ {
				canvas.Set(x, splitY+dy, lerpColor(norm.At(x, topRow), norm.At(x, splitY), t))
			}
		}
	}

	// 3. Copy bottom part (splitY..h) shifted down by stripH so all official text/logos remain untouched.
	draw.Draw(canvas, image.Rect(0, splitY+stripH, w, h+stripH), norm, image.Point{0, splitY}, draw.Src)

	// 4. White out old static QR area completely (with slight padding around old quiet zone).
	padClear := 8
	clearX0 := qrBox.Min.X - padClear
	clearY0 := qrBox.Min.Y - padClear
	clearX1 := qrBox.Max.X + padClear
	clearY1 := qrBox.Max.Y + padClear
	if clearX0 < 0 {
		clearX0 = 0
	}
	if clearY0 < 0 {
		clearY0 = 0
	}
	if clearX1 > w {
		clearX1 = w
	}
	if clearY1 > splitY {
		clearY1 = splitY
	}
	fillRect(canvas, clearX0, clearY0, clearX1, clearY1, colWhite)

	// 5. Draw razor-sharp integer-scaled dynamic QR centered inside the original QR box.
	qrImg, actualQRSize, err := renderVerifiedQRMatrix(dynamicPayload, qrBox.Dx(), true)
	if err != nil {
		return nil, err
	}
	qrX := qrBox.Min.X + (qrBox.Dx()-actualQRSize)/2
	qrY := qrBox.Min.Y + (qrBox.Dy()-actualQRSize)/2
	draw.Draw(canvas, image.Rect(qrX, qrY, qrX+actualQRSize, qrY+actualQRSize), qrImg, image.Point{}, draw.Src)

	// 6. Render ONLY the formatted amount cleanly centered in the inserted white strip.
	boldFont, err := opentype.Parse(gobold.TTF)
	if err != nil {
		return nil, err
	}
	fontSize := float64(w) * 36.0 / 600.0
	if fontSize < 26 {
		fontSize = 26
	}
	amtFace, err := opentype.NewFace(boldFont, &opentype.FaceOptions{Size: fontSize, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		return nil, err
	}
	defer amtFace.Close()

	// Vertically center cap-height inside strip [splitY .. splitY+stripH].
	metrics := amtFace.Metrics()
	ascent := metrics.Ascent.Ceil()
	baselineY := splitY + (stripH+ascent)/2 - 4
	drawCenteredText(canvas, amtFace, FormatRupiah(amountIDR), w/2, baselineY, colInk)

	var buf bytes.Buffer
	if err := png.Encode(&buf, canvas); err != nil {
		return nil, err
	}
	pngBytes := buf.Bytes()

	// Verify round-trip scan integrity against the dynamic EMVCo payload.
	redecoded, err := DecodeImage(pngBytes)
	if err != nil {
		return nil, fmt.Errorf("verifikasi scan kartu QRIS template gagal: %w", err)
	}
	if redecoded != dynamicPayload {
		return nil, errors.New("verifikasi scan kartu QRIS template tidak cocok dengan nominal dinamis")
	}
	return pngBytes, nil
}

// RenderCardPNG generates a crisp, lossless PNG payment card containing the dynamic QRIS code.
func RenderCardPNG(dynamicPayload string, meta Meta, amountIDR int64, label string) ([]byte, error) {
	if _, err := ValidateAndParse(dynamicPayload); err != nil {
		return nil, err
	}

	const (
		cardW  = 720
		cardH  = 940
		qrSize = 480
	)

	qrImg, actualQRSize, err := renderVerifiedQRMatrix(dynamicPayload, qrSize, false)
	if err != nil {
		return nil, err
	}

	boldFont, err := opentype.Parse(gobold.TTF)
	if err != nil {
		return nil, err
	}
	regFont, err := opentype.Parse(goregular.TTF)
	if err != nil {
		return nil, err
	}

	newFace := func(f *opentype.Font, size float64) (font.Face, error) {
		return opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
	}

	headerFace, err := newFace(boldFont, 21)
	if err != nil {
		return nil, err
	}
	defer headerFace.Close()
	titleFace, err := newFace(boldFont, 26)
	if err != nil {
		return nil, err
	}
	defer titleFace.Close()
	subFace, err := newFace(regFont, 18)
	if err != nil {
		return nil, err
	}
	defer subFace.Close()
	amtFace, err := newFace(boldFont, 38)
	if err != nil {
		return nil, err
	}
	defer amtFace.Close()
	labelFace, err := newFace(boldFont, 19)
	if err != nil {
		return nil, err
	}
	defer labelFace.Close()
	footFace, err := newFace(regFont, 16)
	if err != nil {
		return nil, err
	}
	defer footFace.Close()

	colWhite := color.RGBA{255, 255, 255, 255}
	colInk := color.RGBA{20, 20, 20, 255}
	colMint := color.RGBA{82, 229, 168, 255}
	colYellow := color.RGBA{255, 229, 102, 255}
	colGray := color.RGBA{75, 75, 75, 255}

	canvas := image.NewRGBA(image.Rect(0, 0, cardW, cardH))
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{C: colWhite}, image.Point{}, draw.Src)

	// Mint Pop header bar
	fillRect(canvas, 0, 0, cardW, 74, colMint)
	fillRect(canvas, 0, 74, cardW, 78, colInk)
	drawCenteredText(canvas, headerFace, "QRIS PEMBAYARAN  •  NOMINAL OTOMATIS", cardW/2, 46, colInk)

	// Merchant Name (auto-wrap max 2 lines)
	merchant := strings.TrimSpace(meta.MerchantName)
	if merchant == "" {
		merchant = "QRIS MERCHANT"
	}
	mLines := wrapText(titleFace, merchant, cardW-80)
	if len(mLines) > 2 {
		mLines = mLines[:2]
	}
	curY := 124
	if len(mLines) == 2 {
		curY = 114
	}
	for _, ln := range mLines {
		drawCenteredText(canvas, titleFace, ln, cardW/2, curY, colInk)
		curY += 32
	}

	// NMID & City subtitle
	var subParts []string
	if strings.TrimSpace(meta.NMID) != "" {
		subParts = append(subParts, "NMID: "+strings.TrimSpace(meta.NMID))
	}
	if strings.TrimSpace(meta.MerchantCity) != "" {
		subParts = append(subParts, strings.TrimSpace(meta.MerchantCity))
	}
	if len(subParts) > 0 {
		drawCenteredText(canvas, subFace, strings.Join(subParts, "  •  "), cardW/2, curY+8, colGray)
	}

	// Framed QR code (generous white margin + razor-sharp integer-pixel QR)
	qrX := (cardW - actualQRSize) / 2
	qrY := 204 + (qrSize-actualQRSize)/2
	framePad := 16 + (qrSize-actualQRSize)/2
	frameX0 := (cardW-qrSize)/2 - 16
	frameY0 := 204 - 16
	frameX1 := (cardW+qrSize)/2 + 16
	frameY1 := 204 + qrSize + 16
	_ = framePad
	// Offset shadow
	fillRect(canvas, frameX0+6, frameY0+6, frameX1+6, frameY1+6, colInk)
	fillRect(canvas, frameX0, frameY0, frameX1, frameY1, colWhite)
	strokeRect(canvas, frameX0, frameY0, frameX1, frameY1, 3, colInk)
	draw.Draw(canvas, image.Rect(qrX, qrY, qrX+actualQRSize, qrY+actualQRSize), qrImg, image.Point{}, draw.Src)

	// Highlighted Amount Box
	boxX0, boxX1 := 96, cardW-96
	boxY0, boxY1 := 722, 800
	fillRect(canvas, boxX0+5, boxY0+5, boxX1+5, boxY1+5, colInk)
	fillRect(canvas, boxX0, boxY0, boxX1, boxY1, colYellow)
	strokeRect(canvas, boxX0, boxY0, boxX1, boxY1, 4, colInk)
	drawCenteredText(canvas, amtFace, FormatRupiah(amountIDR), cardW/2, boxY0+53, colInk)

	// Optional label (invoice/order code)
	cleanLabel := strings.TrimSpace(label)
	if len(cleanLabel) > 54 {
		cleanLabel = cleanLabel[:54]
	}
	if cleanLabel != "" {
		drawCenteredText(canvas, labelFace, cleanLabel, cardW/2, 842, colInk)
	}

	// Footer hint
	drawCenteredText(canvas, footFace, "Scan lewat GoPay, M-Banking, Dana, OVO, atau ShopeePay", cardW/2, 882, colGray)
	drawCenteredText(canvas, footFace, "Nominal sudah terisi otomatis — mohon kirim bukti bayar", cardW/2, 906, colGray)

	// Outer crisp card border
	strokeRect(canvas, 0, 0, cardW, cardH, 6, colInk)

	var buf bytes.Buffer
	if err := png.Encode(&buf, canvas); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
