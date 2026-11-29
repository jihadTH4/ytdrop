package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Probe reads what a link offers before anything is downloaded: title, picture, the
// qualities with their sizes, and the subtitle languages (written by people, automatic,
// and YouTube's automatic translations).

type QualityOpt struct {
	Height int    `json:"height"`
	Label  string `json:"label"`
	Size   int64  `json:"size"` // estimated bytes with audio (0 = unknown)
	FPS    int    `json:"fps"`
	HDR    bool   `json:"hdr"`
}

type SubLang struct {
	Code string `json:"code"` // the key yt-dlp expects in --sub-langs
	Name string `json:"name"`
	Alt  string `json:"alt"` // YouTube's own (English) name, for searching
	Auto bool   `json:"auto"`
	Orig bool   `json:"orig"` // the video's own automatic subtitles (not a translation)
}

type Entry struct {
	ID       string `json:"id"`
	URL      string `json:"url"`
	Title    string `json:"title"`
	Duration int    `json:"duration"`
	Channel  string `json:"channel"`
	Thumb    string `json:"thumb"`
	Index    int    `json:"index"`
}

type ProbeResult struct {
	Kind      string       `json:"kind"` // video | playlist
	ID        string       `json:"id"`
	URL       string       `json:"url"`
	Title     string       `json:"title"`
	Channel   string       `json:"channel"`
	Thumb     string       `json:"thumb"`
	Duration  int          `json:"duration"`
	Uploaded  string       `json:"uploaded"`
	Views     int64        `json:"views"`
	Live      bool         `json:"live"`
	Qualities []QualityOpt `json:"qualities"`
	AudioSize int64        `json:"audioSize"`
	Subs      []SubLang    `json:"subs"`
	AutoSubs  []SubLang    `json:"autoSubs"`
	ListID    string       `json:"listId"` // a video opened from a playlist
	Entries   []Entry      `json:"entries"`
	Site      string       `json:"site"`
}

type ytFormat struct {
	FormatID       string  `json:"format_id"`
	Height         int     `json:"height"`
	FPS            float64 `json:"fps"`
	VCodec         string  `json:"vcodec"`
	ACodec         string  `json:"acodec"`
	Ext            string  `json:"ext"`
	Filesize       int64   `json:"filesize"`
	FilesizeApprox int64   `json:"filesize_approx"`
	TBR            float64 `json:"tbr"`
	DynamicRange   string  `json:"dynamic_range"`
}

type ytSub struct {
	Ext  string `json:"ext"`
	Name string `json:"name"`
}

type ytInfo struct {
	Type        string                 `json:"_type"`
	ID          string                 `json:"id"`
	Title       string                 `json:"title"`
	Channel     string                 `json:"channel"`
	Uploader    string                 `json:"uploader"`
	Thumbnail   string                 `json:"thumbnail"`
	Thumbnails  []struct{ URL string } `json:"thumbnails"`
	Duration    float64                `json:"duration"`
	UploadDate  string                 `json:"upload_date"`
	ViewCount   int64                  `json:"view_count"`
	IsLive      bool                   `json:"is_live"`
	LiveStatus  string                 `json:"live_status"`
	WebpageURL  string                 `json:"webpage_url"`
	URL         string                 `json:"url"`
	Extractor   string                 `json:"extractor_key"`
	Formats     []ytFormat             `json:"formats"`
	Subtitles   map[string][]ytSub     `json:"subtitles"`
	AutoCaps    map[string][]ytSub     `json:"automatic_captions"`
	Entries     []ytInfo               `json:"entries"`
	PlaylistIdx int                    `json:"playlist_index"`
}

// listParam: the playlist id of a YouTube link, and whether it also names one video.
func listParam(raw string) (list string, hasVideo bool) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", false
	}
	q := u.Query()
	list = q.Get("list")
	hasVideo = q.Get("v") != "" || strings.Contains(u.Host, "youtu.be") || strings.Contains(u.Path, "/shorts/")
	if strings.HasPrefix(list, "RD") || strings.HasPrefix(list, "UL") { // mixes are endless: treat as the video
		if hasVideo {
			list = ""
		}
	}
	return
}

func isYouTube(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "youtu.be" || h == "youtube.com" || strings.HasSuffix(h, ".youtube.com") || h == "youtube-nocookie.com"
}

// cleanURL accepts a pasted link (with spaces or text around it).
func cleanURL(s string) (string, error) {
	s = strings.TrimSpace(s)
	for _, f := range strings.Fields(s) {
		if strings.HasPrefix(f, "http://") || strings.HasPrefix(f, "https://") {
			s = f
			break
		}
	}
	if !strings.Contains(s, "://") && (strings.HasPrefix(s, "youtu") || strings.HasPrefix(s, "www.") || strings.HasPrefix(s, "m.youtube")) {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("الصق رابط فيديو صحيحاً يبدأ بـ https://")
	}
	return u.String(), nil
}

// probe asks yt-dlp what the link holds. playlist=true reads the whole list (titles only).
func probe(raw string, playlist bool) (*ProbeResult, error) {
	link, err := cleanURL(raw)
	if err != nil {
		return nil, err
	}
	list, hasVideo := listParam(link)
	if list != "" && !hasVideo {
		playlist = true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	t, err := prepareTools(ctx, isYouTube(link))
	if err != nil {
		return nil, err
	}
	c := getConfig()
	args := append(commonArgs(t, c), "-J", "--no-progress")
	if playlist {
		args = append(args, "--flat-playlist", "--yes-playlist", "--playlist-end", "1000")
		if list != "" && isYouTube(link) {
			link = "https://www.youtube.com/playlist?list=" + list
		}
	} else {
		args = append(args, "--no-playlist")
	}
	args = append(args, "--", link)
	cmd := ytdlpCmd(ctx, t, args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	runErr := cmd.Run()
	var info ytInfo
	if jerr := json.Unmarshal(out.Bytes(), &info); runErr != nil || jerr != nil {
		lines := strings.Split(strings.TrimSpace(errb.String()), "\n")
		log.Println("probe failed:", redact(link), runErr, redact(strings.Join(lines[max(0, len(lines)-4):], " | ")))
		if ctx.Err() != nil {
			return nil, errors.New("استغرق فحص الرابط وقتاً طويلاً، أعد المحاولة")
		}
		return nil, errors.New(ytMessage(lines))
	}
	r := &ProbeResult{ID: info.ID, Title: info.Title, URL: link, Site: info.Extractor}
	if info.Type == "playlist" {
		r.Kind = "playlist"
		r.Channel = firstNonEmpty(info.Channel, info.Uploader)
		r.ListID = info.ID
		for i, e := range info.Entries {
			if e.Title == "[Private video]" || e.Title == "[Deleted video]" {
				continue
			}
			en := Entry{ID: e.ID, Title: e.Title, Duration: int(e.Duration), Channel: firstNonEmpty(e.Channel, e.Uploader), Index: i + 1}
			en.URL = firstNonEmpty(e.WebpageURL, e.URL)
			if isYouTube(link) && e.ID != "" {
				en.URL = "https://www.youtube.com/watch?v=" + e.ID
				en.Thumb = "https://i.ytimg.com/vi/" + e.ID + "/mqdefault.jpg"
			} else if len(e.Thumbnails) > 0 {
				en.Thumb = e.Thumbnails[len(e.Thumbnails)-1].URL
			}
			if e.PlaylistIdx > 0 {
				en.Index = e.PlaylistIdx
			}
			if en.URL == "" {
				continue
			}
			r.Entries = append(r.Entries, en)
		}
		if len(r.Entries) > 0 {
			r.Thumb = r.Entries[0].Thumb
		}
		if len(r.Entries) == 0 {
			return nil, errors.New("قائمة التشغيل فارغة أو خاصة")
		}
		return r, nil
	}
	r.Kind = "video"
	r.Channel = firstNonEmpty(info.Channel, info.Uploader)
	r.Thumb = info.Thumbnail
	if isYouTube(link) && info.ID != "" {
		r.Thumb = "https://i.ytimg.com/vi/" + info.ID + "/hqdefault.jpg"
		r.URL = "https://www.youtube.com/watch?v=" + info.ID
	} else if info.WebpageURL != "" {
		r.URL = info.WebpageURL
	}
	r.Duration = int(info.Duration)
	r.Views = info.ViewCount
	r.Live = info.IsLive || info.LiveStatus == "is_live" || info.LiveStatus == "is_upcoming"
	if len(info.UploadDate) == 8 {
		r.Uploaded = info.UploadDate[:4] + "-" + info.UploadDate[4:6] + "-" + info.UploadDate[6:]
	}
	if hasVideo && list != "" {
		r.ListID = list
	}
	r.Qualities, r.AudioSize = qualities(info.Formats, info.Duration)
	r.Subs, r.AutoSubs = subLangs(info.Subtitles, info.AutoCaps)
	return r, nil
}

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}

func fmtSize(f ytFormat, dur float64) int64 {
	if f.Filesize > 0 {
		return f.Filesize
	}
	if f.FilesizeApprox > 0 {
		return f.FilesizeApprox
	}
	if f.TBR > 0 && dur > 0 {
		return int64(f.TBR * 1000 / 8 * dur)
	}
	return 0
}

// qualities lists each available height once with an estimated size (best video + best audio).
func qualities(fs []ytFormat, dur float64) ([]QualityOpt, int64) {
	var audio int64
	for _, f := range fs {
		if (f.VCodec == "none" || f.VCodec == "") && f.ACodec != "none" && f.ACodec != "" {
			if s := fmtSize(f, dur); s > audio {
				audio = s
			}
		}
	}
	by := map[int]*QualityOpt{}
	for _, f := range fs {
		if f.Height <= 0 || f.VCodec == "none" || strings.HasPrefix(f.FormatID, "sb") {
			continue
		}
		s := fmtSize(f, dur)
		if f.ACodec == "none" && s > 0 {
			s += audio
		}
		q := by[f.Height]
		if q == nil {
			q = &QualityOpt{Height: f.Height}
			by[f.Height] = q
		}
		// the size shown is the file the default choice (h264/mp4 when there is one) is likely to give
		if s > 0 && (q.Size == 0 || strings.HasPrefix(f.VCodec, "avc") && s < q.Size*2) {
			q.Size = s
		}
		if int(f.FPS) > q.FPS {
			q.FPS = int(f.FPS)
		}
		if strings.HasPrefix(f.DynamicRange, "HDR") {
			q.HDR = true
		}
	}
	var out []QualityOpt
	for _, q := range by {
		q.Label = heightLabel(q.Height)
		out = append(out, *q)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Height > out[j].Height })
	return out, audio
}

func heightLabel(h int) string {
	switch {
	case h >= 4320:
		return "8K"
	case h >= 2160:
		return "4K"
	case h >= 1440:
		return "2K"
	case h >= 1080:
		return "Full HD"
	case h >= 720:
		return "HD"
	}
	return ""
}

// subLangs: written subtitles, and automatic ones (the original language first, then translations).
func subLangs(subs, auto map[string][]ytSub) (written, autos []SubLang) {
	name := func(code string, list []ytSub) string {
		for _, s := range list {
			if s.Name != "" {
				return s.Name
			}
		}
		return langName(code)
	}
	for code, list := range subs {
		if code == "live_chat" || code == "rechat" {
			continue
		}
		written = append(written, SubLang{Code: code, Name: arabicLang(code, name(code, list)), Alt: name(code, list)})
	}
	for code, list := range auto {
		if code == "live_chat" {
			continue
		}
		sl := SubLang{Code: code, Auto: true, Name: arabicLang(code, name(code, list)), Alt: name(code, list)}
		if strings.HasSuffix(code, "-orig") {
			sl.Orig = true
			sl.Name = arabicLang(strings.TrimSuffix(code, "-orig"), "") + " (لغة الفيديو)"
		}
		autos = append(autos, sl)
	}
	order := func(a []SubLang) {
		sort.SliceStable(a, func(i, j int) bool {
			ri, rj := langRank(a[i]), langRank(a[j])
			if ri != rj {
				return ri < rj
			}
			return a[i].Name < a[j].Name
		})
	}
	order(written)
	order(autos)
	return
}

func langRank(s SubLang) int {
	if s.Orig {
		return 0
	}
	base := strings.SplitN(s.Code, "-", 2)[0]
	switch base {
	case "ar":
		return 1
	case "en":
		return 2
	case "fr", "tr", "es", "de":
		return 3
	}
	return 9
}

var arNames = map[string]string{
	"ar": "العربية", "en": "الإنجليزية", "fr": "الفرنسية", "de": "الألمانية", "es": "الإسبانية", "it": "الإيطالية",
	"tr": "التركية", "fa": "الفارسية", "ur": "الأردية", "he": "العبرية", "iw": "العبرية", "ru": "الروسية", "zh": "الصينية",
	"zh-Hans": "الصينية المبسطة", "zh-Hant": "الصينية التقليدية", "ja": "اليابانية", "ko": "الكورية", "hi": "الهندية",
	"id": "الإندونيسية", "ms": "الماليزية", "pt": "البرتغالية", "nl": "الهولندية", "pl": "البولندية", "sv": "السويدية",
	"uk": "الأوكرانية", "el": "اليونانية", "bn": "البنغالية", "ku": "الكردية", "so": "الصومالية", "sw": "السواحلية",
	"az": "الأذربيجانية", "uz": "الأوزبكية", "kk": "الكازاخية", "ro": "الرومانية", "hu": "المجرية", "cs": "التشيكية",
	"da": "الدنماركية", "fi": "الفنلندية", "no": "النرويجية", "th": "التايلاندية", "vi": "الفيتنامية", "ta": "التاميلية",
	"pa": "البنجابية", "ps": "البشتو", "am": "الأمهرية", "ha": "الهوسا", "bs": "البوسنية", "sq": "الألبانية",
	"tl": "الفلبينية", "fil": "الفلبينية", "bg": "البلغارية", "sr": "الصربية", "hr": "الكرواتية",
}

// arabicLang names a language in Arabic when it is a common one; otherwise keeps YouTube's name.
func arabicLang(code, fallback string) string {
	if n, ok := arNames[code]; ok {
		return n
	}
	base := strings.SplitN(code, "-", 2)[0]
	if n, ok := arNames[base]; ok {
		if fallback != "" && fallback != code {
			return n + " · " + fallback
		}
		return n
	}
	if fallback != "" {
		return fallback
	}
	return code
}

func langName(code string) string { return arabicLang(code, code) }
