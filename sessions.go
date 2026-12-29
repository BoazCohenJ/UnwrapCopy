package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	maxAge      = 14 * 24 * time.Hour
	maxTail     = 64 << 20  // read at most this much of a session on first sight
	maxCache    = 64 << 20  // text kept in memory
	maxOutput   = 256 << 10 // longest tool output worth indexing
	searchLimit = 1500 * time.Millisecond
)

// Sessions finds and caches the text of Claude Code session files. It only
// reads, and only when something with Claude Code's layout was copied.
type Sessions struct {
	roots func() []string
	files map[string]*sessionFile
	now   func() time.Time
}

type sessionFile struct {
	offset  int64
	sources []*Source
	size    int
	used    time.Time
}

func newSessions(roots func() []string) *Sessions {
	return &Sessions{roots: roots, files: map[string]*sessionFile{}, now: time.Now}
}

type found struct {
	path string
	mod  time.Time
	size int64
}

func (s *Sessions) recent() []found {
	var out []found
	for _, root := range s.roots() {
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".jsonl") {
				return nil
			}
			if info, err := d.Info(); err == nil && s.now().Sub(info.ModTime()) < maxAge {
				out = append(out, found{p, info.ModTime(), info.Size()})
			}
			return nil
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].mod.After(out[j].mod) })
	return out
}

// Each yields sources from the most recently used session back, newest text first.
func (s *Sessions) Each() func(yield func(*Source) bool) {
	var files []found
	listed := false
	deadline := s.now().Add(searchLimit)
	return func(yield func(*Source) bool) {
		if !listed { // once per copy, also when there is nothing to find
			files, listed = s.recent(), true
		}
		for _, f := range files {
			if s.now().After(deadline) {
				return
			}
			sf := s.load(f)
			for i := len(sf.sources) - 1; i >= 0; i-- {
				if s.now().After(deadline) || !yield(sf.sources[i]) {
					return
				}
			}
		}
	}
}

func (s *Sessions) load(f found) *sessionFile {
	sf := s.files[f.path]
	if sf == nil || f.size < sf.offset {
		sf = &sessionFile{offset: max(0, f.size-maxTail)}
		s.files[f.path] = sf
	}
	sf.used = s.now()
	if f.size > sf.offset {
		if fh, err := os.Open(f.path); err == nil {
			sf.read(fh)
			fh.Close()
		}
		s.trim(sf)
	}
	return sf
}

func (sf *sessionFile) read(fh io.ReadSeeker) {
	if _, err := fh.Seek(sf.offset, io.SeekStart); err != nil {
		return
	}
	r := bufio.NewReaderSize(fh, 1<<20)
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			return // a half-written last line is read next time
		}
		sf.offset += int64(len(line))
		for _, src := range parseLine(line) {
			sf.sources = append(sf.sources, src)
			sf.size += 5*len(src.text) + 5*len(src.key)
		}
	}
}

// trim forgets the least recently used sessions when the cache grows too big.
func (s *Sessions) trim(keep *sessionFile) {
	total := 0
	for _, f := range s.files {
		total += f.size
	}
	for total > maxCache {
		oldest := ""
		for p, f := range s.files {
			if f != keep && f.size > 0 && (oldest == "" || f.used.Before(s.files[oldest].used)) {
				oldest = p
			}
		}
		if oldest == "" {
			return
		}
		total -= s.files[oldest].size
		delete(s.files, oldest)
	}
}

// Forget drops the cached text.
func (s *Sessions) Forget() { s.files = map[string]*sessionFile{} }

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
