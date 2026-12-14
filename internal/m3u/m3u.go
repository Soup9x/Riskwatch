// Package m3u is a streaming parser for extended M3U playlists (#EXTM3U with
// #EXTINF attributes such as tvg-id, tvg-logo and group-title).
//
// Playlists can hold tens of thousands of entries, so Parse reads line by
// line and hands each entry to a callback instead of building a slice.
package m3u

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Entry is one playlist item.
type Entry struct {
	Name       string // display name after the comma in #EXTINF
	URL        string
	TvgID      string
	TvgName    string
	TvgLogo    string
	TvgChno    string
	GroupTitle string
	// Attrs holds every #EXTINF attribute, lower-cased keys.
	Attrs map[string]string
}

// maxLine bounds a single line; anything longer is treated as corrupt input.
const maxLine = 1 << 20

// ErrNotM3U is returned when the input has no #EXTM3U header and no #EXTINF
// lines, e.g. an HTML error page served with a 200 status.
var ErrNotM3U = errors.New("not an M3U playlist")

// Parse reads an M3U playlist from r and calls fn for each entry with a URL.
// Returning an error from fn stops parsing and returns that error.
func Parse(r io.Reader, fn func(Entry) error) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), maxLine)

	var (
		cur      *Entry
		extgrp   string
		lineNo   int
		sawM3U   bool
		sawEntry bool
	)
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if lineNo == 1 {
			line = strings.TrimPrefix(line, "\ufeff")
		}
		switch {
		case line == "":
			continue
		case hasPrefixFold(line, "#EXTM3U"):
			sawM3U = true
		case hasPrefixFold(line, "#EXTINF:"):
			e := parseExtinf(line[len("#EXTINF:"):])
			cur = &e
			extgrp = ""
			sawEntry = true
		case hasPrefixFold(line, "#EXTGRP:"):
			extgrp = strings.TrimSpace(line[len("#EXTGRP:"):])
		case strings.HasPrefix(line, "#"):
			// Other directives (#EXTVLCOPT, #KODIPROP, comments) are ignored.
		default:
			if !sawM3U && !sawEntry {
				return ErrNotM3U
			}
			e := Entry{}
			if cur != nil {
				e = *cur
			}
			e.URL = line
			if e.GroupTitle == "" {
				e.GroupTitle = extgrp
			}
			if e.Name == "" {
				e.Name = e.TvgName
			}
			if e.Name == "" {
				e.Name = line
			}
			cur, extgrp = nil, ""
			if err := fn(e); err != nil {
				return err
			}
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("m3u line %d: %w", lineNo+1, err)
	}
	if !sawM3U && !sawEntry {
		return ErrNotM3U
	}
	return nil
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

// parseExtinf parses `-1 key="v" key2="v2",Display Name`. The name starts
// after the first comma outside quotes.
func parseExtinf(s string) Entry {
	e := Entry{Attrs: map[string]string{}}
	i := 0
	// Skip the duration.
	for i < len(s) && s[i] != ' ' && s[i] != '\t' && s[i] != ',' {
		i++
	}
	for i < len(s) {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			break
		}
		if s[i] == ',' {
			e.Name = strings.TrimSpace(s[i+1:])
			break
		}
		// Read key up to '='.
		start := i
		for i < len(s) && s[i] != '=' && s[i] != ' ' && s[i] != ',' {
			i++
		}
		key := strings.ToLower(s[start:i])
		if i >= len(s) || s[i] != '=' {
			continue // bare token; ignore
		}
		i++ // '='
		var val string
		if i < len(s) && (s[i] == '"' || s[i] == '\'') {
			q := s[i]
			i++
			start = i
			for i < len(s) && s[i] != q {
				i++
			}
			val = s[start:i]
			if i < len(s) {
				i++ // closing quote
			}
		} else {
			start = i
			for i < len(s) && s[i] != ' ' && s[i] != ',' {
				i++
			}
			val = s[start:i]
		}
		if key != "" {
			e.Attrs[key] = strings.TrimSpace(val)
		}
	}
	e.TvgID = e.Attrs["tvg-id"]
	e.TvgName = e.Attrs["tvg-name"]
	e.TvgLogo = e.Attrs["tvg-logo"]
	e.TvgChno = e.Attrs["tvg-chno"]
	if e.TvgChno == "" {
		e.TvgChno = e.Attrs["channel-number"]
	}
	e.GroupTitle = e.Attrs["group-title"]
	return e
}
