// Package transcode describes the optional FFmpeg presets. FFmpeg reads the
// channel's MPEG-TS from stdin and writes MPEG-TS to stdout, so it never sees
// a provider URL or credential. The stream proxy runs one FFmpeg per
// (channel, preset) and shares its output between viewers.
package transcode

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// Original is the name used for "no transcoding" in URLs and settings.
const Original = "original"

// Preset is one FFmpeg recipe.
type Preset struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Description string `json:"description"`
	// Heavy presets re-encode video and cost real CPU.
	Heavy bool `json:"heavy"`
	// Needs lists the FFmpeg encoders the preset uses.
	Needs []string `json:"needs"`
	out   []string
}

// Common input and output options. Input is the relay's TS on stdin; corrupt
// packets are dropped and timestamps regenerated so provider glitches and
// failovers don't stop FFmpeg.
var (
	inputArgs  = []string{"-hide_banner", "-loglevel", "error", "-fflags", "+genpts+discardcorrupt", "-f", "mpegts", "-i", "pipe:0"}
	outputArgs = []string{"-f", "mpegts", "-mpegts_flags", "+resend_headers", "-muxdelay", "0", "pipe:1"}
	firstAV    = []string{"-map", "0:v:0?", "-map", "0:a:0?"}
)

func x264(height, kbps int) []string {
	return []string{
		"-c:v", "libx264", "-preset", "veryfast", "-profile:v", "high", "-pix_fmt", "yuv420p",
		// Deinterlace only frames flagged interlaced (MPEG-2 sport is often 1080i),
		// and never upscale.
		"-vf", fmt.Sprintf("yadif=deint=interlaced,scale=-2:'min(%d,ih)'", height),
		"-crf", "23", "-maxrate", fmt.Sprintf("%dk", kbps), "-bufsize", fmt.Sprintf("%dk", 2*kbps),
		"-g", "50", "-sc_threshold", "0",
	}
}

var aacStereo = []string{"-c:a", "aac", "-b:a", "160k", "-ac", "2"}

func join(parts ...[]string) []string { return slices.Concat(parts...) }

var presets = []Preset{
	{Name: "remux", Label: "Clean up (no re-encode)",
		Description: "Copies video and audio into a fresh MPEG-TS with rebuilt timestamps. Fixes some stuttering or apps that reject a provider's stream. Almost no CPU.",
		out:         join(firstAV, []string{"-c", "copy"})},
	{Name: "audio-aac", Label: "Fix audio (AAC)", Needs: []string{"aac"},
		Description: "Keeps the video, converts audio (AC-3, E-AC-3, MP2) to stereo AAC. Fixes silent or refused playback in browsers and some TVs. Light CPU.",
		out:         join(firstAV, []string{"-c:v", "copy"}, aacStereo)},
	{Name: "browser", Label: "Browser-safe H.264 (up to 1080p)", Heavy: true, Needs: []string{"libx264", "aac"},
		Description: "Re-encodes to H.264 + AAC, which every browser plays. For MPEG-2 or H.265 channels. Heavy CPU: about one core per channel.",
		out:         join(firstAV, x264(1080, 8000), aacStereo)},
	{Name: "h264-720p", Label: "H.264 720p", Heavy: true, Needs: []string{"libx264", "aac"},
		Description: "Re-encodes to 720p H.264 + AAC (about 3.5 Mbit/s) for slower connections or remote viewing.",
		out:         join(firstAV, x264(720, 3500), aacStereo)},
	{Name: "h264-480p", Label: "H.264 480p (mobile)", Heavy: true, Needs: []string{"libx264", "aac"},
		Description: "Re-encodes to 480p H.264 + AAC (about 1.5 Mbit/s) for phones and poor connections.",
		out:         join(firstAV, x264(480, 1500), aacStereo)},
}

// Presets returns every preset in display order.
func Presets() []Preset {
	out := make([]Preset, len(presets))
	copy(out, presets)
	return out
}

// Get returns a preset by name.
func Get(name string) (Preset, bool) {
	for _, p := range presets {
		if p.Name == name {
			return p, true
		}
	}
	return Preset{}, false
}

// Args returns FFmpeg's arguments (without the program name).
func (p Preset) Args() []string { return join(inputArgs, p.out, outputArgs) }

// Info describes the FFmpeg found at start-up.
type Info struct {
	Available bool     `json:"available"`
	Version   string   `json:"version"`
	Encoders  []string `json:"encoders"`
	// Problem explains why FFmpeg isn't available, for the UI.
	Problem string `json:"problem"`
	path    string
}

// Path is the FFmpeg executable ("" when unavailable).
func (i Info) Path() string { return i.path }

// Supports reports whether every encoder a preset needs is present.
func (i Info) Supports(p Preset) bool {
	if !i.Available {
		return false
	}
	for _, e := range p.Needs {
		if !slices.Contains(i.Encoders, e) {
			return false
		}
	}
	return true
}

// Detect looks for FFmpeg. path is a command name or file; "" or "off"
// disables transcoding.
func Detect(ctx context.Context, path string) Info {
	if path == "" || strings.EqualFold(path, "off") || strings.EqualFold(path, "none") {
		return Info{Problem: "Transcoding is turned off (RISKWATCH_FFMPEG_PATH=off)."}
	}
	full, err := exec.LookPath(path)
	if err != nil {
		return Info{Problem: "FFmpeg was not found. Use the riskwatch FFmpeg image (see README) or set RISKWATCH_FFMPEG_PATH to its path."}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ver, err := exec.CommandContext(ctx, full, "-hide_banner", "-version").Output() //nolint:gosec // admin-configured binary
	if err != nil {
		return Info{Problem: "FFmpeg was found but could not be run: " + err.Error()}
	}
	info := Info{Available: true, path: full, Encoders: []string{}}
	if line, _, _ := strings.Cut(string(ver), "\n"); line != "" {
		info.Version = strings.TrimSpace(strings.TrimPrefix(strings.SplitN(line, " Copyright", 2)[0], "ffmpeg version "))
	}
	enc, err := exec.CommandContext(ctx, full, "-hide_banner", "-encoders").Output() //nolint:gosec // as above
	if err == nil {
		info.Encoders = parseEncoders(enc)
	}
	return info
}

// parseEncoders picks the encoders presets care about out of
// `ffmpeg -encoders` output (" V....D libx264  description").
func parseEncoders(out []byte) []string {
	want := map[string]bool{}
	for _, p := range presets {
		for _, e := range p.Needs {
			want[e] = true
		}
	}
	found := []string{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) >= 2 && len(f[0]) == 6 && want[f[1]] && !slices.Contains(found, f[1]) {
			found = append(found, f[1])
		}
	}
	slices.Sort(found)
	return found
}
