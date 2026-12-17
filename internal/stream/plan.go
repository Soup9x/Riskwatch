package stream

import (
	"context"
	"errors"
	"slices"
	"sort"
)

// PlanTile is one thing a browser wants to play: a channel (ID > 0) or a
// single provider stream (ID < 0, as the proxy keys feeds). Held means the
// browser is already playing it, so it already counts as a viewer.
type PlanTile struct {
	ID   int64
	Held bool
}

// Tile statuses in a plan.
const (
	// TilePlaying: the browser already plays it; nothing changes.
	TilePlaying = "playing"
	// TileShared: someone already watches it, so it joins that upstream
	// connection and opens no new one.
	TileShared = "shared"
	// TileNew: it opens a new upstream connection on ProviderID.
	TileNew = "new"
	// TileBlocked: every provider of it is at its connection limit.
	TileBlocked = "blocked"
	// TileUnavailable: it is disabled or has no active streams.
	TileUnavailable = "unavailable"
)

// PlannedTile is the outcome for one tile.
type PlannedTile struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Status       string `json:"status"`
	ProviderID   int64  `json:"provider_id"`
	ProviderName string `json:"provider_name"`
}

// PlannedProvider is a provider the plan touches, with its connections
// after the change.
type PlannedProvider struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Limit int    `json:"limit"` // 0 means unlimited
	InUse int    `json:"in_use"`
	// Channels are what hold its connections after the change.
	Channels []string `json:"channels"`
}

// Plan is what playing a set of tiles would take.
type Plan struct {
	// Fits is true when every tile can play within the provider and user
	// limits.
	Fits      bool              `json:"fits"`
	Tiles     []PlannedTile     `json:"tiles"`
	Providers []PlannedProvider `json:"providers"`
	// UserLimit is the caller's stream limit (0: unlimited); UserStreams is
	// how many streams they would watch after the change.
	UserLimit   int `json:"user_limit"`
	UserStreams int `json:"user_streams"`
}

type planRelay struct {
	name    string
	viewers int
	holding int64
	src     *Source
}

// Plan works out, without opening anything, whether a browser can play
// tiles: which join a connection that is already open (anyone's), which need
// a new one and on which provider, and whether a provider or the user's
// stream limit would be exceeded. drop lists tiles the browser stops
// playing as part of the change (a replaced tile), which frees their slots.
// Lingering relays without viewers count as free, as acquire hands them
// over. It mirrors Open's choices: the first source in failover order whose
// provider has room.
func (m *Manager) Plan(ctx context.Context, userID int64, maxStreams int, tiles []PlanTile, drop []int64) (Plan, error) {
	m.mu.Lock()
	relays := map[int64]*planRelay{}
	for k, r := range m.relays {
		if r.stopped {
			continue
		}
		pr := relays[k.channel]
		if pr == nil {
			pr = &planRelay{name: r.name}
			relays[k.channel] = pr
		}
		if k.preset == "" {
			pr.holding = r.holding
			if r.current != nil {
				s := *r.current
				s.URL = ""
				pr.src = &s
			}
		}
	}
	userStreams := 0
	for _, vw := range m.viewers {
		if vw.probe {
			continue
		}
		// Transcoders and RedZone relays (internal viewers) keep the
		// relays they read busy, but aren't anyone's streams.
		if pr := relays[vw.relay.channelID]; pr != nil {
			pr.viewers++
		}
		if !vw.internal && vw.v.UserID == userID {
			userStreams++
		}
	}
	m.mu.Unlock()

	for _, id := range drop {
		userStreams--
		if pr := relays[id]; pr != nil && pr.viewers > 0 {
			pr.viewers--
		}
	}

	p := Plan{Fits: true, UserLimit: maxStreams, Tiles: make([]PlannedTile, len(tiles))}
	// Relays that stay or will be joined keep their connection.
	for _, t := range tiles {
		if pr := relays[t.ID]; pr != nil {
			pr.viewers++
		}
	}
	providers := map[int64]*PlannedProvider{}
	note := func(s *Source) *PlannedProvider {
		pp := providers[s.ProviderID]
		if pp == nil {
			pp = &PlannedProvider{ID: s.ProviderID, Name: s.ProviderName, Limit: s.MaxConnections, Channels: []string{}}
			providers[s.ProviderID] = pp
		}
		return pp
	}
	for _, pr := range relays {
		if pr.viewers > 0 && pr.holding != 0 && pr.src != nil {
			pp := note(pr.src)
			pp.InUse++
			pp.Channels = append(pp.Channels, pr.name)
		}
	}
	planned := map[int64]int{} // new tile id -> index of the tile that opens it
	for i, t := range tiles {
		pt := PlannedTile{ID: t.ID}
		if pr := relays[t.ID]; pr != nil {
			pt.Name, pt.Status = pr.name, TileShared
			if t.Held {
				pt.Status = TilePlaying
			}
			if pr.src != nil {
				pt.ProviderID, pt.ProviderName = pr.src.ProviderID, pr.src.ProviderName
			}
		} else if j, ok := planned[t.ID]; ok {
			pt = p.Tiles[j]
			pt.Status = TileShared
		} else {
			name, sources, err := m.planSources(ctx, t.ID)
			switch {
			case errors.Is(err, ErrNotFound) || (err == nil && len(sources) == 0):
				pt.Status = TileUnavailable
				pt.Name = name
			case err != nil:
				return Plan{}, err
			default:
				pt.Name, pt.Status = name, TileBlocked
				for k := range sources {
					s := &sources[k]
					pp := note(s)
					if pt.ProviderID == 0 {
						pt.ProviderID, pt.ProviderName = s.ProviderID, s.ProviderName
					}
					if s.MaxConnections == 0 || pp.InUse < s.MaxConnections {
						pp.InUse++
						pp.Channels = append(pp.Channels, name)
						pt.Status, pt.ProviderID, pt.ProviderName = TileNew, s.ProviderID, s.ProviderName
						planned[t.ID] = i
						break
					}
				}
			}
		}
		// A held tile whose relay ended is no longer counted: playing it
		// again counts like a new one.
		if pt.Status != TilePlaying && pt.Status != TileUnavailable {
			userStreams++
		}
		if pt.Status == TileBlocked || pt.Status == TileUnavailable {
			p.Fits = false
		}
		p.Tiles[i] = pt
	}
	p.UserStreams = max(userStreams, 0)
	if maxStreams > 0 && p.UserStreams > maxStreams {
		p.Fits = false
	}
	p.Providers = make([]PlannedProvider, 0, len(providers))
	for _, pp := range providers {
		sort.Strings(pp.Channels)
		pp.Channels = slices.Compact(pp.Channels)
		p.Providers = append(p.Providers, *pp)
	}
	sort.Slice(p.Providers, func(i, j int) bool { return p.Providers[i].Name < p.Providers[j].Name })
	return p, nil
}

// planSources resolves a tile's sources; a directed channel's are those of
// the channel it would play now (none when there is no game).
func (m *Manager) planSources(ctx context.Context, id int64) (string, []Source, error) {
	if d := m.opt.Director; d != nil && id > 0 {
		name, ok, err := d.Directed(ctx, id)
		if err != nil {
			return "", nil, err
		}
		if ok {
			t := d.Preview(ctx, id)
			if t == 0 {
				return name, nil, nil
			}
			_, sources, err := m.opt.Resolver.ChannelSources(ctx, t)
			if errors.Is(err, ErrNotFound) {
				return name, nil, nil
			}
			return name, sources, err
		}
	}
	return m.opt.Resolver.ChannelSources(ctx, id)
}
