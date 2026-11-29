package main

import (
	"encoding/json"
	"html"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// Config holds the user's settings (%AppData%\YTDrop\config.json). Updates must never break
// this format: add fields, don't rename them.
type Config struct {
	DownloadDir string   `json:"downloadDir"` // default download folder
	RecentDirs  []string `json:"recentDirs"`  // folders chosen lately (newest first)
	Quality     string   `json:"quality"`     // best | 2160 | 1440 | 1080 | 720 | 480 | 360 | audio
	Container   string   `json:"container"`   // mp4 | mkv
	AudioFormat string   `json:"audioFormat"` // mp3 | m4a
	SubLangs    []string `json:"subLangs"`    // subtitle languages chosen by default (e.g. ar, en)
	SubMode     string   `json:"subMode"`     // file (separate .srt) | embed (inside the video)
	SubAuto     bool     `json:"subAuto"`     // use YouTube's automatic / translated subtitles when there is no written one
	Parallel    int      `json:"parallel"`    // downloads at the same time (1-3)
	RateLimit   string   `json:"rateLimit"`   // "" | 1M | 2M | 5M | 10M (bytes per second)
	EmbedThumb  bool     `json:"embedThumb"`  // cover picture inside the file
	EmbedMeta   bool     `json:"embedMeta"`   // title, channel, date inside the file
	Cookies     string   `json:"cookies"`     // "" | firefox | chrome | edge | brave (age-restricted videos)
	ListFolder  bool     `json:"listFolder"`  // a sub-folder for each playlist
	Toasts      bool     `json:"toasts"`      // Windows notification when a download finishes
	AutoUpdate  bool     `json:"autoUpdate"`
	Theme       string   `json:"theme"` // auto | light | dark
	HideInstall bool     `json:"hideInstall"`
	Repo        string   `json:"repo"` // GitHub owner/name for updates ("" = official)
}

var (
	cfgMu   sync.RWMutex
	cfg     Config
	dataDir string
)

func initDataDir() error {
	base, err := os.UserConfigDir()
	if err != nil {
		base, _ = os.UserHomeDir()
	}
	dataDir = filepath.Join(base, "YTDrop")
	if v := os.Getenv("YTDROP_DATA"); v != "" {
		dataDir = v
	}
	return os.MkdirAll(dataDir, 0o755)
}

func defaultDownloadDir() string {
	if d := os.Getenv("YTDROP_DOWNLOADS"); d != "" {
		return d
	}
	return filepath.Join(downloadsDir(), "YTDrop")
}

func loadConfig() {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	cfg = Config{Quality: "1080", Container: "mp4", AudioFormat: "mp3", SubMode: "file", SubAuto: true, Parallel: 2,
		EmbedThumb: true, EmbedMeta: true, ListFolder: true, Toasts: true, AutoUpdate: true, Theme: "dark"}
	b, err := os.ReadFile(filepath.Join(dataDir, "config.json"))
	if err == nil {
		_ = json.Unmarshal(b, &cfg)
	}
	if cfg.DownloadDir == "" {
		cfg.DownloadDir = defaultDownloadDir()
	}
	if cfg.Parallel < 1 || cfg.Parallel > 3 {
		cfg.Parallel = 2
	}
	if !validQuality(cfg.Quality) {
		cfg.Quality = "1080"
	}
}

func saveConfig() error {
	cfgMu.RLock()
	b, _ := json.MarshalIndent(cfg, "", "  ")
	cfgMu.RUnlock()
	return writeFileAtomic(filepath.Join(dataDir, "config.json"), b)
}

func getConfig() Config {
	cfgMu.RLock()
	defer cfgMu.RUnlock()
	c := cfg
	c.RecentDirs = append([]string(nil), cfg.RecentDirs...)
	c.SubLangs = append([]string(nil), cfg.SubLangs...)
	return c
}

func updateConfig(f func(c *Config)) error {
	cfgMu.Lock()
	f(&cfg)
	cfgMu.Unlock()
	return saveConfig()
}

// rememberDir puts a folder at the top of the recent list (max 6).
func rememberDir(d string) {
	updateConfig(func(c *Config) {
		out := []string{d}
		for _, x := range c.RecentDirs {
			if !strings.EqualFold(filepath.Clean(x), filepath.Clean(d)) && len(out) < 6 {
				out = append(out, x)
			}
		}
		c.RecentDirs = out
	})
}

func validQuality(q string) bool {
	switch q {
	case "best", "2160", "1440", "1080", "720", "480", "360", "audio":
		return true
	}
	return false
}

func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ---------- names ----------

var badChars = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]`)

// sanitizeName makes a title safe as a Windows file name.
func sanitizeName(s string) string {
	s = html.UnescapeString(s)
	s = badChars.ReplaceAllString(s, "-")
	s = strings.Join(strings.Fields(s), " ")
	s = strings.TrimRight(s, ". ")
	r := []rune(s)
	if len(r) > 120 {
		s = strings.TrimRight(string(r[:120]), ". ")
	}
	if s == "" {
		s = "فيديو"
	}
	up := strings.ToUpper(s)
	for _, res := range []string{"CON", "PRN", "AUX", "NUL", "COM1", "COM2", "LPT1", "LPT2"} {
		if up == res {
			s = "_" + s
		}
	}
	return s
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := dst + ".part"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	out.Close()
	return os.Rename(tmp, dst)
}

var secretRe = regexp.MustCompile(`(?i)(token=|key=|sig=|signature=)[^&\s"']+`)

// redact hides signed parts of links before they reach the log.
func redact(s string) string { return secretRe.ReplaceAllString(s, "${1}***") }
