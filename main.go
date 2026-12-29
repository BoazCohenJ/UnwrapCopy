// UnwrapCopy restores text copied from Claude Code to the way it was written.
package main

import (
	"embed"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"
)

var version = "dev"

//go:embed testdata/sample.md testdata/screen-80.txt testdata/expected.txt
var samples embed.FS

const usage = `UnwrapCopy %s
Copy from Claude Code without the broken lines.

  unwrapcopy install     run in the background, now and at every login
  unwrapcopy uninstall   stop, and remove it from login
  unwrapcopy status      is it running, and which sessions can it see

  unwrapcopy run         run in this terminal and print each fix
  unwrapcopy start|stop  start or stop the background copy
  unwrapcopy fix         restore text from stdin, print it to stdout
  unwrapcopy selftest    check the matching and the clipboard on this computer
  unwrapcopy version

It works on this computer only: no network access, nothing saved.
`

func main() {
	cmd := ""
	if len(os.Args) > 1 {
		cmd = strings.TrimLeft(os.Args[1], "-")
	} else if doubleClicked() {
		setupDialog()
		return
	}
	var err error
	switch cmd {
	case "run":
		err = run(os.Stdout)
	case "background":
		err = run(io.Discard)
	case "start":
		err = start()
	case "stop":
		err = stopRunning()
	case "install":
		// After an upgrade the old version is still the one running: replace it.
		if err = setAutostart(true); err == nil && isRunning() {
			err = stopRunning()
		}
		if err == nil {
			err = start()
		}
		if err == nil {
			fmt.Println("It will also start when you log in. Undo with: unwrapcopy uninstall")
		}
	case "uninstall":
		if err = setAutostart(false); err == nil {
			err = stopRunning()
		}
		if err == nil {
			fmt.Println("Removed from login.")
		}
	case "status":
		status()
	case "fix":
		err = fix()
	case "selftest":
		err = selftest()
	case "version", "v":
		fmt.Println(version)
	default:
		fmt.Printf(usage, version)
		if cmd != "" && cmd != "help" && cmd != "h" {
			os.Exit(2)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "unwrapcopy:", err)
		os.Exit(1)
	}
}

func run(log io.Writer) error {
	release, ok := lock()
	if !ok {
		return fmt.Errorf("already running (stop it with: unwrapcopy stop)")
	}
	defer release()
	cb, err := openClipboard()
	if err != nil {
		return err
	}
	stop := make(chan struct{})
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	go func() { <-sig; close(stop) }()
	fmt.Fprintln(log, "Watching the clipboard. Copy something from Claude Code. Ctrl+C stops.")
	watch(cb, newSessions(sessionRoots), log, stop)
	return nil
}

func start() error {
	if isRunning() {
		fmt.Println("Already running in the background.")
		return nil
	}
	if _, err := openClipboard(); err != nil {
		return err
	}
	if err := spawnBackground(); err != nil {
		return err
	}
	for i := 0; i < 50; i++ {
		if isRunning() {
			fmt.Println("Running in the background.")
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("the background copy did not start")
}

func status() {
	if isRunning() {
		fmt.Println("Running in the background.")
	} else {
		fmt.Println("Not running. Start it with: unwrapcopy install")
	}
	fmt.Println("Starts at login:", map[bool]string{true: "yes", false: "no"}[autostartOn()])
	s := newSessions(sessionRoots)
	for _, r := range sessionRoots() {
		fmt.Println("Sessions folder:", r)
	}
	files := s.recent()
	if len(files) == 0 {
		fmt.Println("No Claude Code sessions from the last 14 days found.")
		return
	}
	fmt.Printf("%d sessions from the last 14 days, the newest used %s ago.\n", len(files), time.Since(files[0].mod).Round(time.Second))
}

func fix() error {
	in, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	if out, ok := Restore(string(in), newSessions(sessionRoots).For(string(in))); ok {
		_, err = os.Stdout.WriteString(out)
		return err
	}
	os.Stdout.Write(in)
	return fmt.Errorf("not found in your recent sessions, printed unchanged")
}

// selftest restores a screen captured from Claude Code, then checks that this
// computer's clipboard can be read and written, putting its text back after.
func selftest() error {
	read := func(n string) string {
		b, _ := samples.ReadFile("testdata/" + n)
		return strings.ReplaceAll(string(b), "\r\n", "\n")
	}
	src := []*Source{newSource(read("sample.md"), false)}
	screen := read("screen-80.txt")
	from := strings.Index(screen, "  2. Then open")
	to := strings.Index(screen, "     - A nested")
	copied := screen[from:to]
	got, ok := Restore(copied, func(yield func(*Source) bool) { yield(src[0]) })
	fmt.Printf("Copied from Claude Code:\n%s\nRestored:\n%s\n", copied, got)
	if !ok || !strings.Contains(read("expected.txt"), strings.TrimSpace(got)) {
		return fmt.Errorf("matching: FAILED")
	}
	fmt.Println("Matching: ok")
	if isRunning() {
		fmt.Println("Clipboard: skipped, the background copy is using it")
		return nil
	}
	cb, err := openClipboard()
	if err != nil {
		return err
	}
	old, had := cb.Read()
	if !had {
		fmt.Println("Clipboard: skipped, it holds something that isn't text")
		return nil
	}
	const probe = "UnwrapCopy test ✓ 日本語\nline 2"
	if err := cb.Write(probe, cb.Seq()); err != nil {
		return fmt.Errorf("clipboard: %w", err)
	}
	back, _ := cb.Read()
	cb.Write(old, cb.Seq())
	if strings.ReplaceAll(back, "\r\n", "\n") != probe {
		return fmt.Errorf("clipboard: FAILED, wrote %q and read %q", probe, back)
	}
	fmt.Println("Clipboard: ok")
	return nil
}
