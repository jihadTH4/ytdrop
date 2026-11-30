# YTDrop — notes for Claude

YouTube downloader for Windows (also builds for Linux/macOS). One Go binary, standard library only,
with the web UI embedded. The owner is not a programmer: explain results to him in Arabic, in plain
words, without code unless he asks.

## How it fits together
- `main.go` — flags, single-instance handoff (`/api/ping`, `/api/quit`), opens the browser window.
- `server.go` — HTTP API on `127.0.0.1:47831`. Every `/api/*` call needs the `X-YTDrop-Token`
  header (a per-start token injected into the page) and a 127.0.0.1/localhost Host. Keep it that way.
- `tools.go` — downloads yt-dlp (+ Deno and FFmpeg on Windows) from official GitHub releases,
  verifies SHA-256, refreshes yt-dlp daily. `ytMessage` maps yt-dlp errors to Arabic.
- `probe.go` — `yt-dlp -J` → qualities with size estimates, written/auto subtitles (Arabic names, `Alt` for search), playlist entries.
- `jobs.go` — queue persisted in `jobs.json`, scheduler (parallel 1–3), pause/resume/cancel via `.part`
  files, `buildArgs` builds the yt-dlp command. Subtitle failure → retry without subs; 403/nsig → refresh yt-dlp and retry.
- `update.go` — self-update from GitHub Releases, verified with `checksums.txt`, waits until no download runs.
  Installed by Setup (`unins000.exe` beside the exe) → downloads `YTDrop-Setup.exe` and runs it silently
  (`/VERYSILENT ... /from=<old version>`), then quits; the installer reopens the app. Portable copy → swaps the exe.
  All-users installs (folder not writable) don't auto-update: the banner asks, and Windows shows a permission prompt.
- `installer/` — Inno Setup script (`ytdrop.iss`, UTF-8 with BOM) and `build.ps1`. Per-user by default
  (`%LOCALAPPDATA%\Programs\YTDrop`, same folder the old in-app install used), optional Program Files.
  Uninstaller runs `YTDrop.exe --quit`, removes the autostart value and offers to delete `%AppData%\YTDrop`.
- `platform_*.go` — folder picker, open/reveal, toast, autostart, shortcuts, install dir.
- `web/` — `index.html` (shell + SVG icon sprite), `style.css` ("Ember" design: dark default, fire
  gradient, light theme via `data-theme`), `app.js` (vanilla JS, renders from state polled every 1s).

## UI rules
- Arabic, RTL. The owner asked for a bold, modern, simple design that does NOT look like unihub/Daftari.
- Layout: top bar (logo, pill nav تنزيل/تنزيلاتي, theme + settings buttons) → huge paste box →
  composer with numbered steps (الجودة → الترجمة → الحفظ) and a floating download bar → settings as a side drawer.
- Numbers and sizes inside Arabic text go through `fmtSize`/`fmtSpeed` (wrapped in a bidi isolate).
- Every icon must exist in the sprite in `index.html` (`#i-<name>`).

## Checks before pushing
```
gofmt -l .            # must print nothing
go vet ./... && go test ./...
GOOS=windows go vet ./... && GOOS=windows go build -ldflags "-H windowsgui" -o /tmp/YTDrop.exe .
node --check web/app.js
```
UI test with a fake yt-dlp (no internet needed):
```
YTDROP_DATA=/tmp/ydata YTDROP_DOWNLOADS=/tmp/ydl YTDROP_YTDLP=<fake script> YTDROP_FFMPEG=<ffmpeg> \
YTDROP_GH_API=http://127.0.0.1:9 ./ytdrop --background
```
Then screenshot with Playwright at 1380px and 390px; check no JS errors and no horizontal overflow.
Other hooks: `YTDROP_TOOLS_BASE`, `YTDROP_INSTALL_DIR`.

## Releasing
1. Bump `VERSION` (e.g. 1.0.1) and write Arabic notes in `RELEASE_NOTES.md`.
2. Push to `main`. `.github/workflows/release.yml` tests, builds `YTDrop.exe` (+ Linux/macOS), builds
   `YTDrop-Setup.exe` on a Windows runner, writes `checksums.txt`, and publishes release `v<VERSION>`. Installed copies update themselves.
3. Confirm: `gh run list -R jihadTH4/ytdrop` and `gh api repos/jihadTH4/ytdrop/releases/latest`.

Landing page: `site/` (single static `index.html` + `shots/*.webp`, no external fonts). Pushing changes to
`site/` on main runs `.github/workflows/pages.yml`, which publishes it to the `gh-pages` branch →
https://jihadth4.github.io/ytdrop/. Download buttons use `/releases/latest/download/...`, so they never need editing.

Icon/resources: `python3 tools/winres.py` regenerates `rsrc_windows_amd64.syso` and `assets/icon.ico`.
