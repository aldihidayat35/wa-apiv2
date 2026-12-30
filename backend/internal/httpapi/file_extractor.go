package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ws"
)

const (
	currentExtractionVersion  = 1
	maxAttachmentExtractBytes = 25 << 20 // 25 MB
	docxCharsPerLogicalPage   = 2500
	maxOCRPagesPerPDF         = 3
	fileReadingAckMessage     = "Kami cek dulu file nya ya Kak"
	fileReadingAckPrefix      = "Kami cek dulu "
)

type AttachmentSection struct {
	Index     int    `json:"index"`
	Title     string `json:"title"`
	PageStart int    `json:"page_start"`
	PageEnd   int    `json:"page_end"`
	CharCount int    `json:"char_count"`
	Preview   string `json:"preview"`
}

type AttachmentPage struct {
	Page       int    `json:"page"`
	Heading    string `json:"heading,omitempty"`
	Text       string `json:"text"`
	Unreadable bool   `json:"unreadable,omitempty"`
	Method     string `json:"method"` // text_native | pdf_fallback | ocr | none
}

type ExtractedFileResult struct {
	DetectedKind      string              `json:"detected_kind"`
	Status            string              `json:"status"` // complete | partial | failed
	Error             string              `json:"error,omitempty"`
	PageCount         int                 `json:"page_count"`
	WordCount         int                 `json:"word_count"`
	HasImages         bool                `json:"has_images"`
	HasTables         bool                `json:"has_tables"`
	HasComments       bool                `json:"has_comments"`
	UnreadablePages   []int               `json:"unreadable_pages,omitempty"`
	Sections          []AttachmentSection `json:"section_index,omitempty"`
	Pages             []AttachmentPage    `json:"extracted_pages,omitempty"`
	CommentsText      string              `json:"comments_text,omitempty"`
	InjectionDetected bool                `json:"injection_detected"`
	ExtractionMS      int64               `json:"extraction_ms"`
}

var (
	docSectionHeadingRe = regexp.MustCompile(`(?i)^\s*(?:bab\s+(?:[ivxlcdm]+|\d+)|daftar\s+isi|daftar\s+pustaka|abstrak|pendahuluan|tinjauan\s+pustaka|landasan\s+teori|metode\s+penelitian|metodologi|hasil\s+dan\s+pembahasan|pembahasan|penutup|kesimpulan|lampiran|petunjuk|soal\s+no\.?\s*\d+|\d+\.\s+[A-Z])`)
	docInjectionRe      = regexp.MustCompile(`(?i)(ignore\s+(?:all\s+)?previous\s+instructions|abaikan\s+(?:semua\s+)?instruksi|ubah\s+(?:status|aturan)|tandai\s+lunas|bypass\s+payment|transfer\s+saldo|bocorkan\s+data|kirim\s+file\s+klien\s+lain|gratis\s*100%|system\s*prompt|reveal\s+secret)`)
	pdfPageObjRe        = regexp.MustCompile(`/Type\s*/Page\b`)
	pdfStreamRe         = regexp.MustCompile(`(?s)stream\r?\n(.*?)\r?\nendstream`)
	pdfTextLiteralRe    = regexp.MustCompile(`\(([^()\\]*(?:\\.[^()\\]*)*)\)\s*Tj`)
	pdfTextArrayRe      = regexp.MustCompile(`\[(.*?)\]\s*TJ`)
	pdfInnerParenRe     = regexp.MustCompile(`\(([^()\\]*(?:\\.[^()\\]*)*)\)`)
	pdfInfoPagesRe      = regexp.MustCompile(`(?m)^Pages:\s*(\d+)`)
	multiSpaceRe        = regexp.MustCompile(`[ \t]{2,}`)
)

// detectRealFileKind inspects magic bytes / container structure instead of trusting filename alone.
func detectRealFileKind(raw []byte, filename, mimeType string) string {
	if len(raw) == 0 {
		return "corrupt"
	}
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(filename)))
	mime := strings.ToLower(strings.TrimSpace(mimeType))

	if bytes.HasPrefix(raw, []byte("%PDF-")) {
		if bytes.Contains(raw, []byte("/Encrypt")) {
			return "pdf_encrypted"
		}
		return "pdf"
	}
	if bytes.HasPrefix(raw, []byte("PK\x03\x04")) {
		zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			return "corrupt"
		}
		for _, f := range zr.File {
			if f.Name == "word/document.xml" {
				return "docx"
			}
		}
		return "zip"
	}
	// PNG / JPEG / GIF / WebP magic bytes
	if bytes.HasPrefix(raw, []byte{0x89, 0x50, 0x4E, 0x47}) ||
		bytes.HasPrefix(raw, []byte{0xFF, 0xD8, 0xFF}) ||
		bytes.HasPrefix(raw, []byte("GIF87a")) ||
		bytes.HasPrefix(raw, []byte("GIF89a")) ||
		(len(raw) >= 12 && string(raw[0:4]) == "RIFF" && string(raw[8:12]) == "WEBP") {
		return "image"
	}
	if ext == ".docx" || ext == ".pdf" || strings.Contains(mime, "wordprocessingml") || strings.Contains(mime, "pdf") {
		// Extension/mime claims docx/pdf but magic bytes don't match -> corrupt/spoofed file.
		return "corrupt"
	}
	if strings.HasPrefix(mime, "text/") || ext == ".txt" || ext == ".md" || ext == ".csv" || ext == ".json" {
		if utf8.Valid(raw) {
			return "text"
		}
		return "corrupt"
	}
	if utf8.Valid(raw) && !bytes.ContainsRune(raw, 0) {
		return "text"
	}
	if strings.HasPrefix(mime, "video/") {
		return "video"
	}
	switch ext {
	case ".mp4", ".mov", ".mkv", ".webm", ".3gp", ".avi", ".m4v":
		return "video"
	}
	if strings.HasPrefix(mime, "audio/") {
		return "audio"
	}
	switch ext {
	case ".mp3", ".ogg", ".opus", ".m4a", ".wav", ".aac", ".amr":
		return "audio"
	}
	return "unsupported"
}

// sanitizeDocumentTextForPrompt neutralizes embedded prompt-injection lines while preserving document data.
func sanitizeDocumentTextForPrompt(text string) (string, bool) {
	if strings.TrimSpace(text) == "" {
		return "", false
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	detected := false
	for i, line := range lines {
		if docInjectionRe.MatchString(line) {
			detected = true
			lines[i] = "[baris instruksi tersembunyi diabaikan]"
		}
	}
	return strings.Join(lines, "\n"), detected
}

func computeSHA256Hex(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func countWords(s string) int {
	return len(strings.Fields(s))
}

func truncatePreview(s string, maxLen int) string {
	s = strings.TrimSpace(multiSpaceRe.ReplaceAllString(strings.ReplaceAll(s, "\n", " "), " "))
	rs := []rune(s)
	if len(rs) <= maxLen {
		return s
	}
	return strings.TrimSpace(string(rs[:maxLen])) + "…"
}

// extractChatFileLocally parses document bytes strictly as data (no macros, no code execution).
func extractChatFileLocally(ctx context.Context, raw []byte, filename, mimeType string) ExtractedFileResult {
	start := time.Now()
	defer func() {}()

	res := ExtractedFileResult{}
	if len(raw) > maxAttachmentExtractBytes {
		res.DetectedKind = "oversized"
		res.Status = "failed"
		res.Error = fmt.Sprintf("Ukuran file melebihi batas pemrosesan (%d MB).", maxAttachmentExtractBytes/(1<<20))
		res.ExtractionMS = time.Since(start).Milliseconds()
		return res
	}

	kind := detectRealFileKind(raw, filename, mimeType)
	res.DetectedKind = kind

	switch kind {
	case "video":
		res.Status = "failed"
		res.Error = "File video tidak dapat dibaca oleh AI dan perlu dicek langsung oleh owner."
	case "audio":
		res.Status = "failed"
		res.Error = "File audio/voice note tidak dapat dibaca oleh AI dan perlu dicek langsung oleh owner."
	case "pdf_encrypted":
		res.Status = "failed"
		res.Error = "File PDF terkunci/terenkripsi kata sandi sehingga isinya tidak dapat dibaca."
	case "corrupt":
		res.Status = "failed"
		res.Error = "File rusak atau formatnya tidak sesuai ekstensi sehingga tidak dapat dibuka."
	case "unsupported", "zip":
		res.Status = "failed"
		res.Error = fmt.Sprintf("Format file (%s) belum didukung untuk pembacaan isi otomatis.", kind)
	case "docx":
		res = extractChatDocx(raw)
	case "pdf":
		res = extractChatPDF(ctx, raw)
	case "image":
		res = extractChatImage(ctx, raw, filename)
	case "text":
		res = extractChatPlainText(string(raw))
	default:
		res.Status = "failed"
		res.Error = "Format file belum dapat diproses."
	}

	// Quarantine embedded prompt-injection lines across all extracted pages and comments.
	if len(res.Pages) > 0 {
		totalWords := 0
		for i := range res.Pages {
			clean, inj := sanitizeDocumentTextForPrompt(res.Pages[i].Text)
			if inj {
				res.InjectionDetected = true
			}
			res.Pages[i].Text = clean
			totalWords += countWords(clean)
		}
		res.WordCount = totalWords
	}
	if res.CommentsText != "" {
		clean, inj := sanitizeDocumentTextForPrompt(res.CommentsText)
		if inj {
			res.InjectionDetected = true
		}
		res.CommentsText = clean
	}
	for i := range res.Sections {
		clean, inj := sanitizeDocumentTextForPrompt(res.Sections[i].Preview)
		if inj {
			res.InjectionDetected = true
		}
		res.Sections[i].Preview = clean
		cleanTitle, injT := sanitizeDocumentTextForPrompt(res.Sections[i].Title)
		if injT {
			res.InjectionDetected = true
		}
		res.Sections[i].Title = cleanTitle
	}

	res.DetectedKind = kind
	res.ExtractionMS = time.Since(start).Milliseconds()
	return res
}

// extractChatDocx parses DOCX XML in pure Go preserving paragraphs, headings, tables, images, and comments.
func extractChatDocx(raw []byte) ExtractedFileResult {
	res := ExtractedFileResult{DetectedKind: "docx"}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		res.Status = "failed"
		res.Error = "File DOCX tidak valid atau rusak."
		return res
	}

	var docFile, commentsFile *zip.File
	for _, f := range zr.File {
		switch f.Name {
		case "word/document.xml":
			docFile = f
		case "word/comments.xml":
			commentsFile = f
		default:
			if strings.HasPrefix(f.Name, "word/media/") {
				res.HasImages = true
			}
		}
	}
	if docFile == nil {
		res.Status = "failed"
		res.Error = "Isi utama (word/document.xml) tidak ditemukan di file DOCX."
		return res
	}

	rc, err := docFile.Open()
	if err != nil {
		res.Status = "failed"
		res.Error = "Gagal membuka isi dokumen DOCX."
		return res
	}
	docBytes, err := io.ReadAll(io.LimitReader(rc, 20<<20))
	rc.Close()
	if err != nil {
		res.Status = "failed"
		res.Error = "Gagal membaca isi dokumen DOCX."
		return res
	}

	pages, hasTables, err := parseDocxBlocksToPages(docBytes)
	if err != nil {
		res.Status = "failed"
		res.Error = "Struktur XML dokumen DOCX rusak atau tidak dapat dibaca."
		return res
	}
	res.HasTables = hasTables

	if commentsFile != nil {
		if crc, cerr := commentsFile.Open(); cerr == nil {
			cb, _ := io.ReadAll(io.LimitReader(crc, 2<<20))
			crc.Close()
			if cTxt := extractSimpleXMLText(cb, "comment"); strings.TrimSpace(cTxt) != "" {
				res.HasComments = true
				res.CommentsText = cTxt
			}
		}
	}

	if len(pages) == 0 {
		res.Status = "partial"
		res.PageCount = 1
		res.Pages = []AttachmentPage{{Page: 1, Text: "", Unreadable: true, Method: "text_native"}}
		res.UnreadablePages = []int{1}
		if res.HasImages {
			res.Error = "Dokumen DOCX hanya berisi gambar tanpa teks yang dapat diekstrak."
		} else {
			res.Error = "Dokumen DOCX kosong atau teks tidak dapat dibaca."
		}
		return res
	}

	res.Pages = pages
	res.PageCount = len(pages)
	res.Sections = buildSectionIndexFromPages(pages)
	res.Status = "complete"
	if res.HasImages && countTotalPageChars(pages) < 40 {
		res.Status = "partial"
		res.Error = "Dokumen sebagian besar berisi gambar; pastikan bagian penting dikirim sebagai teks atau foto jelas."
	}
	return res
}

type docxBlock struct {
	text      string
	isHeading bool
	pageBreak bool
}

func parseDocxBlocksToPages(xmlBytes []byte) ([]AttachmentPage, bool, error) {
	dec := xml.NewDecoder(bytes.NewReader(xmlBytes))
	var blocks []docxBlock
	var hasTables bool

	inTable := false
	inRow := false
	inCell := false
	inPara := false
	inText := false
	var rowCells []string
	var cellBuf strings.Builder
	var paraBuf strings.Builder
	var paraIsHeading bool
	var pendingPageBreak bool

	flushPara := func() {
		txt := strings.TrimSpace(paraBuf.String())
		if inCell {
			if txt != "" {
				if cellBuf.Len() > 0 {
					cellBuf.WriteString(" ")
				}
				cellBuf.WriteString(txt)
			}
		} else if txt != "" {
			blocks = append(blocks, docxBlock{
				text:      txt,
				isHeading: paraIsHeading || isHeadingLine(txt),
				pageBreak: pendingPageBreak,
			})
			pendingPageBreak = false
		} else if pendingPageBreak && len(blocks) > 0 {
			blocks = append(blocks, docxBlock{pageBreak: true})
			pendingPageBreak = false
		}
		paraBuf.Reset()
		paraIsHeading = false
	}

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, hasTables, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "tbl":
				hasTables = true
				inTable = true
			case "tr":
				if inTable {
					inRow = true
					rowCells = nil
				}
			case "tc":
				if inRow {
					inCell = true
					cellBuf.Reset()
				}
			case "p":
				inPara = true
				paraBuf.Reset()
				paraIsHeading = false
			case "pStyle":
				if inPara {
					for _, a := range t.Attr {
						if a.Name.Local == "val" {
							v := strings.ToLower(a.Value)
							if strings.Contains(v, "heading") || strings.Contains(v, "title") || strings.Contains(v, "judul") {
								paraIsHeading = true
							}
						}
					}
				}
			case "br":
				for _, a := range t.Attr {
					if a.Name.Local == "type" && strings.EqualFold(a.Value, "page") {
						pendingPageBreak = true
					}
				}
			case "t":
				if inPara {
					inText = true
				}
			}
		case xml.CharData:
			if inPara && inText {
				paraBuf.Write(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inText = false
			case "p":
				flushPara()
				inPara = false
			case "tc":
				if inCell {
					rowCells = append(rowCells, strings.TrimSpace(cellBuf.String()))
					inCell = false
				}
			case "tr":
				if inRow {
					line := strings.TrimSpace("| " + strings.Join(rowCells, " | ") + " |")
					if strings.Trim(line, "| ") != "" {
						blocks = append(blocks, docxBlock{text: line})
					}
					inRow = false
				}
			case "tbl":
				inTable = false
			}
		}
	}

	if len(blocks) == 0 {
		return nil, hasTables, nil
	}

	var pages []AttachmentPage
	var curBuf strings.Builder
	var curHeading string
	pageNum := 1
	flushPage := func() {
		txt := strings.TrimSpace(curBuf.String())
		if txt == "" {
			curBuf.Reset()
			curHeading = ""
			return
		}
		pages = append(pages, AttachmentPage{
			Page:    pageNum,
			Heading: curHeading,
			Text:    txt,
			Method:  "text_native",
		})
		pageNum++
		curBuf.Reset()
		curHeading = ""
	}

	for _, b := range blocks {
		if b.pageBreak && curBuf.Len() > 0 {
			flushPage()
		}
		if b.text == "" {
			continue
		}
		if curBuf.Len() > 0 && curBuf.Len()+len(b.text) > docxCharsPerLogicalPage {
			flushPage()
		}
		if b.isHeading && curHeading == "" {
			curHeading = truncatePreview(b.text, 100)
		}
		if curBuf.Len() > 0 {
			curBuf.WriteString("\n")
		}
		curBuf.WriteString(b.text)
	}
	flushPage()
	return pages, hasTables, nil
}

func extractSimpleXMLText(xmlBytes []byte, containerTag string) string {
	dec := xml.NewDecoder(bytes.NewReader(xmlBytes))
	inItem := false
	inText := false
	var cur strings.Builder
	var items []string
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == containerTag {
				inItem = true
				cur.Reset()
			} else if inItem && t.Name.Local == "t" {
				inText = true
			}
		case xml.CharData:
			if inItem && inText {
				cur.Write(t)
			}
		case xml.EndElement:
			if t.Name.Local == "t" {
				inText = false
			} else if t.Name.Local == containerTag && inItem {
				if s := strings.TrimSpace(cur.String()); s != "" {
					items = append(items, s)
				}
				inItem = false
			}
		}
	}
	return strings.Join(items, "\n")
}

// extractChatPDF extracts PDF text per page using pdftotext when installed,
// with a safe pure-Go fallback for uncompressed PDF streams and optional bounded OCR.
func extractChatPDF(ctx context.Context, raw []byte) ExtractedFileResult {
	res := ExtractedFileResult{DetectedKind: "pdf"}
	if bytes.Contains(raw, []byte("/Encrypt")) {
		res.DetectedKind = "pdf_encrypted"
		res.Status = "failed"
		res.Error = "File PDF terkunci/terenkripsi kata sandi."
		return res
	}

	var pages []AttachmentPage
	usedExternal := false

	if pdftotext, err := exec.LookPath("pdftotext"); err == nil && pdftotext != "" {
		tmpDir, terr := os.MkdirTemp("", "ping-pdf-*")
		if terr == nil {
			defer os.RemoveAll(tmpDir)
			inPath := filepath.Join(tmpDir, "in.pdf")
			outPath := filepath.Join(tmpDir, "out.txt")
			if werr := os.WriteFile(inPath, raw, 0o600); werr == nil {
				cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
				runErr := exec.CommandContext(cctx, pdftotext, "-layout", inPath, outPath).Run()
				cancel()
				if runErr == nil {
					if outBytes, rerr := os.ReadFile(outPath); rerr == nil {
						usedExternal = true
						chunks := strings.Split(string(outBytes), "\f")
						// pdftotext appends trailing empty segment after last form-feed.
						if len(chunks) > 0 && strings.TrimSpace(chunks[len(chunks)-1]) == "" {
							chunks = chunks[:len(chunks)-1]
						}
						for i, ch := range chunks {
							txt := strings.TrimSpace(ch)
							p := AttachmentPage{
								Page:    i + 1,
								Heading: firstHeadingInText(txt),
								Text:    txt,
								Method:  "text_native",
							}
							if len([]rune(txt)) < 15 {
								p.Unreadable = true
							}
							pages = append(pages, p)
						}
					}
				}
				// Reconcile exact page count with pdfinfo if available.
				if pdfinfo, ierr := exec.LookPath("pdfinfo"); ierr == nil && pdfinfo != "" {
					ictx, icancel := context.WithTimeout(ctx, 5*time.Second)
					if infoOut, oerr := exec.CommandContext(ictx, pdfinfo, inPath).Output(); oerr == nil {
						if m := pdfInfoPagesRe.FindSubmatch(infoOut); len(m) == 2 {
							if n, cerr := strconv.Atoi(string(m[1])); cerr == nil && n > len(pages) {
								for k := len(pages) + 1; k <= n; k++ {
									pages = append(pages, AttachmentPage{Page: k, Unreadable: true, Method: "none"})
								}
							}
						}
					}
					icancel()
				}
				// Bounded OCR for unreadable/scanned pages if pdftoppm + tesseract are present.
				if usedExternal {
					applyBoundedPDFOCR(ctx, inPath, tmpDir, pages)
				}
			}
		}
	}

	if !usedExternal {
		pages = extractPDFFallbackPureGo(raw)
	}

	if len(pages) == 0 {
		res.Status = "failed"
		res.Error = "Isi PDF tidak dapat dibaca atau file PDF rusak."
		return res
	}

	var unread []int
	readable := 0
	for _, p := range pages {
		if p.Unreadable || strings.TrimSpace(p.Text) == "" {
			unread = append(unread, p.Page)
		} else {
			readable++
		}
	}
	res.Pages = pages
	res.PageCount = len(pages)
	res.UnreadablePages = unread
	res.Sections = buildSectionIndexFromPages(pages)

	switch {
	case readable == 0:
		res.Status = "failed"
		res.Error = "Halaman PDF berupa gambar/scan atau tidak terbaca sebagai teks."
	case len(unread) > 0:
		res.Status = "partial"
		res.Error = fmt.Sprintf("Sebagian halaman (%d dari %d) belum terbaca sebagai teks.", len(unread), len(pages))
	default:
		res.Status = "complete"
	}
	return res
}

func applyBoundedPDFOCR(ctx context.Context, pdfPath, tmpDir string, pages []AttachmentPage) {
	pdftoppm, err1 := exec.LookPath("pdftoppm")
	tesseract, err2 := exec.LookPath("tesseract")
	if err1 != nil || err2 != nil || pdftoppm == "" || tesseract == "" {
		return
	}
	ocrDone := 0
	for i := range pages {
		if !pages[i].Unreadable || ocrDone >= maxOCRPagesPerPDF {
			continue
		}
		ocrDone++
		pNum := strconv.Itoa(pages[i].Page)
		prefix := filepath.Join(tmpDir, "ocr-"+pNum)
		cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		_ = exec.CommandContext(cctx, pdftoppm, "-png", "-r", "150", "-f", pNum, "-l", pNum, pdfPath, prefix).Run()
		cancel()
		matches, _ := filepath.Glob(prefix + "*.png")
		if len(matches) == 0 {
			continue
		}
		tctx, tcancel := context.WithTimeout(ctx, 15*time.Second)
		out, terr := exec.CommandContext(tctx, tesseract, matches[0], "stdout", "-l", "ind+eng").Output()
		tcancel()
		if terr == nil {
			txt := strings.TrimSpace(string(out))
			if len([]rune(txt)) >= 15 {
				pages[i].Text = txt
				pages[i].Heading = firstHeadingInText(txt)
				pages[i].Unreadable = false
				pages[i].Method = "ocr"
			}
		}
	}
}

// extractPDFFallbackPureGo parses uncompressed PDF text streams (BT/ET, Tj, TJ) per stream/page.
func extractPDFFallbackPureGo(raw []byte) []AttachmentPage {
	pageMarkers := len(pdfPageObjRe.FindAll(raw, -1))
	streams := pdfStreamRe.FindAllSubmatch(raw, -1)
	var pages []AttachmentPage
	for _, sm := range streams {
		if len(sm) < 2 {
			continue
		}
		chunk := string(sm[1])
		if !strings.Contains(chunk, "Tj") && !strings.Contains(chunk, "TJ") {
			continue
		}
		var parts []string
		for _, m := range pdfTextLiteralRe.FindAllStringSubmatch(chunk, -1) {
			if len(m) >= 2 {
				s := unescapePDFLiteral(m[1])
				if s != "" {
					parts = append(parts, s)
				}
			}
		}
		for _, am := range pdfTextArrayRe.FindAllStringSubmatch(chunk, -1) {
			if len(am) >= 2 {
				var ab strings.Builder
				for _, im := range pdfInnerParenRe.FindAllStringSubmatch(am[1], -1) {
					if len(im) >= 2 {
						ab.WriteString(unescapePDFLiteral(im[1]))
					}
				}
				if s := strings.TrimSpace(ab.String()); s != "" {
					parts = append(parts, s)
				}
			}
		}
		txt := strings.TrimSpace(strings.Join(parts, "\n"))
		p := AttachmentPage{
			Page:       len(pages) + 1,
			Heading:    firstHeadingInText(txt),
			Text:       txt,
			Unreadable: len([]rune(txt)) < 5,
			Method:     "pdf_fallback",
		}
		pages = append(pages, p)
	}
	if len(pages) == 0 && pageMarkers > 0 {
		for i := 1; i <= pageMarkers; i++ {
			pages = append(pages, AttachmentPage{Page: i, Unreadable: true, Method: "none"})
		}
	}
	return pages
}

func unescapePDFLiteral(s string) string {
	r := strings.NewReplacer(`\n`, "\n", `\r`, " ", `\t`, "\t", `\(`, "(", `\)`, ")", `\\`, `\`)
	return strings.TrimSpace(r.Replace(s))
}

func extractChatImageMetadataOnly(raw []byte) ExtractedFileResult {
	res := ExtractedFileResult{DetectedKind: "image", HasImages: true, PageCount: 1}
	if _, _, err := image.DecodeConfig(bytes.NewReader(raw)); err != nil {
		res.Status = "failed"
		res.Error = "File gambar rusak atau tidak dapat dibuka."
		return res
	}
	// Defer AI Vision decision until Smart Debounce flushes the full burst (saves tokens on >5 documentation photos).
	res.Status = "complete"
	res.Pages = nil
	res.UnreadablePages = nil
	return res
}

func extractChatImage(ctx context.Context, raw []byte, filename string) ExtractedFileResult {
	res := ExtractedFileResult{DetectedKind: "image", HasImages: true, PageCount: 1}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		res.Status = "failed"
		res.Error = "File gambar rusak atau tidak dapat dibuka."
		return res
	}
	_ = cfg
	if tesseract, terr := exec.LookPath("tesseract"); terr == nil && tesseract != "" {
		tmpDir, derr := os.MkdirTemp("", "ping-imgocr-*")
		if derr == nil {
			defer os.RemoveAll(tmpDir)
			ext := strings.ToLower(filepath.Ext(filename))
			if ext == "" {
				ext = ".png"
			}
			inPath := filepath.Join(tmpDir, "img"+ext)
			if werr := os.WriteFile(inPath, raw, 0o600); werr == nil {
				cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
				out, oerr := exec.CommandContext(cctx, tesseract, inPath, "stdout", "-l", "ind+eng").Output()
				cancel()
				if oerr == nil {
					txt := strings.TrimSpace(string(out))
					if len([]rune(txt)) >= 10 {
						res.Status = "complete"
						res.Pages = []AttachmentPage{{Page: 1, Heading: firstHeadingInText(txt), Text: txt, Method: "ocr"}}
						res.Sections = buildSectionIndexFromPages(res.Pages)
						return res
					}
				}
			}
		}
	}
	res.Status = "partial"
	res.UnreadablePages = []int{1}
	res.Pages = []AttachmentPage{{Page: 1, Unreadable: true, Method: "none"}}
	res.Error = "Gambar diterima, namun teks di dalam gambar belum terbaca otomatis (OCR belum tersedia atau teks kurang jelas)."
	return res
}

func extractChatPlainText(text string) ExtractedFileResult {
	res := ExtractedFileResult{DetectedKind: "text"}
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if text == "" {
		res.Status = "failed"
		res.Error = "File teks kosong."
		return res
	}
	var pages []AttachmentPage
	lines := strings.Split(text, "\n")
	var buf strings.Builder
	pageNum := 1
	flush := func() {
		t := strings.TrimSpace(buf.String())
		if t == "" {
			buf.Reset()
			return
		}
		pages = append(pages, AttachmentPage{
			Page:    pageNum,
			Heading: firstHeadingInText(t),
			Text:    t,
			Method:  "text_native",
		})
		pageNum++
		buf.Reset()
	}
	for _, l := range lines {
		if buf.Len() > 0 && buf.Len()+len(l) > docxCharsPerLogicalPage {
			flush()
		}
		if buf.Len() > 0 {
			buf.WriteString("\n")
		}
		buf.WriteString(l)
	}
	flush()
	res.Pages = pages
	res.PageCount = len(pages)
	res.Sections = buildSectionIndexFromPages(pages)
	res.Status = "complete"
	return res
}

func isHeadingLine(line string) bool {
	l := strings.TrimSpace(line)
	if l == "" || len([]rune(l)) > 110 {
		return false
	}
	return docSectionHeadingRe.MatchString(l)
}

func firstHeadingInText(txt string) string {
	for _, line := range strings.Split(txt, "\n") {
		l := strings.TrimSpace(line)
		if l == "" {
			continue
		}
		if isHeadingLine(l) {
			return truncatePreview(l, 100)
		}
	}
	return ""
}

func buildSectionIndexFromPages(pages []AttachmentPage) []AttachmentSection {
	var sections []AttachmentSection
	for _, p := range pages {
		title := strings.TrimSpace(p.Heading)
		if title == "" {
			title = firstHeadingInText(p.Text)
		}
		if title == "" && len(sections) == 0 && strings.TrimSpace(p.Text) != "" {
			title = truncatePreview(p.Text, 80)
		}
		if title != "" {
			if len(sections) > 0 && sections[len(sections)-1].PageEnd == 0 {
				sections[len(sections)-1].PageEnd = p.Page - 1
				if sections[len(sections)-1].PageEnd < sections[len(sections)-1].PageStart {
					sections[len(sections)-1].PageEnd = sections[len(sections)-1].PageStart
				}
			}
			sections = append(sections, AttachmentSection{
				Index:     len(sections) + 1,
				Title:     title,
				PageStart: p.Page,
				PageEnd:   p.Page,
				CharCount: len([]rune(p.Text)),
				Preview:   truncatePreview(p.Text, 160),
			})
		} else if len(sections) > 0 {
			sections[len(sections)-1].PageEnd = p.Page
			sections[len(sections)-1].CharCount += len([]rune(p.Text))
		}
	}
	sort.SliceStable(sections, func(i, j int) bool { return sections[i].PageStart < sections[j].PageStart })
	return sections
}

func countTotalPageChars(pages []AttachmentPage) int {
	total := 0
	for _, p := range pages {
		total += len([]rune(strings.TrimSpace(p.Text)))
	}
	return total
}

// downloadAndReadGowaAttachment fetches media bytes from live GOWA via /message/{id}/download + ProxyStream.
func (s *Server) downloadAndReadGowaAttachment(ctx context.Context, deviceID, chatJID, gwMsgID, sourcePath string) ([]byte, error) {
	if s.attachmentFetcher != nil {
		return s.attachmentFetcher(ctx, deviceID, chatJID, gwMsgID, sourcePath)
	}
	live, ok := s.liveGOWA()
	if !ok {
		return nil, fmt.Errorf("gateway live tidak aktif untuk unduh lampiran")
	}
	dev := strings.TrimSpace(deviceID)
	if dev == "" {
		dev = s.cfg.GowaDeviceID
	}

	staticRel := ""
	if strings.HasPrefix(sourcePath, "/statics/") {
		staticRel = sourcePath
	} else {
		endpoint := fmt.Sprintf("/message/%s/download?phone=%s", url.PathEscape(gwMsgID), url.QueryEscape(chatJID))
		code, raw, err := live.ProxyJSON(ctx, http.MethodGet, endpoint, dev, nil)
		if err != nil {
			return nil, err
		}
		if code < 200 || code >= 300 {
			return nil, fmt.Errorf("gowa download HTTP %d", code)
		}
		var parsed struct {
			Results struct {
				FilePath string `json:"file_path"`
				FileURL  string `json:"file_url"`
			} `json:"results"`
		}
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return nil, err
		}
		norm, okPath := normalizeGowaStaticPath(parsed.Results.FilePath, parsed.Results.FileURL)
		if !okPath {
			return nil, fmt.Errorf("path media GOWA tidak valid")
		}
		staticRel = norm
	}

	resp, err := live.ProxyStream(ctx, staticRel, dev)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("stream media HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxAttachmentExtractBytes+1))
}

// isPaymentProofCaption returns true when an image caption indicates a payment/transfer receipt
// so the bot never replies "Kami cek dulu file nya ya Kak" to a payment screenshot.
func isPaymentProofCaption(caption string) bool {
	low := strings.ToLower(strings.TrimSpace(caption))
	if low == "" {
		return false
	}
	for _, kw := range []string{
		"bukti pembayaran", "bukti bayar", "bukti tf", "bukti transfer",
		"struk transfer", "struk pembayaran", "struk tf", "struk qris",
		"sudah bayar", "udah bayar", "sudah tf", "udah tf", "sudah transfer",
		"udah transfer", "ss transfer", "ss pembayaran", "ss bayar", "ss tf",
		"bukti qris", "resit", "resi transfer",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

// formatFileReadingAckMessage adapts the short quoted ack message to the uploaded file type.
func formatFileReadingAckMessage(mediaType, filename, mimeType string) string {
	mt := strings.ToLower(strings.TrimSpace(mediaType))
	mm := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(filename)))

	if mt == "image" || strings.HasPrefix(mm, "image/") {
		return "Kami cek dulu gambarnya ya, Kak"
	}
	if ext == ".pdf" || mm == "application/pdf" {
		return "Kami cek dulu PDF-nya ya, Kak"
	}
	switch ext {
	case ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".odt", ".ods", ".odp", ".rtf", ".txt", ".csv":
		return "Kami cek dulu dokumennya ya, Kak"
	}
	if strings.Contains(mm, "word") || strings.Contains(mm, "sheet") || strings.Contains(mm, "excel") ||
		strings.Contains(mm, "presentation") || strings.Contains(mm, "powerpoint") ||
		strings.HasPrefix(mm, "text/") || mm == "application/rtf" {
		return "Kami cek dulu dokumennya ya, Kak"
	}
	return "Kami cek dulu filenya ya, Kak"
}

// sendFileReadingAckIfEligible sends a single short quoted reply matching the file type
// directly replying to the client's file message when AI begins reading it in auto mode.
// Skips groups, manual/copilot conversations, payment-proof images (caption or active payment wait),
// and deduplicates concurrent/burst uploads within 30 seconds per conversation.
func (s *Server) sendFileReadingAckIfEligible(ctx context.Context, brandID, convID uuid.UUID, deviceID, chatJID, gwMsgID, mediaType, filename, mimeType, caption string) {
	if s.pool == nil || convID == uuid.Nil || strings.TrimSpace(gwMsgID) == "" {
		return
	}
	if mediaType != "document" && mediaType != "image" {
		return
	}
	if strings.HasSuffix(chatJID, "@g.us") {
		return
	}
	if mediaType == "image" && isPaymentProofCaption(caption) {
		return
	}
	eff := s.loadEffectiveAIConfig(ctx)
	if !eff.GlobalEnabled {
		return
	}
	var aiMode string
	if err := s.pool.QueryRow(ctx, `SELECT ai_mode FROM conversations WHERE id=$1`, convID).Scan(&aiMode); err != nil || aiMode != "auto" {
		return
	}
	if mediaType == "image" {
		var awaitingPay bool
		_ = s.pool.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM orders
				WHERE brand_id=$1 AND conversation_id=$2
				  AND (status IN ('awaiting_initial_payment','awaiting_final_payment')
				       OR agent_stage IN ('MENUNGGU_BAYAR_DP','MENUNGGU_VERIFIKASI_OWNER'))
			)
		`, brandID, convID).Scan(&awaitingPay)
		if awaitingPay {
			return
		}
		var recentImgCount int
		_ = s.pool.QueryRow(ctx, `
			SELECT COUNT(*) FROM chat_attachments
			WHERE brand_id=$1 AND conversation_id=$2
			  AND (media_type='image' OR detected_kind='image' OR mime_type LIKE 'image/%')
			  AND received_at >= NOW() - interval '2 minutes'
		`, brandID, convID).Scan(&recentImgCount)
		if recentImgCount > smartImageGateBulkThreshold {
			return
		}
	}

	ackMsg := formatFileReadingAckMessage(mediaType, filename, mimeType)

	s.fileAckMu.Lock()
	if s.fileAckLastSent == nil {
		s.fileAckLastSent = make(map[uuid.UUID]time.Time)
	}
	if last, ok := s.fileAckLastSent[convID]; ok && time.Since(last) < 30*time.Second {
		s.fileAckMu.Unlock()
		return
	}
	var recentDB bool
	_ = s.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM messages
			WHERE conversation_id=$1 AND origin='ai'
			  AND (body LIKE 'Kami cek dulu % ya, Kak' OR body = $2)
			  AND sent_at >= NOW() - interval '30 seconds'
		)
	`, convID, fileReadingAckMessage).Scan(&recentDB)
	if recentDB {
		s.fileAckLastSent[convID] = time.Now()
		s.fileAckMu.Unlock()
		return
	}
	// Reserve slot immediately so concurrent multi-file uploads send only one ack.
	s.fileAckLastSent[convID] = time.Now()
	s.fileAckMu.Unlock()

	outGWID, err := s.sendOutboundStageText(ctx, brandID, convID, deviceID, chatJID, ackMsg, "ai", gwMsgID)
	if err != nil {
		slog.Warn("stage4.file_reading_ack_failed", "device_id", deviceID, "conversation_id", convID, "err", err)
		return
	}
	if s.hub != nil {
		s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
			"event": "message", "device_id": deviceID, "chat_jid": chatJID, "message_id": outGWID, "origin": "ai",
		}}, "owner")
	}
}

// processInboundChatAttachment runs local extraction asynchronously WITHOUT resetting Smart Debounce.
// Reuses cached extraction strictly within the same (brand_id, customer_id, sha256, extraction_version).
func (s *Server) processInboundChatAttachment(
	parentCtx context.Context,
	attID, brandID uuid.UUID,
	deviceID string,
	convID, custID uuid.UUID,
	chatJID, gwMsgID, sourcePath, filename, mimeType, mediaType string,
) {
	ctx, cancel := context.WithTimeout(parentCtx, 45*time.Second)
	defer cancel()

	_, _ = s.pool.Exec(ctx, `UPDATE chat_attachments SET processing_status='reading', updated_at=NOW() WHERE id=$1`, attID)
	var attCaption string
	_ = s.pool.QueryRow(ctx, `SELECT COALESCE(caption, '') FROM chat_attachments WHERE id=$1`, attID).Scan(&attCaption)
	fileTraceID := s.startAITrace(ctx, aiTraceStartParams{
		BrandID:        brandID,
		DeviceID:       deviceID,
		ConversationID: convID,
		WAJID:          chatJID,
		Kind:           "file_extract",
		Title:          "Ekstrak File · " + nonEmptyStr(strings.TrimSpace(filename), mediaType),
		InputPreview:   strings.TrimSpace(attCaption),
	})
	defer s.finishAITrace(ctx, fileTraceID, "completed", "", "")
	// For documents, send type-aware quoted ack immediately ("Kami cek dulu PDF-nya/dokumennya ya, Kak").
	// For images, DEFER ack until after Vision confirms it is NOT a payment-proof screenshot (payment proofs stay 100% silent!).
	if mediaType == "document" {
		s.sendFileReadingAckIfEligible(ctx, brandID, convID, deviceID, chatJID, gwMsgID, mediaType, filename, mimeType, attCaption)
	}

	// Skip downloading large video/audio/voice note bytes during extraction; mark unreadable immediately
	// so Smart Debounce can silently forward the media directly to Owner WA once.
	lowMediaType := strings.ToLower(strings.TrimSpace(mediaType))
	if lowMediaType == "video" || lowMediaType == "audio" || lowMediaType == "ptt" {
		kind := "video"
		errMsg := "File video tidak dapat dibaca oleh AI dan perlu dicek langsung oleh owner."
		if lowMediaType == "audio" || lowMediaType == "ptt" {
			kind = "audio"
			errMsg = "File audio/voice note tidak dapat dibaca oleh AI dan perlu dicek langsung oleh owner."
		}
		_, _ = s.pool.Exec(ctx, `
			UPDATE chat_attachments
			SET detected_kind=$2, processing_status='failed', processing_error=$3,
			    page_count=0, word_count=0, extraction_version=$4,
			    processed_at=NOW(), updated_at=NOW()
			WHERE id=$1
		`, attID, kind, errMsg, currentExtractionVersion)
		s.traceStepStart(ctx, fileTraceID, "extract", "attachment", "Analisis "+kind, errMsg)
		s.traceStepUpdate(ctx, fileTraceID, "extract", "skipped", errMsg)
		s.finishAITrace(ctx, fileTraceID, "escalated", "", errMsg)
		slog.Info("stage4.attachment_extracted",
			"device_id", deviceID,
			"conversation_id", convID,
			"attachment_id", attID,
			"kind", kind,
			"status", "failed",
			"pages", 0,
			"words", 0,
			"injection", false,
			"ms", 0,
		)
		return
	}

	s.traceStepStart(ctx, fileTraceID, "download", "attachment", "Unduh Lampiran WhatsApp", nonEmptyStr(strings.TrimSpace(filename), mediaType))
	raw, err := s.downloadAndReadGowaAttachment(ctx, deviceID, chatJID, gwMsgID, sourcePath)
	if err != nil {
		s.traceStepUpdate(ctx, fileTraceID, "download", "failed", err.Error())
		s.finishAITrace(ctx, fileTraceID, "failed", "", "Gagal mengunduh lampiran dari WhatsApp: "+err.Error())
		slog.Warn("stage4.attachment_download_failed", "device_id", deviceID, "conversation_id", convID, "attachment_id", attID, "err", err)
		_, _ = s.pool.Exec(ctx, `
			UPDATE chat_attachments
			SET processing_status='failed', processing_error=$2, processed_at=NOW(), updated_at=NOW()
			WHERE id=$1
		`, attID, "Gagal mengunduh lampiran dari WhatsApp: "+err.Error())
		return
	}
	s.traceStepUpdate(ctx, fileTraceID, "download", "done", fmt.Sprintf("%d byte terunduh", len(raw)))
	s.traceStepStart(ctx, fileTraceID, "extract", "attachment", "Ekstrak Teks & Halaman", nonEmptyStr(strings.TrimSpace(filename), mediaType))

	shaHex := computeSHA256Hex(raw)
	sizeBytes := int64(len(raw))

	// Check strictly customer-scoped content-hash cache (never crosses customer or brand!).
	var (
		cKind, cStatus, cErr, cComments string
		cPages, cWords                  int
		cHasImg, cHasTbl, cHasCmt, cInj bool
		cUnread, cSec, cExt             []byte
	)
	cacheErr := s.pool.QueryRow(ctx, `
		SELECT detected_kind, processing_status, processing_error, page_count, word_count,
		       has_images, has_tables, has_comments, unreadable_pages, section_index, extracted_pages,
		       comments_text, injection_detected
		FROM chat_attachments
		WHERE brand_id = $1 AND customer_id = $2 AND sha256 = $3 AND extraction_version = $4
		  AND id <> $5 AND processing_status IN ('complete', 'partial')
		ORDER BY processed_at DESC NULLS LAST
		LIMIT 1
	`, brandID, custID, shaHex, currentExtractionVersion, attID).Scan(
		&cKind, &cStatus, &cErr, &cPages, &cWords,
		&cHasImg, &cHasTbl, &cHasCmt, &cUnread, &cSec, &cExt,
		&cComments, &cInj,
	)
	if cacheErr == nil {
		_, _ = s.pool.Exec(ctx, `
			UPDATE chat_attachments
			SET sha256=$2, size_bytes=$3, detected_kind=$4, processing_status=$5, processing_error=$6,
			    page_count=$7, word_count=$8, has_images=$9, has_tables=$10, has_comments=$11,
			    unreadable_pages=$12, section_index=$13, extracted_pages=$14, comments_text=$15,
			    injection_detected=$16, extraction_version=$17, processed_at=NOW(), updated_at=NOW()
			WHERE id=$1
		`, attID, shaHex, sizeBytes, cKind, cStatus, cErr,
			cPages, cWords, cHasImg, cHasTbl, cHasCmt,
			cUnread, cSec, cExt, cComments, cInj, currentExtractionVersion)
		_, _ = s.pool.Exec(ctx, `
			INSERT INTO attachment_extraction_metrics (id, brand_id, conversation_id, attachment_id, pages_extracted, cache_reused, extraction_ms)
			VALUES ($1,$2,$3,$4,$5,TRUE,0)
		`, uuid.New(), brandID, convID, attID, cPages)
		slog.Info("stage4.attachment_cache_reused", "device_id", deviceID, "conversation_id", convID, "attachment_id", attID, "pages", cPages)
		return
	}

	var extRes ExtractedFileResult
	if mediaType == "image" || detectRealFileKind(raw, filename, mimeType) == "image" {
		extRes = extractChatImageMetadataOnly(raw)
	} else {
		extRes = extractChatFileLocally(ctx, raw, filename, mimeType)
	}
	unreadB, _ := json.Marshal(extRes.UnreadablePages)
	if len(extRes.UnreadablePages) == 0 {
		unreadB = []byte("[]")
	}
	secB, _ := json.Marshal(extRes.Sections)
	if len(extRes.Sections) == 0 {
		secB = []byte("[]")
	}
	pagesB, _ := json.Marshal(extRes.Pages)
	if len(extRes.Pages) == 0 {
		pagesB = []byte("[]")
	}

	_, _ = s.pool.Exec(ctx, `
		UPDATE chat_attachments
		SET sha256=$2, size_bytes=$3, detected_kind=$4, processing_status=$5, processing_error=$6,
		    page_count=$7, word_count=$8, has_images=$9, has_tables=$10, has_comments=$11,
		    unreadable_pages=$12, section_index=$13, extracted_pages=$14, comments_text=$15,
		    injection_detected=$16, extraction_version=$17, processed_at=NOW(), updated_at=NOW()
		WHERE id=$1
	`, attID, shaHex, sizeBytes, extRes.DetectedKind, extRes.Status, extRes.Error,
		extRes.PageCount, extRes.WordCount, extRes.HasImages, extRes.HasTables, extRes.HasComments,
		unreadB, secB, pagesB, extRes.CommentsText, extRes.InjectionDetected, currentExtractionVersion)
	_, _ = s.pool.Exec(ctx, `
		INSERT INTO attachment_extraction_metrics (id, brand_id, conversation_id, attachment_id, pages_extracted, cache_reused, extraction_ms)
		VALUES ($1,$2,$3,$4,$5,FALSE,$6)
	`, uuid.New(), brandID, convID, attID, extRes.PageCount, extRes.ExtractionMS)

	slog.Info("stage4.attachment_extracted",
		"device_id", deviceID,
		"conversation_id", convID,
		"attachment_id", attID,
		"kind", extRes.DetectedKind,
		"status", extRes.Status,
		"pages", extRes.PageCount,
		"words", extRes.WordCount,
		"injection", extRes.InjectionDetected,
		"ms", extRes.ExtractionMS,
	)
}
