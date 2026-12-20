package sports

import (
	"strings"
	"time"
)

// TypicalLength is how long an event usually lasts when its schedule has no
// end time: a motorsport session by its kind, a game by its sport.
func TypicalLength(kind Kind, sport string, session Session) time.Duration {
	if kind == KindMotorsport || session != SessionNone {
		// A rally stage's live coverage runs while the top crews go
		// through, about an hour; the shakedown is a morning.
		if session.Stage() > 0 || session == SessionPowerStage {
			return time.Hour
		}
		switch session {
		case SessionShakedown:
			return 2 * time.Hour
		case SessionRace:
			return 150 * time.Minute
		case SessionSprint, SessionSprintQualifying, SessionPreRace, SessionPostRace, SessionPreQualifying,
			SessionPostQualifying, SessionWarmUp:
			return time.Hour
		case SessionNone:
			return 2 * time.Hour
		}
		return 75 * time.Minute
	}
	switch SportFamily(sport) {
	case "basketball", "hockey":
		return 165 * time.Minute
	case "football":
		return 210 * time.Minute
	case "baseball":
		return 195 * time.Minute
	case "soccer":
		return 2 * time.Hour
	}
	return 3 * time.Hour
}

// SportFamily is a league's sport as one lower-case word: the catalog and
// TheSportsDB say "American Football" and "Ice Hockey", ESPN slugs
// "football" and "hockey". Soccer stays "soccer".
func SportFamily(sport string) string {
	s := strings.ToLower(strings.Join(strings.Fields(sport), " "))
	switch s {
	case "american football", "gridiron", "gridiron football":
		return "football"
	case "ice hockey":
		return "hockey"
	}
	return s
}
