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
	// Read returns the text, or false if there is none or it is marked private.
	Read() (string, bool)
	// Write replaces the text, unless the clipboard changed after seq.
	Write(text string, seq uint64) error
	Interval() time.Duration
}

func watch(cb Clipboard, s *Sessions, log io.Writer, stop <-chan struct{}) {
	last := cb.Seq()
	var looked time.Time
	written := ""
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
		if seq == last {
			continue
		}
		last = seq
		text, ok := cb.Read()
		// Recognise our own text by content: skipping "the change we just made"
		// would also skip something copied right after it.
		if !ok || len(text) > 1<<20 || strings.ReplaceAll(text, "\r\n", "\n") == written {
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
		if cb.Write(fixed, seq) == nil {
			written = fixed
			fmt.Fprintf(log, "%s  restored %d characters, %d rows -> %d (%d ms)\n", t.Format("15:04:05"),
				len([]rune(fixed)), rows(text), rows(fixed), time.Since(t).Milliseconds())
		}
	}
}

func rows(s string) int { return strings.Count(strings.TrimRight(s, "\r\n"), "\n") + 1 }
