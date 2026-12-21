package main

import (
	"slices"
	"strings"
	"unicode"
)

// On Windows, Claude Code reverses right-to-left text itself before drawing it,
// row by row, because terminals there don't. Copied Hebrew is therefore
// backwards. The letters on a row are still the same letters, so rows are
// matched as sets of characters, and the order comes from the source.

func hasRTL(lines []clipLine) bool {
	for _, l := range lines {
		for _, r := range l.body {
			if unicode.In(r, unicode.Hebrew, unicode.Arabic) {
				return true
			}
		}
	}
	return false
}

func (s *Source) restoreRTL(lines []clipLine) (string, bool) {
	var rows [][]rune
	total := 0
	for _, l := range lines {
		var row []rune
		for _, r := range l.body {
			if !unicode.IsSpace(r) && !ignorable(r) {
				row = append(row, r)
			}
		}
		if len(row) > 0 {
			rows = append(rows, row)
			total += len(row)
		}
	}
	if total < minKeyBytes {
		return "", false
	}
	key := []rune(s.key)
	if len(key) < total {
		return "", false
	}
	// Slide over the source, tracking how far the window is from the first row.
	diff := map[rune]int{}
	bump := func(r rune, by int) {
		if diff[r] += by; diff[r] == 0 {
			delete(diff, r)
		}
	}
	first := len(rows[0])
	for _, r := range rows[0] {
		bump(r, -1)
	}
	for i, r := range key {
		bump(r, 1)
		if i >= first {
			bump(key[i-first], -1)
		}
		start := i - first + 1
		if start < 0 || len(diff) > 0 || start+total > len(key) {
			continue
		}
		ok, at := true, start+first
		for _, row := range rows[1:] {
			if !sameBag(key[at:at+len(row)], row) {
				ok = false
				break
			}
			at += len(row)
		}
		if !ok {
			continue
		}
		from := int(s.at[len(string(key[:start]))])
		to := int(s.at[len(string(key[:start+total-1]))])
		if res, ok := s.visibleSpan(from, to, lines); ok {
			return res, true
		}
	}
	return "", false
}

func sameBag(a, b []rune) bool {
	x, y := slices.Clone(a), slices.Clone(b)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}

// bracket gives both halves of a pair one name, since reversing swaps them.
func bracket(r rune) rune {
	switch r {
	case ')':
		return '('
	case ']':
		return '['
	case '>':
		return '<'
	}
	return r
}

// visibleSpan returns source text without the markup that wasn't on screen.
func (s *Source) visibleSpan(from, to int, lines []clipLine) (string, bool) {
	markup := func(i int) bool { return i >= 0 && i < len(s.text) && ignorable(s.text[i]) }
	for markup(from - 1) {
		from--
	}
	for markup(to + 1) {
		to++
	}
	span := s.text[from : to+1]
	shown, inSource := map[rune]int{}, map[rune]int{}
	for _, l := range lines {
		for _, r := range l.body {
			if ignorable(r) {
				shown[bracket(r)]++
			}
		}
	}
	for _, r := range span {
		if ignorable(r) {
			inSource[bracket(r)]++
		}
	}
	for r, n := range shown {
		if n != inSource[r] {
			return "", false
		}
	}
	var out strings.Builder
	for i, r := range span {
		if ignorable(r) && shown[bracket(r)] == 0 {
			continue
		}
		if r == '(' && i > 0 && span[i-1] == ']' && shown['['] == 0 {
			out.WriteByte(' ')
		}
		out.WriteRune(r)
	}
	return strings.TrimSpace(out.String()), true
}
