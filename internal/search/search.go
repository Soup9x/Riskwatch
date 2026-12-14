// Package search builds forgiving, portable SQL filters for free-text search.
//
// A query is split into words on anything that isn't a letter or digit, so
// "raptors-hornets", "Raptors vs. Hornets" and "hornets raptors" all find
// "NBA 01: Raptors vs Hornets 7:00 PM ET". Every word must appear (in any
// order) in at least one of the searched fields.
package search

import (
	"strings"
	"unicode"
)

// MaxTokens bounds the number of words used from one query.
const MaxTokens = 8

// Tokens splits q into lower-case words.
func Tokens(q string) []string {
	words := strings.FieldsFunc(strings.ToLower(q), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	if len(words) > MaxTokens {
		words = words[:MaxTokens]
	}
	return words
}

// Clause returns a SQL condition and its arguments matching q against exprs.
// Each expr is a condition with one or more "?" placeholders that each take
// a LIKE pattern, e.g. "LOWER(s.name) LIKE ?". An empty query gives "".
// Only LOWER and LIKE are used, so the SQL is portable to Postgres.
func Clause(q string, exprs ...string) (string, []any) {
	tokens := Tokens(q)
	if len(tokens) == 0 || len(exprs) == 0 {
		return "", nil
	}
	var (
		parts []string
		args  []any
	)
	or := "(" + strings.Join(exprs, " OR ") + ")"
	n := strings.Count(or, "?")
	for _, t := range tokens {
		parts = append(parts, or)
		like := "%" + t + "%"
		for range n {
			args = append(args, like)
		}
	}
	return "(" + strings.Join(parts, " AND ") + ")", args
}
