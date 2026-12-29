package main

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	maxAge      = 14 * 24 * time.Hour
	maxFile     = 64 << 20  // read at most this much of a session, from its end
	maxScan     = 256 << 20 // read at most this much per copy when looking for words
	maxParse    = 64 << 20  // and this much when every line has to be parsed
	chunk       = 4 << 20
	maxOutput   = 256 << 10 // longest tool output worth indexing
	searchLimit = 1500 * time.Millisecond
)

// Sessions finds the original of copied text in Claude Code's session files. It
// only reads, and only when something with Claude Code's layout was copied.
type Sessions struct {
	roots func() []string
	now   func() time.Time

	looked bool // since the watcher last gave memory back
}

func newSessions(roots func() []string) *Sessions {
	return &Sessions{roots: roots, now: time.Now}
}

type found struct {
	path string
	mod  time.Time
	size int64
}

// recent lists the session files, most recently used first.
func (s *Sessions) recent() []found {
	var (
		out []found
		mu  sync.Mutex
		wg  sync.WaitGroup
	)
	walk := func(dir string) {
		defer wg.Done()
		var here []found
		filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".jsonl") {
				return nil
			}
			if info, err := d.Info(); err == nil && s.now().Sub(info.ModTime()) < maxAge {
				here = append(here, found{p, info.ModTime(), info.Size()})
			}
			return nil
		})
		mu.Lock()
		out = append(out, here...)
		mu.Unlock()
	}
	// Each project has a folder. People have hundreds, so go through them side by side.
	for _, root := range s.roots() {
		dirs, _ := os.ReadDir(root)
		for _, d := range dirs {
			wg.Add(1)
			go walk(filepath.Join(root, d.Name()))
		}
	}
	wg.Wait()
	sort.Slice(out, func(i, j int) bool {
		if !out[i].mod.Equal(out[j].mod) {
			return out[i].mod.After(out[j].mod)
		}
		return out[i].path < out[j].path
	})
	return out
}

// For yields the sources the copied text can come from, newest first. Parsing
// is the slow part, so only lines with one of the text's words are parsed.
func (s *Sessions) For(text string) func(yield func(*Source) bool) {
	var (
		words    [][]byte
		deadline = s.now().Add(searchLimit)
		left     = int64(maxScan)
		files    []found
		file     *backReader
		got      []*Source // so far, for the next part of the same text
		buf      []byte
		listed   bool
		done     bool
	)
	// more looks through the next chunk.
	more := func() {
		if !listed { // once per copy, also when there is nothing to find
			files, listed, s.looked = s.recent(), true, true
			if words = searchWords(text); words == nil {
				left = maxParse
			}
		}
		if file == nil {
			if len(files) == 0 {
				done = true
				return
			}
			file = newBackReader(files[0], &buf)
			files = files[1:]
		}
		lines, ok := file.next()
		if !ok {
			file = nil
			return
		}
		if left -= int64(len(lines)); left < 0 {
			done = true
		}
		if words != nil && !containsAny(lines, words) {
			return
		}
		for len(lines) > 0 {
			i := bytes.LastIndexByte(lines[:len(lines)-1], '\n') + 1
			line := lines[i:]
			lines = lines[:i]
			if words == nil || containsAny(line, words) {
				srcs := parseLine(line)
				for j := len(srcs) - 1; j >= 0; j-- {
					got = append(got, srcs[j])
				}
			}
		}
	}
	return func(yield func(*Source) bool) {
		for i := 0; ; i++ {
			for i >= len(got) {
				if done || s.now().After(deadline) {
					return
				}
				more()
			}
			if s.now().After(deadline) || !yield(got[i]) {
				return
			}
		}
	}
}

// searchWords picks words that are also in the session file, whatever the
// window did to the lines. Every paragraph gets one, because they can come from
// different messages. It returns nil if a paragraph has no usable word.
func searchWords(text string) [][]byte {
	const shortest, most = 5, 12
	var out [][]byte
	ps := splitParagraphs(trimBlank(splitClip(text)))
	each := max(1, 3/max(1, len(ps)))
	if len(ps) > most {
		return nil
	}
	for _, p := range ps {
		var ws []string
		for _, l := range p.lines {
			ws = append(ws, strings.FieldsFunc(l.body, func(r rune) bool {
				return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
			})...)
		}
		sort.SliceStable(ws, func(i, j int) bool { return len(ws[i]) > len(ws[j]) })
		n := 0
		for i, w := range ws {
			if n == each || len(w) < shortest {
				break
			}
			if i == 0 || w != ws[i-1] {
				out = append(out, []byte(w))
				n++
			}
		}
		if n == 0 {
			return nil
		}
	}
	return out
}

func containsAny(b []byte, words [][]byte) bool {
	for _, w := range words {
		if bytes.Contains(b, w) {
			return true
		}
	}
	return false
}

// backReader reads a file from its end, in chunks of whole lines. A chunk is
// valid until the next one is read. The file isn't kept open in between.
type backReader struct {
	path  string
	start int64 // of what has been read
	low   int64 // don't read before this
	buf   *[]byte
	rest  []byte
	first bool
}

func newBackReader(f found, buf *[]byte) *backReader {
	return &backReader{path: f.path, start: f.size, low: max(0, f.size-maxFile), buf: buf, first: true}
}

func (r *backReader) next() ([]byte, bool) {
	if r.start <= r.low {
		return nil, false
	}
	fh, err := os.Open(r.path)
	if err != nil {
		return nil, false
	}
	defer fh.Close()
	for r.start > r.low {
		from := max(r.low, r.start-chunk)
		n := int(r.start - from)
		if need := n + len(r.rest); cap(*r.buf) < need {
			*r.buf = make([]byte, max(need, chunk+chunk/4))
		}
		buf := (*r.buf)[:n+len(r.rest)]
		if _, err := fh.ReadAt(buf[:n], from); err != nil && err != io.EOF {
			return nil, false
		}
		copy(buf[n:], r.rest)
		r.start, r.rest = from, r.rest[:0]
		if r.first { // a half-written last line is read next time
			i := bytes.LastIndexByte(buf, '\n')
			if i < 0 {
				continue
			}
			buf, r.first = buf[:i+1], false
		}
		if from > 0 { // the first line starts in the chunk before
			i := bytes.IndexByte(buf, '\n')
			if i < 0 {
				i = len(buf) - 1
			}
			r.rest = append(r.rest, buf[:i+1]...)
			buf = buf[i+1:]
		}
		if len(buf) > 0 {
			return buf, true
		}
	}
	return nil, false
}

type record struct {
	Type    string `json:"type"`
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type part struct {
	Type    string          `json:"type"`
	Text    string          `json:"text"`
	Name    string          `json:"name"`
	Content json.RawMessage `json:"content"`
	Input   struct {
		Command string `json:"command"`
		Plan    string `json:"plan"`
	} `json:"input"`
}

func parseLine(line []byte) []*Source {
	if !bytes.Contains(line, []byte(`"message"`)) || bytes.HasPrefix(line, []byte(`{"type":"api-`)) {
		return nil
	}
	// Only what was said is wanted, not the pictures: they can be megabytes.
	line = dropImages(line)
	var rec record
	if json.Unmarshal(line, &rec) != nil || (rec.Type != "assistant" && rec.Type != "user") {
		return nil
	}
	assistant := rec.Type == "assistant"
	var out []*Source
	add := func(text string, raw bool) {
		if len(text) >= minKeyBytes && (!raw || len(text) <= maxOutput) {
			out = append(out, newSource(text, raw))
		}
	}
	text, parts := decodeContent(rec.Message.Content)
	add(text, !assistant)
	for _, p := range parts {
		switch p.Type {
		case "text":
			add(p.Text, !assistant)
		case "tool_use":
			if p.Input.Command != "" {
				add(p.Name+"("+p.Input.Command+")", true)
			}
			add(p.Input.Plan, false)
		case "tool_result":
			t, ps := decodeContent(p.Content)
			add(t, true)
			for _, q := range ps {
				add(q.Text, true)
			}
		}
	}
	return out
}

// dropImages empties long "data" values. They are base64, so they end at the next
// quote, and in a text the quotes around the name would be escaped.
func dropImages(line []byte) []byte {
	const longest = 4 << 10
	name := []byte(`"data":"`)
	if len(line) <= longest || !bytes.Contains(line, name) {
		return line
	}
	var out []byte
	for {
		i := bytes.Index(line, name)
		if i < 0 {
			return append(out, line...)
		}
		i += len(name)
		n := bytes.IndexByte(line[i:], '"')
		if n < 0 {
			return append(out, line...)
		}
		out = append(out, line[:i]...)
		if n <= longest {
			out = append(out, line[i:i+n]...)
		}
		line = line[i+n:]
	}
}

// decodeContent reads a content field, which is a string or a list of parts.
func decodeContent(raw json.RawMessage) (string, []part) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return "", nil
	}
	if raw[0] == '"' {
		var s string
		json.Unmarshal(raw, &s)
		return s, nil
	}
	// One part of an unexpected shape must not lose the others.
	var items []json.RawMessage
	json.Unmarshal(raw, &items)
	var ps []part
	for _, it := range items {
		var p part
		if json.Unmarshal(it, &p) == nil {
			ps = append(ps, p)
		}
	}
	return "", ps
}

func sessionRoots() []string {
	var dirs []string
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		dirs = append(dirs, d)
	}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".claude"), filepath.Join(home, ".config", "claude"))
	}
	dirs = append(dirs, extraConfigDirs()...)
	var out []string
	seen := map[string]bool{}
	for _, d := range dirs {
		p := filepath.Join(d, "projects")
		if st, err := os.Stat(p); err == nil && st.IsDir() && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}
