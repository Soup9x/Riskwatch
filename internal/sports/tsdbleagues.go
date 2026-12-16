package sports

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Soup9x/Riskwatch/internal/search"
)

// tsdbLeagueCache keeps TheSportsDB's league list for a day.
type tsdbLeagueCache struct {
	mu   sync.Mutex
	at   time.Time
	list []tsdbListedLeague
}

const tsdbLeaguesTTL = 24 * time.Hour

// LeagueSearch is the result of SearchTheSportsDBLeagues.
type LeagueSearch struct {
	Items []CatalogItem `json:"items"`
	// Limited is true when TheSportsDB returned only a short list (the free
	// key lists about ten leagues), so the catalog is all there is.
	Limited bool `json:"limited"`
}

// SearchTheSportsDBLeagues finds TheSportsDB leagues by name: the catalog's
// first, then TheSportsDB's own list of every league (needs a personal key
// for more than a handful). A failure to fetch the list still returns the
// catalog matches, with Limited set.
func (s *Service) SearchTheSportsDBLeagues(ctx context.Context, q string) LeagueSearch {
	words := search.Tokens(q)
	match := func(c CatalogItem, alt string) bool {
		text := strings.ToLower(c.Name + " " + c.Abbreviation + " " + c.Sport + " " + alt)
		for _, w := range words {
			if !strings.Contains(text, w) {
				return false
			}
		}
		return true
	}
	var out LeagueSearch
	seen := map[string]bool{}
	for _, c := range Catalog {
		if c.Source == SourceTheSportsDB && match(c, "") {
			seen[c.SourceKey] = true
			out.Items = append(out.Items, c)
		}
	}
	t, _ := s.Providers[SourceTheSportsDB].(*TheSportsDB)
	if t == nil {
		out.Limited = true
		return out
	}
	all, err := t.allLeagues(ctx)
	if err != nil {
		s.log.Warn("TheSportsDB league list", "err", err)
	}
	out.Limited = len(all) < 100
	for _, l := range all {
		if len(out.Items) >= 50 {
			break
		}
		if !seen[l.SourceKey] && match(l.CatalogItem, l.alternate) {
			seen[l.SourceKey] = true
			out.Items = append(out.Items, l.CatalogItem)
		}
	}
	return out
}

type tsdbListedLeague struct {
	CatalogItem
	alternate string
}

func (t *TheSportsDB) allLeagues(ctx context.Context) ([]tsdbListedLeague, error) {
	t.cache.mu.Lock()
	defer t.cache.mu.Unlock()
	if !t.cache.at.IsZero() && time.Since(t.cache.at) < tsdbLeaguesTTL {
		return t.cache.list, nil
	}
	key := t.APIKey
	if key == "" {
		key = TheSportsDBFreeKey
	}
	var body struct {
		Leagues []struct {
			ID        flexString `json:"idLeague"`
			Name      flexString `json:"strLeague"`
			Sport     flexString `json:"strSport"`
			Alternate flexString `json:"strLeagueAlternate"`
		} `json:"leagues"`
	}
	u := strings.TrimRight(t.BaseURL, "/") + "/" + url.PathEscape(key) + "/all_leagues.php"
	if err := getJSON(ctx, t.HTTP, u, &body); err != nil {
		return t.cache.list, fmt.Errorf("TheSportsDB leagues: %w", err)
	}
	list := make([]tsdbListedLeague, 0, len(body.Leagues))
	for _, l := range body.Leagues {
		if l.ID == "" || l.Name == "" || strings.HasPrefix(string(l.Name), "_") {
			continue // "_Defunct ..." and "_No League" are TheSportsDB's bins
		}
		list = append(list, tsdbListedLeague{
			CatalogItem: CatalogItem{Source: SourceTheSportsDB, SourceKey: string(l.ID), Name: string(l.Name),
				Sport: string(l.Sport), Kind: KindOfSport(string(l.Sport))},
			alternate: string(l.Alternate),
		})
	}
	t.cache.list, t.cache.at = list, time.Now()
	return list, nil
}

// KindOfSport guesses a league's kind from TheSportsDB's sport name.
func KindOfSport(sport string) Kind {
	switch strings.ToLower(sport) {
	case "motorsport":
		return KindMotorsport
	case "soccer", "basketball", "ice hockey", "american football", "baseball", "rugby", "australian football",
		"handball", "volleyball", "cricket", "field hockey", "netball", "gaelic football", "hurling", "lacrosse",
		"water polo", "futsal", "esports":
		return KindTeam
	}
	return KindOther
}
