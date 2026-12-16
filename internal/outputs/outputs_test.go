package outputs

import (
	"bytes"
	"context"
	"encoding/xml"
	"strings"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/epg"
)

func TestWriteM3U(t *testing.T) {
	chans := []Channel{{ID: 3, Number: 101, Name: "Sports \"One\"\nHD", Group: "Sports", Logo: "http://l.test/a.png"}}
	var b bytes.Buffer
	if err := WriteM3U(&b, chans, "http://h.test/g.xml", func(c Channel) string { return "http://h.test/s/3.ts" }); err != nil {
		t.Fatal(err)
	}
	want := "#EXTM3U url-tvg=\"http://h.test/g.xml\" x-tvg-url=\"http://h.test/g.xml\"\n" +
		"#EXTINF:-1 tvg-id=\"riskwatch.3\" tvg-name=\"Sports 'One' HD\" tvg-logo=\"http://l.test/a.png\" tvg-chno=\"101\" channel-number=\"101\" group-title=\"Sports\",Sports 'One' HD\n" +
		"http://h.test/s/3.ts\n"
	if b.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", b.String(), want)
	}
}

func TestWriteXMLTV(t *testing.T) {
	start := time.Date(2026, 3, 1, 19, 0, 0, 0, time.UTC)
	chans := []Channel{{ID: 1, Number: 5, Name: "A & B"}, {ID: 2, Number: 6, Name: "Empty"}}
	export := func(_ context.Context, ids []int64, _, _ time.Time, fn func(epg.ExportChannel) error) error {
		if len(ids) != 2 {
			t.Errorf("ids = %v", ids)
		}
		if err := fn(epg.ExportChannel{ChannelID: 1, Programmes: []epg.Programme{{Start: start, Stop: start.Add(time.Hour),
			Title: "Raptors <at> Hornets", Description: "NBA", Categories: []string{"Sports"}, New: true}}}); err != nil {
			return err
		}
		return fn(epg.ExportChannel{ChannelID: 2})
	}
	var b bytes.Buffer
	if err := WriteXMLTV(context.Background(), &b, chans, start, start.Add(time.Hour), export, nil); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{`<channel id="riskwatch.1">`, `<display-name>A &amp; B</display-name>`,
		`start="20260301190000 +0000"`, `<title>Raptors &lt;at&gt; Hornets</title>`, `<new></new>`, "</tv>"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	// It must be well-formed XML.
	dec := xml.NewDecoder(strings.NewReader(out))
	dec.Strict = false
	for {
		if _, err := dec.Token(); err != nil {
			if err.Error() != "EOF" {
				t.Fatalf("invalid XML: %v", err)
			}
			break
		}
	}
}
