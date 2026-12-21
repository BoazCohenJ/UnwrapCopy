package main

import (
	"strings"
	"unicode"
)

type tableRow struct {
	raw   string
	rule  string // the |---| line, on the header row
	cells []string
}

func isTableRule(l string) bool {
	l = strings.TrimSpace(l)
	return strings.Contains(l, "-") && strings.Contains(l, "|") && strings.Trim(l, "|-: \t") == ""
}

func rawCells(l string) []string {
	l = strings.TrimSpace(l)
	l = strings.TrimPrefix(l, "|")
	if strings.HasSuffix(l, "|") && !strings.HasSuffix(l, `\|`) {
		l = l[:len(l)-1]
	}
	const esc = "\x01"
	var out []string
	for _, c := range strings.Split(strings.ReplaceAll(l, `\|`, esc), "|") {
		out = append(out, strings.TrimSpace(strings.ReplaceAll(c, esc, "|")))
	}
	return out
}

func splitRow(l string) []string {
	out := rawCells(l)
	for i := range out {
		out[i] = cellKey(out[i])
	}
	return out
}

func cellKey(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || ignorable(r) {
			return -1
		}
		return r
	}, s)
}

func isBoxRow(s string) bool {
	for _, r := range s {
		return strings.ContainsRune("┌├└│", r)
	}
	return false
}

// parseBox reads the rows of a drawn table. A cell wrapped over several screen
// rows is put back together; drawn rules separate the real rows.
func parseBox(lines []clipLine) [][]string {
	var rows [][]string
	var cur []string
	for _, l := range lines {
		if l.body == "" {
			continue
		}
		if !strings.HasPrefix(l.body, "│") {
			if cur != nil {
				rows = append(rows, cur)
				cur = nil
			}
			continue
		}
		cells := strings.Split(strings.TrimSuffix(strings.TrimPrefix(l.body, "│"), "│"), "│")
		if cur == nil {
			cur = make([]string, len(cells))
		}
		if len(cells) != len(cur) {
			return nil
		}
		for i, c := range cells {
			cur[i] += cellKey(c)
		}
	}
	if cur != nil {
		rows = append(rows, cur)
	}
	return rows
}

// matchTable returns the Markdown of the copied rows if they are in table t.
func matchTable(rows [][]string, t []tableRow) (string, bool) {
	for start := 0; start+len(rows) <= len(t); start++ {
		ok := true
		for i := 0; ok && i < len(rows); i++ {
			ok = sameCells(rows[i], t[start+i].cells)
		}
		if !ok {
			continue
		}
		var out []string
		for _, r := range t[start : start+len(rows)] {
			out = append(out, r.raw)
			if r.rule != "" {
				out = append(out, r.rule)
			}
		}
		return strings.Join(out, "\n"), true
	}
	return "", false
}

func sameCells(a, b []string) bool {
	for i := 0; i < max(len(a), len(b)); i++ {
		x, y := "", ""
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		// Reversed Hebrew has the same letters in another order (see rtl.go).
		if x != y && !(hasRTL([]clipLine{{body: x}}) && sameBag([]rune(x), []rune(y))) {
			return false
		}
	}
	return true
}
