package main

import (
	"strings"
	"unicode"
)

// The idea: Claude Code draws text with a two-space margin and real line breaks
// at the window width. In the copied text, a break it added looks the same as a
// break that was always there. The session file on disk still has the original,
// so we line the copied characters up with it and ask, at each break, what was
// really between those two characters.
//
// Every visible character in the result comes from the copied text. The session
// file only decides whitespace, so a wrong match can never swap in other words.

// Source is one piece of original text from a session file.
type Source struct {
	text []rune
	// raw text (commands, tool output, prompts) keeps its own indentation.
	// Markdown gets it only inside code fences.
	raw    bool
	code   []bool // per rune: inside a code fence
	key    string // text without whitespace and markup
	at     []int32
	tables [][]tableRow
}

const minKeyBytes = 8

// Characters that Markdown may hide, or that the renderer adds. They are left
// out of the search key on both sides.
func ignorable(r rune) bool {
	switch r {
	case '\uFE0F': // asks for the emoji form of a character; terminals drop it
		return true
	case '*', '_', '`', '~', '\\', '#', '[', ']', '(', ')', '<', '>', '|':
		return true
	}
	return isGlyph(r)
}

// Marks drawn at the start of a row.
func isGlyph(r rune) bool {
	switch r {
	case '●', '⏺', '❯', '⎿', '▎', '⧉':
		return true
	}
	return false
}

func newSource(s string, raw bool) *Source {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	src := &Source{raw: raw}
	if raw {
		src.text = []rune(s)
	} else {
		src.addMarkdown(s)
	}
	var b strings.Builder
	for i, r := range src.text {
		if unicode.IsSpace(r) || ignorable(r) {
			continue
		}
		n := b.Len()
		b.WriteRune(r)
		for ; n < b.Len(); n++ {
			src.at = append(src.at, int32(i))
		}
	}
	src.key = b.String()
	return src
}

// addMarkdown drops what the renderer never shows as text: fence lines and
// tables (tables are matched separately).
func (s *Source) addMarkdown(md string) {
	lines := strings.Split(md, "\n")
	fence, fenceIndent := "", 0
	add := func(line string, code bool) {
		for _, r := range line + "\n" {
			s.text = append(s.text, r)
			s.code = append(s.code, code)
		}
	}
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimLeft(line, " \t")
		if fence != "" {
			if strings.HasPrefix(trimmed, fence) && strings.Trim(trimmed, fence[:1]+" \t") == "" {
				fence = ""
				add("", false)
				continue
			}
			for n := 0; n < fenceIndent && strings.HasPrefix(line, " "); n++ {
				line = line[1:]
			}
			add(line, true)
			continue
		}
		if f := fenceOf(trimmed); f != "" {
			fence, fenceIndent = f, len(line)-len(trimmed)
			add("", false)
			continue
		}
		if i+1 < len(lines) && strings.Contains(line, "|") && isTableRule(lines[i+1]) {
			rows := []tableRow{{raw: strings.TrimSpace(line), cells: splitRow(line)}}
			rule := strings.TrimSpace(lines[i+1])
			for i += 2; i < len(lines) && strings.Contains(lines[i], "|"); i++ {
				rows = append(rows, tableRow{raw: strings.TrimSpace(lines[i]), cells: splitRow(lines[i])})
			}
			i--
			rows[0].rule = rule
			s.tables = append(s.tables, rows)
			// In a narrow window a table is drawn as "Header: cell" rows. The NULs
			// are never in copied text, so nothing matches across a table's edge.
			head := rawCells(rows[0].raw)
			for _, r := range rows[1:] {
				add("\x00", false)
				for c, cell := range rawCells(r.raw) {
					if c < len(head) {
						add(head[c]+": "+cell, false)
					}
				}
			}
			add("\x00", false)
			continue
		}
		// Every bullet style is drawn as "-".
		if len(trimmed) > 1 && (trimmed[0] == '*' || trimmed[0] == '+') && trimmed[1] == ' ' {
			line = line[:len(line)-len(trimmed)] + "-" + trimmed[1:]
		}
		add(line, false)
	}
}

func fenceOf(s string) string {
	for _, c := range []string{"`", "~"} {
		n := len(s) - len(strings.TrimLeft(s, c))
		if n >= 3 && !(c == "`" && strings.Contains(s[n:], "`")) {
			return s[:n]
		}
	}
	return ""
}

// clipChar is a visible character of the copied text and what came before it.
type clipChar struct {
	r      rune
	breaks int // line breaks since the previous visible character
	indent int // if breaks > 0: columns before the character on its line
	space  int // if breaks == 0: spaces before it
}

type clipLine struct {
	indent int
	glyph  rune
	body   string
}

func splitClip(text string) []clipLine {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\u00a0", " ")
	var out []clipLine
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimRightFunc(l, unicode.IsSpace)
		body := strings.TrimLeft(l, " ")
		cl := clipLine{indent: len(l) - len(body), body: body}
		for {
			rs := []rune(cl.body)
			if len(rs) == 0 || !isGlyph(rs[0]) || (len(rs) > 1 && rs[1] != ' ') {
				break
			}
			if cl.glyph == 0 {
				cl.glyph = rs[0]
			}
			rest := string(rs[1:])
			cl.body = strings.TrimLeft(rest, " ")
			cl.indent += 1 + len(rest) - len(cl.body)
		}
		out = append(out, cl)
	}
	return out
}

// looksRendered reports whether text has Claude Code's layout: every row after
// the first sits behind the two-column margin. Text copied from an editor or a
// browser almost never does, and is left alone without any lookup.
func looksRendered(lines []clipLine) bool {
	seen, margin := 0, false
	for i, l := range lines {
		if l.body == "" && l.glyph == 0 {
			continue
		}
		seen++
		if l.indent >= 2 {
			margin = true
		} else if i > 0 {
			return false
		}
	}
	return seen > 0 && margin
}

func toChars(lines []clipLine) []clipChar {
	var out []clipChar
	breaks := 0
	for i, l := range lines {
		if i > 0 {
			breaks++
		}
		space, first := 0, true
		for _, r := range l.body {
			if unicode.IsSpace(r) {
				space++
				continue
			}
			c := clipChar{r: r, space: space}
			if first {
				c.breaks, c.indent, c.space = breaks, l.indent, 0
				breaks, first = 0, false
			}
			out = append(out, c)
			space = 0
		}
	}
	return out
}

// Restore returns the original form of copied text, or ok=false if it isn't
// (entirely or partly) found. next yields sources, newest first.
func Restore(text string, sources func(yield func(*Source) bool)) (string, bool) {
	hadTrailing := strings.HasSuffix(text, "\n")
	lines := splitClip(text)
	if !looksRendered(lines) {
		return "", false
	}
	lines = trimBlank(lines)
	if len(lines) == 0 {
		return "", false
	}

	var out strings.Builder
	found := 0
	blocks := splitBlocks(lines)
	for i, b := range blocks {
		if i > 0 {
			out.WriteString(strings.Repeat("\n", 1+b.blanks))
		}
		s, ok := b.restore(sources)
		if ok {
			found++
			out.WriteString(s)
			continue
		}
		// Not found as a whole: take the longest runs of paragraphs that are, and
		// keep the rest as it was.
		ps := splitParagraphs(b.lines)
		for j := 0; j < len(ps); {
			if j > 0 {
				out.WriteString(strings.Repeat("\n", 1+ps[j].blanks))
			}
			n, s := longestRun(ps[j:], j > 0, sources)
			if n > 0 {
				found++
				out.WriteString(s)
				j += n
			} else {
				out.WriteString(ps[j].verbatim())
				j++
			}
		}
	}
	if found == 0 {
		return "", false
	}
	res := out.String()
	if !hasTable(blocks) && !hasRTL(lines) && visible(res) != visible(text) {
		return "", false
	}
	if hadTrailing && len(lines) > 1 {
		res += "\n"
	}
	return res, true
}

func trimBlank(lines []clipLine) []clipLine {
	for len(lines) > 0 && lines[len(lines)-1].body == "" {
		lines = lines[:len(lines)-1]
	}
	for len(lines) > 0 && lines[0].body == "" {
		lines = lines[1:]
	}
	return lines
}

// longestRun restores as many of the leading paragraphs as possible at once.
func longestRun(ps []block, inside bool, sources func(yield func(*Source) bool)) (int, string) {
	const most = 30 // keeps a huge selection from searching forever
	for n := min(len(ps), most); n > 0; n-- {
		run := block{inside: inside}
		for i, p := range ps[:n] {
			for k := 0; i > 0 && k < p.blanks; k++ {
				run.lines = append(run.lines, clipLine{})
			}
			run.lines = append(run.lines, p.lines...)
		}
		if s, ok := run.restore(sources); ok {
			return n, s
		}
	}
	return 0, ""
}

func hasTable(blocks []block) bool {
	for _, b := range blocks {
		if b.table {
			return true
		}
	}
	return false
}

// visible is the text without whitespace and row marks.
func visible(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || isGlyph(r) {
			return -1
		}
		return r
	}, s)
}

type block struct {
	lines  []clipLine
	blanks int // blank lines before it
	table  bool
	inside bool // more of the selection comes before it, so keep its indentation
}

// splitBlocks separates messages, tool calls, tool results and tables.
func splitBlocks(lines []clipLine) []block {
	var out []block
	blanks, lastRule := 0, false
	for i, l := range lines {
		if l.body == "" {
			blanks++
			continue
		}
		table := isBoxRow(l.body)
		rule := strings.Trim(l.body, "─") == ""
		start := i == 0 || rule || lastRule || table != out[len(out)-1].table || (l.glyph != 0 && l.glyph != '▎')
		if start {
			out = append(out, block{blanks: blanks, table: table})
		}
		cur := &out[len(out)-1]
		if !start {
			for ; blanks > 0; blanks-- {
				cur.lines = append(cur.lines, clipLine{})
			}
		}
		blanks, lastRule = 0, rule
		cur.lines = append(cur.lines, l)
	}
	return out
}

func splitParagraphs(lines []clipLine) []block {
	var out []block
	blanks := 0
	for i, l := range lines {
		if l.body == "" {
			blanks++
			continue
		}
		if i == 0 || blanks > 0 {
			out = append(out, block{blanks: blanks})
		}
		blanks = 0
		out[len(out)-1].lines = append(out[len(out)-1].lines, l)
	}
	return out
}

func (b block) verbatim() string {
	var ls []string
	for _, l := range b.lines {
		if l.body == "" {
			ls = append(ls, "")
			continue
		}
		s := l.body
		pad := l.indent
		if l.glyph != 0 {
			s = string(l.glyph) + " " + s
		}
		if l.glyph != 0 || b.lines[0].glyph == 0 {
			pad = max(0, pad-2) // the margin
		}
		ls = append(ls, strings.Repeat(" ", pad)+s)
	}
	return strings.Join(ls, "\n")
}

func (b block) restore(sources func(yield func(*Source) bool)) (string, bool) {
	res, ok := "", false
	if b.table {
		rows := parseBox(b.lines)
		if len(rows) == 0 {
			return "", false
		}
		sources(func(s *Source) bool {
			for _, t := range s.tables {
				if res, ok = matchTable(rows, t); ok {
					return false
				}
			}
			return true
		})
		return res, ok
	}
	chars := toChars(b.lines)
	var kb strings.Builder
	var first = -1
	for i, c := range chars {
		if !ignorable(c.r) {
			if first < 0 {
				first = i
			}
			kb.WriteRune(c.r)
		}
	}
	key := kb.String()
	if len(key) < minKeyBytes {
		return "", false
	}
	rtl := hasRTL(b.lines)
	sources(func(s *Source) bool {
		if rtl {
			if res, ok = s.restoreRTL(b.lines); ok {
				return false
			}
		}
		for from := 0; ; {
			i := strings.Index(s.key[from:], key)
			if i < 0 {
				return true
			}
			i += from
			if res, ok = s.apply(chars, i, b.lines[0], b.inside); ok {
				return false
			}
			from = i + 1
		}
	})
	return res, ok
}

// apply rebuilds the copied characters using the whitespace found in the source
// at key offset k.
func (s *Source) apply(chars []clipChar, k int, firstLine clipLine, inside bool) (string, bool) {
	var out strings.Builder
	prev := -1 // source position of the previous matched character
	var pend []clipChar
	fullFirst := firstLine.indent >= 2
	multi := false

	flush := func(gap []rune, cur int) bool {
		// pend: ignorable characters since the last match, plus the matched one.
		g := 0
		// A [text](url) link is drawn as "text (url)": a space the source lacks.
		asIs := s.raw || s.inCode(cur) // shown exactly as written
		link := !asIs && strings.Contains(string(gap), "](")
		for _, c := range pend {
			// Whitespace the source has before this character.
			end := len(gap)
			if ignorable(c.r) {
				for j := g; j < len(gap); j++ {
					if gap[j] == c.r {
						end = j
						break
					}
				}
			}
			ws := gapSpace(gap[g:end])
			switch {
			case prev < 0 && out.Len() == 0:
				// First character: nothing before it.
			case c.breaks > 0:
				if i := strings.LastIndexByte(ws, '\n'); i >= 0 {
					multi = true
					n := c.breaks
					if asIs { // spaces past the window's edge can leave an extra empty row
						n = min(n, strings.Count(ws, "\n"))
					}
					out.WriteString(strings.Repeat("\n", n))
					ind := ws[i+1:]
					if !s.raw && !s.inCode(cur) {
						ind = strings.Repeat(" ", max(0, c.indent-2))
					}
					out.WriteString(ind)
				} else if c.breaks > 1 {
					return false // a blank row where the source has none
				} else if asIs && ws == "" && ignorable(c.r) && end == len(gap) {
					return false // that character isn't here: the same text in another place
				} else if ws != "" {
					out.WriteString(ws)
				} else if link {
					out.WriteByte(' ')
				}
			default:
				// Same row: both sides must agree on whether there is a space.
				if prev >= 0 && !ignorable(c.r) && len(pend) == 1 && !link && (c.space > 0) != (ws != "") {
					return false
				}
				if asIs && c.space > 0 && strings.Contains(ws, "\t") {
					out.WriteString(ws) // tabs are drawn as spaces
				} else {
					out.WriteString(strings.Repeat(" ", c.space))
				}
			}
			out.WriteRune(c.r)
			if end < len(gap) {
				g = end + 1
			} else if !ignorable(c.r) {
				g = end
			}
		}
		pend = pend[:0]
		return true
	}

	firstPos := -1
	for _, c := range chars {
		pend = append(pend, c)
		if ignorable(c.r) {
			continue
		}
		cur := int(s.at[k])
		k += len(string(c.r))
		var gap []rune
		if prev >= 0 {
			gap = s.text[prev+1 : cur]
		} else {
			firstPos = s.startOf(pend[:len(pend)-1], cur)
			gap = s.text[firstPos:cur]
		}
		if !flush(gap, cur) {
			return "", false
		}
		prev = cur
	}
	// Characters after the last match, such as a closing bracket.
	if len(pend) > 0 {
		end := prev + 1
		for end < len(s.text) && (unicode.IsSpace(s.text[end]) || ignorable(s.text[end])) {
			end++
		}
		if !flush(s.text[prev+1:end], prev) {
			return "", false
		}
	}

	res := out.String()
	if fullFirst && (multi || inside) && firstLine.glyph == 0 {
		// The whole first row was selected, so its own indentation belongs to it.
		if s.raw || s.inCode(firstPos) {
			i := firstPos
			for i > 0 && s.text[i-1] != '\n' {
				i--
			}
			j := i
			for j < len(s.text) && (s.text[j] == ' ' || s.text[j] == '\t') {
				j++
			}
			if strings.TrimFunc(string(s.text[j:firstPos]), ignorable) == "" {
				res = string(s.text[i:j]) + res
			}
		} else {
			res = strings.Repeat(" ", firstLine.indent-2) + res
			if !inside {
				res = dedent(res)
			}
		}
	}
	return res, true
}

// startOf finds where markup characters selected before position cur begin.
func (s *Source) startOf(lead []clipChar, cur int) int {
	start := cur
	for i := len(lead) - 1; i >= 0; i-- {
		j := start - 1
		for j >= 0 && s.text[j] != lead[i].r && (unicode.IsSpace(s.text[j]) || ignorable(s.text[j])) {
			j--
		}
		if j < 0 || s.text[j] != lead[i].r {
			break
		}
		start = j
	}
	return start
}

func (s *Source) inCode(i int) bool { return i >= 0 && i < len(s.code) && s.code[i] }

// gapSpace returns the whitespace in a gap, preferring a run with a line break.
func gapSpace(gap []rune) string {
	best := ""
	for i := 0; i < len(gap); {
		if !unicode.IsSpace(gap[i]) {
			i++
			continue
		}
		j := i
		for j < len(gap) && unicode.IsSpace(gap[j]) {
			j++
		}
		run := string(gap[i:j])
		if best == "" || (strings.Contains(run, "\n") && !strings.Contains(best, "\n")) {
			best = run
		}
		i = j
	}
	return best
}

func dedent(s string) string {
	lines := strings.Split(s, "\n")
	n := -1
	for _, l := range lines {
		if t := strings.TrimLeft(l, " "); t != "" && (n < 0 || len(l)-len(t) < n) {
			n = len(l) - len(t)
		}
	}
	for i, l := range lines {
		if len(l) >= n && n > 0 {
			lines[i] = l[n:]
		}
	}
	return strings.Join(lines, "\n")
}
