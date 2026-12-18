package sports

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Session is a motorsport session within a meeting (race weekend). Team
// sports leave it empty.
type Session string

// Sessions. Practice without a number is SessionPractice.
const (
	SessionNone             Session = ""
	SessionPractice         Session = "practice"
	SessionPractice1        Session = "practice_1"
	SessionPractice2        Session = "practice_2"
	SessionPractice3        Session = "practice_3"
	SessionSprintQualifying Session = "sprint_qualifying"
	SessionSprint           Session = "sprint"
	SessionQualifying       Session = "qualifying"
	SessionRace             Session = "race"
	SessionPreRace          Session = "pre_race"
	SessionPostRace         Session = "post_race"
	SessionPreQualifying    Session = "pre_qualifying"
	SessionPostQualifying   Session = "post_qualifying"
	SessionWarmUp           Session = "warm_up"
	// Rallies: a special stage is "stage_<n>" (StageSession), plus the
	// shakedown and a Power Stage named without its number.
	SessionShakedown  Session = "shakedown"
	SessionPowerStage Session = "power_stage"
)

// StageSession is a rally's special stage n ("SS16"): stage_16.
func StageSession(n int) Session { return Session("stage_" + strconv.Itoa(n)) }

// Stage is the special stage number of a rally stage session, else 0.
func (s Session) Stage() int {
	n, err := strconv.Atoi(strings.TrimPrefix(string(s), "stage_"))
	if err != nil || !strings.HasPrefix(string(s), "stage_") || n <= 0 {
		return 0
	}
	return n
}

// IsRally reports whether the session is part of a rally: a special stage,
// the shakedown or the Power Stage.
func (s Session) IsRally() bool {
	return s.Stage() > 0 || s == SessionShakedown || s == SessionPowerStage
}

var sessionLabels = map[Session]string{
	SessionPractice:         "Practice",
	SessionPractice1:        "Practice 1",
	SessionPractice2:        "Practice 2",
	SessionPractice3:        "Practice 3",
	SessionSprintQualifying: "Sprint Qualifying",
	SessionSprint:           "Sprint",
	SessionQualifying:       "Qualifying",
	SessionRace:             "Race",
	SessionPreRace:          "Pre-race",
	SessionPostRace:         "Post-race",
	SessionPreQualifying:    "Pre-qualifying",
	SessionPostQualifying:   "Post-qualifying",
	SessionWarmUp:           "Weekend warm-up",
	SessionShakedown:        "Shakedown",
	SessionPowerStage:       "Power Stage",
}

// Label is the display name of a session.
func (s Session) Label() string {
	if n := s.Stage(); n > 0 {
		return "SS" + strconv.Itoa(n)
	}
	return sessionLabels[s]
}

// IsShow reports whether the session is a studio show around the track
// action (build-up, review, warm-up). Schedules rarely list those.
func (s Session) IsShow() bool {
	switch s {
	case SessionPreRace, SessionPostRace, SessionPreQualifying, SessionPostQualifying, SessionWarmUp:
		return true
	}
	return false
}

// numberPractices gives unnumbered practice sessions their number when a
// race weekend has several of them ("Practice", "Practice", "Practice" become
// Practice 1, 2 and 3 in start order), so a stream naming "Practice 3" finds
// the right one. Weekends that already number a practice are left alone.
func numberPractices(evs []EventData) {
	byMeeting := map[string][]int{}
	numbered := map[string]bool{}
	for i, e := range evs {
		key := e.MeetingExtID
		if key == "" {
			key = "m:" + MeetingKey(e.Meeting)
		}
		switch e.Session {
		case SessionPractice:
			byMeeting[key] = append(byMeeting[key], i)
		case SessionPractice1, SessionPractice2, SessionPractice3:
			numbered[key] = true
		}
	}
	for key, idx := range byMeeting {
		if numbered[key] || len(idx) < 2 || len(idx) > 3 {
			continue
		}
		sort.SliceStable(idx, func(a, b int) bool { return evs[idx[a]].Start.Before(evs[idx[b]].Start) })
		for n, i := range idx {
			e := &evs[i]
			e.Session = []Session{SessionPractice1, SessionPractice2, SessionPractice3}[n]
			if base, ok := strings.CutSuffix(e.Name, " - "+SessionPractice.Label()); ok {
				e.Name = base + " - " + e.Session.Label()
			}
		}
	}
}

// dropRallyTotals leaves out a rally's own event ("WRC Rally Sweden",
// listed at its finish) once its special stages are listed: the stages are
// what's on air, and the rally event would overlap them all. A rally whose
// stages aren't listed yet keeps it.
func dropRallyTotals(evs []EventData) []EventData {
	staged := map[string]bool{}
	key := func(e EventData) string {
		if e.MeetingExtID != "" {
			return e.MeetingExtID
		}
		return "m:" + MeetingKey(e.Meeting)
	}
	for _, e := range evs {
		if e.Session.IsRally() {
			staged[key(e)] = true
		}
	}
	out := evs[:0]
	for _, e := range evs {
		if e.Session == SessionNone && staged[key(e)] && rallyWordRe.MatchString(e.Meeting) {
			continue
		}
		out = append(out, e)
	}
	return out
}

// sessionPatterns are tried in order, so the more specific phrases win
// ("sprint qualifying" before "sprint" and "qualifying", "pre-race" before
// "race").
var sessionPatterns = []struct {
	re *regexp.Regexp
	s  Session
}{
	{regexp.MustCompile(`(?i)\bshake[\s-]*down\b`), SessionShakedown},
	{regexp.MustCompile(`(?i)\bpower[\s-]*stage\b`), SessionPowerStage},
	{regexp.MustCompile(`(?i)\bpre[\s-]*(?:qualifying|quali)\b`), SessionPreQualifying},
	{regexp.MustCompile(`(?i)\bpost[\s-]*(?:qualifying|quali)\b`), SessionPostQualifying},
	{regexp.MustCompile(`(?i)\b(?:weekend\s*)?warm[\s-]*up\b`), SessionWarmUp},
	{regexp.MustCompile(`(?i)\b(?:pre[\s-]*race|race\s*build[\s-]*up|grid\s*walk|pre[\s-]*show)\b`), SessionPreRace},
	{regexp.MustCompile(`(?i)\b(?:post[\s-]*race|race\s*review|post[\s-]*show|podium)\b`), SessionPostRace},
	{regexp.MustCompile(`(?i)\bsprint\s*(?:qualifying|quali|shoot[\s-]*out)\b|\bsq\b`), SessionSprintQualifying},
	{regexp.MustCompile(`(?i)\b(?:free\s*)?practice\s*(?:session\s*)?(?:#|no\.?\s*)?1\b|\bfp\s*1\b`), SessionPractice1},
	{regexp.MustCompile(`(?i)\b(?:free\s*)?practice\s*(?:session\s*)?(?:#|no\.?\s*)?2\b|\bfp\s*2\b`), SessionPractice2},
	{regexp.MustCompile(`(?i)\b(?:free\s*)?practice\s*(?:session\s*)?(?:#|no\.?\s*)?3\b|\bfp\s*3\b`), SessionPractice3},
	{regexp.MustCompile(`(?i)\b(?:free\s*)?practice\b`), SessionPractice},
	{regexp.MustCompile(`(?i)\bsprint(?:\s*race)?\b`), SessionSprint},
	{regexp.MustCompile(`(?i)\bqualifying\b|\bquali\b`), SessionQualifying},
	{regexp.MustCompile(`(?i)\b(?:feature\s*race|main\s*race|race)\b`), SessionRace},
}

// stageRe finds a rally's special stage number.
var stageRe = regexp.MustCompile(`(?i)\b(?:ss|special\s+stage)\s*(\d{1,2})\b`)

// sessionCodes are the short codes data sources use (ESPN's FP1, Qual, ...).
var sessionCodes = map[string]Session{
	"fp1": SessionPractice1, "fp2": SessionPractice2, "fp3": SessionPractice3,
	"p1": SessionPractice1, "p2": SessionPractice2, "p3": SessionPractice3,
	"q": SessionQualifying, "qual": SessionQualifying, "quali": SessionQualifying,
	"sq": SessionSprintQualifying, "ss": SessionSprintQualifying, "sprint qualifying": SessionSprintQualifying,
	"sr": SessionSprint, "sprint": SessionSprint,
	"r": SessionRace, "race": SessionRace,
}

// ParseSession finds the session named in text: a code such as "FP2" or
// "Qual", or a phrase such as "Practice 3", "Sprint Shootout" or "Race".
func ParseSession(text string) Session {
	s, _, _ := findSession(text)
	return s
}

// findSession returns the session and the byte span of the words naming it.
func findSession(text string) (Session, int, int) {
	if s, ok := sessionCodes[strings.ToLower(strings.TrimSpace(text))]; ok {
		return s, 0, len(text)
	}
	// A rally's special stage: "SS16", "SS 4", "Special Stage 3". The
	// number wins over a "Power Stage" name after it.
	if m := stageRe.FindStringSubmatchIndex(text); m != nil {
		n, _ := strconv.Atoi(text[m[2]:m[3]])
		if n > 0 {
			return StageSession(n), m[0], m[1]
		}
	}
	for _, p := range sessionPatterns {
		if loc := p.re.FindStringIndex(text); loc != nil {
			return p.s, loc[0], loc[1]
		}
	}
	return SessionNone, -1, -1
}
