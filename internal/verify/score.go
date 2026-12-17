// Package verify checks that an event channel's streams play the game they
// are labelled with. Providers reuse numbered event slots and move games
// between them during the day, so a stream can play fine (good health
// score) while showing another game. A check reads a short sample of the
// stream's closed captions (package captions), counts the team, city and
// player names it hears for the expected game and for every other game on
// around the same time, and gives a verdict: match, wrong (another game's
// names, not this one's) or unknown (no captions, too few names, or both).
// Wrong streams go to the back of failover and show on the Fix page.
package verify

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode"
)

// Verdicts.
const (
	Match   = "match"
	Wrong   = "wrong"
	Unknown = "unknown"
)

// Reasons for an unknown verdict.
const (
	ReasonNoVideo    = "no_video"
	ReasonNoCaptions = "no_captions"
	ReasonFewNames   = "few_names"
	ReasonMixed      = "mixed"
)

// Team is one side of a game with the names captions may use.
type Team struct {
	ID        int64
	Name      string // full name, e.g. "Riverton Hawks"
	ShortName string // nickname, e.g. "Hawks"
	Location  string // e.g. "Riverton"
	Players   []string
}

// Game is a scheduled game.
type Game struct {
	EventID int64
	Title   string
	Teams   []Team
}

// Result is the outcome of scoring caption text.
type Result struct {
	Verdict string `json:"verdict"`
	Reason  string `json:"reason"`
	// Expected is the score of the game the stream is labelled with.
	Expected float64 `json:"expected_score"`
	// Detected is the best score of another game, DetectedEvent that game
	// (0 when none scored).
	Detected      float64 `json:"detected_score"`
	DetectedEvent int64   `json:"detected_event_id"`
	DetectedTitle string  `json:"detected_title"`
	// Heard lists the names that counted, most heard first.
	Heard []string `json:"heard"`
}

// Thresholds.
const (
	// minEvidence: below this, neither game was named enough to judge.
	minEvidence = 4.0
	// A wrong verdict needs another game at wrongScore and at least
	// wrongRatio times this game's score.
	wrongScore = 6.0
	wrongRatio = 3.0
	// A match needs matchRatio times the best other game.
	matchRatio = 2.0
	// Sure verdicts stop sampling early.
	sureScore = 10.0
	// capHits: a name counts at most this many times.
	capHits = 4
)

// Weights per kind of name.
const (
	wFullName  = 3.0
	wNickname  = 2.0
	wWordy     = 1.0 // a nickname that is also an everyday word (Heat, Magic)
	wLocation  = 1.0
	wPlayer    = 3.0
	wLastName  = 1.5
	minLastLen = 4
)

// commonWords are nicknames and surnames that are also everyday words in
// commentary, so they count less (nicknames) or not at all (surnames).
var commonWords = map[string]bool{
	"heat": true, "magic": true, "jazz": true, "thunder": true, "kings": true, "nets": true, "suns": true, "sun": true,
	"sky": true, "fever": true, "wild": true, "lightning": true, "avalanche": true, "blues": true, "storm": true,
	"fire": true, "union": true, "galaxy": true, "crew": true, "fury": true, "dream": true, "spark": true, "sparks": true,
	"liberty": true, "mercury": true, "giants": true, "chiefs": true, "jets": true, "rays": true, "reds": true,
	"will": true, "green": true, "young": true, "brown": true, "white": true, "black": true, "love": true, "hill": true,
	"king": true, "price": true, "banks": true, "rice": true, "house": true, "holiday": true, "bridges": true,
	"walker": true, "wood": true, "rose": true, "may": true, "case": true, "ball": true, "hunter": true, "parker": true,
	"miller": true, "carter": true, "turner": true, "baker": true, "cook": true, "long": true, "early": true,
	"strong": true, "best": true, "little": true, "head": true, "light": true, "bell": true, "field": true,
	"rich": true, "grant": true, "wall": true, "hart": true, "gay": true, "gray": true, "grey": true, "short": true,
	"fox": true, "wolf": true, "bird": true, "swift": true, "hall": true, "north": true, "south": true, "west": true,
	"east": true, "lane": true, "cash": true, "jones": true, "smith": true, "johnson": true, "williams": true,
	"davis": true, "james": true, "allen": true, "harris": true, "thomas": true, "jackson": true, "martin": true,
	"murray": true, "lee": true, "moore": true, "taylor": true, "anderson": true, "wilson": true, "robinson": true,
	"thompson": true, "city": true, "united": true, "state": true, "team": true, "game": true,
}

// normalize lower-cases text and turns everything but letters and digits
// into single spaces, with a space at each end for whole-word matching.
func normalize(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte(' ')
	space := true
	for _, r := range strings.ToLower(s) {
		r = fold(r)
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			space = false
		case r == '\'' || r == '’':
			// "O'Neal" -> "oneal"
		case !space:
			b.WriteByte(' ')
			space = true
		}
	}
	if !space {
		b.WriteByte(' ')
	}
	return b.String()
}

// fold drops common Latin accents (captions often lack them).
func fold(r rune) rune {
	switch {
	case strings.ContainsRune("àáâãäå", r):
		return 'a'
	case strings.ContainsRune("èéêë", r):
		return 'e'
	case strings.ContainsRune("ìíîï", r):
		return 'i'
	case strings.ContainsRune("òóôõöø", r):
		return 'o'
	case strings.ContainsRune("ùúûü", r):
		return 'u'
	case r == 'ñ':
		return 'n'
	case r == 'ç':
		return 'c'
	case r == 'ć' || r == 'č':
		return 'c'
	case r == 'š':
		return 's'
	case r == 'ž':
		return 'z'
	}
	return r
}

// phrase is a name to look for.
type phrase struct {
	key     string // normalized, with surrounding spaces
	display string
	weight  float64
	game    int // index into the grouped games
}

// group is one real game: the same matchup from two schedule sources
// (ESPN and TheSportsDB) is one group, so its names don't cancel out.
type group struct {
	game  Game
	teams []Team
}

func teamKey(t Team) string { return strings.TrimSpace(normalize(t.Name)) }

func gameKey(g Game) string {
	ks := make([]string, 0, len(g.Teams))
	for _, t := range g.Teams {
		ks = append(ks, teamKey(t))
	}
	sort.Strings(ks)
	return strings.Join(ks, "|")
}

// groups merges games with the same teams; the expected game is group 0.
// Other games sharing a team with it are left out (a double-header or the
// same team's next game).
func groups(expected Game, others []Game) []group {
	out := []group{{game: expected, teams: append([]Team(nil), expected.Teams...)}}
	byKey := map[string]int{gameKey(expected): 0}
	mine := map[string]bool{}
	for _, t := range expected.Teams {
		mine[teamKey(t)] = true
	}
	for _, g := range others {
		if g.EventID == expected.EventID || len(g.Teams) == 0 {
			continue
		}
		k := gameKey(g)
		if i, ok := byKey[k]; ok {
			mergeTeams(&out[i], g.Teams)
			continue
		}
		shared := false
		for _, t := range g.Teams {
			if mine[teamKey(t)] {
				shared = true
			}
		}
		if shared {
			continue
		}
		byKey[k] = len(out)
		out = append(out, group{game: g, teams: append([]Team(nil), g.Teams...)})
	}
	return out
}

func mergeTeams(g *group, teams []Team) {
	for _, t := range teams {
		k := teamKey(t)
		for i := range g.teams {
			if teamKey(g.teams[i]) == k {
				g.teams[i].Players = append(g.teams[i].Players, t.Players...)
				if g.teams[i].ShortName == "" {
					g.teams[i].ShortName = t.ShortName
				}
				if g.teams[i].Location == "" {
					g.teams[i].Location = t.Location
				}
			}
		}
	}
}

// phrases lists every name of every group; names used by more than one
// group (a shared city, a common surname) are dropped as ambiguous.
func phrases(gs []group) []phrase {
	byKey := map[string]*phrase{}
	owners := map[string]map[int]bool{}
	add := func(display string, weight float64, gi int) {
		k := normalize(display)
		if len(strings.TrimSpace(k)) < 3 {
			return
		}
		if owners[k] == nil {
			owners[k] = map[int]bool{}
		}
		owners[k][gi] = true
		if p, ok := byKey[k]; !ok || p.weight < weight {
			byKey[k] = &phrase{key: k, display: display, weight: weight, game: gi}
		}
	}
	for gi, g := range gs {
		for _, t := range g.teams {
			add(t.Name, wFullName, gi)
			if t.ShortName != "" && !strings.EqualFold(t.ShortName, t.Name) {
				w := wNickname
				if commonWords[strings.TrimSpace(normalize(t.ShortName))] {
					w = wWordy
				}
				add(t.ShortName, w, gi)
			}
			if t.Location != "" && !strings.EqualFold(t.Location, t.Name) {
				add(t.Location, wLocation, gi)
			}
			for _, p := range t.Players {
				add(p, wPlayer, gi)
				f := strings.Fields(normalize(p))
				if len(f) >= 2 {
					last := f[len(f)-1]
					if len(last) >= minLastLen && !commonWords[last] {
						add(last, wLastName, gi)
					}
				}
			}
		}
	}
	out := make([]phrase, 0, len(byKey))
	for k, p := range byKey {
		if len(owners[k]) == 1 {
			out = append(out, *p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].key < out[j].key })
	return out
}

// Judge scores caption text: how strongly it names the expected game and
// each other game, and the verdict.
func Judge(text string, expected Game, others []Game) Result {
	gs := groups(expected, others)
	ps := phrases(gs)
	// Doubled spaces let a name match twice in a row ("hawks hawks").
	norm := spaced(normalize(text))
	scores := make([]float64, len(gs))
	type heard struct {
		display string
		hits    int
		game    int
	}
	var hs []heard
	// Longer names first, so "riverton hawks" isn't counted again as
	// "riverton" and "hawks".
	sort.SliceStable(ps, func(i, j int) bool { return len(ps[i].key) > len(ps[j].key) })
	for _, p := range ps {
		key := " " + spaced(strings.TrimSpace(p.key)) + " "
		n := strings.Count(norm, key)
		if n == 0 {
			continue
		}
		norm = strings.ReplaceAll(norm, key, " | ")
		scores[p.game] += p.weight * float64(min(n, capHits))
		hs = append(hs, heard{p.display, n, p.game})
	}
	r := Result{Expected: round(scores[0])}
	best := 0
	for i := 1; i < len(gs); i++ {
		if scores[i] > 0 && (best == 0 || scores[i] > scores[best]) {
			best = i
		}
	}
	if best > 0 {
		r.Detected, r.DetectedEvent, r.DetectedTitle = round(scores[best]), gs[best].game.EventID, gs[best].game.Title
	}
	sort.SliceStable(hs, func(i, j int) bool { return hs[i].hits > hs[j].hits })
	for _, h := range hs {
		if h.game != 0 && h.game != best {
			continue
		}
		s := h.display
		if h.hits > 1 {
			s = fmt.Sprintf("%s ×%d", h.display, h.hits)
		}
		r.Heard = append(r.Heard, s)
	}
	e, o := r.Expected, r.Detected
	switch {
	case strings.TrimSpace(text) == "":
		r.Verdict, r.Reason = Unknown, ReasonNoCaptions
	case e+o < minEvidence:
		r.Verdict, r.Reason = Unknown, ReasonFewNames
	case o >= wrongScore && o >= wrongRatio*e:
		r.Verdict = Wrong
	case e >= minEvidence && e >= matchRatio*o:
		r.Verdict = Match
	default:
		r.Verdict, r.Reason = Unknown, ReasonMixed
	}
	return r
}

// Sure reports whether a result is clear enough to stop sampling.
func (r Result) Sure() bool {
	switch r.Verdict {
	case Match:
		return r.Expected >= sureScore && r.Expected >= 3*r.Detected
	case Wrong:
		return r.Detected >= sureScore && r.Detected >= 4*r.Expected
	}
	return false
}

func spaced(s string) string { return strings.ReplaceAll(s, " ", "  ") }

func round(v float64) float64 { return math.Round(v*10) / 10 }
