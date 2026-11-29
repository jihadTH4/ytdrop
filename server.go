package main

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

//go:embed web/*
var webFS embed.FS

var (
	apiToken = func() string {
		b := make([]byte, 16)
		rand.Read(b)
		return hex.EncodeToString(b)
	}()
	httpSrv *http.Server
	exiting atomic.Bool
)

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func readBody(r *http.Request, v any) error {
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4<<20)).Decode(v)
}

func stateJSON() map[string]any {
	c := getConfig()
	return map[string]any{
		"version":    Version,
		"config":     c,
		"tools":      toolsInfo(),
		"update":     getUpdateState(),
		"installed":  isInstalled(),
		"canInstall": canInstall(),
		"canPick":    canPickFolder(),
		"autostart":  getAutostart(),
		"os":         runtime.GOOS,
		"defaultDir": defaultDownloadDir(),
		"repo":       currentRepo(),
		"dataDir":    dataDir,
		"active":     activeCount(),
	}
}

func newServer() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" {
			name = "index.html"
		}
		b, err := webFS.ReadFile("web/" + name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		switch filepath.Ext(name) {
		case ".html":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			b = []byte(strings.Replace(string(b), "__API_TOKEN__", apiToken, 1))
		case ".js":
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		case ".css":
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
		case ".svg":
			w.Header().Set("Content-Type", "image/svg+xml")
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Write(b)
	})

	mux.HandleFunc("/api/ping", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]string{"app": "ytdrop", "version": Version})
	})

	mux.HandleFunc("/api/state", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, stateJSON())
	})

	mux.HandleFunc("/api/jobs", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"jobs": listJobs(), "tools": toolsInfo(), "update": getUpdateState()})
	})

	mux.HandleFunc("/api/probe", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			URL      string `json:"url"`
			Playlist bool   `json:"playlist"`
		}
		if readBody(r, &req) != nil {
			writeErr(w, 400, "طلب غير صالح")
			return
		}
		res, err := probe(req.URL, req.Playlist)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, res)
	})

	mux.HandleFunc("/api/add", func(w http.ResponseWriter, r *http.Request) {
		var req AddRequest
		if readBody(r, &req) != nil {
			writeErr(w, 400, "طلب غير صالح")
			return
		}
		n, err := addJobs(req)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, map[string]int{"added": n})
	})

	mux.HandleFunc("/api/job", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID string `json:"id"`
			Op string `json:"op"`
		}
		if readBody(r, &req) != nil {
			writeErr(w, 400, "طلب غير صالح")
			return
		}
		switch req.Op {
		case "open", "reveal", "folder":
			file, dir := jobFile(req.ID)
			var err error
			switch {
			case req.Op == "open" && file != "" && fileExists(file):
				err = openPath(file)
			case req.Op == "reveal" && file != "" && fileExists(file):
				err = revealPath(file)
			case dir != "" && fileExists(dir):
				err = openPath(dir)
			default:
				writeErr(w, 404, "الملف لم يعد موجوداً في مكانه")
				return
			}
			if err != nil {
				writeErr(w, 500, "تعذر الفتح")
				return
			}
		default:
			if err := jobAction(req.ID, req.Op); err != nil {
				writeErr(w, 400, err.Error())
				return
			}
		}
		writeJSON(w, map[string]bool{"ok": true})
	})

	mux.HandleFunc("/api/jobs/bulk", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Op string `json:"op"`
		}
		readBody(r, &req)
		bulkAction(req.Op)
		writeJSON(w, map[string]bool{"ok": true})
	})

	mux.HandleFunc("/api/settings", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]json.RawMessage
		if readBody(r, &in) != nil {
			writeErr(w, 400, "طلب غير صالح")
			return
		}
		var errMsg string
		err := updateConfig(func(c *Config) {
			str := func(k string) (string, bool) {
				v, ok := in[k]
				if !ok {
					return "", false
				}
				var s string
				json.Unmarshal(v, &s)
				return strings.TrimSpace(s), true
			}
			boolv := func(k string, dst *bool) {
				if v, ok := in[k]; ok {
					json.Unmarshal(v, dst)
				}
			}
			if s, ok := str("downloadDir"); ok {
				if s == "" || !filepath.IsAbs(s) {
					errMsg = "اكتب مساراً كاملاً للمجلد"
				} else if err := os.MkdirAll(s, 0o755); err != nil {
					errMsg = "تعذر إنشاء المجلد"
				} else {
					c.DownloadDir = filepath.Clean(s)
				}
			}
			if s, ok := str("quality"); ok && validQuality(s) {
				c.Quality = s
			}
			if s, ok := str("container"); ok && (s == "mp4" || s == "mkv") {
				c.Container = s
			}
			if s, ok := str("audioFormat"); ok && (s == "mp3" || s == "m4a") {
				c.AudioFormat = s
			}
			if s, ok := str("subMode"); ok && (s == "file" || s == "embed") {
				c.SubMode = s
			}
			if s, ok := str("rateLimit"); ok && (s == "" || s == "1M" || s == "2M" || s == "5M" || s == "10M" || s == "500K") {
				c.RateLimit = s
			}
			if s, ok := str("cookies"); ok && (s == "" || s == "firefox" || s == "chrome" || s == "edge" || s == "brave") {
				c.Cookies = s
			}
			if s, ok := str("theme"); ok && (s == "auto" || s == "light" || s == "dark") {
				c.Theme = s
			}
			if v, ok := in["subLangs"]; ok {
				var l []string
				json.Unmarshal(v, &l)
				var clean []string
				for _, x := range l {
					if x = strings.TrimSpace(x); x != "" && len(x) < 20 && !strings.ContainsAny(x, ", /\\") && len(clean) < 8 {
						clean = append(clean, x)
					}
				}
				c.SubLangs = clean
			}
			if v, ok := in["parallel"]; ok {
				var n int
				json.Unmarshal(v, &n)
				if n >= 1 && n <= 3 {
					c.Parallel = n
				}
			}
			boolv("subAuto", &c.SubAuto)
			boolv("embedThumb", &c.EmbedThumb)
			boolv("embedMeta", &c.EmbedMeta)
			boolv("listFolder", &c.ListFolder)
			boolv("toasts", &c.Toasts)
			boolv("autoUpdate", &c.AutoUpdate)
			boolv("hideInstall", &c.HideInstall)
		})
		if v, ok := in["autostart"]; ok {
			var on bool
			json.Unmarshal(v, &on)
			setAutostart(on)
		}
		if errMsg != "" {
			writeErr(w, 400, errMsg)
			return
		}
		if err != nil {
			writeErr(w, 500, "تعذر حفظ الإعدادات")
			return
		}
		wake()
		writeJSON(w, stateJSON())
	})

	mux.HandleFunc("/api/pickfolder", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Start string `json:"start"`
		}
		readBody(r, &req)
		p, err := pickFolder(req.Start)
		if err != nil {
			writeJSON(w, map[string]string{"path": ""})
			return
		}
		writeJSON(w, map[string]string{"path": p})
	})

	// opens a folder the user chose for downloads (the default or a recent one)
	mux.HandleFunc("/api/openfolder", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Path string `json:"path"`
		}
		readBody(r, &req)
		c := getConfig()
		p := filepath.Clean(req.Path)
		ok := strings.EqualFold(p, filepath.Clean(c.DownloadDir))
		for _, d := range c.RecentDirs {
			ok = ok || strings.EqualFold(p, filepath.Clean(d))
		}
		if !ok || !fileExists(p) {
			writeErr(w, 404, "المجلد غير موجود")
			return
		}
		openPath(p)
		writeJSON(w, map[string]bool{"ok": true})
	})

	mux.HandleFunc("/api/tools/update", func(w http.ResponseWriter, r *http.Request) {
		if err := refreshYTDLP(); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		writeJSON(w, toolsInfo())
	})

	mux.HandleFunc("/api/update/check", func(w http.ResponseWriter, r *http.Request) {
		if _, err := checkUpdate(); err != nil {
			writeErr(w, 502, err.Error())
			return
		}
		writeJSON(w, getUpdateState())
	})

	mux.HandleFunc("/api/update/apply", func(w http.ResponseWriter, r *http.Request) {
		if err := applyUpdate(); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		writeJSON(w, getUpdateState())
	})

	mux.HandleFunc("/api/update/seen", func(w http.ResponseWriter, r *http.Request) {
		setUpd(func(u *UpdateState) { u.JustUpdated, u.Notes = "", "" })
		writeJSON(w, map[string]bool{"ok": true})
	})

	mux.HandleFunc("/api/install", func(w http.ResponseWriter, r *http.Request) {
		if !canInstall() {
			writeErr(w, 400, "غير متاح على هذا النظام")
			return
		}
		if err := installSelf(); err != nil {
			writeErr(w, 500, "تعذر التثبيت: "+err.Error())
			return
		}
		writeJSON(w, map[string]bool{"ok": true})
	})

	mux.HandleFunc("/api/openurl", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			URL string `json:"url"`
		}
		readBody(r, &req)
		if strings.HasPrefix(req.URL, "https://") {
			openURL(req.URL)
		}
		writeJSON(w, map[string]bool{"ok": true})
	})

	mux.HandleFunc("/api/quit", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]bool{"ok": true})
		go func() {
			time.Sleep(300 * time.Millisecond)
			exiting.Store(true)
			stopAllForExit()
			os.Exit(0)
		}()
	})

	// security: only this computer, only pages we served (Host check against DNS rebinding,
	// a per-start token on every API call against other websites)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.Host)
		if host == "" {
			host = r.Host
		}
		if host != "127.0.0.1" && host != "localhost" {
			http.Error(w, "forbidden", 403)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/api/ping" {
			if r.Method != "POST" && r.Method != "GET" {
				writeErr(w, 405, "method")
				return
			}
			if r.Header.Get("X-YTDrop-Token") != apiToken {
				writeErr(w, 403, "انتهت الجلسة، أعد تحميل الصفحة")
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

func listen(port int) (net.Listener, error) {
	return net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
}
