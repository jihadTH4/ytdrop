package main

// Self-update from GitHub Releases.
//
// Flow: check releases/latest -> download YTDrop.exe + checksums.txt -> verify SHA-256 ->
// rename the running exe to .old -> put the new exe in place -> start it and exit.
// The user's data lives in %AppData%\YTDrop and in their own folders, so an update never touches it.
// Downloads in progress are paused first and continue in the new version.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Set at build time: -ldflags "-X main.Version=1.2.0 -X main.UpdateRepo=owner/repo"
var (
	Version    = "1.0.0"
	UpdateRepo = "jihadTH4/ytdrop"
	httpClient = &http.Client{Timeout: 60 * time.Second}
)

const (
	exeName   = "YTDrop.exe"
	setupName = "YTDrop-Setup.exe"
)

func ghAPI() string {
	if v := os.Getenv("YTDROP_GH_API"); v != "" {
		return strings.TrimRight(v, "/")
	}
	return "https://api.github.com"
}

func currentRepo() string {
	if r := strings.TrimSpace(getConfig().Repo); r != "" {
		return r
	}
	return UpdateRepo
}

var repoRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

type ReleaseInfo struct {
	Version   string `json:"version"`
	Notes     string `json:"notes"`
	URL       string `json:"url"`
	Published string `json:"published"`
	exeURL    string
	sumURL    string
	setupURL  string
}

type UpdateState struct {
	Checking    bool         `json:"checking"`
	Installing  bool         `json:"installing"`
	Progress    int          `json:"progress"`
	Available   *ReleaseInfo `json:"available"`
	Error       string       `json:"error"`
	LastCheck   int64        `json:"lastCheck"`
	JustUpdated string       `json:"justUpdated"`
	Notes       string       `json:"notes"`
	CanSelf     bool         `json:"canSelf"`    // this build can replace itself (Windows)
	NeedsAdmin  bool         `json:"needsAdmin"` // installed for all users: Windows asks permission to update
}

var (
	updMu sync.Mutex
	upd   UpdateState
)

func getUpdateState() UpdateState {
	updMu.Lock()
	defer updMu.Unlock()
	u := upd
	u.CanSelf = runtime.GOOS == "windows" || os.Getenv("YTDROP_GH_API") != ""
	u.NeedsAdmin = needsAdmin()
	return u
}

func setUpd(f func(u *UpdateState)) {
	updMu.Lock()
	f(&upd)
	updMu.Unlock()
}

func parseVersion(v string) [3]int {
	var out [3]int
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	v = strings.SplitN(v, "-", 2)[0]
	for i, p := range strings.SplitN(v, ".", 3) {
		n, _ := strconv.Atoi(p)
		out[i] = n
	}
	return out
}

func newerVersion(a, b string) bool {
	x, y := parseVersion(a), parseVersion(b)
	for i := 0; i < 3; i++ {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

func ghGet(path string, out any) error {
	req, _ := http.NewRequest("GET", ghAPI()+path, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "YTDrop/"+Version)
	resp, err := httpClient.Do(req)
	if err != nil {
		return errors.New("لا يوجد اتصال بالإنترنت")
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return errors.New("لا توجد إصدارات منشورة بعد")
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("GitHub: HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func checkUpdate() (*ReleaseInfo, error) {
	repo := currentRepo()
	if !repoRe.MatchString(repo) {
		return nil, errors.New("مستودع التحديثات غير صالح")
	}
	setUpd(func(u *UpdateState) { u.Checking = true })
	defer setUpd(func(u *UpdateState) { u.Checking = false; u.LastCheck = time.Now().Unix() })
	var rel struct {
		TagName     string `json:"tag_name"`
		Body        string `json:"body"`
		HTMLURL     string `json:"html_url"`
		PublishedAt string `json:"published_at"`
		Assets      []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := ghGet("/repos/"+repo+"/releases/latest", &rel); err != nil {
		// the API allows 60 requests an hour per network without an account: the release pages
		// on github.com have no such limit
		if web, werr := latestFromWeb(repo); werr == nil {
			return finishCheck(web)
		}
		setUpd(func(u *UpdateState) { u.Error = err.Error() })
		return nil, err
	}
	info := &ReleaseInfo{Version: strings.TrimPrefix(rel.TagName, "v"), Notes: rel.Body, URL: rel.HTMLURL, Published: rel.PublishedAt}
	for _, a := range rel.Assets {
		switch strings.ToLower(a.Name) {
		case strings.ToLower(exeName):
			info.exeURL = a.URL
		case "checksums.txt":
			info.sumURL = a.URL
		case strings.ToLower(setupName):
			info.setupURL = a.URL
		}
	}
	return finishCheck(info)
}

// latestFromWeb: github.com/<repo>/releases/latest redirects to .../releases/tag/vX.Y.Z.
func latestFromWeb(repo string) (*ReleaseInfo, error) {
	base := "https://github.com/" + repo
	if os.Getenv("YTDROP_GH_API") != "" {
		base = ghAPI() + "/web/" + repo
	}
	c := &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, _ := http.NewRequest("GET", base+"/releases/latest", nil)
	req.Header.Set("User-Agent", "YTDrop/"+Version)
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	i := strings.LastIndex(loc, "/releases/tag/")
	if resp.StatusCode/100 != 3 || i < 0 {
		return nil, fmt.Errorf("no release redirect (HTTP %d)", resp.StatusCode)
	}
	tag := loc[i+len("/releases/tag/"):]
	if !strings.HasPrefix(tag, "v") || strings.ContainsAny(tag, "/?#") {
		return nil, errors.New("bad tag")
	}
	dl := base + "/releases/download/" + tag + "/"
	info := &ReleaseInfo{Version: strings.TrimPrefix(tag, "v"), URL: base + "/releases/tag/" + tag,
		exeURL: dl + exeName, sumURL: dl + "checksums.txt", setupURL: dl + setupName}
	if r, err := httpClient.Get("https://raw.githubusercontent.com/" + repo + "/" + tag + "/RELEASE_NOTES.md"); err == nil {
		if r.StatusCode == 200 {
			b, _ := io.ReadAll(io.LimitReader(r.Body, 64<<10))
			info.Notes = string(b)
		}
		r.Body.Close()
	}
	return info, nil
}

// latestSeen is the newest published release from the last check, even when it isn't newer than this copy.
var latestSeen atomic.Pointer[ReleaseInfo]

func finishCheck(info *ReleaseInfo) (*ReleaseInfo, error) {
	latestSeen.Store(info)
	if !newerVersion(info.Version, Version) {
		setUpd(func(u *UpdateState) { u.Available = nil; u.Error = "" })
		return nil, nil
	}
	if info.exeURL == "" || info.sumURL == "" {
		err := errors.New("الإصدار الجديد ما زال قيد التجهيز على GitHub، ستتم المحاولة لاحقاً")
		setUpd(func(u *UpdateState) { u.Error = err.Error() })
		return nil, err
	}
	setUpd(func(u *UpdateState) { u.Available = info; u.Error = "" })
	return info, nil
}

type progressWriter struct{ total, done int64 }

func (p *progressWriter) Write(b []byte) (int, error) {
	p.done += int64(len(b))
	if p.total > 0 {
		pct := int(p.done * 100 / p.total)
		setUpd(func(u *UpdateState) { u.Progress = pct })
	}
	return len(b), nil
}

func downloadTo(url, dest string, pw *progressWriter) error {
	c := &http.Client{Timeout: 20 * time.Minute}
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("User-Agent", "YTDrop/"+Version)
	resp, err := c.Do(req)
	if err != nil {
		return errors.New("انقطع الاتصال أثناء تنزيل التحديث")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("تعذر تنزيل التحديث (HTTP %d)", resp.StatusCode)
	}
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	var w io.Writer = f
	if pw != nil {
		pw.total = resp.ContentLength
		w = io.MultiWriter(f, pw)
	}
	_, err = io.Copy(w, io.LimitReader(resp.Body, 200<<20))
	f.Close()
	return err
}

func fileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), nil
}

func applyUpdate() error {
	info := getUpdateState().Available
	if info == nil {
		var err error
		if info, err = checkUpdate(); err != nil {
			return err
		}
		if info == nil {
			return errors.New("أنت تستخدم أحدث إصدار")
		}
	}
	if !getUpdateState().CanSelf {
		openURL(info.URL)
		return errors.New("نزّل الإصدار الجديد من صفحة GitHub التي فُتحت")
	}
	updMu.Lock()
	if upd.Installing {
		updMu.Unlock()
		return errors.New("التحديث يعمل الآن")
	}
	upd.Installing, upd.Progress, upd.Error = true, 0, ""
	updMu.Unlock()
	fail := func(err error) error {
		setUpd(func(u *UpdateState) { u.Installing = false; u.Error = err.Error() })
		return err
	}

	if setupInstalled() && info.setupURL != "" {
		setup, err := fetchVerified(info, info.setupURL, setupName)
		if err != nil {
			return fail(err)
		}
		log.Println("updating through the installer", Version, "->", info.Version)
		setUpd(func(u *UpdateState) { u.Progress = 100 })
		go runSetupAndExit(setup, "/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/CLOSEAPPLICATIONS", "/from="+Version)
		return nil
	}

	dir := filepath.Join(dataDir, "update")
	os.RemoveAll(dir)
	os.MkdirAll(dir, 0o755)
	newExe := filepath.Join(dir, exeName)
	sums := filepath.Join(dir, "checksums.txt")
	if err := downloadTo(info.sumURL, sums, nil); err != nil {
		return fail(err)
	}
	if err := downloadTo(info.exeURL, newExe, &progressWriter{}); err != nil {
		return fail(err)
	}
	b, _ := os.ReadFile(sums)
	want, _ := hashFor(string(b), exeName)
	got, _ := fileSHA256(newExe)
	if want == "" || got != want {
		return fail(errors.New("فشل التحقق من سلامة ملف التحديث، لم يتم التثبيت"))
	}

	exe, err := os.Executable()
	if err != nil {
		return fail(err)
	}
	exe, _ = filepath.EvalSymlinks(exe)
	old := exe + ".old"
	os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		return fail(fmt.Errorf("لا يمكن استبدال البرنامج: %v", err))
	}
	var cerr error
	for i := 0; i < 10; i++ { // antivirus software may hold the new file for a few seconds
		if cerr = copyFile(newExe, exe); cerr == nil {
			break
		}
		time.Sleep(time.Second)
	}
	if cerr != nil {
		os.Remove(exe)
		os.Rename(old, exe) // roll back
		return fail(fmt.Errorf("تعذر وضع النسخة الجديدة مكان القديمة: %v", cerr))
	}
	os.Chmod(exe, 0o755)
	os.RemoveAll(dir)
	log.Println("updated", Version, "->", info.Version)
	setUpd(func(u *UpdateState) { u.Progress = 100 })
	go restartInto(exe, "--wait-port", "--reopen", "--updated-from="+Version)
	return nil
}

// fetchVerified downloads one release file into the data folder and checks it against checksums.txt.
func fetchVerified(info *ReleaseInfo, url, name string) (string, error) {
	dir := filepath.Join(dataDir, "update")
	os.RemoveAll(dir)
	os.MkdirAll(dir, 0o755)
	dst, sums := filepath.Join(dir, name), filepath.Join(dir, "checksums.txt")
	if err := downloadTo(info.sumURL, sums, nil); err != nil {
		return "", err
	}
	if err := downloadTo(url, dst, &progressWriter{}); err != nil {
		return "", err
	}
	b, _ := os.ReadFile(sums)
	want, _ := hashFor(string(b), name)
	got, _ := fileSHA256(dst)
	if want == "" || got != want {
		os.Remove(dst)
		return "", errors.New("فشل التحقق من سلامة ملف التحديث، لم يتم التثبيت")
	}
	return dst, nil
}

// runSetupAndExit pauses downloads, starts the installer and quits so it can replace the program.
// The installer opens YTDrop again when it finishes.
func runSetupAndExit(setup string, args ...string) {
	time.Sleep(500 * time.Millisecond)
	exiting.Store(true)
	stopAllForExit()
	if httpSrv != nil {
		httpSrv.Close()
	}
	if err := startDetached(setup, args...); err != nil {
		log.Println("installer:", err)
		setUpd(func(u *UpdateState) {
			u.Installing = false
			u.Error = "تعذر تشغيل برنامج التثبيت"
		})
		exiting.Store(false)
		return
	}
	os.Exit(0)
}

// setupInstalled: YTDrop-Setup.exe put the program here (its uninstaller sits beside it).
func setupInstalled() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	return fileExists(filepath.Join(filepath.Dir(exe), "unins000.exe"))
}

var (
	adminOnce sync.Once
	adminNeed bool
)

// needsAdmin: the program folder is not writable for this user (installed in Program Files for everyone).
func needsAdmin() bool {
	adminOnce.Do(func() {
		exe, err := os.Executable()
		if err != nil {
			return
		}
		f, err := os.CreateTemp(filepath.Dir(exe), ".write-test-*")
		if err != nil {
			adminNeed = true
			return
		}
		f.Close()
		os.Remove(f.Name())
	})
	return adminNeed
}

// stopAllForExit pauses running downloads (yt-dlp keeps the .part, the next start continues it).
func stopAllForExit() {
	jobsMu.Lock()
	for id, c := range running {
		stopWhy[id] = "exit"
		c()
	}
	jobsMu.Unlock()
	for i := 0; i < 40 && activeCount() > 0; i++ {
		time.Sleep(250 * time.Millisecond)
	}
	saveJobsNow()
}

// restartInto stops this process cleanly and starts exe in its place.
func restartInto(exe string, args ...string) {
	time.Sleep(500 * time.Millisecond) // let the HTTP response reach the browser
	exiting.Store(true)
	stopAllForExit()
	if httpSrv != nil {
		httpSrv.Close()
	}
	var err error
	for i := 0; i < 5; i++ {
		if err = startDetached(exe, args...); err == nil {
			os.Exit(0)
		}
		log.Println("restart failed:", err)
		time.Sleep(2 * time.Second)
	}
	if old := exe + ".old"; fileExists(old) { // put the previous program back
		os.Remove(exe)
		if os.Rename(old, exe) == nil {
			startDetached(exe, "--wait-port")
		}
	}
	os.Exit(1)
}

// afterUpdate runs at startup: cleans the old exe and remembers what's new.
func afterUpdate(from string) {
	if exe, err := os.Executable(); err == nil {
		go func() {
			for i := 0; i < 20; i++ {
				if err := os.Remove(exe + ".old"); err == nil || os.IsNotExist(err) {
					return
				}
				time.Sleep(time.Second)
			}
		}()
	}
	if from == "" || from == Version {
		return
	}
	setUpd(func(u *UpdateState) { u.JustUpdated = from })
	go func() {
		var rel struct {
			Body string `json:"body"`
		}
		if ghGet("/repos/"+currentRepo()+"/releases/tags/v"+Version, &rel) == nil {
			setUpd(func(u *UpdateState) { u.Notes = rel.Body })
		}
	}()
}

// installSelf copies the program to a fixed folder and adds Start-menu and desktop shortcuts.
func installSelf() error {
	if runtime.GOOS == "windows" {
		checkUpdate()
		// the real installer registers YTDrop in Windows "Installed apps" with an uninstaller
		if info := latestSeen.Load(); info != nil && info.setupURL != "" && info.sumURL != "" {
			if setup, err := fetchVerified(info, info.setupURL, setupName); err == nil {
				go runSetupAndExit(setup, "/SILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/CLOSEAPPLICATIONS", "/from="+Version)
				return nil
			}
		}
	}
	return copySelf()
}

// copySelf is the offline fallback: copy the program to a fixed folder and add shortcuts.
func copySelf() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dst := filepath.Join(installDir(), exeName)
	if filepath.Clean(exe) == filepath.Clean(dst) {
		return createShortcuts(dst)
	}
	if err := os.MkdirAll(installDir(), 0o755); err != nil {
		return err
	}
	if fileExists(dst) {
		os.Remove(dst + ".old")
		os.Rename(dst, dst+".old")
	}
	if err := copyFile(exe, dst); err != nil {
		return err
	}
	os.Chmod(dst, 0o755)
	if err := createShortcuts(dst); err != nil {
		log.Println("shortcuts:", err)
	}
	go restartInto(dst, "--wait-port", "--reopen")
	return nil
}

func isInstalled() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	return setupInstalled() || strings.EqualFold(filepath.Clean(filepath.Dir(exe)), filepath.Clean(installDir()))
}

// updateLoop checks shortly after start and then every hour; installs when nothing is downloading.
func updateLoop() {
	time.Sleep(15 * time.Second)
	for {
		info, err := checkUpdate()
		if err == nil && info != nil {
			c := getConfig()
			if st := getUpdateState(); c.AutoUpdate && st.CanSelf && !st.NeedsAdmin {
				for activeCount() > 0 { // never in the middle of a download
					time.Sleep(30 * time.Second)
				}
				if err := applyUpdate(); err != nil {
					log.Println("auto update:", err)
				}
			} else if c.Toasts {
				notify("تحديث جديد متاح", "الإصدار "+info.Version+" من YTDrop جاهز")
			}
		}
		time.Sleep(time.Hour)
	}
}
