package transcode

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPresetsAndArgs(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range Presets() {
		if seen[p.Name] || p.Name == Original || p.Label == "" || p.Description == "" {
			t.Errorf("bad preset %+v", p)
		}
		seen[p.Name] = true
		args := p.Args()
		if i := slices.Index(args, "-i"); i < 0 || args[i+1] != "pipe:0" || args[len(args)-1] != "pipe:1" {
			t.Errorf("%s: args don't read stdin and write stdout: %v", p.Name, args)
		}
		if p.Heavy != slices.Contains(p.Needs, "libx264") {
			t.Errorf("%s: heavy should mean video re-encode", p.Name)
		}
	}
	if _, ok := Get("browser"); !ok {
		t.Fatal("browser preset missing")
	}
	if _, ok := Get(Original); ok {
		t.Fatal("original is not a preset")
	}
}

func TestParseEncoders(t *testing.T) {
	out := []byte(`Encoders:
 V..... = Video
 ------
 V....D libx264              libx264 H.264 / AVC
 V....D libx264rgb           libx264 H.264 RGB
 A....D aac                  AAC (Advanced Audio Coding)
 A....D ac3                  ATSC A/52A (AC-3)
`)
	if got := parseEncoders(out); !slices.Equal(got, []string{"aac", "libx264"}) {
		t.Fatalf("encoders = %v", got)
	}
	info := Info{Available: true, Encoders: []string{"aac"}}
	a, _ := Get("audio-aac")
	b, _ := Get("browser")
	if !info.Supports(a) || info.Supports(b) {
		t.Fatal("Supports wrong")
	}
}

func TestDetect(t *testing.T) {
	ctx := context.Background()
	if i := Detect(ctx, "off"); i.Available || !strings.Contains(i.Problem, "off") {
		t.Fatalf("off = %+v", i)
	}
	if i := Detect(ctx, filepath.Join(t.TempDir(), "no-ffmpeg")); i.Available || i.Problem == "" {
		t.Fatalf("missing = %+v", i)
	}
}

// TestPresetsWithFFmpeg runs every preset on a synthetic 1080i MPEG-2 + AC-3
// clip, the format browsers can't play. It needs ffmpeg and ffprobe.
func TestPresetsWithFFmpeg(t *testing.T) {
	info := Detect(context.Background(), "ffmpeg")
	if !info.Available {
		t.Skip("ffmpeg not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}
	dir := t.TempDir()
	in := filepath.Join(dir, "in.ts")
	gen := exec.Command(info.Path(), "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=size=1920x1080:rate=25",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000", "-t", "2", "-c:v", "mpeg2video", "-flags", "+ilme+ildct",
		"-c:a", "ac3", "-f", "mpegts", in)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("make fixture: %v %s", err, out)
	}
	want := map[string]string{
		"remux":     "mpeg2video,1080|ac3",
		"audio-aac": "mpeg2video,1080|aac",
		"browser":   "h264,1080|aac",
		"h264-720p": "h264,720|aac",
		"h264-480p": "h264,480|aac",
	}
	for _, p := range Presets() {
		t.Run(p.Name, func(t *testing.T) {
			if !info.Supports(p) {
				t.Skipf("ffmpeg lacks %v", p.Needs)
			}
			src, err := os.Open(in)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = src.Close() }()
			var out, stderr bytes.Buffer
			cmd := exec.Command(info.Path(), p.Args()...)
			cmd.Stdin, cmd.Stdout, cmd.Stderr = src, &out, &stderr
			if err := cmd.Run(); err != nil {
				t.Fatalf("ffmpeg: %v %s", err, stderr.String())
			}
			outFile := filepath.Join(dir, p.Name+".ts")
			if err := os.WriteFile(outFile, out.Bytes(), 0o600); err != nil {
				t.Fatal(err)
			}
			probe, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_name,height", "-of", "json", outFile).Output()
			if err != nil {
				t.Fatal(err)
			}
			var v struct {
				Streams []struct {
					Codec  string `json:"codec_name"`
					Height int    `json:"height"`
				} `json:"streams"`
			}
			if err := json.Unmarshal(probe, &v); err != nil {
				t.Fatal(err)
			}
			var parts []string
			for _, s := range v.Streams {
				if s.Height > 0 {
					parts = append(parts, fmt.Sprintf("%s,%d", s.Codec, s.Height))
				} else {
					parts = append(parts, s.Codec)
				}
			}
			got := strings.Join(parts, "|")
			if got != want[p.Name] {
				t.Errorf("streams = %q, want %q", got, want[p.Name])
			}
		})
	}
}
