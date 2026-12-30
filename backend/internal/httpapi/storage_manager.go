package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/auth"
)

const storageRetentionSettingsKey = "storage_retention_policy"

var gowaFilenamePrefixRe = regexp.MustCompile(`^\d{8,}-[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}-`)

type StorageRetentionPolicy struct {
	Enabled          bool       `json:"enabled"`
	MaxAgeDays       int        `json:"max_age_days"`
	SkipActiveOrders bool       `json:"skip_active_orders"`
	LastRunAt        *time.Time `json:"last_run_at,omitempty"`
	LastDeletedCount int        `json:"last_deleted_count"`
	LastFreedBytes   int64      `json:"last_freed_bytes"`
}

type storageItemDTO struct {
	ID              string    `json:"id"`
	Source          string    `json:"source"`   // chat_media | gowa_file | order_asset | media_cache
	Category        string    `json:"category"` // image | video | audio | sticker | document | other
	SessionID       string    `json:"session_id"`
	SessionName     string    `json:"session_name"`
	BrandID         string    `json:"brand_id,omitempty"`
	BrandName       string    `json:"brand_name,omitempty"`
	BrandColor      string    `json:"brand_color,omitempty"`
	Filename        string    `json:"filename"`
	RawFilename     string    `json:"raw_filename,omitempty"`
	MimeType        string    `json:"mime_type"`
	SizeBytes       int64     `json:"size_bytes"`
	OnDisk          bool      `json:"on_disk"`
	CustomerName    string    `json:"customer_name,omitempty"`
	CustomerPhone   string    `json:"customer_phone,omitempty"`
	OrderID         string    `json:"order_id,omitempty"`
	OrderCode       string    `json:"order_code,omitempty"`
	OrderStatus     string    `json:"order_status,omitempty"`
	AssetKind       string    `json:"asset_kind,omitempty"`
	RetentionHold   bool      `json:"retention_hold,omitempty"`
	ProtectedActive bool      `json:"protected_active"`
	CreatedAt       time.Time `json:"created_at"`
	PreviewURL      string    `json:"preview_url,omitempty"`
	DownloadURL     string    `json:"download_url,omitempty"`

	absPath       string
	relGowaMedia  string
	chatAttID     uuid.UUID
	orderAssetID  uuid.UUID
	gwDeviceID    string
	gwMessageID   string
	cacheFileName string
}

type storageSessionSummary struct {
	SessionID      string `json:"session_id"`
	SessionName    string `json:"session_name"`
	PhoneNumber    string `json:"phone_number,omitempty"`
	Online         bool   `json:"online"`
	IsUnassigned   bool   `json:"is_unassigned"`
	BrandID        string `json:"brand_id,omitempty"`
	BrandName      string `json:"brand_name,omitempty"`
	BrandColor     string `json:"brand_color,omitempty"`
	TotalFiles     int    `json:"total_files"`
	TotalBytes     int64  `json:"total_bytes"`
	MediaCount     int    `json:"media_count"`
	MediaBytes     int64  `json:"media_bytes"`
	DocumentCount  int    `json:"document_count"`
	DocumentBytes  int64  `json:"document_bytes"`
	ImageBytes     int64  `json:"image_bytes"`
	VideoBytes     int64  `json:"video_bytes"`
	AudioBytes     int64  `json:"audio_bytes"`
	StickerBytes   int64  `json:"sticker_bytes"`
	OtherBytes     int64  `json:"other_bytes"`
	ProtectedCount int    `json:"protected_count"`
}

type storageGlobalSummary struct {
	TotalFiles           int   `json:"total_files"`
	TotalBytes           int64 `json:"total_bytes"`
	MediaCount           int   `json:"media_count"`
	MediaBytes           int64 `json:"media_bytes"`
	DocumentCount        int   `json:"document_count"`
	DocumentBytes        int64 `json:"document_bytes"`
	SessionCount         int   `json:"session_count"`
	SystemProtectedBytes int64 `json:"system_protected_bytes"`
}

type storageSessionMeta struct {
	SessionID   string
	DisplayName string
	PhoneNumber string
	Online      bool
	BrandID     string
	BrandName   string
	BrandColor  string
}

type storagePhoneOwner struct {
	DeviceID      string
	CustomerName  string
	CustomerPhone string
	BrandID       string
	BrandName     string
	BrandColor    string
}

type storageInventory struct {
	Summary  storageGlobalSummary
	Sessions []storageSessionSummary
	Items    []storageItemDTO
	MetaMap  map[string]*storageSessionMeta
}

func (s *Server) uploadRootDir() string {
	u := strings.TrimSpace(s.cfg.UploadDir)
	if u == "" {
		return ".local/uploads"
	}
	return u
}

func (s *Server) gowaStaticsDir() string {
	if d := strings.TrimSpace(s.cfg.GowaStaticsDir); d != "" {
		return d
	}
	uploadAbs, err := filepath.Abs(s.uploadRootDir())
	if err == nil {
		// e.g. /opt/ping/data/uploads -> /opt/ping/gowa/statics
		auto := filepath.Join(filepath.Dir(filepath.Dir(uploadAbs)), "gowa", "statics")
		if st, serr := os.Stat(auto); serr == nil && st.IsDir() {
			return auto
		}
	}
	if st, err := os.Stat("/opt/ping/gowa/statics"); err == nil && st.IsDir() {
		return "/opt/ping/gowa/statics"
	}
	return ""
}

func isPathInsideDir(root, candidate string) bool {
	if strings.TrimSpace(root) == "" || strings.TrimSpace(candidate) == "" {
		return false
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	absCand, err := filepath.Abs(candidate)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(absRoot, absCand)
	if err != nil {
		return false
	}
	if rel == "." || rel == "" {
		return false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return true
}

func pruneEmptyParentDirs(filePath, stopRoot string) {
	if strings.TrimSpace(stopRoot) == "" || strings.TrimSpace(filePath) == "" {
		return
	}
	absRoot, err := filepath.Abs(stopRoot)
	if err != nil {
		return
	}
	dir := filepath.Dir(filePath)
	for {
		absDir, derr := filepath.Abs(dir)
		if derr != nil || absDir == absRoot || !isPathInsideDir(absRoot, absDir) {
			return
		}
		entries, rerr := os.ReadDir(absDir)
		if rerr != nil || len(entries) > 0 {
			return
		}
		if err := os.Remove(absDir); err != nil {
			return
		}
		dir = filepath.Dir(absDir)
	}
}

func digitsOnlyStorage(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func cleanGowaDisplayFilename(raw string) string {
	base := filepath.Base(strings.TrimSpace(raw))
	if base == "" || base == "." || base == "/" {
		return "file"
	}
	cleaned := strings.TrimSpace(gowaFilenamePrefixRe.ReplaceAllString(base, ""))
	if cleaned == "" {
		return base
	}
	return cleaned
}

func classifyStorageCategory(mediaType, mimeType, filename string) string {
	mt := strings.ToLower(strings.TrimSpace(mediaType))
	mm := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(filename)))

	if mt == "sticker" {
		return "sticker"
	}
	if strings.Contains(strings.ToLower(filepath.Base(filename)), "sticker_") && ext == ".webp" {
		return "sticker"
	}
	switch mt {
	case "image":
		return "image"
	case "video":
		return "video"
	case "audio", "voice", "ptt":
		return "audio"
	case "document", "file":
		return "document"
	}

	if strings.HasPrefix(mm, "image/") {
		return "image"
	}
	if strings.HasPrefix(mm, "video/") {
		return "video"
	}
	if strings.HasPrefix(mm, "audio/") {
		return "audio"
	}
	if strings.HasPrefix(mm, "application/pdf") ||
		strings.Contains(mm, "word") ||
		strings.Contains(mm, "sheet") ||
		strings.Contains(mm, "excel") ||
		strings.Contains(mm, "presentation") ||
		strings.Contains(mm, "powerpoint") ||
		strings.Contains(mm, "zip") ||
		strings.Contains(mm, "rar") ||
		strings.Contains(mm, "7z") ||
		strings.HasPrefix(mm, "text/") ||
		mm == "application/rtf" ||
		mm == "application/json" ||
		mm == "application/csv" {
		return "document"
	}

	switch ext {
	case ".jpg", ".jpeg", ".jfif", ".png", ".gif", ".webp", ".bmp", ".tiff", ".heic":
		return "image"
	case ".mp4", ".mov", ".mkv", ".avi", ".webm", ".3gp", ".m4v":
		return "video"
	case ".mp3", ".ogg", ".opus", ".wav", ".m4a", ".aac", ".flac":
		return "audio"
	case ".pdf", ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".txt", ".csv", ".rtf", ".odt", ".ods", ".odp", ".zip", ".rar", ".7z", ".sav", ".spv", ".json", ".xml":
		return "document"
	default:
		return "other"
	}
}

func isMediaStorageCategory(cat string) bool {
	switch cat {
	case "image", "video", "audio", "sticker":
		return true
	default:
		return false
	}
}

func matchesCategoryFilter(itemCategory, filter string) bool {
	f := strings.ToLower(strings.TrimSpace(filter))
	switch f {
	case "", "all":
		return true
	case "media":
		return isMediaStorageCategory(itemCategory)
	default:
		return strings.EqualFold(itemCategory, f)
	}
}

func guessMimeFromFilename(filename string) string {
	ext := strings.ToLower(filepath.Ext(filename))
	switch ext {
	case ".jfif":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".opus":
		return "audio/opus"
	case ".m4a":
		return "audio/mp4"
	case ".docx":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case ".xlsx":
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case ".pptx":
		return "application/vnd.openxmlformats-officedocument.presentationml.presentation"
	}
	if m := mime.TypeByExtension(ext); m != "" {
		return m
	}
	return "application/octet-stream"
}

func storageItemURLs(id string, onDisk bool, category string) (previewURL, downloadURL string) {
	if !onDisk {
		return "", ""
	}
	esc := url.QueryEscape(id)
	downloadURL = "/api/v1/storage/file?id=" + esc + "&download=1"
	if category == "image" || category == "sticker" {
		previewURL = "/api/v1/storage/file?id=" + esc
	}
	return previewURL, downloadURL
}

func dirTotalBytes(dir string) int64 {
	if strings.TrimSpace(dir) == "" {
		return 0
	}
	var total int64
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, ierr := d.Info(); ierr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

func (s *Server) systemProtectedStorageBytes() int64 {
	uploadRoot := s.uploadRootDir()
	base := filepath.Dir(uploadRoot)
	var total int64
	total += dirTotalBytes(filepath.Join(uploadRoot, "branding"))
	total += dirTotalBytes(filepath.Join(base, "qris_template"))
	total += dirTotalBytes(filepath.Join(base, "template_media"))
	return total
}

func (s *Server) loadStorageSessionMeta(ctx context.Context) (map[string]*storageSessionMeta, map[string]string, map[string]storagePhoneOwner) {
	metaMap := make(map[string]*storageSessionMeta)
	brandDefaultDev := make(map[string]string)
	phoneToOwner := make(map[string]storagePhoneOwner)

	ensureMeta := func(id string) *storageSessionMeta {
		id = strings.TrimSpace(id)
		if id == "" {
			id = "unassigned"
		}
		m, ok := metaMap[id]
		if !ok {
			name := id
			if id == "unassigned" {
				name = "Media Gateway & Cache Umum"
			}
			m = &storageSessionMeta{SessionID: id, DisplayName: name}
			metaMap[id] = m
		}
		return m
	}

	if s.pool != nil {
		rows, err := s.pool.Query(ctx, `
			SELECT bd.device_id, b.id::text, b.name, b.color_token
			FROM brand_devices bd
			JOIN brands b ON b.id = bd.brand_id
			ORDER BY bd.device_id ASC
		`)
		if err == nil {
			for rows.Next() {
				var devID, brandID, brandName, brandColor string
				if rows.Scan(&devID, &brandID, &brandName, &brandColor) == nil {
					m := ensureMeta(devID)
					m.BrandID = brandID
					m.BrandName = brandName
					m.BrandColor = brandColor
					if _, exists := brandDefaultDev[brandID]; !exists {
						brandDefaultDev[brandID] = devID
					}
				}
			}
			rows.Close()
		}

		// Map phone digits -> most recent session/customer for attributing untracked GOWA media subdirectories.
		prows, perr := s.pool.Query(ctx, `
			SELECT COALESCE(conv.gateway_device_id, ''), cu.name, cu.phone, b.id::text, b.name, b.color_token
			FROM conversations conv
			JOIN customers cu ON cu.id = conv.customer_id
			JOIN brands b ON b.id = conv.brand_id
			ORDER BY COALESCE(conv.last_message_at, conv.created_at) DESC
		`)
		if perr == nil {
			for prows.Next() {
				var devID, cname, cphone, bid, bname, bcolor string
				if prows.Scan(&devID, &cname, &cphone, &bid, &bname, &bcolor) == nil {
					digits := digitsOnlyStorage(cphone)
					if digits == "" {
						continue
					}
					if _, exists := phoneToOwner[digits]; !exists {
						phoneToOwner[digits] = storagePhoneOwner{
							DeviceID:      strings.TrimSpace(devID),
							CustomerName:  cname,
							CustomerPhone: cphone,
							BrandID:       bid,
							BrandName:     bname,
							BrandColor:    bcolor,
						}
					}
				}
			}
			prows.Close()
		}
	}

	if live, ok := s.liveGOWA(); ok {
		dctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		code, raw, err := live.ProxyJSON(dctx, http.MethodGet, "/devices", "", nil)
		cancel()
		if err == nil && code >= 200 && code < 300 {
			var parsed struct {
				Results struct {
					Data []struct {
						ID          string `json:"id"`
						DisplayName string `json:"display_name"`
						PhoneNumber string `json:"phone_number"`
						State       string `json:"state"`
					} `json:"data"`
				} `json:"results"`
			}
			if json.Unmarshal(raw, &parsed) == nil {
				for _, d := range parsed.Results.Data {
					if strings.TrimSpace(d.ID) == "" {
						continue
					}
					m := ensureMeta(d.ID)
					if strings.TrimSpace(d.DisplayName) != "" {
						m.DisplayName = strings.TrimSpace(d.DisplayName)
					}
					m.PhoneNumber = strings.TrimSpace(d.PhoneNumber)
					m.Online = strings.EqualFold(d.State, "logged_in")
				}
			}
		}
	}

	return metaMap, brandDefaultDev, phoneToOwner
}

func (s *Server) collectStorageInventory(ctx context.Context, brandFilter string) (*storageInventory, error) {
	brandFilter = strings.TrimSpace(brandFilter)
	if strings.EqualFold(brandFilter, "all") {
		brandFilter = ""
	}

	metaMap, brandDefaultDev, phoneToOwner := s.loadStorageSessionMeta(ctx)
	ensureMeta := func(id string) *storageSessionMeta {
		id = strings.TrimSpace(id)
		if id == "" {
			id = "unassigned"
		}
		m, ok := metaMap[id]
		if !ok {
			name := id
			if id == "unassigned" {
				name = "Media Gateway & Cache Umum"
			}
			m = &storageSessionMeta{SessionID: id, DisplayName: name}
			metaMap[id] = m
		}
		return m
	}

	staticsDir := s.gowaStaticsDir()
	gowaMediaRoot := ""
	if staticsDir != "" {
		gowaMediaRoot = filepath.Join(staticsDir, "media")
	}
	uploadRoot := s.uploadRootDir()
	cacheDir := s.chatMediaCacheDir()

	seenGowaRel := make(map[string]struct{})
	seenCacheKeys := make(map[string]struct{})
	items := make([]storageItemDTO, 0, 128)

	// --- Source 1: chat_attachments ---
	if s.pool != nil {
		rows, err := s.pool.Query(ctx, `
			SELECT ca.id, ca.brand_id::text, COALESCE(b.name, ''), COALESCE(b.color_token, ''),
			       COALESCE(ca.device_id, ''), ca.gateway_message_id,
			       COALESCE(ca.media_type, ''), COALESCE(ca.filename, ''), COALESCE(ca.mime_type, ''),
			       ca.size_bytes, COALESCE(ca.source_path, ''),
			       COALESCE(cu.name, ''), COALESCE(cu.phone, ''),
			       COALESCE(o.id::text, ''), COALESCE(o.order_code, ''), COALESCE(o.status, ''),
			       ca.received_at
			FROM chat_attachments ca
			LEFT JOIN customers cu ON cu.id = ca.customer_id
			LEFT JOIN orders o ON o.id = ca.linked_order_id
			LEFT JOIN brands b ON b.id = ca.brand_id
			ORDER BY ca.received_at DESC
		`)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var attID uuid.UUID
			var brandID, brandName, brandColor, devID, gwMsgID, mediaType, filename, mimeType, sourcePath string
			var custName, custPhone, orderID, orderCode, orderStatus string
			var sizeBytes int64
			var receivedAt time.Time
			if err := rows.Scan(
				&attID, &brandID, &brandName, &brandColor,
				&devID, &gwMsgID,
				&mediaType, &filename, &mimeType,
				&sizeBytes, &sourcePath,
				&custName, &custPhone,
				&orderID, &orderCode, &orderStatus,
				&receivedAt,
			); err != nil {
				continue
			}

			if devID != "" && gwMsgID != "" {
				seenCacheKeys[chatMediaCacheKey(devID, gwMsgID)] = struct{}{}
			}

			var absPath, relUnderMedia string
			onDisk := false
			if relStatic, ok := normalizeGowaStaticPath(sourcePath, ""); ok && strings.HasPrefix(relStatic, "/statics/media/") {
				relUnderMedia = strings.TrimPrefix(relStatic, "/statics/media/")
				seenGowaRel[filepath.ToSlash(relUnderMedia)] = struct{}{}
				if gowaMediaRoot != "" {
					cand := filepath.Join(gowaMediaRoot, filepath.FromSlash(relUnderMedia))
					if isPathInsideDir(gowaMediaRoot, cand) {
						if st, serr := os.Stat(cand); serr == nil && !st.IsDir() {
							onDisk = true
							absPath = cand
							sizeBytes = st.Size()
						}
					}
				}
			}

			if brandFilter != "" && brandID != brandFilter {
				continue
			}

			sessionID := strings.TrimSpace(devID)
			if sessionID == "" {
				sessionID = "unassigned"
			}
			meta := ensureMeta(sessionID)
			rawFn := strings.TrimSpace(filename)
			if rawFn == "" && relUnderMedia != "" {
				rawFn = filepath.Base(relUnderMedia)
			}
			if rawFn == "" {
				rawFn = mediaType
			}
			displayFn := cleanGowaDisplayFilename(rawFn)
			cat := classifyStorageCategory(mediaType, mimeType, rawFn)
			if mimeType == "" {
				mimeType = guessMimeFromFilename(rawFn)
			}
			itemID := "chat_media:" + attID.String()
			previewURL, downloadURL := storageItemURLs(itemID, onDisk, cat)
			protected := orderStatus != "" && orderStatus != "closed" && orderStatus != "cancelled"

			items = append(items, storageItemDTO{
				ID:              itemID,
				Source:          "chat_media",
				Category:        cat,
				SessionID:       sessionID,
				SessionName:     meta.DisplayName,
				BrandID:         brandID,
				BrandName:       brandName,
				BrandColor:      brandColor,
				Filename:        displayFn,
				RawFilename:     rawFn,
				MimeType:        mimeType,
				SizeBytes:       sizeBytes,
				OnDisk:          onDisk,
				CustomerName:    custName,
				CustomerPhone:   custPhone,
				OrderID:         orderID,
				OrderCode:       orderCode,
				OrderStatus:     orderStatus,
				ProtectedActive: protected,
				CreatedAt:       receivedAt.UTC(),
				PreviewURL:      previewURL,
				DownloadURL:     downloadURL,
				absPath:         absPath,
				relGowaMedia:    relUnderMedia,
				chatAttID:       attID,
				gwDeviceID:      devID,
				gwMessageID:     gwMsgID,
			})
		}
		rows.Close()
	}

	// --- Source 2: Untracked files under <gowaStaticsDir>/media/ ---
	if gowaMediaRoot != "" {
		_ = filepath.WalkDir(gowaMediaRoot, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if strings.HasSuffix(d.Name(), ".tmp") {
				return nil
			}
			rel, rerr := filepath.Rel(gowaMediaRoot, path)
			if rerr != nil {
				return nil
			}
			relSlash := filepath.ToSlash(rel)
			if _, already := seenGowaRel[relSlash]; already {
				return nil
			}
			info, ierr := d.Info()
			if ierr != nil {
				return nil
			}

			sessionID := "unassigned"
			var brandID, brandName, brandColor, custName, custPhone string
			parts := strings.Split(relSlash, "/")
			if len(parts) > 1 {
				segDigits := digitsOnlyStorage(parts[0])
				if owner, ok := phoneToOwner[segDigits]; ok {
					if owner.DeviceID != "" {
						sessionID = owner.DeviceID
					}
					custName = owner.CustomerName
					custPhone = owner.CustomerPhone
					brandID = owner.BrandID
					brandName = owner.BrandName
					brandColor = owner.BrandColor
				}
			}
			if brandFilter != "" && brandID != brandFilter {
				return nil
			}

			meta := ensureMeta(sessionID)
			rawFn := d.Name()
			displayFn := cleanGowaDisplayFilename(rawFn)
			mimeType := guessMimeFromFilename(rawFn)
			cat := classifyStorageCategory("", mimeType, rawFn)
			encoded := base64.RawURLEncoding.EncodeToString([]byte(relSlash))
			itemID := "gowa_file:" + encoded
			previewURL, downloadURL := storageItemURLs(itemID, true, cat)

			items = append(items, storageItemDTO{
				ID:            itemID,
				Source:        "gowa_file",
				Category:      cat,
				SessionID:     sessionID,
				SessionName:   meta.DisplayName,
				BrandID:       brandID,
				BrandName:     brandName,
				BrandColor:    brandColor,
				Filename:      displayFn,
				RawFilename:   rawFn,
				MimeType:      mimeType,
				SizeBytes:     info.Size(),
				OnDisk:        true,
				CustomerName:  custName,
				CustomerPhone: custPhone,
				CreatedAt:     info.ModTime().UTC(),
				PreviewURL:    previewURL,
				DownloadURL:   downloadURL,
				absPath:       path,
				relGowaMedia:  relSlash,
			})
			return nil
		})
	}

	// --- Source 3: Order assets (assets table + UploadDir) ---
	if s.pool != nil {
		rows, err := s.pool.Query(ctx, `
			SELECT a.id, a.kind, a.filename, a.mime_type, a.size_bytes, a.storage_key, a.retention_hold, a.created_at,
			       COALESCE(o.id::text, ''), COALESCE(o.order_code, ''), COALESCE(o.status, ''),
			       COALESCE(o.brand_id::text, ''), COALESCE(b.name, ''), COALESCE(b.color_token, ''),
			       COALESCE(conv.gateway_device_id, ''),
			       COALESCE(cu.name, ''), COALESCE(cu.phone, '')
			FROM assets a
			LEFT JOIN orders o ON o.id = a.order_id
			LEFT JOIN conversations conv ON conv.id = o.conversation_id
			LEFT JOIN customers cu ON cu.id = o.customer_id
			LEFT JOIN brands b ON b.id = o.brand_id
			ORDER BY a.created_at DESC
		`)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var assetID uuid.UUID
			var kind, filename, mimeType, storageKey string
			var sizeBytes int64
			var retentionHold bool
			var createdAt time.Time
			var orderID, orderCode, orderStatus, brandID, brandName, brandColor, convDevID, custName, custPhone string
			if err := rows.Scan(
				&assetID, &kind, &filename, &mimeType, &sizeBytes, &storageKey, &retentionHold, &createdAt,
				&orderID, &orderCode, &orderStatus,
				&brandID, &brandName, &brandColor,
				&convDevID, &custName, &custPhone,
			); err != nil {
				continue
			}

			var absPath string
			onDisk := false
			if strings.TrimSpace(storageKey) != "" {
				cand := filepath.Join(uploadRoot, filepath.FromSlash(storageKey))
				if isPathInsideDir(uploadRoot, cand) {
					if st, serr := os.Stat(cand); serr == nil && !st.IsDir() {
						onDisk = true
						absPath = cand
						sizeBytes = st.Size()
					}
				}
			}

			// Skip previously purged assets whose DB row is kept only for FK integrity.
			if !onDisk && sizeBytes == 0 {
				continue
			}
			if brandFilter != "" && brandID != brandFilter {
				continue
			}

			sessionID := strings.TrimSpace(convDevID)
			if sessionID == "" && brandID != "" {
				sessionID = brandDefaultDev[brandID]
			}
			if sessionID == "" {
				sessionID = "unassigned"
			}
			meta := ensureMeta(sessionID)
			if mimeType == "" {
				mimeType = guessMimeFromFilename(filename)
			}
			cat := classifyStorageCategory("", mimeType, filename)
			itemID := "order_asset:" + assetID.String()
			previewURL, downloadURL := storageItemURLs(itemID, onDisk, cat)
			protected := retentionHold || (orderStatus != "" && orderStatus != "closed" && orderStatus != "cancelled")

			items = append(items, storageItemDTO{
				ID:              itemID,
				Source:          "order_asset",
				Category:        cat,
				SessionID:       sessionID,
				SessionName:     meta.DisplayName,
				BrandID:         brandID,
				BrandName:       brandName,
				BrandColor:      brandColor,
				Filename:        filename,
				RawFilename:     filename,
				MimeType:        mimeType,
				SizeBytes:       sizeBytes,
				OnDisk:          onDisk,
				CustomerName:    custName,
				CustomerPhone:   custPhone,
				OrderID:         orderID,
				OrderCode:       orderCode,
				OrderStatus:     orderStatus,
				AssetKind:       kind,
				RetentionHold:   retentionHold,
				ProtectedActive: protected,
				CreatedAt:       createdAt.UTC(),
				PreviewURL:      previewURL,
				DownloadURL:     downloadURL,
				absPath:         absPath,
				orderAssetID:    assetID,
			})
		}
		rows.Close()
	}

	// --- Source 4: Chat media cache (orphan entries not tied to chat_attachments) ---
	if brandFilter == "" {
		if entries, err := os.ReadDir(cacheDir); err == nil {
			meta := ensureMeta("unassigned")
			for _, e := range entries {
				if e.IsDir() || strings.HasSuffix(e.Name(), ".tmp") {
					continue
				}
				stem := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
				if _, seen := seenCacheKeys[stem]; seen {
					continue
				}
				info, ierr := e.Info()
				if ierr != nil {
					continue
				}
				itemID := "media_cache:" + e.Name()
				mimeType := guessMimeFromFilename(e.Name())
				previewURL, downloadURL := storageItemURLs(itemID, true, "image")
				items = append(items, storageItemDTO{
					ID:            itemID,
					Source:        "media_cache",
					Category:      "image",
					SessionID:     "unassigned",
					SessionName:   meta.DisplayName,
					Filename:      e.Name(),
					RawFilename:   e.Name(),
					MimeType:      mimeType,
					SizeBytes:     info.Size(),
					OnDisk:        true,
					CreatedAt:     info.ModTime().UTC(),
					PreviewURL:    previewURL,
					DownloadURL:   downloadURL,
					absPath:       filepath.Join(cacheDir, e.Name()),
					cacheFileName: e.Name(),
				})
			}
		}
	}

	// Build session summaries (include all known GOWA/brand devices even if 0 files).
	sessionMap := make(map[string]*storageSessionSummary)
	ensureSess := func(id string) *storageSessionSummary {
		if id == "" {
			id = "unassigned"
		}
		if ss, ok := sessionMap[id]; ok {
			return ss
		}
		meta := ensureMeta(id)
		ss := &storageSessionSummary{
			SessionID:    id,
			SessionName:  meta.DisplayName,
			PhoneNumber:  meta.PhoneNumber,
			Online:       meta.Online,
			IsUnassigned: id == "unassigned",
			BrandID:      meta.BrandID,
			BrandName:    meta.BrandName,
			BrandColor:   meta.BrandColor,
		}
		sessionMap[id] = ss
		return ss
	}

	for id, m := range metaMap {
		if id == "unassigned" {
			continue
		}
		if brandFilter != "" && m.BrandID != brandFilter {
			continue
		}
		ensureSess(id)
	}

	var summary storageGlobalSummary
	for _, it := range items {
		ss := ensureSess(it.SessionID)
		ss.TotalFiles++
		ss.TotalBytes += it.SizeBytes
		if it.ProtectedActive {
			ss.ProtectedCount++
		}
		summary.TotalFiles++
		summary.TotalBytes += it.SizeBytes

		switch it.Category {
		case "image":
			ss.MediaCount++
			ss.MediaBytes += it.SizeBytes
			ss.ImageBytes += it.SizeBytes
			summary.MediaCount++
			summary.MediaBytes += it.SizeBytes
		case "video":
			ss.MediaCount++
			ss.MediaBytes += it.SizeBytes
			ss.VideoBytes += it.SizeBytes
			summary.MediaCount++
			summary.MediaBytes += it.SizeBytes
		case "audio":
			ss.MediaCount++
			ss.MediaBytes += it.SizeBytes
			ss.AudioBytes += it.SizeBytes
			summary.MediaCount++
			summary.MediaBytes += it.SizeBytes
		case "sticker":
			ss.MediaCount++
			ss.MediaBytes += it.SizeBytes
			ss.StickerBytes += it.SizeBytes
			summary.MediaCount++
			summary.MediaBytes += it.SizeBytes
		case "document":
			ss.DocumentCount++
			ss.DocumentBytes += it.SizeBytes
			summary.DocumentCount++
			summary.DocumentBytes += it.SizeBytes
		default:
			ss.OtherBytes += it.SizeBytes
		}
	}

	sessions := make([]storageSessionSummary, 0, len(sessionMap))
	for _, ss := range sessionMap {
		if ss.IsUnassigned && ss.TotalFiles == 0 {
			continue
		}
		sessions = append(sessions, *ss)
	}
	sort.Slice(sessions, func(i, j int) bool {
		if sessions[i].IsUnassigned != sessions[j].IsUnassigned {
			return !sessions[i].IsUnassigned
		}
		if sessions[i].TotalBytes != sessions[j].TotalBytes {
			return sessions[i].TotalBytes > sessions[j].TotalBytes
		}
		return strings.ToLower(sessions[i].SessionName) < strings.ToLower(sessions[j].SessionName)
	})
	summary.SessionCount = len(sessions)
	summary.SystemProtectedBytes = s.systemProtectedStorageBytes()

	return &storageInventory{
		Summary:  summary,
		Sessions: sessions,
		Items:    items,
		MetaMap:  metaMap,
	}, nil
}

func (s *Server) parseStorageCutoff(olderThanDays int, beforeDate string) (time.Time, bool, error) {
	bd := strings.TrimSpace(beforeDate)
	if bd != "" {
		t, err := time.ParseInLocation("2006-01-02", bd, s.businessLocation())
		if err != nil {
			return time.Time{}, false, fmt.Errorf("format tanggal tidak valid (gunakan YYYY-MM-DD)")
		}
		return t.UTC(), true, nil
	}
	if olderThanDays >= 1 {
		if olderThanDays > 3650 {
			olderThanDays = 3650
		}
		return time.Now().UTC().AddDate(0, 0, -olderThanDays), true, nil
	}
	return time.Time{}, false, nil
}

func filterStorageItems(items []storageItemDTO, sessionID, category, source, query string, hasCutoff bool, cutoffAt time.Time) []storageItemDTO {
	sess := strings.TrimSpace(sessionID)
	if strings.EqualFold(sess, "all") {
		sess = ""
	}
	src := strings.ToLower(strings.TrimSpace(source))
	if src == "all" {
		src = ""
	}
	q := strings.ToLower(strings.TrimSpace(query))

	out := make([]storageItemDTO, 0, len(items))
	for _, it := range items {
		if sess != "" && it.SessionID != sess {
			continue
		}
		if !matchesCategoryFilter(it.Category, category) {
			continue
		}
		if src != "" && it.Source != src {
			continue
		}
		if hasCutoff && !it.CreatedAt.Before(cutoffAt) {
			continue
		}
		if q != "" {
			hay := strings.ToLower(strings.Join([]string{
				it.Filename,
				it.RawFilename,
				it.CustomerName,
				it.CustomerPhone,
				it.OrderCode,
				it.SessionName,
				it.SessionID,
			}, " "))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, it)
	}
	return out
}

func sortStorageItems(items []storageItemDTO, sortKey string) {
	switch strings.ToLower(strings.TrimSpace(sortKey)) {
	case "oldest":
		sort.Slice(items, func(i, j int) bool {
			return items[i].CreatedAt.Before(items[j].CreatedAt)
		})
	case "largest":
		sort.Slice(items, func(i, j int) bool {
			if items[i].SizeBytes != items[j].SizeBytes {
				return items[i].SizeBytes > items[j].SizeBytes
			}
			return items[i].CreatedAt.After(items[j].CreatedAt)
		})
	case "smallest":
		sort.Slice(items, func(i, j int) bool {
			if items[i].SizeBytes != items[j].SizeBytes {
				return items[i].SizeBytes < items[j].SizeBytes
			}
			return items[i].CreatedAt.After(items[j].CreatedAt)
		})
	default: // newest
		sort.Slice(items, func(i, j int) bool {
			return items[i].CreatedAt.After(items[j].CreatedAt)
		})
	}
}

func (s *Server) deleteStorageItem(ctx context.Context, rawID string) (freedBytes int64, err error) {
	kind, val, ok := strings.Cut(strings.TrimSpace(rawID), ":")
	if !ok || val == "" {
		return 0, errors.New("id item tidak valid")
	}

	staticsDir := s.gowaStaticsDir()
	gowaMediaRoot := ""
	if staticsDir != "" {
		gowaMediaRoot = filepath.Join(staticsDir, "media")
	}
	uploadRoot := s.uploadRootDir()
	cacheDir := s.chatMediaCacheDir()

	switch kind {
	case "chat_media":
		attID, perr := uuid.Parse(val)
		if perr != nil {
			return 0, errors.New("id chat_media tidak valid")
		}
		var devID, gwMsgID, sourcePath string
		var dbSize int64
		if qerr := s.pool.QueryRow(ctx, `
			SELECT COALESCE(device_id,''), gateway_message_id, COALESCE(source_path,''), size_bytes
			FROM chat_attachments WHERE id = $1
		`, attID).Scan(&devID, &gwMsgID, &sourcePath, &dbSize); qerr != nil {
			return 0, errors.New("file chat tidak ditemukan")
		}
		if _, derr := s.pool.Exec(ctx, `DELETE FROM chat_attachments WHERE id = $1`, attID); derr != nil {
			return 0, derr
		}

		var diskFreed int64
		if relStatic, okRel := normalizeGowaStaticPath(sourcePath, ""); okRel && strings.HasPrefix(relStatic, "/statics/media/") && gowaMediaRoot != "" {
			var otherRefs int
			_ = s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM chat_attachments WHERE source_path = $1`, sourcePath).Scan(&otherRefs)
			if otherRefs == 0 {
				relUnder := strings.TrimPrefix(relStatic, "/statics/media/")
				cand := filepath.Join(gowaMediaRoot, filepath.FromSlash(relUnder))
				if isPathInsideDir(gowaMediaRoot, cand) {
					if st, serr := os.Stat(cand); serr == nil && !st.IsDir() {
						if rerr := os.Remove(cand); rerr == nil {
							diskFreed += st.Size()
							pruneEmptyParentDirs(cand, gowaMediaRoot)
						}
					}
				}
			}
		}

		if devID != "" && gwMsgID != "" {
			ck := chatMediaCacheKey(devID, gwMsgID)
			for _, ext := range []string{".webp", ".orig"} {
				cp := filepath.Join(cacheDir, ck+ext)
				if isPathInsideDir(cacheDir, cp) {
					if st, serr := os.Stat(cp); serr == nil && !st.IsDir() {
						if rerr := os.Remove(cp); rerr == nil {
							diskFreed += st.Size()
						}
					}
				}
			}
		}

		if diskFreed > 0 {
			return diskFreed, nil
		}
		return dbSize, nil

	case "gowa_file":
		if gowaMediaRoot == "" {
			return 0, errors.New("direktori media GOWA tidak tersedia")
		}
		decoded, derr := base64.RawURLEncoding.DecodeString(val)
		if derr != nil {
			return 0, errors.New("encoding gowa_file tidak valid")
		}
		relSlash := filepath.ToSlash(strings.TrimSpace(string(decoded)))
		if relSlash == "" || strings.HasPrefix(relSlash, "/") || strings.Contains(relSlash, "..") {
			return 0, errors.New("path file tidak aman")
		}
		cand := filepath.Join(gowaMediaRoot, filepath.FromSlash(relSlash))
		if !isPathInsideDir(gowaMediaRoot, cand) {
			return 0, errors.New("path file di luar direktori media")
		}
		st, serr := os.Stat(cand)
		if serr != nil || st.IsDir() {
			return 0, errors.New("file tidak ditemukan di disk")
		}
		if rerr := os.Remove(cand); rerr != nil {
			return 0, rerr
		}
		pruneEmptyParentDirs(cand, gowaMediaRoot)
		return st.Size(), nil

	case "order_asset":
		assetID, perr := uuid.Parse(val)
		if perr != nil {
			return 0, errors.New("id order_asset tidak valid")
		}
		var storageKey string
		var dbSize int64
		if qerr := s.pool.QueryRow(ctx, `SELECT storage_key, size_bytes FROM assets WHERE id = $1`, assetID).Scan(&storageKey, &dbSize); qerr != nil {
			return 0, errors.New("aset pesanan tidak ditemukan")
		}
		var diskFreed int64
		if strings.TrimSpace(storageKey) != "" {
			cand := filepath.Join(uploadRoot, filepath.FromSlash(storageKey))
			if !isPathInsideDir(uploadRoot, cand) {
				return 0, errors.New("path aset tidak aman")
			}
			if st, serr := os.Stat(cand); serr == nil && !st.IsDir() {
				if rerr := os.Remove(cand); rerr != nil {
					return 0, rerr
				}
				diskFreed = st.Size()
				pruneEmptyParentDirs(cand, uploadRoot)
			}
		}

		var referenced bool
		if qerr := s.pool.QueryRow(ctx, `
			SELECT EXISTS(SELECT 1 FROM submission_files WHERE asset_id = $1)
			    OR EXISTS(SELECT 1 FROM withdrawals WHERE proof_asset_id = $1)
		`, assetID).Scan(&referenced); qerr != nil {
			// Fall back to preserving row if reference check fails.
			referenced = true
		}
		if referenced {
			if _, uerr := s.pool.Exec(ctx, `UPDATE assets SET size_bytes = 0 WHERE id = $1`, assetID); uerr != nil && diskFreed == 0 {
				return 0, uerr
			}
		} else {
			if _, derr := s.pool.Exec(ctx, `DELETE FROM assets WHERE id = $1`, assetID); derr != nil {
				_, _ = s.pool.Exec(ctx, `UPDATE assets SET size_bytes = 0 WHERE id = $1`, assetID)
			}
		}
		if diskFreed > 0 {
			return diskFreed, nil
		}
		return dbSize, nil

	case "media_cache":
		clean := strings.TrimSpace(val)
		if clean == "" || strings.Contains(clean, "..") || strings.ContainsAny(clean, `/\`) || filepath.Base(clean) != clean {
			return 0, errors.New("nama cache tidak valid")
		}
		cand := filepath.Join(cacheDir, clean)
		if !isPathInsideDir(cacheDir, cand) {
			return 0, errors.New("path cache di luar direktori")
		}
		st, serr := os.Stat(cand)
		if serr != nil || st.IsDir() {
			return 0, errors.New("file cache tidak ditemukan")
		}
		if rerr := os.Remove(cand); rerr != nil {
			return 0, rerr
		}
		return st.Size(), nil

	default:
		return 0, errors.New("tipe item storage tidak dikenal")
	}
}

func (s *Server) resolveStorageItemPath(ctx context.Context, rawID string) (absPath, filename, mimeType string, err error) {
	kind, val, ok := strings.Cut(strings.TrimSpace(rawID), ":")
	if !ok || val == "" {
		return "", "", "", errors.New("id tidak valid")
	}
	staticsDir := s.gowaStaticsDir()
	gowaMediaRoot := ""
	if staticsDir != "" {
		gowaMediaRoot = filepath.Join(staticsDir, "media")
	}
	uploadRoot := s.uploadRootDir()
	cacheDir := s.chatMediaCacheDir()

	switch kind {
	case "chat_media":
		attID, perr := uuid.Parse(val)
		if perr != nil {
			return "", "", "", errors.New("id chat_media tidak valid")
		}
		var sourcePath, fn, mt string
		if qerr := s.pool.QueryRow(ctx, `
			SELECT COALESCE(source_path,''), COALESCE(filename,''), COALESCE(mime_type,'')
			FROM chat_attachments WHERE id = $1
		`, attID).Scan(&sourcePath, &fn, &mt); qerr != nil {
			return "", "", "", errors.New("tidak ditemukan")
		}
		relStatic, okRel := normalizeGowaStaticPath(sourcePath, "")
		if !okRel || !strings.HasPrefix(relStatic, "/statics/media/") || gowaMediaRoot == "" {
			return "", "", "", errors.New("file fisik tidak tersedia")
		}
		cand := filepath.Join(gowaMediaRoot, filepath.FromSlash(strings.TrimPrefix(relStatic, "/statics/media/")))
		if !isPathInsideDir(gowaMediaRoot, cand) {
			return "", "", "", errors.New("path tidak aman")
		}
		if st, serr := os.Stat(cand); serr != nil || st.IsDir() {
			return "", "", "", errors.New("file tidak ada di disk")
		}
		if fn == "" {
			fn = cleanGowaDisplayFilename(cand)
		}
		if mt == "" {
			mt = guessMimeFromFilename(fn)
		}
		return cand, fn, mt, nil

	case "gowa_file":
		if gowaMediaRoot == "" {
			return "", "", "", errors.New("direktori GOWA tidak tersedia")
		}
		decoded, derr := base64.RawURLEncoding.DecodeString(val)
		if derr != nil {
			return "", "", "", errors.New("id tidak valid")
		}
		relSlash := filepath.ToSlash(strings.TrimSpace(string(decoded)))
		if relSlash == "" || strings.HasPrefix(relSlash, "/") || strings.Contains(relSlash, "..") {
			return "", "", "", errors.New("path tidak aman")
		}
		cand := filepath.Join(gowaMediaRoot, filepath.FromSlash(relSlash))
		if !isPathInsideDir(gowaMediaRoot, cand) {
			return "", "", "", errors.New("path tidak aman")
		}
		if st, serr := os.Stat(cand); serr != nil || st.IsDir() {
			return "", "", "", errors.New("file tidak ada di disk")
		}
		fn := cleanGowaDisplayFilename(cand)
		return cand, fn, guessMimeFromFilename(fn), nil

	case "order_asset":
		assetID, perr := uuid.Parse(val)
		if perr != nil {
			return "", "", "", errors.New("id order_asset tidak valid")
		}
		var storageKey, fn, mt string
		if qerr := s.pool.QueryRow(ctx, `SELECT storage_key, filename, mime_type FROM assets WHERE id = $1`, assetID).Scan(&storageKey, &fn, &mt); qerr != nil {
			return "", "", "", errors.New("tidak ditemukan")
		}
		cand := filepath.Join(uploadRoot, filepath.FromSlash(storageKey))
		if !isPathInsideDir(uploadRoot, cand) {
			return "", "", "", errors.New("path tidak aman")
		}
		if st, serr := os.Stat(cand); serr != nil || st.IsDir() {
			return "", "", "", errors.New("file tidak ada di disk")
		}
		if mt == "" {
			mt = guessMimeFromFilename(fn)
		}
		return cand, fn, mt, nil

	case "media_cache":
		clean := strings.TrimSpace(val)
		if clean == "" || strings.Contains(clean, "..") || strings.ContainsAny(clean, `/\`) || filepath.Base(clean) != clean {
			return "", "", "", errors.New("nama file tidak aman")
		}
		cand := filepath.Join(cacheDir, clean)
		if !isPathInsideDir(cacheDir, cand) {
			return "", "", "", errors.New("path tidak aman")
		}
		if st, serr := os.Stat(cand); serr != nil || st.IsDir() {
			return "", "", "", errors.New("file tidak ada di disk")
		}
		return cand, clean, guessMimeFromFilename(clean), nil

	default:
		return "", "", "", errors.New("tipe tidak dikenal")
	}
}

func (s *Server) loadStorageRetentionPolicy(ctx context.Context) StorageRetentionPolicy {
	policy := StorageRetentionPolicy{
		Enabled:          false,
		MaxAgeDays:       30,
		SkipActiveOrders: true,
	}
	if s.pool == nil {
		return policy
	}
	var raw []byte
	if err := s.pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key = $1`, storageRetentionSettingsKey).Scan(&raw); err == nil && len(raw) > 0 {
		_ = json.Unmarshal(raw, &policy)
	}
	if policy.MaxAgeDays < 1 {
		policy.MaxAgeDays = 30
	}
	if policy.MaxAgeDays > 3650 {
		policy.MaxAgeDays = 3650
	}
	return policy
}

func (s *Server) saveStorageRetentionPolicy(ctx context.Context, p StorageRetentionPolicy) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_at)
		VALUES ($1, $2::jsonb, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
	`, storageRetentionSettingsKey, string(raw))
	return err
}

func (s *Server) handleGetStorageOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	brandID := strings.TrimSpace(q.Get("brand_id"))
	sessionID := strings.TrimSpace(q.Get("session_id"))
	category := strings.TrimSpace(q.Get("category"))
	source := strings.TrimSpace(q.Get("source"))
	search := strings.TrimSpace(q.Get("q"))
	sortKey := strings.TrimSpace(q.Get("sort"))
	beforeDate := strings.TrimSpace(q.Get("before_date"))

	olderThanDays := 0
	if raw := strings.TrimSpace(q.Get("older_than_days")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			olderThanDays = n
		}
	}
	cutoffAt, hasCutoff, err := s.parseStorageCutoff(olderThanDays, beforeDate)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_cutoff", "message": err.Error()})
		return
	}

	limit := 50
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if n, lerr := strconv.Atoi(raw); lerr == nil && n > 0 {
			limit = n
		}
	}
	if limit > 200 {
		limit = 200
	}
	offset := 0
	if raw := strings.TrimSpace(q.Get("offset")); raw != "" {
		if n, oerr := strconv.Atoi(raw); oerr == nil && n >= 0 {
			offset = n
		}
	}

	inv, err := s.collectStorageInventory(ctx, brandID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "storage_scan_failed", "message": err.Error()})
		return
	}

	filtered := filterStorageItems(inv.Items, sessionID, category, source, search, hasCutoff, cutoffAt)
	sortStorageItems(filtered, sortKey)

	totalItems := len(filtered)
	pageItems := []storageItemDTO{}
	if offset < totalItems {
		end := offset + limit
		if end > totalItems {
			end = totalItems
		}
		pageItems = filtered[offset:end]
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"summary":     inv.Summary,
		"sessions":    inv.Sessions,
		"items":       pageItems,
		"total_items": totalItems,
		"limit":       limit,
		"offset":      offset,
		"retention":   s.loadStorageRetentionPolicy(ctx),
	})
}

func (s *Server) handleServeStorageFile(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	absPath, fn, mt, err := s.resolveStorageItemPath(r.Context(), id)
	if err != nil {
		status := http.StatusNotFound
		if strings.Contains(err.Error(), "tidak aman") || strings.Contains(err.Error(), "tidak valid") {
			status = http.StatusBadRequest
		}
		writeJSON(w, status, map[string]any{"error": "file_error", "message": err.Error()})
		return
	}
	w.Header().Set("Content-Type", mt)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=300")
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", formatContentDisposition("attachment", sanitizeDownloadFilename(fn, absPath)))
	}
	http.ServeFile(w, r, absPath)
}

func (s *Server) handleDeleteStorageItems(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	var req struct {
		IDs []string `json:"ids"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	if len(req.IDs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "empty_ids", "message": "Pilih minimal satu file untuk dihapus"})
		return
	}
	if len(req.IDs) > 500 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "too_many_ids", "message": "Maksimal 500 file per penghapusan manual"})
		return
	}

	deleted := 0
	var freed int64
	failed := 0
	errList := make([]string, 0)
	for _, id := range req.IDs {
		n, err := s.deleteStorageItem(r.Context(), id)
		if err != nil {
			failed++
			if len(errList) < 10 {
				errList = append(errList, fmt.Sprintf("%s: %s", id, err.Error()))
			}
			continue
		}
		deleted++
		freed += n
	}

	if deleted > 0 && p != nil {
		s.audit(r.Context(), p, "storage.deleted", "storage", "batch", map[string]any{
			"deleted_count": deleted,
			"freed_bytes":   freed,
			"failed_count":  failed,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"deleted_count": deleted,
		"freed_bytes":   freed,
		"failed_count":  failed,
		"errors":        errList,
	})
}

func (s *Server) executeBulkDeleteStorage(ctx context.Context, sessionID, category, source string, cutoffAt time.Time, skipActive bool, dryRun bool) (map[string]any, error) {
	inv, err := s.collectStorageInventory(ctx, "")
	if err != nil {
		return nil, err
	}
	candidates := filterStorageItems(inv.Items, sessionID, category, source, "", true, cutoffAt)

	toDelete := make([]storageItemDTO, 0, len(candidates))
	skippedProtected := 0
	var matchedBytes int64
	bySessionMap := make(map[string]*struct {
		SessionID   string `json:"session_id"`
		SessionName string `json:"session_name"`
		Count       int    `json:"count"`
		Bytes       int64  `json:"bytes"`
	})

	for _, it := range candidates {
		if skipActive && it.ProtectedActive {
			skippedProtected++
			continue
		}
		toDelete = append(toDelete, it)
		matchedBytes += it.SizeBytes
		bs, ok := bySessionMap[it.SessionID]
		if !ok {
			bs = &struct {
				SessionID   string `json:"session_id"`
				SessionName string `json:"session_name"`
				Count       int    `json:"count"`
				Bytes       int64  `json:"bytes"`
			}{
				SessionID:   it.SessionID,
				SessionName: it.SessionName,
			}
			bySessionMap[it.SessionID] = bs
		}
		bs.Count++
		bs.Bytes += it.SizeBytes
	}

	if dryRun {
		bySession := make([]any, 0, len(bySessionMap))
		for _, v := range bySessionMap {
			bySession = append(bySession, v)
		}
		sortStorageItems(toDelete, "largest")
		sampleLimit := 8
		if len(toDelete) < sampleLimit {
			sampleLimit = len(toDelete)
		}
		sample := make([]storageItemDTO, 0, sampleLimit)
		sample = append(sample, toDelete[:sampleLimit]...)
		return map[string]any{
			"dry_run":                 true,
			"cutoff_at":               cutoffAt,
			"matched_count":           len(toDelete),
			"matched_bytes":           matchedBytes,
			"skipped_protected_count": skippedProtected,
			"by_session":              bySession,
			"sample_items":            sample,
		}, nil
	}

	deleted := 0
	var freed int64
	failed := 0
	for _, it := range toDelete {
		n, derr := s.deleteStorageItem(ctx, it.ID)
		if derr != nil {
			failed++
			continue
		}
		deleted++
		freed += n
	}

	return map[string]any{
		"dry_run":                 false,
		"cutoff_at":               cutoffAt,
		"deleted_count":           deleted,
		"freed_bytes":             freed,
		"skipped_protected_count": skippedProtected,
		"failed_count":            failed,
	}, nil
}

func (s *Server) handleBulkDeleteStorage(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	var req struct {
		SessionID        string `json:"session_id"`
		Category         string `json:"category"`
		Source           string `json:"source"`
		OlderThanDays    int    `json:"older_than_days"`
		BeforeDate       string `json:"before_date"`
		SkipActiveOrders *bool  `json:"skip_active_orders"`
		DryRun           bool   `json:"dry_run"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}

	cutoffAt, hasCutoff, err := s.parseStorageCutoff(req.OlderThanDays, req.BeforeDate)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_cutoff", "message": err.Error()})
		return
	}
	if !hasCutoff {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":   "cutoff_required",
			"message": "Tentukan tenggat waktu penghapusan (usia hari minimal 1 atau pilih tanggal batas).",
		})
		return
	}

	skipActive := true
	if req.SkipActiveOrders != nil {
		skipActive = *req.SkipActiveOrders
	}

	res, err := s.executeBulkDeleteStorage(r.Context(), req.SessionID, req.Category, req.Source, cutoffAt, skipActive, req.DryRun)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "bulk_delete_failed", "message": err.Error()})
		return
	}

	if !req.DryRun && p != nil {
		s.audit(r.Context(), p, "storage.bulk_deleted", "storage", "bulk", map[string]any{
			"session_id":              req.SessionID,
			"category":                req.Category,
			"source":                  req.Source,
			"older_than_days":         req.OlderThanDays,
			"before_date":             req.BeforeDate,
			"skip_active_orders":      skipActive,
			"deleted_count":           res["deleted_count"],
			"freed_bytes":             res["freed_bytes"],
			"skipped_protected_count": res["skipped_protected_count"],
		})
	}

	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGetStorageRetention(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.loadStorageRetentionPolicy(r.Context()))
}

func (s *Server) handleUpdateStorageRetention(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	var req struct {
		Enabled          bool  `json:"enabled"`
		MaxAgeDays       int   `json:"max_age_days"`
		SkipActiveOrders *bool `json:"skip_active_orders"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	if req.MaxAgeDays < 1 || req.MaxAgeDays > 3650 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_days", "message": "Batas usia retensi harus antara 1 sampai 3650 hari."})
		return
	}
	cur := s.loadStorageRetentionPolicy(r.Context())
	cur.Enabled = req.Enabled
	cur.MaxAgeDays = req.MaxAgeDays
	if req.SkipActiveOrders != nil {
		cur.SkipActiveOrders = *req.SkipActiveOrders
	}
	if err := s.saveStorageRetentionPolicy(r.Context(), cur); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	if p != nil {
		s.audit(r.Context(), p, "storage.retention_updated", "app_settings", storageRetentionSettingsKey, map[string]any{
			"enabled":            cur.Enabled,
			"max_age_days":       cur.MaxAgeDays,
			"skip_active_orders": cur.SkipActiveOrders,
		})
	}
	writeJSON(w, http.StatusOK, cur)
}

func (s *Server) processStorageRetentionSweep(ctx context.Context) error {
	if s.pool == nil {
		return nil
	}
	policy := s.loadStorageRetentionPolicy(ctx)
	if !policy.Enabled || policy.MaxAgeDays < 1 {
		return nil
	}
	now := time.Now().UTC()
	if policy.LastRunAt != nil && now.Sub(*policy.LastRunAt) < time.Hour {
		return nil
	}
	cutoff := now.AddDate(0, 0, -policy.MaxAgeDays)
	res, err := s.executeBulkDeleteStorage(ctx, "", "", "", cutoff, policy.SkipActiveOrders, false)
	if err != nil {
		return err
	}
	policy.LastRunAt = &now
	if dc, ok := res["deleted_count"].(int); ok {
		policy.LastDeletedCount = dc
	}
	if fb, ok := res["freed_bytes"].(int64); ok {
		policy.LastFreedBytes = fb
	}
	return s.saveStorageRetentionPolicy(ctx, policy)
}
