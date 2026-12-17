// Package outputs renders what IPTV clients consume: the channel lineup as
// an M3U playlist, the guide as XMLTV, and the JSON documents of the
// HDHomeRun and Xtream Codes APIs. HTTP handling lives in the server package.
package outputs

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/xml"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/Soup9x/Riskwatch/internal/epg"
)

// Channel is one channel of the lineup.
type Channel struct {
	ID      int64
	Number  int // the channel's number, or one assigned after the highest
	Name    string
	GroupID int64
	Group   string
	Logo    string
}

// XMLTVID is the channel id used in both the playlist and the guide, so
// clients always pair them.
func (c Channel) XMLTVID() string { return "riskwatch." + strconv.FormatInt(c.ID, 10) }

// Lineup returns enabled channels that have at least one active stream
// (or are RedZone channels, which play other channels), in
// number order. Channels without a number get numbers after the highest one,
// in name order, so every output has a stable guide number. Automatic event
// channels are listed only inside their window around the event (at now).
func Lineup(ctx context.Context, db *sql.DB, now time.Time) ([]Channel, error) {
	now = now.UTC()
	rows, err := db.QueryContext(ctx, `SELECT c.id, c.number, c.name, COALESCE(c.group_id, 0), COALESCE(g.name, ''),
		COALESCE(NULLIF(c.logo_url, ''), (SELECT s.tvg_logo FROM channel_streams cs JOIN streams s ON s.id = cs.stream_id
			WHERE cs.channel_id = c.id AND s.removed_at IS NULL AND s.tvg_logo <> '' ORDER BY cs.priority LIMIT 1), '')
		FROM channels c LEFT JOIN channel_groups g ON g.id = c.group_id LEFT JOIN channel_auto ca ON ca.channel_id = c.id
		WHERE c.enabled = ? AND (EXISTS (SELECT 1 FROM channel_streams cs JOIN streams s ON s.id = cs.stream_id
			JOIN providers p ON p.id = s.provider_id WHERE cs.channel_id = c.id AND s.removed_at IS NULL AND p.enabled = ?)
			OR EXISTS (SELECT 1 FROM redzone_channels rz WHERE rz.channel_id = c.id))
		AND (ca.active_from IS NULL OR ca.active_from <= ?) AND (ca.active_until IS NULL OR ca.active_until > ?)
		ORDER BY CASE WHEN c.number IS NULL THEN 1 ELSE 0 END, c.number, LOWER(c.name), c.id`, true, true, now, now)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Channel{}
	highest := 0
	for rows.Next() {
		var (
			c   Channel
			num sql.NullInt64
		)
		if err := rows.Scan(&c.ID, &num, &c.Name, &c.GroupID, &c.Group, &c.Logo); err != nil {
			return nil, err
		}
		if num.Valid {
			c.Number = int(num.Int64)
			highest = max(highest, c.Number)
		} else {
			highest++
			c.Number = highest
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// clean makes a value safe inside an #EXTINF attribute or title.
func clean(s string) string {
	s = strings.NewReplacer("\r", " ", "\n", " ", `"`, "'").Replace(s)
	return strings.TrimSpace(s)
}

// WriteM3U writes an extended M3U playlist. streamURL returns a channel's
// stream URL; guideURL (may be empty) is advertised as url-tvg.
func WriteM3U(w io.Writer, chans []Channel, guideURL string, streamURL func(Channel) string) error {
	bw := bufio.NewWriter(w)
	if guideURL != "" {
		fmt.Fprintf(bw, "#EXTM3U url-tvg=%q x-tvg-url=%q\n", guideURL, guideURL)
	} else {
		_, _ = bw.WriteString("#EXTM3U\n")
	}
	for _, c := range chans {
		fmt.Fprintf(bw, "#EXTINF:-1 tvg-id=\"%s\" tvg-name=\"%s\" tvg-logo=\"%s\" tvg-chno=\"%d\" channel-number=\"%d\" group-title=\"%s\",%s\n%s\n",
			c.XMLTVID(), clean(c.Name), clean(c.Logo), c.Number, c.Number, clean(c.Group), clean(c.Name), streamURL(c))
	}
	return bw.Flush()
}

// XMLTVTime formats a time as XMLTV expects.
func XMLTVTime(t time.Time) string { return t.UTC().Format("20060102150405 -0700") }

type xIcon struct {
	Src string `xml:"src,attr"`
}

type xText struct {
	Lang  string `xml:"lang,attr,omitempty"`
	Value string `xml:",chardata"`
}

type xChannel struct {
	XMLName xml.Name `xml:"channel"`
	ID      string   `xml:"id,attr"`
	Names   []xText  `xml:"display-name"`
	Icon    *xIcon   `xml:"icon"`
}

type xEpisode struct {
	System string `xml:"system,attr"`
	Value  string `xml:",chardata"`
}

type xProgramme struct {
	XMLName    xml.Name  `xml:"programme"`
	Start      string    `xml:"start,attr"`
	Stop       string    `xml:"stop,attr"`
	Channel    string    `xml:"channel,attr"`
	Title      xText     `xml:"title"`
	SubTitle   *xText    `xml:"sub-title"`
	Desc       *xText    `xml:"desc"`
	Categories []xText   `xml:"category"`
	Episode    *xEpisode `xml:"episode-num"`
	Icon       *xIcon    `xml:"icon"`
	New        *struct{} `xml:"new"`
}

// GuideExporter streams programmes for channel ids (epg.Store.Export).
type GuideExporter func(ctx context.Context, ids []int64, from, to time.Time, fn func(epg.ExportChannel) error) error

// WriteXMLTV streams an XMLTV document of the lineup and its programmes
// between from and to. Memory stays flat: programmes are written as each
// batch of channels is read. icon (may be nil) rewrites programme image
// URLs; an empty result leaves the icon out. Channel icons are c.Logo as
// given.
func WriteXMLTV(ctx context.Context, w io.Writer, chans []Channel, from, to time.Time, export GuideExporter, icon func(string) string) error {
	bw := bufio.NewWriterSize(w, 64*1024)
	_, _ = bw.WriteString(xml.Header + `<!DOCTYPE tv SYSTEM "xmltv.dtd">` + "\n" + `<tv generator-info-name="Riskwatch">` + "\n")
	enc := xml.NewEncoder(bw)
	enc.Indent("  ", "  ")
	ids := make([]int64, len(chans))
	byID := make(map[int64]Channel, len(chans))
	for i, c := range chans {
		ids[i] = c.ID
		byID[c.ID] = c
		xc := xChannel{ID: c.XMLTVID(), Names: []xText{{Value: c.Name}, {Value: strconv.Itoa(c.Number)}}}
		if c.Logo != "" {
			xc.Icon = &xIcon{Src: c.Logo}
		}
		if err := enc.Encode(xc); err != nil {
			return err
		}
	}
	err := export(ctx, ids, from, to, func(ec epg.ExportChannel) error {
		c := byID[ec.ChannelID]
		for _, p := range ec.Programmes {
			xp := xProgramme{Start: XMLTVTime(p.Start), Stop: XMLTVTime(p.Stop), Channel: c.XMLTVID(), Title: xText{Value: p.Title}}
			if p.SubTitle != "" {
				xp.SubTitle = &xText{Value: p.SubTitle}
			}
			if p.Description != "" {
				xp.Desc = &xText{Value: p.Description}
			}
			for _, cat := range p.Categories {
				xp.Categories = append(xp.Categories, xText{Value: cat})
			}
			if p.Episode != "" {
				xp.Episode = &xEpisode{System: "onscreen", Value: p.Episode}
			}
			src := p.IconURL
			if icon != nil && src != "" {
				src = icon(src)
			}
			if src != "" {
				xp.Icon = &xIcon{Src: src}
			}
			if p.New {
				xp.New = &struct{}{}
			}
			if err := enc.Encode(xp); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := enc.Flush(); err != nil {
		return err
	}
	_, _ = bw.WriteString("\n</tv>\n")
	return bw.Flush()
}
