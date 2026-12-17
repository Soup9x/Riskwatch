package quality

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The fixtures are FFmpeg test patterns (testsrc2), 1.5-2 s each.
func TestAnalyzerFixtures(t *testing.T) {
	tests := []struct {
		file, label, codec string
		w, h               int
		interlaced         bool
		audio              []string
		rank               int
	}{
		{"h264_1080p60.ts", "1080p60", "H.264", 1920, 1080, false, []string{"AAC"}, 35},
		{"h264_720p30.ts", "720p30", "H.264", 1280, 720, false, []string{"AC-3"}, 20},
		{"h264_1080i.ts", "1080i", "H.264", 1920, 1080, true, []string{}, 30},
		{"hevc_1080p25.ts", "1080p25", "HEVC", 1920, 1080, false, []string{}, 30},
		{"mpeg2_480i.ts", "480i", "MPEG-2", 704, 480, true, []string{"MP2"}, 10},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			b, err := os.ReadFile(filepath.Join("testdata", tt.file))
			if err != nil {
				t.Fatal(err)
			}
			a := NewAnalyzer()
			// Odd chunk sizes: packets split across writes.
			for len(b) > 0 {
				n := min(len(b), 1000)
				_, _ = a.Write(b[:n])
				b = b[n:]
			}
			in, ok := a.Result()
			if !ok {
				t.Fatal("no result")
			}
			if in.Label != tt.label || in.Codec != tt.codec || in.Width != tt.w || in.Height != tt.h || in.Interlaced != tt.interlaced {
				t.Errorf("got %+v", in)
			}
			if !slices.Equal(in.Audio, tt.audio) {
				t.Errorf("audio %v, want %v", in.Audio, tt.audio)
			}
			if in.BitrateKbps <= 0 {
				t.Errorf("bitrate %d", in.BitrateKbps)
			}
			if in.Rank() != tt.rank {
				t.Errorf("rank %d, want %d", in.Rank(), tt.rank)
			}
			t.Logf("%+v", in)
		})
	}
}

func TestAnalyzerGarbage(t *testing.T) {
	a := NewAnalyzer()
	junk := make([]byte, 50000)
	for i := range junk {
		junk[i] = byte(i * 7)
	}
	_, _ = a.Write(junk)
	if _, ok := a.Result(); ok {
		t.Fatal("result from garbage")
	}
}

func TestLabels(t *testing.T) {
	tests := []struct {
		in   Info
		want string
		rank int
	}{
		{Info{Height: 1088, FPS: 59.94}, "1080p60", 35},
		{Info{Height: 720, FPS: 59.94}, "720p60", 25},
		{Info{Height: 2160, FPS: 50}, "2160p50", 55},
		{Info{Height: 544, FPS: 25}, "540p25", 10},
		{Info{Height: 1080, Interlaced: true, FPS: 29.97}, "1080i", 30},
		{Info{Height: 404, FPS: 30}, "360p30", 0},
		{Info{Height: 720}, "720p", 20},
		{Info{}, "", Unknown},
	}
	for _, tt := range tests {
		if got := tt.in.label(); got != tt.want {
			t.Errorf("%+v: label %q, want %q", tt.in, got, tt.want)
		}
		if got := tt.in.Rank(); got != tt.rank {
			t.Errorf("%+v: rank %d, want %d", tt.in, got, tt.rank)
		}
	}
}
