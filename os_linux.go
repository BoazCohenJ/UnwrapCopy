package main

import (
	"bytes"
	"errors"
	"hash/fnv"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// linuxClipboard polls through xclip or xsel. On Wayland it goes through
// XWayland, because wl-paste can take the keyboard focus on every call.
type linuxClipboard struct{ read, write []string }

func openClipboard() (Clipboard, error) {
	if os.Getenv("DISPLAY") == "" {
		return nil, errors.New("no X11 or XWayland display found; `unwrapcopy fix` still works")
	}
	if p, err := exec.LookPath("xclip"); err == nil {
		return &linuxClipboard{[]string{p, "-selection", "clipboard", "-o"}, []string{p, "-selection", "clipboard", "-i"}}, nil
	}
	if p, err := exec.LookPath("xsel"); err == nil {
		return &linuxClipboard{[]string{p, "-b", "-o"}, []string{p, "-b", "-i"}}, nil
	}
	return nil, errors.New("install xclip or xsel first")
}

func (*linuxClipboard) Interval() time.Duration { return 400 * time.Millisecond }

func (c *linuxClipboard) get() (string, bool) {
	cmd := exec.Command(c.read[0], c.read[1:]...)
	timer := time.AfterFunc(2*time.Second, func() {
		if cmd.Process != nil {
			cmd.Process.Kill()
		}
	})
	defer timer.Stop()
	out, err := cmd.Output()
	return string(out), err == nil
}

func (c *linuxClipboard) Seq() uint64 {
	s, _ := c.get()
	h := fnv.New64a()
	h.Write([]byte(s))
	return h.Sum64()
}

func (c *linuxClipboard) Read() (string, bool) {
	// Password managers mark what they copy with this. xsel can't ask for it.
	if strings.HasSuffix(c.read[0], "xclip") {
		hint := &linuxClipboard{read: append(slices.Clone(c.read), "-t", "x-kde-passwordManagerHint")}
		if h, ok := hint.get(); ok && strings.TrimSpace(h) == "secret" {
			return "", false
		}
	}
	return c.get()
}

func (c *linuxClipboard) Write(text string, seq uint64) error {
	if c.Seq() != seq {
		return errors.New("the clipboard changed in the meantime")
	}
	cmd := exec.Command(c.write[0], c.write[1:]...)
	cmd.Stdin = bytes.NewReader([]byte(text))
	return cmd.Run()
}

func autostartPath() string {
	dir, _ := os.UserConfigDir()
	return filepath.Join(dir, "autostart", "unwrapcopy.desktop")
}

func setAutostart(on bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe = strings.NewReplacer(`\`, `\\\\`, `"`, `\\"`, "`", "\\\\`", `$`, `\\$`, `%`, `%%`).Replace(exe)
	return writeAutostart(autostartPath(), "[Desktop Entry]\nType=Application\nName=UnwrapCopy\nExec=\""+exe+"\" background\n", on)
}
