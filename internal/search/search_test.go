package search

import (
	"reflect"
	"testing"
)

func TestTokens(t *testing.T) {
	tests := []struct {
		in   string
		want []string
	}{
		{"NBA 01: Raptors vs. Hornets", []string{"nba", "01", "raptors", "vs", "hornets"}},
		{"  raptors-hornets ", []string{"raptors", "hornets"}},
		{"100%_off", []string{"100", "off"}},
		{"Bayern München", []string{"bayern", "münchen"}},
		{"", []string{}},
		{"a b c d e f g h i j", []string{"a", "b", "c", "d", "e", "f", "g", "h"}},
	}
	for _, tt := range tests {
		if got := Tokens(tt.in); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("Tokens(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestClause(t *testing.T) {
	sql, args := Clause("raptors hornets", "LOWER(a) LIKE ?", "EXISTS (SELECT 1 WHERE LOWER(b) LIKE ? OR LOWER(c) LIKE ?)")
	want := "((LOWER(a) LIKE ? OR EXISTS (SELECT 1 WHERE LOWER(b) LIKE ? OR LOWER(c) LIKE ?)) AND (LOWER(a) LIKE ? OR EXISTS (SELECT 1 WHERE LOWER(b) LIKE ? OR LOWER(c) LIKE ?)))"
	if sql != want {
		t.Errorf("sql = %s", sql)
	}
	if len(args) != 6 || args[0] != "%raptors%" || args[5] != "%hornets%" {
		t.Errorf("args = %v", args)
	}
	if s, a := Clause("  ..  ", "x LIKE ?"); s != "" || a != nil {
		t.Errorf("empty query gave %q %v", s, a)
	}
}
