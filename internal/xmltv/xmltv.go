// Package xmltv is a streaming parser for XMLTV guide files.
//
// Guide files can be hundreds of megabytes, so Parse decodes one <channel> or
// <programme> element at a time and hands it to a callback; memory use stays
// flat whatever the file size. Gzip-compressed input is detected and
// decompressed transparently.
package xmltv

import (
	"bufio"
	"compress/gzip"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// Channel is one <channel> element.
type Channel struct {
	ID           string
	DisplayNames []string
	Icon         string
}

// Programme is one <programme> element.
type Programme struct {
	Channel     string
	Start, Stop time.Time
	Title       string
	SubTitle    string
	Description string
	Categories  []string
	Episode     string // onscreen episode number if given, else xmltv_ns made readable
	Icon        string
	New         bool // <new/> or <premiere>
	Live        bool // <live/> (a common extension) or a "Live" category
}

// Handler receives parsed elements. Either func may be nil. Returning an error
// stops parsing and returns that error.
type Handler struct {
	Channel   func(Channel) error
	Programme func(Programme) error
}

// Stats counts what Parse saw.
type Stats struct {
	Channels   int
	Programmes int
	// Skipped counts programmes without a channel, title or valid start time.
	Skipped int
}

// ErrNotXMLTV is returned when the document's root element is not <tv>, e.g.
// an HTML error page served with a 200 status.
var ErrNotXMLTV = errors.New("not an XMLTV document")

// maxElement bounds one element's size so a corrupt file can't exhaust memory.
const maxElement = 1 << 20

type xChannel struct {
	ID           string  `xml:"id,attr"`
	DisplayNames []xText `xml:"display-name"`
	Icon         []xIcon `xml:"icon"`
}

type xText struct {
	Lang  string `xml:"lang,attr"`
	Value string `xml:",chardata"`
}

type xIcon struct {
	Src string `xml:"src,attr"`
}

type xEpisode struct {
	System string `xml:"system,attr"`
	Value  string `xml:",chardata"`
}

type xProgramme struct {
	Channel    string     `xml:"channel,attr"`
	Start      string     `xml:"start,attr"`
	Stop       string     `xml:"stop,attr"`
	Titles     []xText    `xml:"title"`
	SubTitles  []xText    `xml:"sub-title"`
	Descs      []xText    `xml:"desc"`
	Categories []xText    `xml:"category"`
	Episodes   []xEpisode `xml:"episode-num"`
	Icon       []xIcon    `xml:"icon"`
	New        *struct{}  `xml:"new"`
	Premiere   *xText     `xml:"premiere"`
	Live       *struct{}  `xml:"live"`
}

// Parse reads an XMLTV document (plain or gzip) from r and calls h for each
// channel and programme.
func Parse(r io.Reader, h Handler) (Stats, error) {
	var st Stats
	br := bufio.NewReaderSize(r, 64*1024)
	if magic, err := br.Peek(2); err == nil && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return st, fmt.Errorf("xmltv: gzip: %w", err)
		}
		defer func() { _ = gz.Close() }()
		br = bufio.NewReaderSize(gz, 64*1024)
	}

	lr := &limitedElementReader{r: br}
	dec := xml.NewDecoder(lr)
	dec.Strict = false
	dec.Entity = xml.HTMLEntity
	// XMLTV files are nearly always UTF-8; accept other declared charsets
	// byte-for-byte rather than failing the whole import.
	dec.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil }

	sawRoot := false
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return st, fmt.Errorf("xmltv: %w", err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if !sawRoot {
			if se.Name.Local != "tv" {
				return st, ErrNotXMLTV
			}
			sawRoot = true
			continue
		}
		lr.reset()
		switch se.Name.Local {
		case "channel":
			var xc xChannel
			if err := dec.DecodeElement(&xc, &se); err != nil {
				return st, fmt.Errorf("xmltv: channel: %w", err)
			}
			c, ok := xc.convert()
			if !ok {
				continue
			}
			st.Channels++
			if h.Channel != nil {
				if err := h.Channel(c); err != nil {
					return st, err
				}
			}
		case "programme":
			var xp xProgramme
			if err := dec.DecodeElement(&xp, &se); err != nil {
				return st, fmt.Errorf("xmltv: programme: %w", err)
			}
			p, ok := xp.convert()
			if !ok {
				st.Skipped++
				continue
			}
			st.Programmes++
			if h.Programme != nil {
				if err := h.Programme(p); err != nil {
					return st, err
				}
			}
		default:
			if err := dec.Skip(); err != nil {
				return st, fmt.Errorf("xmltv: %w", err)
			}
		}
	}
	if !sawRoot {
		return st, ErrNotXMLTV
	}
	return st, nil
}

// limitedElementReader fails if a single element grows beyond maxElement.
// Parse resets the count at the start of every top-level element.
type limitedElementReader struct {
	r io.Reader
	n int
}

func (l *limitedElementReader) reset() { l.n = 0 }

func (l *limitedElementReader) Read(p []byte) (int, error) {
	n, err := l.r.Read(p)
	l.n += n
	// The decoder reads ahead in 4 KiB chunks, so allow some slack.
	if l.n > maxElement+64*1024 {
		return n, fmt.Errorf("element larger than %d bytes", maxElement)
	}
	return n, err
}

func clean(s string) string { return strings.Join(strings.Fields(s), " ") }

func (xc xChannel) convert() (Channel, bool) {
	c := Channel{ID: strings.TrimSpace(xc.ID)}
	if c.ID == "" {
		return c, false
	}
	for _, d := range xc.DisplayNames {
		if v := clean(d.Value); v != "" {
			c.DisplayNames = append(c.DisplayNames, v)
		}
	}
	if len(xc.Icon) > 0 {
		c.Icon = strings.TrimSpace(xc.Icon[0].Src)
	}
	return c, true
}

func first(ts []xText) string {
	for _, t := range ts {
		if v := strings.TrimSpace(t.Value); v != "" {
			return v
		}
	}
	return ""
}

func (xp xProgramme) convert() (Programme, bool) {
	p := Programme{
		Channel:     strings.TrimSpace(xp.Channel),
		Title:       clean(first(xp.Titles)),
		SubTitle:    clean(first(xp.SubTitles)),
		Description: strings.TrimSpace(first(xp.Descs)),
		New:         xp.New != nil || xp.Premiere != nil,
		Live:        xp.Live != nil,
	}
	start, err := ParseTime(xp.Start)
	if err != nil || p.Channel == "" || p.Title == "" {
		return p, false
	}
	p.Start = start
	if stop, err := ParseTime(xp.Stop); err == nil && stop.After(start) {
		p.Stop = stop
	}
	for _, c := range xp.Categories {
		if v := clean(c.Value); v != "" {
			p.Categories = append(p.Categories, v)
			if strings.EqualFold(v, "live") {
				p.Live = true
			}
		}
	}
	p.Episode = episode(xp.Episodes)
	if len(xp.Icon) > 0 {
		p.Icon = strings.TrimSpace(xp.Icon[0].Src)
	}
	return p, true
}

// episode prefers an onscreen number and otherwise turns xmltv_ns
// ("1.4.0/1", zero-based) into "S2 E5".
func episode(eps []xEpisode) string {
	var ns string
	for _, e := range eps {
		v := strings.TrimSpace(e.Value)
		switch strings.ToLower(e.System) {
		case "onscreen":
			if v != "" {
				return v
			}
		case "xmltv_ns":
			ns = v
		}
	}
	if ns == "" {
		return ""
	}
	parts := strings.Split(ns, ".")
	var out []string
	labels := []string{"S", "E", "P"}
	for i, part := range parts {
		if i >= len(labels) {
			break
		}
		part = strings.TrimSpace(part)
		if j := strings.IndexByte(part, '/'); j >= 0 {
			part = strings.TrimSpace(part[:j])
		}
		var n int
		if _, err := fmt.Sscanf(part, "%d", &n); err != nil || part == "" {
			continue
		}
		if i == 2 {
			continue // part numbers are rarely useful in a guide
		}
		out = append(out, fmt.Sprintf("%s%d", labels[i], n+1))
	}
	return strings.Join(out, " ")
}

// ParseTime parses XMLTV times: "YYYYMMDDhhmmss +hhmm", with the seconds,
// minutes, hours and offset optional. A missing offset means UTC. The result
// is in UTC.
func ParseTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, errors.New("empty time")
	}
	digits, zone := s, ""
	if i := strings.IndexAny(s, " +-"); i >= 0 {
		digits, zone = s[:i], strings.TrimSpace(s[i:])
	}
	if len(digits) > 14 || len(digits) < 8 || len(digits)%2 != 0 {
		return time.Time{}, fmt.Errorf("bad time %q", s)
	}
	digits += "000000"[:14-len(digits)]
	t, err := time.Parse("20060102150405", digits)
	if err != nil {
		return time.Time{}, fmt.Errorf("bad time %q", s)
	}
	if zone != "" && !strings.EqualFold(zone, "UTC") && !strings.EqualFold(zone, "GMT") && zone != "Z" {
		off, err := parseOffset(zone)
		if err != nil {
			return time.Time{}, fmt.Errorf("bad time zone in %q", s)
		}
		t = t.Add(-off)
	}
	return t.UTC(), nil
}

func parseOffset(z string) (time.Duration, error) {
	if len(z) == 6 && z[3] == ':' {
		z = z[:3] + z[4:]
	}
	if len(z) != 5 || (z[0] != '+' && z[0] != '-') {
		return 0, errors.New("bad offset")
	}
	var h, m int
	if _, err := fmt.Sscanf(z[1:], "%02d%02d", &h, &m); err != nil || h > 14 || m > 59 {
		return 0, errors.New("bad offset")
	}
	d := time.Duration(h)*time.Hour + time.Duration(m)*time.Minute
	if z[0] == '-' {
		d = -d
	}
	return d, nil
}
