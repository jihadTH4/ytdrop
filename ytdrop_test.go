package main

import (
	"strings"
	"testing"
)

func TestCleanURL(t *testing.T) {
	ok := map[string]string{
		"  https://youtu.be/abc  ":                   "https://youtu.be/abc",
		"شاهد هذا https://www.youtube.com/watch?v=x": "https://www.youtube.com/watch?v=x",
		"youtube.com/watch?v=x":                      "",
		"www.youtube.com/watch?v=y":                  "https://www.youtube.com/watch?v=y",
	}
	for in, want := range ok {
		got, err := cleanURL(in)
		if want == "" {
			continue
		}
		if err != nil || got != want {
			t.Errorf("cleanURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "file:///etc/passwd", "javascript:alert(1)", "ftp://x"} {
		if _, err := cleanURL(bad); err == nil {
			t.Errorf("cleanURL(%q) accepted", bad)
		}
	}
}

func TestListParam(t *testing.T) {
	cases := []struct {
		url      string
		list     string
		hasVideo bool
	}{
		{"https://www.youtube.com/playlist?list=PL1", "PL1", false},
		{"https://www.youtube.com/watch?v=a&list=PL1", "PL1", true},
		{"https://www.youtube.com/watch?v=a&list=RDa", "", true}, // endless mix
		{"https://youtu.be/a", "", true},
	}
	for _, c := range cases {
		l, v := listParam(c.url)
		if l != c.list || v != c.hasVideo {
			t.Errorf("listParam(%q) = %q,%v", c.url, l, v)
		}
	}
}

func TestSanitizeName(t *testing.T) {
	if got := sanitizeName(`a:b/c\d*e?"f<g>|h`); strings.ContainsAny(got, `:/\*?"<>|`) {
		t.Errorf("bad chars left: %q", got)
	}
	if got := sanitizeName("CON"); got != "_CON" {
		t.Errorf("reserved name: %q", got)
	}
	if got := sanitizeName("  ...  "); got != "فيديو" {
		t.Errorf("empty name: %q", got)
	}
	if n := len([]rune(sanitizeName(strings.Repeat("ع", 300)))); n > 120 {
		t.Errorf("too long: %d", n)
	}
}

func TestHashFor(t *testing.T) {
	h := strings.Repeat("a", 64)
	if got, _ := hashFor(h+"  yt-dlp_win.zip\n"+strings.Repeat("b", 64)+"  yt-dlp.exe\n", "yt-dlp_win.zip"); got != h {
		t.Errorf("list: %q", got)
	}
	if got, _ := hashFor(h+" *YTDrop.exe", "YTDrop.exe"); got != h {
		t.Errorf("star: %q", got)
	}
}

func TestQualities(t *testing.T) {
	fs := []ytFormat{
		{FormatID: "137", Height: 1080, VCodec: "avc1", ACodec: "none", Filesize: 100},
		{FormatID: "248", Height: 1080, VCodec: "vp9", ACodec: "none", Filesize: 80},
		{FormatID: "22", Height: 720, VCodec: "avc1", ACodec: "mp4a", Filesize: 50},
		{FormatID: "140", VCodec: "none", ACodec: "mp4a", Filesize: 10},
		{FormatID: "sb0", Height: 90, VCodec: "none"},
	}
	q, audio := qualities(fs, 60)
	if audio != 10 || len(q) != 2 || q[0].Height != 1080 || q[1].Height != 720 {
		t.Fatalf("qualities: %+v audio=%d", q, audio)
	}
	if q[1].Size != 50 {
		t.Errorf("muxed size should not add audio: %d", q[1].Size)
	}
}

func TestBuildArgs(t *testing.T) {
	c := Config{EmbedThumb: true, EmbedMeta: true}
	j := &Job{URL: "https://youtu.be/a", Base: "/d/x", Quality: "1080", Format: "mp4", Subs: []string{"ar", "en"}, SubAuto: true, SubMode: "embed"}
	a := strings.Join(buildArgs(j, Tools{YTDLP: "y", FFmpeg: "/f/ffmpeg"}, c, true), " ")
	for _, want := range []string{"-S res:1080,vcodec:h264,acodec:m4a", "--merge-output-format mp4", "--sub-langs ar,en", "--write-auto-subs", "--embed-subs", "-- https://youtu.be/a"} {
		if !strings.Contains(a, want) {
			t.Errorf("missing %q in %s", want, a)
		}
	}
	if strings.Contains(strings.Join(buildArgs(j, Tools{YTDLP: "y", FFmpeg: "f"}, c, false), " "), "--sub-langs") {
		t.Error("subtitles asked for when disabled")
	}
	j.Quality, j.Audio = "audio", "mp3"
	a = strings.Join(buildArgs(j, Tools{YTDLP: "y", FFmpeg: "/f/ffmpeg"}, c, true), " ")
	if !strings.Contains(a, "--audio-format mp3") || strings.Contains(a, "--embed-subs") || strings.Contains(a, "--embed-thumbnail") {
		t.Errorf("audio args: %s", a)
	}
	j.Quality = "720"
	a = strings.Join(buildArgs(j, Tools{YTDLP: "y"}, c, false), " ")
	if !strings.Contains(a, "b[height<=720]") || strings.Contains(a, "--embed") {
		t.Errorf("no-ffmpeg args: %s", a)
	}
}

func TestNewerVersion(t *testing.T) {
	if !newerVersion("1.10.0", "1.9.9") || newerVersion("1.0.0", "1.0.0") || newerVersion("v1.0.0", "1.0.1") {
		t.Error("version compare")
	}
}

func TestYTMessage(t *testing.T) {
	if m := ytMessage([]string{"ERROR: [youtube] x: Private video"}); !strings.Contains(m, "خاص") {
		t.Errorf("private: %s", m)
	}
	if m := ytMessage([]string{"ERROR: x token=SECRET123"}); strings.Contains(m, "SECRET123") {
		t.Errorf("not redacted: %s", m)
	}
}
