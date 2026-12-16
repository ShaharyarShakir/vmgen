// Package match is the search of the pickers: what you type is looked for as written, in any case, and the
// folder whose own name has it comes first. Scattered letters count only when nothing has the word itself.
package match

import (
	"slices"
	"strings"
	"unicode"

	"github.com/sahilm/fuzzy"
)

// Match is one line that matched; At are the places (in runes) of what was found, to highlight.
type Match struct {
	Str string
	At  []int
}

// Find returns the items that match query, best first. Every word typed has to be in an item. Equal items
// keep their order, which is most used or nearest first.
func Find(query string, items []string) []Match {
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		out := make([]Match, len(items))
		for i, s := range items {
			out[i] = Match{Str: s}
		}
		return out
	}
	type scored struct {
		m     Match
		score int
	}
	var found []scored
next:
	for _, s := range items {
		m, total := Match{Str: s}, 0
		for _, w := range words {
			score, at := word(w, s)
			if at == nil {
				continue next
			}
			total += score
			m.At = append(m.At, at...)
		}
		found = append(found, scored{m, total})
	}
	if len(found) == 0 {
		return scattered(strings.Join(words, ""), items)
	}
	slices.SortStableFunc(found, func(a, b scored) int { return b.score - a.score })
	out := make([]Match, len(found))
	for i, f := range found {
		out[i] = f.m
	}
	return out
}

func separator(r rune) bool { return r == '-' || r == '_' || r == ' ' || r == '.' }

// word looks for w in s and rates the best place: in the last part of a path (16) before higher up, at the
// start of a word (4), and written as typed (2) before across a - or _ ("mcpfull" finds mcp-full).
func word(w, s string) (best int, at []int) {
	r := []rune(s)
	for i, c := range r {
		r[i] = unicode.ToLower(c)
	}
	last := 0
	for i := len(r) - 2; i >= 0; i-- {
		if r[i] == '/' {
			last = i + 1
			break
		}
	}
	want := []rune(w)
	for start := range r {
		if r[start] != want[0] {
			continue
		}
		var got []int
		skipped := false
		for i := start; i < len(r) && len(got) < len(want); i++ {
			if r[i] == want[len(got)] {
				got = append(got, i)
			} else if separator(r[i]) {
				skipped = true
			} else {
				break
			}
		}
		if len(got) != len(want) {
			continue
		}
		score := 1
		if start >= last {
			score += 16
		}
		if start == 0 || r[start-1] == '/' || separator(r[start-1]) {
			score += 4
		}
		if !skipped {
			score += 2
		}
		if score > best {
			best, at = score, got
		}
	}
	return best, at
}

// scattered is the fallback: the letters in order, anywhere.
func scattered(query string, items []string) []Match {
	var out []Match
	for _, f := range fuzzy.Find(query, items) {
		var at []int
		for _, b := range f.MatchedIndexes {
			at = append(at, len([]rune(f.Str[:b])))
		}
		out = append(out, Match{f.Str, at})
	}
	return out
}
