package sports

import (
	"regexp"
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
)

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
}

// Label is the display name of a session.
func (s Session) Label() string { return sessionLabels[s] }

// sessionPatterns are tried in order, so the more specific phrases win
// ("sprint qualifying" before "sprint" and "qualifying", "pre-race" before
// "race").
var sessionPatterns = []struct {
	re *regexp.Regexp
	s  Session
}{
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
	for _, p := range sessionPatterns {
		if loc := p.re.FindStringIndex(text); loc != nil {
			return p.s, loc[0], loc[1]
		}
	}
	return SessionNone, -1, -1
}
