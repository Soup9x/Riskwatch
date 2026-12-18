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
	switch strings.ToLower(sport) {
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
