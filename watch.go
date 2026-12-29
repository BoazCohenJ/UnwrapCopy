package main

import (
	"fmt"
	"io"
	"runtime/debug"
	"strings"
	"time"
)

// Clipboard is what the watcher needs from the operating system.
type Clipboard interface {
	// Seq changes whenever the clipboard does.
	Seq() uint64
	// Read returns the text, or false if there is none, it is marked private, or
	// another program is holding the clipboard.
	Read() (string, bool)
	// Write replaces the text, unless the clipboard changed after seq.
	Write(text string, seq uint64) error
	Interval() time.Duration
}

// Another program can hold the clipboard for a moment after a copy, so a failed
// read or write is tried again on this many ticks.
const attempts = 6

func watch(cb Clipboard, s *Sessions, log io.Writer, stop <-chan struct{}) {
	last := cb.Seq()
	var looked time.Time
	written := ""
	failed := 0
	tick := time.NewTicker(cb.Interval())
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
		}
		if !looked.IsZero() && time.Since(looked) > 5*time.Minute {
			looked = time.Time{}
			s.Forget()
			debug.FreeOSMemory()
		}
		seq := cb.Seq()
		if seq != last {
			last, failed = seq, 0
		} else if failed == 0 || failed >= attempts {
			continue
		}
		text, ok := cb.Read()
		if !ok {
			failed++
			continue
		}
		tries := failed
		failed = 0
		// Recognise our own text by content: skipping "the change we just made"
		// would also skip something copied right after it.
		if len(text) > 1<<20 || strings.ReplaceAll(text, "\r\n", "\n") == written {
			continue
		}
		t := time.Now()
		if looksRendered(splitClip(text)) {
			looked = t
		}
		fixed, ok := Restore(text, s.Each())
		if !ok || fixed == strings.ReplaceAll(text, "\r\n", "\n") {
			continue
		}
		if cb.Write(fixed, seq) != nil {
			failed = tries + 1
		} else {
			written = fixed
			fmt.Fprintf(log, "%s  restored %d characters, %d rows -> %d (%d ms)\n", t.Format("15:04:05"),
				len([]rune(fixed)), rows(text), rows(fixed), time.Since(t).Milliseconds())
		}
	}
}

func rows(s string) int { return strings.Count(strings.TrimRight(s, "\r\n"), "\n") + 1 }
