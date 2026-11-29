package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

// YTDrop downloads with yt-dlp, the open-source downloader that keeps up with YouTube's changes.
// The tools it needs are fetched by the program itself the first time (from their official GitHub
// releases, each checked against the published SHA-256), kept in <data>/tools, and yt-dlp is
// refreshed once a day:
//   - yt-dlp   the downloader
//   - deno     JavaScript runtime YouTube now needs (yt-dlp solves its challenges with it)
//   - ffmpeg   joins the separate HD video and audio streams, converts and embeds subtitles
// On Linux/macOS a copy found in PATH is used first.

type ytTool struct {
	Name   string // folder under tools/
	Exe    string // file to look for inside the folder
	File   string // download path (under toolsBase)
	Sums   string // checksum list path
	Asset  string // name of the file in the checksum list
	Raw    bool   // a single program, not a zip
	Every  time.Duration
	Title  string
	Approx int64 // shown before the size is known
}

var (
	toolsBase = "https://github.com"
	toolYTDLP = map[string]ytTool{
		"windows": {Name: "yt-dlp", Exe: "yt-dlp.exe", File: "/yt-dlp/yt-dlp/releases/latest/download/yt-dlp_win.zip",
			Sums: "/yt-dlp/yt-dlp/releases/latest/download/SHA2-256SUMS", Asset: "yt-dlp_win.zip", Every: 24 * time.Hour,
			Title: "أداة التنزيل yt-dlp", Approx: 25 << 20},
		"linux": {Name: "yt-dlp", Exe: "yt-dlp", File: "/yt-dlp/yt-dlp/releases/latest/download/yt-dlp_linux", Raw: true,
			Sums: "/yt-dlp/yt-dlp/releases/latest/download/SHA2-256SUMS", Asset: "yt-dlp_linux", Every: 24 * time.Hour,
			Title: "أداة التنزيل yt-dlp", Approx: 35 << 20},
		"darwin": {Name: "yt-dlp", Exe: "yt-dlp", File: "/yt-dlp/yt-dlp/releases/latest/download/yt-dlp_macos", Raw: true,
			Sums: "/yt-dlp/yt-dlp/releases/latest/download/SHA2-256SUMS", Asset: "yt-dlp_macos", Every: 24 * time.Hour,
			Title: "أداة التنزيل yt-dlp", Approx: 35 << 20},
	}[runtime.GOOS]
	toolDeno = ytTool{Name: "deno", Exe: "deno.exe", File: "/denoland/deno/releases/latest/download/deno-x86_64-pc-windows-msvc.zip",
		Sums: "/denoland/deno/releases/latest/download/deno-x86_64-pc-windows-msvc.zip.sha256sum", Asset: "deno-x86_64-pc-windows-msvc.zip",
		Every: 30 * 24 * time.Hour, Title: "مكوّن يوتيوب (Deno)", Approx: 45 << 20}
	toolFFmpeg = ytTool{Name: "ffmpeg", Exe: "ffmpeg.exe", File: "/yt-dlp/FFmpeg-Builds/releases/download/latest/ffmpeg-master-latest-win64-gpl-shared.zip",
		Sums: "/yt-dlp/FFmpeg-Builds/releases/download/latest/checksums.sha256", Asset: "ffmpeg-master-latest-win64-gpl-shared.zip",
		Every: 0, Title: "أداة دمج الصوت والصورة (FFmpeg)", Approx: 90 << 20}

	toolsMu sync.Mutex // one preparation at a time

	tMu       sync.Mutex
	toolsBusy string // title of the tool being prepared (for the page)
	toolsDone int64
	toolsTot  int64
	toolsErr  string
)

func init() {
	if b := os.Getenv("YTDROP_TOOLS_BASE"); b != "" { // tests: a local copy of the release files
		toolsBase = strings.TrimRight(b, "/")
	}
}

func toolsDir() string { return filepath.Join(dataDir, "tools") }

type toolState struct {
	Hash    string `json:"hash"`
	Checked int64  `json:"checked"`
}

func loadToolStates() map[string]toolState {
	m := map[string]toolState{}
	if b, err := os.ReadFile(filepath.Join(toolsDir(), "tools.json")); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

func saveToolStates(m map[string]toolState) {
	b, _ := json.MarshalIndent(m, "", "  ")
	_ = os.WriteFile(filepath.Join(toolsDir(), "tools.json"), b, 0o644)
}

// findExe looks for the program inside a tool folder (zips keep it in a sub-folder).
func findExe(dir, exe string) string {
	found := ""
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || found != "" {
			return nil
		}
		if !d.IsDir() && strings.EqualFold(d.Name(), exe) {
			found = p
		}
		return nil
	})
	return found
}

func toolReady(t ytTool) string {
	if t.Name == "" {
		return ""
	}
	return findExe(filepath.Join(toolsDir(), t.Name), t.Exe)
}

var hexRe = regexp.MustCompile(`(?i)\b[0-9a-f]{64}\b`)

func expectedHash(ctx context.Context, t ytTool) (string, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", toolsBase+t.Sums, nil)
	resp, err := (&http.Client{Timeout: 40 * time.Second}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return hashFor(string(b), t.Asset)
}

// hashFor reads a checksum file in any of the usual layouts: "<hash>  <file>" lists (with or
// without "*" or a folder), or a file holding the hash of this one asset only.
func hashFor(text, asset string) (string, error) {
	base := func(s string) string {
		s = strings.Trim(s, "*\"'")
		if i := strings.LastIndexAny(s, "/\\"); i >= 0 {
			s = s[i+1:]
		}
		return s
	}
	for _, l := range strings.Split(text, "\n") {
		h := hexRe.FindString(l)
		if h == "" {
			continue
		}
		for _, f := range strings.Fields(l) {
			if base(f) == asset {
				return strings.ToLower(h), nil
			}
		}
	}
	all := map[string]bool{}
	for _, h := range hexRe.FindAllString(text, -1) {
		all[strings.ToLower(h)] = true
	}
	if len(all) == 1 {
		for h := range all {
			return h, nil
		}
	}
	return "", errors.New("لم يُعثر على بصمة الملف")
}

// ensureTool installs or refreshes one tool and returns the program's path.
func ensureTool(ctx context.Context, t ytTool, force bool) (string, error) {
	exe := toolReady(t)
	states := loadToolStates()
	s := states[t.Name]
	if exe != "" && !force && (t.Every == 0 || time.Since(time.Unix(s.Checked, 0)) < t.Every) {
		return exe, nil
	}
	want, err := expectedHash(ctx, t)
	if err != nil {
		if exe != "" {
			return exe, nil // offline: keep using the copy we have
		}
		return "", fmt.Errorf("تعذر تجهيز %s: %v", t.Title, err)
	}
	if exe != "" && want == s.Hash {
		s.Checked = time.Now().Unix()
		states[t.Name] = s
		saveToolStates(states)
		return exe, nil
	}
	setTools(t.Title, 0, t.Approx, "-")
	if err := installTool(ctx, t, want); err != nil {
		if exe != "" {
			log.Println("tools: update failed, keeping the old copy:", t.Name, err)
			return exe, nil
		}
		return "", fmt.Errorf("تعذر تجهيز %s: %v", t.Title, err)
	}
	states = loadToolStates()
	states[t.Name] = toolState{Hash: want, Checked: time.Now().Unix()}
	saveToolStates(states)
	if exe = toolReady(t); exe == "" {
		return "", fmt.Errorf("تعذر تجهيز %s", t.Title)
	}
	log.Println("tools: ready", t.Name)
	return exe, nil
}

func installTool(ctx context.Context, t ytTool, want string) error {
	dir := toolsDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(dir, t.Name+".download")
	defer os.Remove(tmp)
	req, _ := http.NewRequestWithContext(ctx, "GET", toolsBase+t.File, nil)
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	h := sha256.New()
	total := resp.ContentLength
	if total <= 0 {
		total = t.Approx
	}
	var done int64
	buf := make([]byte, 256<<10)
	stall := time.AfterFunc(90*time.Second, func() { resp.Body.Close() })
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			stall.Reset(90 * time.Second)
			f.Write(buf[:n])
			h.Write(buf[:n])
			done += int64(n)
			setTools(t.Title, done, total, "-")
		}
		if rerr != nil {
			if rerr != io.EOF {
				stall.Stop()
				f.Close()
				return errors.New("انقطع الاتصال أثناء التنزيل")
			}
			break
		}
	}
	stall.Stop()
	f.Close()
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return errors.New("الملف المنزّل لا يطابق البصمة المنشورة، لم يُستخدم")
	}
	newDir := filepath.Join(dir, t.Name+".new")
	os.RemoveAll(newDir)
	if t.Raw {
		os.MkdirAll(newDir, 0o755)
		if err := copyFile(tmp, filepath.Join(newDir, t.Exe)); err != nil {
			os.RemoveAll(newDir)
			return err
		}
		os.Chmod(filepath.Join(newDir, t.Exe), 0o755)
	} else if err := unzipTo(tmp, newDir); err != nil {
		os.RemoveAll(newDir)
		return err
	}
	cur, old := filepath.Join(dir, t.Name), filepath.Join(dir, t.Name+".old")
	os.RemoveAll(old)
	if _, err := os.Stat(cur); err == nil {
		if err := retryRename(cur, old); err != nil {
			os.RemoveAll(newDir)
			return err // in use right now: try again next time
		}
	}
	if err := retryRename(newDir, cur); err != nil {
		os.Rename(old, cur)
		return err
	}
	os.RemoveAll(old)
	return nil
}

// retryRename: antivirus programs briefly lock files that were just written.
func retryRename(a, b string) (err error) {
	for i := 0; i < 10; i++ {
		if err = os.Rename(a, b); err == nil {
			return nil
		}
		time.Sleep(time.Duration(300*(i+1)) * time.Millisecond)
	}
	return err
}

// unzipTo extracts a zip, refusing paths that would leave the target folder.
func unzipTo(zipPath, dst string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, zf := range zr.File {
		p := filepath.Join(dst, filepath.FromSlash(zf.Name))
		if rel, err := filepath.Rel(dst, p); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return errors.New("ملف مضغوط غير صالح")
		}
		if zf.FileInfo().IsDir() {
			os.MkdirAll(p, 0o755)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			rc.Close()
			return err
		}
		_, err = io.Copy(out, rc)
		rc.Close()
		out.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// Tools is what one run of yt-dlp needs.
type Tools struct {
	YTDLP, Deno, FFmpeg string
}

// prepareTools gets yt-dlp (required), deno (YouTube) and ffmpeg (HD, audio conversion, subtitles).
func prepareTools(ctx context.Context, youtube bool) (Tools, error) {
	toolsMu.Lock()
	defer toolsMu.Unlock()
	defer setTools("", 0, 0, "-")
	var t Tools
	if p := os.Getenv("YTDROP_YTDLP"); p != "" { // tests and developers: a yt-dlp already installed
		t.YTDLP, t.FFmpeg = p, os.Getenv("YTDROP_FFMPEG")
		return t, nil
	}
	var err error
	if runtime.GOOS != "windows" {
		if p, e := exec.LookPath("yt-dlp"); e == nil {
			t.YTDLP = p
		}
		t.FFmpeg, _ = exec.LookPath("ffmpeg")
		t.Deno, _ = exec.LookPath("deno")
	}
	if t.YTDLP == "" {
		if toolYTDLP.Name == "" {
			return t, errors.New("هذا النظام غير مدعوم: ثبّت yt-dlp يدوياً")
		}
		if t.YTDLP, err = ensureTool(ctx, toolYTDLP, false); err != nil {
			setTools("-", 0, 0, err.Error())
			return t, err
		}
	}
	if runtime.GOOS == "windows" {
		if youtube {
			if t.Deno, err = ensureTool(ctx, toolDeno, false); err != nil {
				log.Println("tools:", err) // older formats may still work without it
			}
		}
		if t.FFmpeg, err = ensureTool(ctx, toolFFmpeg, false); err != nil {
			log.Println("tools:", err) // single-file qualities still work
		}
	}
	setTools("-", 0, 0, "")
	return t, nil
}

// refreshYTDLP checks for a newer yt-dlp now (the «تحديث أداة التنزيل» button).
func refreshYTDLP() error {
	if os.Getenv("YTDROP_YTDLP") != "" || toolYTDLP.Name == "" {
		return nil
	}
	toolsMu.Lock()
	defer toolsMu.Unlock()
	defer setTools("", 0, 0, "-")
	_, err := ensureTool(context.Background(), toolYTDLP, true)
	return err
}

func setTools(busy string, done, total int64, err string) {
	tMu.Lock()
	defer tMu.Unlock()
	if busy != "-" {
		toolsBusy, toolsDone, toolsTot = busy, done, total
	}
	if err != "-" {
		toolsErr = err
	}
}

func toolsInfo() map[string]any {
	tMu.Lock()
	defer tMu.Unlock()
	st := loadToolStates()
	return map[string]any{"busy": toolsBusy, "done": toolsDone, "total": toolsTot, "error": toolsErr,
		"ytdlp": toolReady(toolYTDLP) != "" || os.Getenv("YTDROP_YTDLP") != "", "ffmpeg": toolReady(toolFFmpeg) != "",
		"deno": toolReady(toolDeno) != "", "checked": st["yt-dlp"].Checked}
}

// ytdlpCmd builds a hidden yt-dlp process with UTF-8 output.
func ytdlpCmd(ctx context.Context, t Tools, args ...string) *exec.Cmd {
	cmd := hidden(exec.CommandContext(ctx, t.YTDLP, args...))
	cmd.Cancel = func() error { return killTree(cmd) }
	cmd.WaitDelay = 8 * time.Second
	cmd.Env = append(os.Environ(), "PYTHONIOENCODING=utf-8", "PYTHONUTF8=1")
	return cmd
}

// commonArgs: options every yt-dlp run gets.
func commonArgs(t Tools, c Config) []string {
	a := []string{"--ignore-config", "--encoding", "utf-8", "--no-warnings", "--cache-dir", filepath.Join(toolsDir(), "cache")}
	if t.Deno != "" {
		a = append(a, "--js-runtimes", "deno:"+t.Deno)
	}
	if t.FFmpeg != "" {
		a = append(a, "--ffmpeg-location", filepath.Dir(t.FFmpeg))
	}
	switch c.Cookies {
	case "firefox", "chrome", "edge", "brave":
		a = append(a, "--cookies-from-browser", c.Cookies)
	}
	return a
}

// ytMessage turns yt-dlp's English errors into short Arabic explanations.
func ytMessage(lines []string) string {
	msg := ""
	for _, l := range lines {
		if strings.HasPrefix(l, "ERROR:") {
			msg = strings.TrimSpace(strings.TrimPrefix(l, "ERROR:"))
		}
	}
	low := strings.ToLower(msg)
	switch {
	case msg == "":
		if len(lines) > 0 {
			msg = lines[len(lines)-1]
		}
	case strings.Contains(low, "is not a valid url") || strings.Contains(low, "unsupported url"):
		return "الرابط غير مدعوم، تأكد أنه رابط فيديو أو قائمة تشغيل"
	case strings.Contains(low, "private video"):
		return "الفيديو خاص، لا يمكن تنزيله"
	case strings.Contains(low, "confirm your age") || strings.Contains(low, "age-restricted") || strings.Contains(low, "sign in to confirm"):
		return "الفيديو يحتاج تسجيل دخول في يوتيوب: اختر متصفحك من الإعدادات ← «حساب يوتيوب»"
	case strings.Contains(low, "members-only") || strings.Contains(low, "join this channel"):
		return "الفيديو للأعضاء المشتركين في القناة فقط"
	case strings.Contains(low, "not a bot"):
		return "طلب يوتيوب التحقق مؤقتاً، أعد المحاولة بعد قليل أو فعّل «حساب يوتيوب» في الإعدادات"
	case strings.Contains(low, "video unavailable") || strings.Contains(low, "has been removed") || strings.Contains(low, "does not exist"):
		return "الفيديو لم يعد متاحاً على الموقع"
	case strings.Contains(low, "not available in your country"):
		return "الفيديو غير متاح في بلدك"
	case strings.Contains(low, "live event") || strings.Contains(low, "premieres in"):
		return "البث لم يبدأ بعد"
	case strings.Contains(low, "http error 403") || strings.Contains(low, "nsig") || strings.Contains(low, "signature"):
		return "رفض يوتيوب التنزيل مؤقتاً، أعد المحاولة بعد قليل (تُحدَّث أداة التنزيل تلقائياً)"
	case strings.Contains(low, "requested format is not available"):
		return "الجودة المطلوبة غير متوفرة لهذا الفيديو، اختر جودة أخرى"
	case strings.Contains(low, "unable to download") || strings.Contains(low, "timed out") || strings.Contains(low, "connection") || strings.Contains(low, "getaddrinfo"):
		return "انقطع الاتصال، أعد المحاولة وسيُستكمل التنزيل من حيث توقف"
	case strings.Contains(low, "no space left"):
		return "لا توجد مساحة كافية على القرص"
	case strings.Contains(low, "permission denied") || strings.Contains(low, "access is denied"):
		return "لا يمكن الكتابة في مجلد التنزيل، اختر مجلداً آخر"
	case strings.Contains(low, "could not copy") && strings.Contains(low, "cookie"):
		return "تعذرت قراءة تسجيل الدخول من المتصفح: أغلق المتصفح ثم أعد المحاولة، أو اختر Firefox"
	}
	if len([]rune(msg)) > 180 {
		msg = string([]rune(msg)[:180]) + "…"
	}
	return "تعذر التنزيل: " + redact(msg)
}
