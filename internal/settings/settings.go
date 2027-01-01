// Package settings persists desktop app preferences in a single JSON file.
package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"utsuri/internal/domain"
)

// Settings holds all user preferences persisted by the desktop app.
type Settings struct {
	Appearance       string  `json:"appearance"`
	Accent           string  `json:"accent"`            // AccentDefault or a color as #rrggbb
	AccentFromCover  bool    `json:"accent_from_cover"` // the cover in view decides, Accent stands in
	Schedule         bool    `json:"schedule"`
	Explore          bool    `json:"explore"` // may send what the user looks for
	ScanOnLaunch     bool    `json:"scan_on_launch"`
	AutoNext         bool    `json:"auto_next"`
	NextDelay        int     `json:"next_delay"`
	Resume           bool    `json:"resume"`
	AutoFullscreen   bool    `json:"auto_fullscreen"`
	Speed            float64 `json:"speed"`
	SeekStep         int     `json:"seek_step"`
	HideAfter        float64 `json:"hide_after"`
	SubtitleScale    int     `json:"subtitle_scale"`
	SubtitleLanguage string  `json:"subtitle_language"`
	AudioLanguage    string  `json:"audio_language"`
	Volume           float64 `json:"volume"`
	Upscale          string  `json:"upscale"` // a playback.Upscale
	Danmaku          bool    `json:"danmaku"`
	DanmakuScale     int     `json:"danmaku_scale"`    // percent of the usual text size
	DanmakuOpacity   int     `json:"danmaku_opacity"`  // percent
	DanmakuArea      int     `json:"danmaku_area"`     // percent of the height, from the top
	DanmakuFixed     bool    `json:"danmaku_fixed"`    // also those that stand still
	DanmakuMerge     bool    `json:"danmaku_merge"`    // repeated ones show once
	DanmakuOnline    bool    `json:"danmaku_online"`   // alone consents to Bilibili, never file matching
	Dandanplay       string  `json:"dandanplay"`       // separate consent, including where credentials may come from
	DanmakuKeywords  string  `json:"danmaku_keywords"` // comma-separated phrases, stored locally
	Metadata         bool    `json:"metadata"`         // sends the titles of the library to Bangumi
	MetadataAsked    bool    `json:"metadata_asked"`   // the user was offered Metadata once
	DownloadFolder   string  `json:"download_folder"`  // "" until the user chose one
	DownloadUpload   int     `json:"download_upload"`  // KiB per second, 0 for no limit
	DownloadSeed     bool    `json:"download_seed"`    // go on uploading what is done
	Artwork          bool    `json:"artwork"`          // backdrops, logos and stills, from TMDB
	ArtworkAsked     bool    `json:"artwork_asked"`
	BlurStills       bool    `json:"blur_stills"` // of episodes not seen yet
	PosterWidth      int     `json:"poster_width"`
	SidebarHidden    bool    `json:"sidebar_hidden"`
}

// AccentDefault is the accent of the app itself.
const AccentDefault = "default"

// An old online preference may have been granted for Bilibili alone.
// A supplied credential never grants permission to read the login keychain.
const (
	DandanplaySupplied = "supplied"
	DandanplayKeychain = "keychain"
)

// IsColor says whether v is a color as #rrggbb, in lower case.
func IsColor(v string) bool {
	return len(v) == 7 && v[0] == '#' && strings.Trim(v[1:], "0123456789abcdef") == ""
}

// Default returns the default preferences.
func Default() Settings {
	return Settings{
		Appearance:       "system",
		Accent:           AccentDefault,
		Schedule:         false,
		ScanOnLaunch:     true,
		AutoNext:         true,
		NextDelay:        8,
		Resume:           true,
		AutoFullscreen:   false,
		Speed:            1,
		SeekStep:         10,
		HideAfter:        2.5,
		SubtitleScale:    100,
		SubtitleLanguage: "zh-Hans",
		AudioLanguage:    "ja",
		Volume:           100,
		Upscale:          "off",
		Danmaku:          true,
		DanmakuScale:     100,
		DanmakuOpacity:   80,
		DanmakuArea:      50,
		DanmakuFixed:     true,
		DanmakuMerge:     true,
		DanmakuOnline:    false,
		Metadata:         false,
		MetadataAsked:    false,
		DownloadUpload:   1024,
		BlurStills:       true,
		PosterWidth:      220,
		SidebarHidden:    false,
	}
}

// Normalized returns a copy of s with any out-of-range or unknown values
// replaced by each field's default.
func (s Settings) Normalized() Settings {
	def := Default()

	switch s.Appearance {
	case "system", "light", "dark":
	default:
		s.Appearance = def.Appearance
	}

	s.Accent = strings.ToLower(s.Accent)
	if s.Accent != AccentDefault && !IsColor(s.Accent) {
		s.Accent = def.Accent
	}

	if s.NextDelay < 0 || s.NextDelay > 30 {
		s.NextDelay = def.NextDelay
	}

	// Negated range checks also catch NaN and infinities.
	if !(s.Speed >= 0.5 && s.Speed <= 3) {
		s.Speed = def.Speed
	}

	if s.SeekStep < 1 || s.SeekStep > 120 {
		s.SeekStep = def.SeekStep
	}

	if !(s.HideAfter >= 1 && s.HideAfter <= 10) {
		s.HideAfter = def.HideAfter
	}

	if s.SubtitleScale < 50 || s.SubtitleScale > 200 {
		s.SubtitleScale = def.SubtitleScale
	}

	switch s.SubtitleLanguage {
	case "zh-Hans", "zh-Hant", "ja", "off":
	default:
		s.SubtitleLanguage = def.SubtitleLanguage
	}

	switch s.AudioLanguage {
	case "ja", "zh", "en":
	default:
		s.AudioLanguage = def.AudioLanguage
	}

	if !(s.Volume >= 0 && s.Volume <= 100) {
		s.Volume = def.Volume
	}
	// Collapse -0.0 so equality and JSON output stay canonical.
	if s.Volume == 0 {
		s.Volume = 0
	}

	switch s.Upscale {
	case "off", "light", "standard", "restore":
	default:
		s.Upscale = def.Upscale
	}

	if s.DanmakuScale < 50 || s.DanmakuScale > 200 {
		s.DanmakuScale = def.DanmakuScale
	}

	if s.DanmakuOpacity < 20 || s.DanmakuOpacity > 100 {
		s.DanmakuOpacity = def.DanmakuOpacity
	}

	switch s.DanmakuArea {
	case 25, 50, 75, 100:
	default:
		s.DanmakuArea = def.DanmakuArea
	}

	if !s.DanmakuOnline || (s.Dandanplay != DandanplaySupplied && s.Dandanplay != DandanplayKeychain) {
		s.Dandanplay = ""
	}
	s.DanmakuKeywords = normalizeKeywords(s.DanmakuKeywords)

	switch s.DownloadUpload {
	case 0, 128, 512, 1024, 5120:
	default:
		s.DownloadUpload = def.DownloadUpload
	}

	if s.PosterWidth < 160 || s.PosterWidth > 280 {
		s.PosterWidth = def.PosterWidth
	}

	return s
}

// Keep spaces inside a phrase. Empty entries must never hide all comments.
func normalizeKeywords(text string) string {
	if text == "" {
		return ""
	}
	var words []string
	seen := make(map[string]bool)
	for _, word := range strings.FieldsFunc(text, func(r rune) bool {
		return strings.ContainsRune(",，、\r\n;；", r)
	}) {
		word = strings.TrimSpace(word)
		key := strings.ToLower(word)
		if word != "" && !seen[key] {
			seen[key] = true
			words = append(words, word)
		}
	}
	return strings.Join(words, ", ")
}

// Store manages synchronized reads and atomic updates of a settings file.
type Store struct {
	mu      sync.RWMutex
	path    string
	current Settings
}

// Open loads settings from path. A missing file starts from defaults without
// creating the file; a corrupt file is renamed to <path>.broken and defaults
// are used.
func Open(path string) (*Store, error) {
	const op = "settings: open"
	if path == "" {
		return nil, domain.E(domain.CodeInvalidArgument, op, errors.New("empty path"))
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &Store{path: path, current: Default()}, nil
		}
		return nil, domain.E(domain.CodeOpenFailed, op, fmt.Errorf("read settings: %w", err))
	}

	cfg, ok := decodeSettings(data)
	if !ok {
		if err := os.Rename(path, path+".broken"); err != nil {
			return nil, domain.E(domain.CodeInternal, op, fmt.Errorf("quarantine corrupt settings: %w", err))
		}
		return &Store{path: path, current: Default()}, nil
	}
	return &Store{path: path, current: cfg}, nil
}

// Get returns the current normalized settings.
func (s *Store) Get() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.current
}

// Update applies fn to a copy of the current settings, normalizes the result,
// and atomically writes the file if any field changed.
func (s *Store) Update(fn func(*Settings)) error {
	const op = "settings: update"
	if fn == nil {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	next := s.current
	fn(&next)
	next = next.Normalized()
	if next == s.current {
		return nil
	}

	if err := writeAtomic(s.path, next); err != nil {
		return domain.E(domain.CodeInternal, op, err)
	}
	s.current = next
	return nil
}

func decodeSettings(data []byte) (Settings, bool) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return Settings{}, false
	}
	// Pre-populate defaults so omitted keys keep non-zero defaults.
	cfg := Default()
	if err := json.Unmarshal(trimmed, &cfg); err != nil {
		return Settings{}, false
	}
	return cfg.Normalized(), true
}

func writeAtomic(path string, cfg Settings) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create settings dir: %w", err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode settings: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, ".settings-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp settings: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp settings: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp settings: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp settings: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp settings: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("rename temp settings: %w", err)
	}
	cleanup = false
	return nil
}
