// Package activity keeps the streaming log (who watched what, from which
// app, IP and device), sums up each user's devices and spots accounts that
// stream from several places at once.
package activity

import (
	"regexp"
	"strings"
)

// Device is a readable guess at what a User-Agent is.
type Device struct {
	// App is the browser or player ("Chrome", "VLC", "TiviMate").
	App string `json:"app"`
	// OS is the system it runs on ("Windows", "Android TV"), "" if unknown.
	OS string `json:"os"`
	// Kind is browser, app or tv.
	Kind string `json:"kind"`
	// Label is "Chrome on Windows", "VLC", "Unknown device".
	Label string `json:"label"`
}

type rule struct {
	re   *regexp.Regexp
	name string
	kind string
}

// Players and apps first: many embed a browser engine and say "Chrome" too.
var apps = []rule{
	{regexp.MustCompile(`(?i)riskwatch-(apple|android)tv`), "Riskwatch", "tv"},
	{regexp.MustCompile(`(?i)tivimate`), "TiviMate", "app"},
	{regexp.MustCompile(`(?i)iptv ?smarters`), "IPTV Smarters", "app"},
	{regexp.MustCompile(`(?i)iptvnator`), "IPTVnator", "app"},
	{regexp.MustCompile(`(?i)\bkodi\b`), "Kodi", "app"},
	{regexp.MustCompile(`(?i)\bplex`), "Plex", "app"},
	{regexp.MustCompile(`(?i)jellyfin`), "Jellyfin", "app"},
	{regexp.MustCompile(`(?i)\bemby`), "Emby", "app"},
	{regexp.MustCompile(`(?i)channels ?dvr|com\.getchannels`), "Channels", "app"},
	{regexp.MustCompile(`(?i)\binfuse`), "Infuse", "app"},
	{regexp.MustCompile(`(?i)\bgse\b`), "GSE Smart IPTV", "app"},
	{regexp.MustCompile(`(?i)ott ?navigator`), "OTT Navigator", "app"},
	{regexp.MustCompile(`(?i)perfect ?player`), "Perfect Player", "app"},
	{regexp.MustCompile(`(?i)\bsparkle`), "Sparkle", "app"},
	{regexp.MustCompile(`(?i)\bvlc\b|libvlc`), "VLC", "app"},
	{regexp.MustCompile(`(?i)\bmpv\b`), "mpv", "app"},
	{regexp.MustCompile(`(?i)lavf|ffmpeg|ffprobe`), "FFmpeg", "app"},
	{regexp.MustCompile(`(?i)exoplayer`), "Android player", "app"},
	{regexp.MustCompile(`(?i)okhttp|dalvik`), "Android app", "app"},
	{regexp.MustCompile(`(?i)applecoremedia|appletv|\btvos\b`), "Apple player", "app"},
	{regexp.MustCompile(`(?i)\broku\b`), "Roku", "tv"},
	{regexp.MustCompile(`(?i)curl/|wget/|python-|go-http-client`), "Script", "app"},
	{regexp.MustCompile(`(?i)\bedg[ea]?/`), "Edge", "browser"},
	{regexp.MustCompile(`(?i)\bopr/|opera`), "Opera", "browser"},
	{regexp.MustCompile(`(?i)samsungbrowser`), "Samsung Internet", "browser"},
	{regexp.MustCompile(`(?i)firefox/|fxios/`), "Firefox", "browser"},
	{regexp.MustCompile(`(?i)chrome/|crios/|chromium/`), "Chrome", "browser"},
	{regexp.MustCompile(`(?i)version/[\d.]+.*safari/`), "Safari", "browser"},
}

var systems = []struct {
	re   *regexp.Regexp
	name string
	tv   bool
}{
	{regexp.MustCompile(`(?i)\baft[a-z]+\b|fire ?tv`), "Fire TV", true},
	{regexp.MustCompile(`(?i)android ?tv|\bbravia\b|shield android`), "Android TV", true},
	{regexp.MustCompile(`(?i)\btizen\b`), "Samsung TV", true},
	{regexp.MustCompile(`(?i)web0s|webos`), "LG TV", true},
	{regexp.MustCompile(`(?i)appletv|\btvos\b`), "Apple TV", true},
	{regexp.MustCompile(`(?i)\broku\b`), "Roku", true},
	{regexp.MustCompile(`(?i)\bipad\b`), "iPadOS", false},
	{regexp.MustCompile(`(?i)\biphone\b|\bios\b`), "iOS", false},
	{regexp.MustCompile(`(?i)android`), "Android", false},
	{regexp.MustCompile(`(?i)\bcros\b`), "ChromeOS", false},
	{regexp.MustCompile(`(?i)windows`), "Windows", false},
	{regexp.MustCompile(`(?i)mac ?os|macintosh|darwin`), "macOS", false},
	{regexp.MustCompile(`(?i)linux`), "Linux", false},
}

// ParseDevice reads a User-Agent. Casts have the user agent "cast".
func ParseDevice(ua string) Device {
	ua = strings.TrimSpace(ua)
	if ua == "" {
		return Device{Kind: "app", Label: "Unknown device"}
	}
	if ua == "cast" {
		return Device{App: "Cast", Kind: "tv", Label: "Cast to a TV"}
	}
	d := Device{Kind: "app"}
	for _, r := range apps {
		if r.re.MatchString(ua) {
			d.App, d.Kind = r.name, r.kind
			break
		}
	}
	for _, s := range systems {
		if s.re.MatchString(ua) {
			d.OS = s.name
			if s.tv && d.Kind != "browser" {
				d.Kind = "tv"
			}
			break
		}
	}
	switch {
	case d.App != "" && d.OS != "" && d.App != d.OS:
		d.Label = d.App + " on " + d.OS
	case d.App != "":
		d.Label = d.App
	case d.OS != "":
		d.Label = "App on " + d.OS
	default:
		name, _, _ := strings.Cut(ua, "/")
		name, _, _ = strings.Cut(name, " ")
		if len(name) > 30 {
			name = name[:30]
		}
		d.App, d.Label = name, name
	}
	return d
}
