package stream

import (
	"context"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/events"
)

func TestPlan(t *testing.T) {
	up := &endless{}
	srv := httptest.NewServer(up)
	defer srv.Close()
	// Provider 7 allows two connections (like Nolan's); channel 4 falls
	// back to provider 8, which has no limit; channel 5 has no streams.
	src := func(id, provider int64, limit int) Source {
		return Source{StreamID: id, ProviderID: provider, ProviderName: fmt.Sprintf("P%d", provider), MaxConnections: limit,
			URL: fmt.Sprintf("%s/%d.ts", srv.URL, id)}
	}
	res := fakeResolver{
		1: {src(1, 7, 2)},
		2: {src(2, 7, 2)},
		3: {src(3, 7, 2)},
		4: {src(4, 7, 2), src(14, 8, 0)},
		5: {},
	}
	m := newTestManager(t, res, events.New(10, nil))
	defer m.Close()
	m.opt.Linger = time.Hour

	// Someone else (user 2) watches channel 1.
	other, err := m.Open(context.Background(), 1, viewerFor(2))
	if err != nil {
		t.Fatal(err)
	}
	readSome(t, other, 10_000)

	statuses := func(p Plan) string {
		s := ""
		for _, tl := range p.Tiles {
			s += fmt.Sprintf("%d:%s/P%d ", tl.ID, tl.Status, tl.ProviderID)
		}
		return s
	}
	for _, tc := range []struct {
		name   string
		limit  int
		tiles  []PlanTile
		drop   []int64
		fits   bool
		want   string
		inUse7 int
		user   int
	}{
		{"share an open connection", 0, []PlanTile{{ID: 1}}, nil, true, "1:shared/P7 ", 1, 1},
		{"one new connection fits", 0, []PlanTile{{ID: 1}, {ID: 2}}, nil, true, "1:shared/P7 2:new/P7 ", 2, 2},
		{"third connection is blocked", 0, []PlanTile{{ID: 1}, {ID: 2}, {ID: 3}}, nil, false, "1:shared/P7 2:new/P7 3:blocked/P7 ", 2, 3},
		{"fails over to an unlimited provider", 0, []PlanTile{{ID: 2}, {ID: 4}}, nil, true, "2:new/P7 4:new/P8 ", 2, 2},
		{"same channel twice opens one connection", 0, []PlanTile{{ID: 2}, {ID: 2}}, nil, true, "2:new/P7 2:shared/P7 ", 2, 2},
		{"no streams", 0, []PlanTile{{ID: 5}}, nil, false, "5:unavailable/P0 ", 1, 0},
		{"user limit", 1, []PlanTile{{ID: 1}, {ID: 4}}, nil, false, "1:shared/P7 4:new/P7 ", 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := m.Plan(context.Background(), 1, tc.limit, tc.tiles, tc.drop)
			if err != nil {
				t.Fatal(err)
			}
			if p.Fits != tc.fits || statuses(p) != tc.want || p.UserStreams != tc.user {
				t.Errorf("plan = fits %v %q user %d, want %v %q user %d", p.Fits, statuses(p), p.UserStreams, tc.fits, tc.want, tc.user)
			}
			for _, pp := range p.Providers {
				if pp.ID == 7 && pp.InUse != tc.inUse7 {
					t.Errorf("provider 7 in use = %d, want %d", pp.InUse, tc.inUse7)
				}
			}
		})
	}

	// User 1 plays channel 2: provider 7 is full. Adding 3 doesn't fit,
	// replacing 2 with 3 does.
	mine, err := m.Open(context.Background(), 2, viewerFor(1))
	if err != nil {
		t.Fatal(err)
	}
	readSome(t, mine, 10_000)
	p, _ := m.Plan(context.Background(), 1, 0, []PlanTile{{ID: 2, Held: true}, {ID: 3}}, nil)
	if p.Fits || statuses(p) != "2:playing/P7 3:blocked/P7 " || p.UserStreams != 2 {
		t.Errorf("add = %v %q %d", p.Fits, statuses(p), p.UserStreams)
	}
	p, _ = m.Plan(context.Background(), 1, 0, []PlanTile{{ID: 3}}, []int64{2})
	if !p.Fits || statuses(p) != "3:new/P7 " || p.UserStreams != 1 {
		t.Errorf("replace = %v %q %d", p.Fits, statuses(p), p.UserStreams)
	}
	// When the other viewer leaves, channel 1's lingering connection is free.
	other.Close()
	p, _ = m.Plan(context.Background(), 1, 0, []PlanTile{{ID: 2, Held: true}, {ID: 3}}, nil)
	if !p.Fits || statuses(p) != "2:playing/P7 3:new/P7 " {
		t.Errorf("after other left = %v %q", p.Fits, statuses(p))
	}
	mine.Close()
	if up.conns.Load() != 2 {
		t.Errorf("Plan opened connections: %d", up.conns.Load())
	}
}
