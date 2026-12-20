package sports

import (
	"testing"
	"time"
)

func TestTypicalLengthSportNames(t *testing.T) {
	tests := []struct {
		sport string
		want  time.Duration
	}{
		{"American Football", 210 * time.Minute},
		{"football", 210 * time.Minute},
		{"Ice Hockey", 165 * time.Minute},
		{"Basketball", 165 * time.Minute},
		{"Soccer", 2 * time.Hour},
		{"Darts", 3 * time.Hour},
	}
	for _, tc := range tests {
		if got := TypicalLength(KindTeam, tc.sport, SessionNone); got != tc.want {
			t.Errorf("TypicalLength(%q) = %v, want %v", tc.sport, got, tc.want)
		}
	}
}
