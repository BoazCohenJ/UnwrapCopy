package main

import (
	"bytes"
	"errors"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const samplePrompt = "UnwrapCopy render probe. This user prompt is also long enough that it is going to wrap on a normal terminal, I think."
const sampleCommand = "curl -sSL --retry 3 https://example.com/some/long/path/to/an/archive.tar.gz | tar -xz -C /opt/example --strip-components=1"
const sampleOutput = "first output line which is rather long and goes on and on until it has to wrap in the terminal\nsecond line"

func list(ss ...*Source) func(func(*Source) bool) {
	return func(yield func(*Source) bool) {
		for _, s := range ss {
			if !yield(s) {
				return
			}
		}
	}
}

func sample(t testing.TB) func(func(*Source) bool) {
	md, err := os.ReadFile("testdata/sample.md")
	if err != nil {
		t.Fatal(err)
	}
	return list(newSource(sampleOutput, true), newSource("Bash("+sampleCommand+")", true),
		newSource(string(md), false), newSource(samplePrompt, true))
}

func screens(t testing.TB) map[string]string {
	files, _ := filepath.Glob("testdata/screen-*.txt")
	if len(files) == 0 {
		t.Fatal("no captured screens")
	}
	m := map[string]string{}
	for _, f := range files {
		b, _ := os.ReadFile(f)
		m[filepath.Base(f)] = strings.ReplaceAll(string(b), "\r\n", "\n")
	}
	return m
}

// The screens in testdata were captured from Claude Code itself.
func TestWholeScreen(t *testing.T) {
	want, _ := os.ReadFile("testdata/expected.txt")
	for name, scr := range screens(t) {
		got, ok := Restore(scr, sample(t))
		if !ok {
			t.Errorf("%s: not found", name)
			continue
		}
		w := strings.ReplaceAll(string(want), "\r\n", "\n")
		if !strings.Contains(scr, "┌") {
			w = strings.Replace(w, tableMarkdown, tableAsList, 1)
		}
		if got != w {
			t.Errorf("%s:\n%s", name, firstDiff(got, w))
		}
	}
}

const tableMarkdown = "| Tool | What it does | Notes |\n|---|---|---|\n" +
	"| `alpha` | Does the first thing, and explains it at some length here | none |\n" +
	"| beta | Second | A fairly long note about the second tool that wraps |"

// How a narrow window shows the same table.
const tableAsList = "Tool: alpha\nWhat it does: Does the first thing, and explains it at some length here\nNotes: none\n" +
	"────────────────────────────────────────\n" +
	"Tool: beta\nWhat it does: Second\nNotes: A fairly long note about the second tool that wraps"

func firstDiff(a, b string) string {
	x, y := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := 0; i < len(x) && i < len(y); i++ {
		if x[i] != y[i] {
			return "got  " + x[i] + "\nwant " + y[i]
		}
	}
	return "different length\n" + a
}

// Any piece a mouse can select must come back as a piece of the original.
func TestRandomSelections(t *testing.T) {
	wantB, _ := os.ReadFile("testdata/expected.txt")
	want := squeeze(string(wantB)) + "\n" + tableAsList
	rng := rand.New(rand.NewSource(1))
	for name, scr := range screens(t) {
		var rows [][]rune
		for _, l := range strings.Split(strings.TrimRight(scr, "\n"), "\n") {
			if !isBoxRow(strings.TrimSpace(l)) {
				rows = append(rows, []rune(l))
			} else {
				rows = append(rows, nil)
			}
		}
		tried, restored := 0, 0
		for n := 0; n < 4000; n++ {
			r := rng.Intn(len(rows))
			end := min(len(rows)-1, r+1+rng.Intn(4))
			table := false
			var sel []string
			for i := r; i <= end; i++ {
				table = table || rows[i] == nil
				l := rows[i]
				if i == end && len(l) > 2 {
					l = l[:2+rng.Intn(len(l)-1)]
				}
				if i == r && len(l) > 0 {
					l = l[rng.Intn(len(l)):]
				}
				sel = append(sel, string(l))
			}
			if table {
				continue
			}
			text := strings.Join(sel, "\n")
			tried++
			got, ok := Restore(text, sample(t))
			if !ok {
				continue
			}
			restored++
			if visible(got) != visible(text) {
				t.Fatalf("%s: characters changed\n%q\n%q", name, text, got)
			}
			for _, part := range strings.Split(squeeze(got), "\n") {
				if !strings.Contains(want, strings.TrimLeft(part, " ●⎿❯▎")) {
					t.Fatalf("%s: not in the original: %q\nselected %q", name, part, text)
				}
			}
		}
		t.Logf("%s: %d of %d selections restored", name, restored, tried)
		if restored < tried*8/10 {
			t.Errorf("%s: only %d of %d restored", name, restored, tried)
		}
	}
}

func squeeze(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\t", " ")
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}
	return s
}

func TestCases(t *testing.T) {
	url := "https://example.com/auth?client_id=9d1c250a-e61b-44d9-88ed-5944d1962f5e&scope=all"
	cases := []struct{ name, md, clip, want string }{
		{"url cut mid-token", "Open " + url + " now.", "  https://example.com/auth?client_id=9d1c250a-\n  e61b-44d9-88ed-5944d1962f5e&scope=all", url},
		{"single command", "```\nnpm install --save-dev typescript\n```", "  npm install --save-dev typescript", "npm install --save-dev typescript"},
		{"trailing spaces", "Some words here that wrap", "Some words here   \n  that wrap      ", "Some words here that wrap"},
		{"real break kept", "```\ncd project\nnpm test\n```", "  cd project\n  npm test", "cd project\nnpm test"},
		{"code indentation", "```\ndef f():\n    return 12345\n```", "  def f():\n      return 12345", "def f():\n    return 12345"},
		{"tabs come back", "```\nif x {\n\treturn 12345\n}\n```", "  if x {\n          return 12345\n  }", "if x {\n\treturn 12345\n}"},
		{"star bullets", "* first item\n* second item", "  - first item\n  - second item", "- first item\n- second item"},
		{"windows line ends", "Some words here that wrap", "  Some words here\r\n  that wrap", "Some words here that wrap"},
		{"glob star at a break", "```\nrm -rf build/*.log dist/*.tmp\n```", "  rm -rf build/*.log\n  dist/*.tmp", "rm -rf build/*.log dist/*.tmp"},
		{"shell parens", "```\necho $(date) && (cd sub && make)\n```", "  echo $(date) &&\n  (cd sub && make)", "echo $(date) && (cd sub && make)"},
		{"hebrew reversed by the renderer", "**שלום** לכולם, זאת בדיקה (קצרה) של 25 מילים", "  לש )הרצק( הקידב תאז ,םלוכל םולש\n  םילימ 25", "שלום לכולם, זאת בדיקה (קצרה) של 25 מילים"},
		{"brackets cut in code", "```\n{\"link\":\"[name](thread://v2/3c11340f)\"}\n```", "  {\"link\":\"[name\n  ](thread://v2/3c11340f)\"}", "{\"link\":\"[name](thread://v2/3c11340f)\"}"},
		{"empty row from trailing spaces", "```\nfirst line here      \nsecond line\n```", "  first line here\n\n  second line", "first line here\nsecond line"},
		{"tabs between columns", "```\nname\tkind\tsize\n```", "  name    kind    size", "name\tkind\tsize"},
		{"same code twice", "```\n[[\n  12345678\n],\n[[\n  12345678\n]\n]\n```", "    12345678\n  ]\n  ]", "  12345678\n]\n]"},
		{"emoji form dropped", "⚠️ Careful with this one, it wraps", "  ⚠ Careful with this one,\n  it wraps", "⚠ Careful with this one, it wraps"},
	}
	for _, c := range cases {
		got, ok := Restore(c.clip, list(newSource(c.md, false)))
		if !ok || got != c.want {
			t.Errorf("%s: ok=%v\n got %q\nwant %q", c.name, ok, got, c.want)
		}
	}
}

func TestLeftAlone(t *testing.T) {
	src := newSource("The quick brown fox jumps over the lazy dog", false)
	for _, clip := range []string{
		"The quick brown fox jumps over the lazy dog",               // already clean
		"The quick brown fox\njumps over the lazy dog",              // wrapped by an editor, no margin
		"  something Claude never said, at some length\n  and more", // no match
		"  The quick brown foxjumps over\n  the lazy dog",           // spaces disagree
		"  fox",
		"",
		"\n\n",
	} {
		if got, ok := Restore(clip, list(src)); ok && got != clip {
			t.Errorf("%q became %q", clip, got)
		}
	}
}

func TestPartlyFound(t *testing.T) {
	src := newSource("The quick brown fox jumps over the lazy dog", false)
	got, ok := Restore("● The quick brown fox\n  jumps over\n\n● Unknown text that\n  stays wrapped", list(src))
	want := "The quick brown fox jumps over\n\n● Unknown text that\n  stays wrapped"
	if !ok || got != want {
		t.Errorf("ok=%v %q", ok, got)
	}
}

func TestSessions(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "p"), 0o755)
	f := filepath.Join(dir, "p", "s.jsonl")
	lines := `{"type":"summary","x":1}
{"type":"user","message":{"role":"user","content":"please run the long command now"}}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Run ` + "`go build ./...`" + ` and then wait for it"},{"type":"tool_use","name":"Bash","input":{"command":"go test ./... -count=1 -race"}},{"type":"tool_use","name":"X","input":{"command":["not","a","string"]}}]}}
{"type":"user","message":{"role":"user","content":[{"type":"tool_result","content":[{"type":"text","text":"ok   example.com/thing   0.123s"}]}]}}
`
	half := `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"written a little later`
	os.WriteFile(f, []byte(lines+half), 0o644)
	s := newSessions(func() []string { return []string{dir} })
	check := func(clip, want string) {
		t.Helper()
		if got, ok := Restore(clip, s.For(clip)); !ok || got != want {
			t.Errorf("ok=%v %q, want %q", ok, got, want)
		}
	}
	check("  Run go build ./... and\n  then wait for it", "Run go build ./... and then wait for it")
	check("● Bash(go test ./...\n      -count=1 -race)", "Bash(go test ./... -count=1 -race)")
	check("❯ please run the\n  long command now", "please run the long command now")
	check("  ⎿  ok   example.com/thing\n     0.123s", "ok   example.com/thing   0.123s")
	os.WriteFile(f, []byte(lines+half+`"}]}}`+"\n"), 0o644)
	check("  written a\n  little later", "written a little later")
}

type fakeClipboard struct {
	text string
	seq  uint64
	mu   sync.Mutex

	after string
	busy  int // reads and writes that fail first
}

func (f *fakeClipboard) isBusy() bool {
	if f.busy > 0 {
		f.busy--
		return true
	}
	return false
}

func (f *fakeClipboard) Seq() uint64 { f.mu.Lock(); defer f.mu.Unlock(); return f.seq }
func (f *fakeClipboard) Read() (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.text, !f.isBusy()
}
func (f *fakeClipboard) Interval() time.Duration { return time.Millisecond }
func (f *fakeClipboard) Write(s string, seq uint64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.isBusy() {
		return errors.New("busy")
	}
	f.text = s
	f.seq++
	if f.after != "" { // someone copies again at once
		f.text, f.after = f.after, ""
		f.seq++
	}
	return nil
}

func TestNoSessionsAreListedOncePerCopy(t *testing.T) {
	n := 0
	s := newSessions(func() []string { n++; return nil })
	clip := "  one paragraph here\n\n  another paragraph\n\n  and a third one"
	Restore(clip, s.For(clip))
	if n != 1 {
		t.Errorf("looked for sessions %d times", n)
	}
}

func TestWatchRetriesABusyClipboard(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "s.jsonl"), []byte(`{"type":"assistant","message":{"content":[{"type":"text","text":"npm install --save-dev typescript"}]}}`+"\n"), 0o644)
	cb := &fakeClipboard{}
	stop := make(chan struct{})
	defer close(stop)
	go watch(cb, newSessions(func() []string { return []string{dir} }), io.Discard, stop)
	time.Sleep(20 * time.Millisecond)
	cb.mu.Lock()
	cb.text, cb.busy = "  npm install --save-dev\n  typescript", 3
	cb.seq++
	cb.mu.Unlock()
	for i := 0; i < 200; i++ {
		cb.mu.Lock()
		got := cb.text
		cb.mu.Unlock()
		if got == "npm install --save-dev typescript" {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Error("gave up on a busy clipboard")
}

func TestWatch(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "s.jsonl"), []byte(`{"type":"assistant","message":{"content":[{"type":"text","text":"npm install --save-dev typescript"}]}}`+"\n"), 0o644)
	cb := &fakeClipboard{}
	stop := make(chan struct{})
	defer close(stop)
	go watch(cb, newSessions(func() []string { return []string{dir} }), io.Discard, stop)
	time.Sleep(20 * time.Millisecond)
	cb.mu.Lock()
	cb.text, cb.after = "  npm install --save-dev\n  typescript", "  npm install\n  --save-dev typescript"
	cb.seq++
	cb.mu.Unlock()
	for i := 0; i < 200; i++ {
		if got, _ := cb.Read(); got == "npm install --save-dev typescript" {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	got, _ := cb.Read()
	t.Errorf("clipboard is still %q", got)
}

func FuzzRestore(f *testing.F) {
	f.Add("  a b\n  c", "a b c")
	f.Fuzz(func(t *testing.T, clip, md string) {
		if got, ok := Restore(clip, list(newSource(md, false))); ok && !strings.ContainsAny(clip, "┌├└│") && visible(got) != visible(clip) {
			t.Errorf("characters changed: %q -> %q", clip, got)
		}
	})
}

func TestReadsSessionsBackwards(t *testing.T) {
	line := func(n int, b byte) string { return strings.Repeat(string(b), n) + "\n" }
	all := []string{line(10, 'a'), line(chunk*2+7, 'b'), line(0, 'c'), line(chunk-1, 'd'), line(chunk/2, 'e'), line(3, 'f')}
	for _, tail := range []string{"", "half a line"} {
		p := filepath.Join(t.TempDir(), "s.jsonl")
		whole := strings.Join(all, "")
		os.WriteFile(p, []byte(whole+tail), 0o644)
		r := newBackReader(found{path: p, size: int64(len(whole + tail))}, new([]byte))
		got := ""
		for {
			b, ok := r.next()
			if !ok {
				break
			}
			if b[len(b)-1] != '\n' {
				t.Error("not whole lines")
			}
			got = string(b) + got
		}
		if got != whole {
			t.Errorf("tail %q: read %d bytes, want %d", tail, len(got), len(whole))
		}
	}
}

func TestPicturesAreSkipped(t *testing.T) {
	pic := strings.Repeat("iVBORw0KGgo", 1000)
	line := `{"type":"user","message":{"content":[{"type":"image","source":{"type":"base64","data":"` + pic + `"}},{"type":"text","text":"look at this: \"data\":\"` + pic + `\" ok"}]}}`
	if short := dropImages([]byte(line)); len(short) != len(line)-len(pic) {
		t.Errorf("%d of %d bytes left", len(short), len(line))
	}
	src := parseLine([]byte(line))
	if len(src) != 1 || !strings.HasSuffix(string(src[0].text), `" ok`) || len(src[0].text) < len(pic) {
		t.Errorf("got %d sources", len(src))
	}
}

func TestSearchWords(t *testing.T) {
	for _, c := range []struct{ clip, want string }{
		{"● The implementation of\n  something", "implementation something"},
		{"  one paragraph\n\n  yes no", ""}, // the second has no word to look for
		{"  שלום עולם", ""},
	} {
		if got := string(bytes.Join(searchWords(c.clip), []byte(" "))); got != c.want {
			t.Errorf("%q: %q, want %q", c.clip, got, c.want)
		}
	}
}

// Text whose words don't help must still be found, and so must an older session.
func TestFindsOlderSessions(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string, age time.Duration) {
		p := filepath.Join(dir, name+".jsonl")
		os.WriteFile(p, []byte(`{"type":"assistant","message":{"content":"`+text+`"}}`+"\n"), 0o644)
		at := time.Now().Add(-age)
		os.Chtimes(p, at, at)
	}
	write("new", "something else entirely, not what was copied", time.Minute)
	write("old", "it is so on the way to it, as he and we do", time.Hour)
	write("older", "the implementation was finished a long time ago", 2*time.Hour)
	s := newSessions(func() []string { return []string{dir} })
	for _, clip := range []string{"  it is so on the way\n  to it, as he and we do", "  the implementation was\n  finished a long time ago"} {
		if got, ok := Restore(clip, s.For(clip)); !ok || strings.Contains(got, "\n") {
			t.Errorf("%v %q", ok, got)
		}
	}
}
