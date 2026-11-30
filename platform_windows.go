//go:build windows

package main

import (
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unicode/utf16"
)

const createNoWindow = 0x08000000

func hidden(cmd *exec.Cmd) *exec.Cmd {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	return cmd
}

// killTree stops a helper program and everything it started (yt-dlp runs ffmpeg and deno).
func killTree(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	hidden(exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))).Run()
	return cmd.Process.Kill()
}

func openPath(p string) error {
	return exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", p).Start()
}

func revealPath(p string) error {
	cmd := exec.Command("explorer.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + p + `"`}
	return cmd.Start()
}

func openURL(u string) error {
	return exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", u).Start()
}

func psEncode(script string) string {
	u := utf16.Encode([]rune(script))
	b := make([]byte, len(u)*2)
	for i, v := range u {
		b[2*i] = byte(v)
		b[2*i+1] = byte(v >> 8)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func runPS(script string) ([]byte, error) {
	cmd := hidden(exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-STA", "-ExecutionPolicy", "Bypass",
		"-EncodedCommand", psEncode(script)))
	return cmd.Output()
}

func notify(title, body string) {
	script := `
$ErrorActionPreference = 'SilentlyContinue'
$title = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('` + b64(title) + `'))
$body = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('` + b64(body) + `'))
[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] > $null
$xml = [Windows.UI.Notifications.ToastNotificationManager]::GetTemplateContent([Windows.UI.Notifications.ToastTemplateType]::ToastText02)
$t = $xml.GetElementsByTagName('text')
$t.Item(0).AppendChild($xml.CreateTextNode($title)) > $null
$t.Item(1).AppendChild($xml.CreateTextNode($body)) > $null
$toast = [Windows.UI.Notifications.ToastNotification]::new($xml)
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe').Show($toast)
`
	go runPS(script)
}

// pickFolder shows the Windows folder dialog, starting in start when it exists.
func pickFolder(start string) (string, error) {
	script := `
Add-Type -AssemblyName System.Windows.Forms
[Console]::OutputEncoding = [Text.Encoding]::UTF8
$start = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('` + b64(start) + `'))
$f = New-Object System.Windows.Forms.Form -Property @{TopMost = $true; ShowInTaskbar = $false}
$d = New-Object System.Windows.Forms.FolderBrowserDialog
$d.Description = 'اختر مجلد التنزيل'
$d.ShowNewFolderButton = $true
if ($start -and (Test-Path -LiteralPath $start)) { $d.SelectedPath = $start }
if ($d.ShowDialog($f) -eq [System.Windows.Forms.DialogResult]::OK) { Write-Output $d.SelectedPath }
`
	out, err := runPS(script)
	if err != nil {
		return "", err
	}
	p := strings.TrimSpace(strings.TrimPrefix(string(out), "\uFEFF"))
	if p == "" {
		return "", errors.New("cancelled")
	}
	return p, nil
}

func canPickFolder() bool { return true }

const runKey = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`

// autostartState caches the registry answer: 0 = not read yet, 1 = off, 2 = on.
// The page asks every second, and starting reg.exe that often made the whole app sluggish.
var autostartState atomic.Int32

func setAutostart(on bool) error {
	autostartState.Store(0)
	if !on {
		hidden(exec.Command("reg", "delete", runKey, "/v", "YTDrop", "/f")).Run()
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return setAutostartPath(exe)
}

func setAutostartPath(exe string) error {
	defer autostartState.Store(0)
	return hidden(exec.Command("reg", "add", runKey, "/v", "YTDrop", "/t", "REG_SZ", "/d", `"`+exe+`" --background`, "/f")).Run()
}

func getAutostart() bool {
	if v := autostartState.Load(); v != 0 {
		return v == 2
	}
	on := hidden(exec.Command("reg", "query", runKey, "/v", "YTDrop")).Run() == nil
	if on {
		autostartState.Store(2)
	} else {
		autostartState.Store(1)
	}
	return on
}

// ---------- installation ----------

func installDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base, _ = os.UserConfigDir()
	}
	return filepath.Join(base, "Programs", "YTDrop")
}

func canInstall() bool { return true }

func createShortcuts(target string) error {
	script := `
$ErrorActionPreference = 'Stop'
$name = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('` + b64(appTitle) + `'))
$target = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('` + b64(target) + `'))
$ws = New-Object -ComObject WScript.Shell
foreach ($dir in @([Environment]::GetFolderPath('Programs'), [Environment]::GetFolderPath('Desktop'))) {
  $s = $ws.CreateShortcut((Join-Path $dir ($name + '.lnk')))
  $s.TargetPath = $target
  $s.IconLocation = "$target,0"
  $s.WorkingDirectory = Split-Path $target
  $s.Description = $name
  $s.Save()
}
`
	_, err := runPS(script)
	return err
}

func startDetached(exe string, args ...string) error {
	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000008 | 0x00000200} // DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP
	return cmd.Start()
}

// downloadsDir: the user's real Downloads folder (it can be moved to another drive).
var (
	downloadsOnce sync.Once
	downloadsPath string
)

// downloadsDir asks Windows once (PowerShell takes about a second) and remembers the answer.
func downloadsDir() string {
	downloadsOnce.Do(func() { downloadsPath = findDownloadsDir() })
	return downloadsPath
}

func findDownloadsDir() string {
	out, err := runPS(`[Console]::OutputEncoding = [Text.Encoding]::UTF8
(New-Object -ComObject Shell.Application).NameSpace('shell:Downloads').Self.Path`)
	if err == nil {
		if p := strings.TrimSpace(strings.TrimPrefix(string(out), "\uFEFF")); p != "" && filepath.IsAbs(p) {
			return p
		}
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, "Downloads")
}
