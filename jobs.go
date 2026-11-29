package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Job is one video in the download list (jobs.json). Add fields, never rename them.
type Job struct {
	ID       string   `json:"id"`
	URL      string   `json:"url"`
	VideoID  string   `json:"videoId"`
	Title    string   `json:"title"`
	Channel  string   `json:"channel"`
	Thumb    string   `json:"thumb"`
	Duration int      `json:"duration"`
	Dir      string   `json:"dir"`
	Quality  string   `json:"quality"` // best | <height> | audio
	Audio    string   `json:"audio"`   // mp3 | m4a (audio only)
	Format   string   `json:"format"`  // mp4 | mkv
	Subs     []string `json:"subs"`    // subtitle codes as yt-dlp names them
	SubAuto  bool     `json:"subAuto"`
	SubMode  string   `json:"subMode"` // file | embed
	Playlist string   `json:"playlist,omitempty"`
	Index    int      `json:"index,omitempty"`

	Status   string   `json:"status"` // queued | running | paused | done | error | canceled
	Stage    string   `json:"stage"`  // what the running job is doing now (Arabic)
	Done     int64    `json:"done"`
	Total    int64    `json:"total"`
	Speed    float64  `json:"speed"`
	ETA      int      `json:"eta"`
	Error    string   `json:"error,omitempty"`
	Warning  string   `json:"warning,omitempty"`
	File     string   `json:"file,omitempty"`
	SubFiles []string `json:"subFiles,omitempty"`
	Size     int64    `json:"size,omitempty"`
	Base     string   `json:"base,omitempty"` // output path without extension
	Added    int64    `json:"added"`
	Started  int64    `json:"started,omitempty"`
	Finished int64    `json:"finished,omitempty"`
	Order    int64    `json:"order"`
}

var (
	jobsMu   sync.Mutex
	jobs     = map[string]*Job{}
	running  = map[string]context.CancelFunc{}
	stopWhy  = map[string]string{} // id -> pause | cancel | remove
	wakeCh   = make(chan struct{}, 1)
	saveCh   = make(chan struct{}, 1)
	orderSeq int64
)

func newID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func loadJobs() {
	b, err := os.ReadFile(filepath.Join(dataDir, "jobs.json"))
	if err != nil {
		return
	}
	var list []*Job
	if json.Unmarshal(b, &list) != nil {
		return
	}
	jobsMu.Lock()
	defer jobsMu.Unlock()
	for _, j := range list {
		if j.Status == "running" { // the program was closed in the middle: continue it
			j.Status, j.Stage, j.Speed, j.ETA = "queued", "", 0, 0
		}
		jobs[j.ID] = j
		if j.Order > orderSeq {
			orderSeq = j.Order
		}
	}
}

func saveJobsNow() {
	jobsMu.Lock()
	list := make([]*Job, 0, len(jobs))
	for _, j := range jobs {
		c := *j
		list = append(list, &c)
	}
	jobsMu.Unlock()
	sort.Slice(list, func(a, b int) bool { return list[a].Order < list[b].Order })
	b, _ := json.MarshalIndent(list, "", " ")
	if err := writeFileAtomic(filepath.Join(dataDir, "jobs.json"), b); err != nil {
		log.Println("save jobs:", err)
	}
}

func saveJobs() {
	select {
	case saveCh <- struct{}{}:
	default:
	}
}

func saverLoop() {
	for range saveCh {
		saveJobsNow()
		time.Sleep(2 * time.Second)
	}
}

func wake() {
	select {
	case wakeCh <- struct{}{}:
	default:
	}
}

func listJobs() []Job {
	jobsMu.Lock()
	defer jobsMu.Unlock()
	out := make([]Job, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, *j)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Order > out[b].Order })
	return out
}

// AddRequest: one or more videos with the same choices.
type AddRequest struct {
	Items    []Entry  `json:"items"`
	Playlist string   `json:"playlist"`
	Dir      string   `json:"dir"`
	Quality  string   `json:"quality"`
	Audio    string   `json:"audio"`
	Format   string   `json:"format"`
	Subs     []string `json:"subs"`
	SubAuto  bool     `json:"subAuto"`
	SubMode  string   `json:"subMode"`
}

func addJobs(r AddRequest) (int, error) {
	if len(r.Items) == 0 {
		return 0, errors.New("لم يتم اختيار أي فيديو")
	}
	dir := strings.TrimSpace(r.Dir)
	if dir == "" {
		dir = getConfig().DownloadDir
	}
	if !filepath.IsAbs(dir) {
		return 0, errors.New("مجلد التنزيل غير صالح")
	}
	dir = filepath.Clean(dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, errors.New("تعذر إنشاء مجلد التنزيل: " + err.Error())
	}
	if !validQuality(r.Quality) {
		if _, err := strconv.Atoi(r.Quality); err != nil {
			r.Quality = "1080"
		}
	}
	if r.Audio != "m4a" {
		r.Audio = "mp3"
	}
	if r.Format != "mkv" {
		r.Format = "mp4"
	}
	if r.SubMode != "embed" {
		r.SubMode = "file"
	}
	var subs []string
	for _, s := range r.Subs {
		if s = strings.TrimSpace(s); s != "" && len(s) < 40 && !strings.ContainsAny(s, ",/\\ ") {
			subs = append(subs, s)
		}
	}
	if len(subs) > 12 {
		subs = subs[:12]
	}
	if r.Playlist != "" && getConfig().ListFolder {
		dir = filepath.Join(dir, sanitizeName(r.Playlist))
	}
	jobsMu.Lock()
	n := 0
	for _, it := range r.Items {
		link, err := cleanURL(it.URL)
		if err != nil {
			continue
		}
		orderSeq++
		j := &Job{ID: newID(), URL: link, VideoID: it.ID, Title: it.Title, Channel: it.Channel, Thumb: it.Thumb, Duration: it.Duration,
			Dir: dir, Quality: r.Quality, Audio: r.Audio, Format: r.Format, Subs: subs, SubAuto: r.SubAuto, SubMode: r.SubMode,
			Playlist: r.Playlist, Status: "queued", Added: time.Now().Unix(), Order: orderSeq}
		if r.Playlist != "" {
			j.Index = it.Index
		}
		jobs[j.ID] = j
		n++
	}
	jobsMu.Unlock()
	if n == 0 {
		return 0, errors.New("الروابط غير صالحة")
	}
	rememberDir(filepath.Clean(r.Dir))
	saveJobs()
	wake()
	return n, nil
}

// jobAction: pause | resume | cancel | retry | remove | top
func jobAction(id, op string) error {
	jobsMu.Lock()
	j := jobs[id]
	if j == nil {
		jobsMu.Unlock()
		return errors.New("التنزيل غير موجود")
	}
	cancel := running[id]
	switch op {
	case "pause":
		if cancel != nil {
			stopWhy[id] = "pause"
			cancel()
		} else if j.Status == "queued" {
			j.Status = "paused"
		}
	case "resume", "retry":
		if j.Status == "paused" || j.Status == "error" || j.Status == "canceled" {
			j.Status, j.Error, j.Stage = "queued", "", ""
		}
	case "cancel":
		if cancel != nil {
			stopWhy[id] = "cancel"
			cancel()
		} else if j.Status == "queued" || j.Status == "paused" || j.Status == "error" {
			j.Status, j.Stage, j.Speed = "canceled", "", 0
			go removePartials(j.Base)
		}
	case "remove":
		if cancel != nil {
			stopWhy[id] = "remove"
			cancel()
		} else {
			if j.Status != "done" {
				go removePartials(j.Base)
			}
			delete(jobs, id) // the downloaded file itself is never deleted
		}
	case "top":
		if j.Status == "queued" || j.Status == "paused" {
			orderSeq++
			j.Order = -orderSeq // runs before the others (the scheduler takes the smallest order)
			j.Status = "queued"
		}
	default:
		jobsMu.Unlock()
		return errors.New("عملية غير معروفة")
	}
	jobsMu.Unlock()
	saveJobs()
	wake()
	return nil
}

// bulk: pauseall | resumeall | clear (finished and canceled leave the list)
func bulkAction(op string) {
	jobsMu.Lock()
	for id, j := range jobs {
		switch op {
		case "pauseall":
			if c := running[id]; c != nil {
				stopWhy[id] = "pause"
				c()
			} else if j.Status == "queued" {
				j.Status = "paused"
			}
		case "resumeall":
			if j.Status == "paused" || j.Status == "error" {
				j.Status, j.Error = "queued", ""
			}
		case "clear":
			if j.Status == "done" || j.Status == "canceled" {
				delete(jobs, id)
			}
		}
	}
	jobsMu.Unlock()
	saveJobs()
	wake()
}

// scheduler starts queued jobs, up to the number allowed at the same time (oldest first).
func scheduler() {
	tick := time.NewTicker(3 * time.Second)
	for {
		if exiting.Load() {
			return
		}
		jobsMu.Lock()
		limit := getConfig().Parallel
		var queued []*Job
		for _, j := range jobs {
			if j.Status == "queued" && running[j.ID] == nil {
				queued = append(queued, j)
			}
		}
		sort.Slice(queued, func(a, b int) bool { return queued[a].Order < queued[b].Order })
		for _, j := range queued {
			if len(running) >= limit {
				break
			}
			ctx, cancel := context.WithCancel(context.Background())
			running[j.ID] = cancel
			j.Status, j.Stage, j.Error, j.Started = "running", "يجهّز", "", time.Now().Unix()
			go runJob(ctx, j.ID)
		}
		jobsMu.Unlock()
		select {
		case <-wakeCh:
		case <-tick.C:
		}
	}
}

func update(id string, f func(j *Job)) {
	jobsMu.Lock()
	if j := jobs[id]; j != nil {
		f(j)
	}
	jobsMu.Unlock()
}

func runJob(ctx context.Context, id string) {
	err := download(ctx, id)
	jobsMu.Lock()
	why := stopWhy[id]
	delete(stopWhy, id)
	delete(running, id)
	j := jobs[id]
	title, notifyDone, notifyErr := "", false, ""
	if j != nil {
		title = j.Title
		j.Speed, j.ETA = 0, 0
		switch {
		case why == "exit": // the program is closing or updating: continue next time
			j.Status, j.Stage = "queued", ""
		case why == "pause":
			j.Status, j.Stage = "paused", ""
		case why == "cancel":
			j.Status, j.Stage = "canceled", ""
			go removePartials(j.Base)
		case why == "remove":
			go removePartials(j.Base)
			delete(jobs, id)
		case err != nil:
			j.Status, j.Stage, j.Error = "error", "", err.Error()
			notifyErr = err.Error()
		default:
			j.Status, j.Stage, j.Finished = "done", "", time.Now().Unix()
			if j.Total > 0 {
				j.Done = j.Total
			}
			notifyDone = true
		}
	}
	jobsMu.Unlock()
	saveJobs()
	wake()
	if c := getConfig(); c.Toasts {
		if notifyDone {
			notify("اكتمل التنزيل", title)
		} else if notifyErr != "" {
			notify("تعذر التنزيل", title+"\n"+notifyErr)
		}
	}
}

var (
	finalExt = map[string]bool{"mp4": true, "mkv": true, "webm": true, "m4a": true, "mp3": true, "opus": true, "mov": true, "flv": true, "3gp": true, "ogg": true, "wav": true, "aac": true, "flac": true}
	subExt   = map[string]bool{"srt": true, "vtt": true, "ass": true, "ttml": true, "srv3": true, "json3": true, "lrc": true}
	fmtRe    = regexp.MustCompile(`^f[\w-]+\.\w+(\.part)?$`)
)

// partials: our unfinished pieces of one download (base = folder + file name without extension).
func partials(base string) []string {
	if base == "" {
		return nil
	}
	dir, prefix := filepath.Dir(base), filepath.Base(base)+"."
	ents, _ := os.ReadDir(dir)
	var out []string
	for _, e := range ents {
		n := e.Name()
		if e.IsDir() || !strings.HasPrefix(n, prefix) {
			continue
		}
		rest := n[len(prefix):]
		if strings.HasSuffix(rest, ".part") || strings.HasSuffix(rest, ".ytdl") || strings.Contains(rest, ".part-Frag") ||
			fmtRe.MatchString(rest) || strings.HasPrefix(rest, "temp.") || strings.HasSuffix(rest, ".temp") {
			out = append(out, filepath.Join(dir, n))
		}
	}
	return out
}

func removePartials(base string) {
	time.Sleep(time.Second) // let yt-dlp release the files
	for _, p := range partials(base) {
		os.Remove(p)
	}
}

// finalFile: the finished media file of a download, if there is one.
func finalFile(base string) string {
	dir, prefix := filepath.Dir(base), filepath.Base(base)+"."
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		n := e.Name()
		if !e.IsDir() && strings.HasPrefix(n, prefix) && finalExt[strings.ToLower(n[len(prefix):])] {
			return filepath.Join(dir, n)
		}
	}
	return ""
}

// subFiles: subtitle files written next to the video (base.<lang>.srt).
func subFiles(base string) []string {
	dir, prefix := filepath.Dir(base), filepath.Base(base)+"."
	ents, _ := os.ReadDir(dir)
	var out []string
	for _, e := range ents {
		n := e.Name()
		if e.IsDir() || !strings.HasPrefix(n, prefix) {
			continue
		}
		parts := strings.Split(n[len(prefix):], ".")
		if len(parts) == 2 && subExt[strings.ToLower(parts[1])] {
			out = append(out, filepath.Join(dir, n))
		}
	}
	return out
}

// outputBase picks the file name: the title, numbered inside a playlist, and " (2)" when a
// different file already has the name.
func outputBase(j *Job) string {
	name := sanitizeName(j.Title)
	if j.Title == "" {
		name = sanitizeName(firstNonEmpty(j.VideoID, "فيديو"))
	}
	if j.Index > 0 {
		name = fmt.Sprintf("%03d - %s", j.Index, name)
	}
	base := filepath.Join(j.Dir, name)
	if len(partials(base)) == 0 && finalFile(base) != "" {
		for i := 2; ; i++ {
			b := fmt.Sprintf("%s (%d)", base, i)
			if finalFile(b) == "" {
				return b
			}
		}
	}
	return base
}

// buildArgs: the yt-dlp command line for one job.
func buildArgs(j *Job, t Tools, c Config, withSubs bool) []string {
	a := commonArgs(t, c)
	a = append(a, "--no-playlist", "--newline", "--progress", "--no-mtime", "--continue",
		"--retries", "15", "--fragment-retries", "15", "--concurrent-fragments", "4",
		"--progress-template", "download:YTP %(progress.downloaded_bytes)s %(progress.total_bytes)s %(progress.total_bytes_estimate)s %(progress.speed)s %(progress.eta)s %(info.format_id)s",
		"--print", "after_move:YTF %(filepath)s",
		"-o", j.Base+".%(ext)s")
	ff := t.FFmpeg != ""
	if j.Quality == "audio" {
		if ff {
			if j.Audio == "m4a" {
				a = append(a, "-f", "ba[ext=m4a]/ba/b", "-x", "--audio-format", "m4a")
			} else {
				a = append(a, "-f", "ba/b", "-x", "--audio-format", "mp3", "--audio-quality", "0")
			}
		} else {
			a = append(a, "-f", "ba[ext=m4a]/ba/b")
		}
	} else {
		h := j.Quality
		if ff {
			sortKey := "res"
			if h != "best" {
				sortKey = "res:" + h
			}
			if j.Format == "mp4" {
				sortKey += ",vcodec:h264,acodec:m4a"
			}
			a = append(a, "-f", "bv*+ba/b", "-S", sortKey, "--merge-output-format", j.Format)
		} else if h == "best" {
			a = append(a, "-f", "b[ext=mp4]/b")
		} else {
			a = append(a, "-f", fmt.Sprintf("b[height<=%s][ext=mp4]/b[height<=%s]/b", h, h))
		}
	}
	if ff && j.Quality != "audio" && c.EmbedThumb {
		a = append(a, "--embed-thumbnail")
	}
	if ff && c.EmbedMeta {
		a = append(a, "--embed-metadata")
	}
	if withSubs && len(j.Subs) > 0 {
		a = append(a, "--write-subs", "--sub-langs", strings.Join(j.Subs, ","), "--sleep-subtitles", "1")
		if j.SubAuto {
			a = append(a, "--write-auto-subs")
		}
		if ff {
			a = append(a, "--sub-format", "srt/vtt/best")
			if j.SubMode == "embed" && j.Quality != "audio" {
				a = append(a, "--embed-subs")
			} else {
				a = append(a, "--convert-subs", "srt")
			}
		} else {
			a = append(a, "--sub-format", "srt/vtt/best")
		}
	}
	if r := strings.TrimSpace(c.RateLimit); r != "" {
		a = append(a, "--limit-rate", r)
	}
	return append(a, "--", j.URL)
}

func ytNum(s string) float64 {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f < 0 {
		return 0
	}
	return f
}

var stageWords = []struct{ prefix, stage string }{
	{"[Merger]", "دمج الصوت والصورة"},
	{"[ExtractAudio]", "تحويل الصوت"},
	{"[EmbedSubtitle]", "إضافة الترجمة إلى الفيديو"},
	{"[SubtitlesConvertor]", "تحويل الترجمة"},
	{"[EmbedThumbnail]", "إضافة الغلاف"},
	{"[Metadata]", "كتابة معلومات الفيديو"},
	{"[FixupM3u8]", "إصلاح الملف"},
	{"[VideoConvertor]", "تحويل الفيديو"},
	{"[info] Writing video subtitles", "تنزيل الترجمة"},
	{"[info] Downloading subtitles", "تنزيل الترجمة"},
}

// download runs yt-dlp for one job; subtitles that fail are retried once without them, so the
// video itself is not lost because of a subtitle.
func download(ctx context.Context, id string) error {
	jobsMu.Lock()
	j0 := jobs[id]
	if j0 == nil {
		jobsMu.Unlock()
		return errors.New("التنزيل غير موجود")
	}
	if j0.Base == "" || (len(partials(j0.Base)) == 0 && finalFile(j0.Base) != "" && j0.Status != "done") {
		j0.Base = outputBase(j0)
	}
	j := *j0
	jobsMu.Unlock()

	if err := os.MkdirAll(j.Dir, 0o755); err != nil {
		return errors.New("تعذر إنشاء مجلد التنزيل")
	}
	update(id, func(x *Job) { x.Stage = "تجهيز أدوات التنزيل" })
	t, err := prepareTools(ctx, isYouTube(j.URL))
	if err != nil {
		if ctx.Err() != nil {
			return context.Canceled
		}
		return err
	}
	c := getConfig()
	err = runYTDLP(ctx, &j, t, c, true)
	// YouTube changes often; a refused download is usually fixed by the newest yt-dlp
	if err != nil && ctx.Err() == nil && errors.Is(err, errRefused) {
		update(id, func(x *Job) { x.Stage = "تحديث أداة التنزيل" })
		if refreshYTDLP() == nil {
			err = runYTDLP(ctx, &j, t, c, true)
		}
	}
	if err != nil && ctx.Err() == nil && len(j.Subs) > 0 && errors.Is(err, errSubs) {
		log.Println("subtitles failed, retrying without them:", j.ID)
		update(id, func(x *Job) {
			x.Warning = "تعذر تنزيل الترجمة المختارة، نُزّل الفيديو بدونها"
		})
		err = runYTDLP(ctx, &j, t, c, false)
	}
	return err
}

var (
	errSubs    = errors.New("subtitles")
	errRefused = errors.New("refused")
)

type refusedError struct{ msg string }

func (e refusedError) Error() string        { return e.msg }
func (e refusedError) Is(target error) bool { return target == errRefused }

type subsError struct{ msg string }

func (e subsError) Error() string        { return e.msg }
func (e subsError) Is(target error) bool { return target == errSubs }

func runYTDLP(ctx context.Context, j *Job, t Tools, c Config, withSubs bool) error {
	id := j.ID
	args := buildArgs(j, t, c, withSubs)
	cmd := ytdlpCmd(ctx, t, args...)
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	update(id, func(x *Job) { x.Stage = "الاتصال بالموقع" })
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("تعذر تشغيل أداة التنزيل: %v", err)
	}
	waitErr := make(chan error, 1)
	go func() { waitErr <- cmd.Wait(); pw.Close() }()

	// a download that shows no progress for 3 minutes is stopped (the next try continues it)
	var stalled bool
	var smu sync.Mutex
	ctx2, cancel2 := context.WithCancel(ctx)
	defer cancel2()
	go func() { <-ctx2.Done(); killTree(cmd) }()
	stall := time.AfterFunc(3*time.Minute, func() { smu.Lock(); stalled = true; smu.Unlock(); cancel2() })
	defer stall.Stop()

	var tail []string
	final := ""
	var base0, prevDone, prevTotal float64
	streams := 0
	lastFmt := ""
	sc := bufio.NewScanner(pr)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		stall.Reset(3 * time.Minute)
		switch {
		case strings.HasPrefix(line, "YTP "):
			f := strings.Fields(line)
			if len(f) < 6 {
				continue
			}
			done, total, est, speed, eta := ytNum(f[1]), ytNum(f[2]), ytNum(f[3]), ytNum(f[4]), ytNum(f[5])
			fid := ""
			if len(f) > 6 {
				fid = f[6]
			}
			if total == 0 {
				total = est
			}
			if (lastFmt != "" && fid != lastFmt) || (prevDone > 1<<20 && done < prevDone/2) {
				base0 += prevTotal // the next stream (audio after video) started
				streams++
			}
			lastFmt = fid
			prevDone, prevTotal = done, total
			stage := "تنزيل الفيديو"
			if j.Quality == "audio" {
				stage = "تنزيل الصوت"
			} else if streams > 0 {
				stage = "تنزيل الصوت"
			}
			update(id, func(x *Job) {
				x.Done, x.Total, x.Speed, x.ETA, x.Stage = int64(base0+done), int64(base0+total), speed, int(eta), stage
			})
		case strings.HasPrefix(line, "YTF "):
			final = strings.TrimSpace(strings.TrimPrefix(line, "YTF "))
		default:
			for _, s := range stageWords {
				if strings.HasPrefix(line, s.prefix) {
					st := s.stage
					update(id, func(x *Job) { x.Stage, x.Speed, x.ETA = st, 0, 0 })
					break
				}
			}
			tail = append(tail, line)
			if len(tail) > 40 {
				tail = tail[1:]
			}
		}
	}
	err := <-waitErr
	if ctx.Err() != nil {
		return context.Canceled // paused, cancelled or removed by the user
	}
	smu.Lock()
	st0 := stalled
	smu.Unlock()
	if st0 {
		return errors.New("توقف التنزيل عن التقدم، اضغط «إعادة المحاولة» ليُستكمل من حيث توقف")
	}
	if final == "" || !strings.HasPrefix(filepath.Clean(final), filepath.Clean(j.Dir)) {
		final = finalFile(j.Base)
	}
	if err != nil {
		n := len(tail)
		log.Println("yt-dlp failed:", j.ID, err, "|", redact(strings.Join(tail[max(0, n-6):], " | ")))
		msg := ytMessage(tail)
		low := strings.ToLower(strings.Join(tail, "\n"))
		if withSubs && strings.Contains(low, "subtitle") && (final == "" || !fileExists(final)) {
			return subsError{msg}
		}
		if final == "" || !fileExists(final) {
			if strings.Contains(low, "http error 403") || strings.Contains(low, "nsig") {
				return refusedError{msg}
			}
			return errors.New(msg)
		}
		// the video is there; only an extra (subtitle, cover) failed
		update(id, func(x *Job) { x.Warning = "اكتمل الفيديو، لكن: " + msg })
	}
	fi, serr := os.Stat(final)
	if final == "" || serr != nil {
		return errors.New(ytMessage(append(tail, "ERROR: لم يُعثر على الملف بعد التنزيل")))
	}
	markFromWeb(final, j.URL)
	subs := subFiles(j.Base)
	for _, s := range subs {
		markFromWeb(s, j.URL)
	}
	update(id, func(x *Job) {
		x.File, x.Size, x.SubFiles = final, fi.Size(), subs
		if withSubs && len(x.Subs) > 0 && x.SubMode == "file" && len(subs) == 0 && x.Warning == "" {
			x.Warning = "لم تتوفر ترجمة باللغة المختارة لهذا الفيديو"
		}
	})
	return nil
}

// jobFile returns a finished job's file (to open it or show it in its folder).
func jobFile(id string) (string, string) {
	jobsMu.Lock()
	defer jobsMu.Unlock()
	j := jobs[id]
	if j == nil {
		return "", ""
	}
	return j.File, j.Dir
}

func activeCount() int {
	jobsMu.Lock()
	defer jobsMu.Unlock()
	return len(running)
}
