package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	appPort  = 47831
	appTitle = "YTDrop - منزّل يوتيوب"
)

func main() {
	background := flag.Bool("background", false, "run without opening the window")
	reopen := flag.Bool("reopen", false, "open the window after an update or install")
	port := flag.Int("port", appPort, "local port")
	waitPort := flag.Bool("wait-port", false, "wait for the previous copy to release the port")
	updatedFrom := flag.String("updated-from", "", "previous version, set by the updater")
	showVersion := flag.Bool("version", false, "print the version and exit")
	quit := flag.Bool("quit", false, "close the running copy (used by the uninstaller)")
	flag.Parse()
	if *showVersion {
		fmt.Println(Version)
		return
	}
	if *quit {
		base := "http://127.0.0.1:" + strconv.Itoa(*port) + "/"
		if _, ok := pingRunning(base); ok {
			stopRunning(base)
		}
		return
	}
	if err := initDataDir(); err != nil {
		fmt.Println("cannot create data folder:", err)
		os.Exit(1)
	}
	if lf, err := os.OpenFile(filepath.Join(dataDir, "ytdrop.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
		if fi, _ := lf.Stat(); fi != nil && fi.Size() > 5<<20 {
			lf.Truncate(0)
		}
		log.SetOutput(io.MultiWriter(os.Stderr, lf))
	}
	url := "http://127.0.0.1:" + strconv.Itoa(*port) + "/"

	ln, err := listen(*port)
	for i := 0; err != nil && *waitPort && i < 100; i++ {
		time.Sleep(200 * time.Millisecond)
		ln, err = listen(*port)
	}
	if err != nil {
		// another copy is running: if it is older, take its place; otherwise show its window
		running, ok := pingRunning(url)
		if !ok {
			log.Fatal("cannot listen: ", err)
		}
		if !newerVersion(Version, running) {
			if !*background {
				openURL(url)
			}
			return
		}
		log.Println("taking over from running version", running)
		if err := stopRunning(url); err != nil {
			log.Println("handoff:", err)
			openURL(url)
			return
		}
		for i := 0; i < 100 && err != nil; i++ {
			time.Sleep(200 * time.Millisecond)
			ln, err = listen(*port)
		}
		if err != nil {
			log.Fatal("cannot listen: ", err)
		}
		if *updatedFrom == "" {
			*updatedFrom = running
		}
	}

	vf := filepath.Join(dataDir, "last-version")
	if b, err := os.ReadFile(vf); err == nil {
		if prev := strings.TrimSpace(string(b)); *updatedFrom == "" && prev != "" && newerVersion(Version, prev) {
			*updatedFrom = prev
		}
	}
	os.WriteFile(vf, []byte(Version), 0o644)

	loadConfig()
	loadJobs()
	go func() { defaultDownloadDir(); getAutostart() }() // warm the slow system lookups before the page asks
	afterUpdate(*updatedFrom)
	go saverLoop()
	go scheduler()
	go updateLoop()
	go func() {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
		<-ch
		exiting.Store(true)
		stopAllForExit()
		os.Exit(0)
	}()

	log.Println("YTDrop", Version, "running at", url)
	if !*background || *reopen {
		go func() {
			time.Sleep(400 * time.Millisecond)
			openURL(url)
		}()
	}
	httpSrv = &http.Server{Handler: newServer(), ReadHeaderTimeout: 10 * time.Second}
	if err := httpSrv.Serve(ln); err != http.ErrServerClosed {
		log.Fatal(err)
	}
	select {} // restarting: wait for os.Exit
}

// ---------- another copy already running ----------

var tokenRe = regexp.MustCompile(`API_TOKEN = "([0-9a-f]+)"`)

func pingRunning(base string) (string, bool) {
	c := &http.Client{Timeout: 2 * time.Second}
	resp, err := c.Get(base + "api/ping")
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	var p struct {
		App     string `json:"app"`
		Version string `json:"version"`
	}
	if json.NewDecoder(resp.Body).Decode(&p) != nil || p.App != "ytdrop" {
		return "", false
	}
	return p.Version, true
}

// stopRunning asks the running copy to quit, using the token it gives its own page.
func stopRunning(base string) error {
	c := &http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get(base)
	if err != nil {
		return err
	}
	page, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	m := tokenRe.FindSubmatch(page)
	if m == nil {
		return errors.New("no session token")
	}
	req, _ := http.NewRequest("POST", base+"api/quit", strings.NewReader("{}"))
	req.Header.Set("X-YTDrop-Token", string(m[1]))
	resp, err = c.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	for i := 0; i < 50; i++ {
		time.Sleep(200 * time.Millisecond)
		if _, alive := pingRunning(base); !alive {
			return nil
		}
	}
	return errors.New("the old copy did not stop")
}
