//go:build !windows

package main

import (
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func opener() string {
	if runtime.GOOS == "darwin" {
		return "open"
	}
	return "xdg-open"
}

func openPath(p string) error   { return exec.Command(opener(), p).Start() }
func revealPath(p string) error { return exec.Command(opener(), filepath.Dir(p)).Start() }
func openURL(u string) error    { return exec.Command(opener(), u).Start() }
func notify(title, body string) { log.Printf("[notify] %s: %s", title, body) }

// pickFolder uses zenity (Linux) or osascript (macOS) when available.
func pickFolder(start string) (string, error) {
	var out []byte
	var err error
	switch {
	case runtime.GOOS == "darwin":
		out, err = exec.Command("osascript", "-e", `POSIX path of (choose folder with prompt "اختر مجلد التنزيل")`).Output()
	default:
		if _, e := exec.LookPath("zenity"); e != nil {
			return "", errors.New("unsupported")
		}
		out, err = exec.Command("zenity", "--file-selection", "--directory", "--filename="+start+"/").Output()
	}
	if err != nil {
		return "", errors.New("cancelled")
	}
	p := strings.TrimRight(strings.TrimSpace(string(out)), "/")
	if p == "" {
		return "", errors.New("cancelled")
	}
	return p, nil
}

func canPickFolder() bool {
	if runtime.GOOS == "darwin" {
		return true
	}
	_, err := exec.LookPath("zenity")
	return err == nil
}

func setAutostart(on bool) error        { return nil }
func getAutostart() bool                { return false }
func setAutostartPath(exe string) error { return nil }
func installDir() string {
	if d := os.Getenv("YTDROP_INSTALL_DIR"); d != "" {
		return d
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".local", "share", "YTDrop")
}
func canInstall() bool                    { return os.Getenv("YTDROP_INSTALL_DIR") != "" }
func createShortcuts(target string) error { return nil }
func startDetached(exe string, args ...string) error {
	cmd := exec.Command(exe, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Start()
}
func downloadsDir() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, "Downloads")
}
