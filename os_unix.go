//go:build !windows

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func extraConfigDirs() []string { return nil }
func doubleClicked() bool       { return false }
func setupDialog()              {}

func pidFile() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	dir = filepath.Join(dir, "unwrapcopy")
	os.MkdirAll(dir, 0o700)
	return filepath.Join(dir, "pid")
}

// lock holds an flock on the pid file for as long as the program runs.
func lock() (func(), bool) {
	f, err := os.OpenFile(pidFile(), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, false
	}
	// isRunning takes the lock for an instant to look; that must not count as another copy.
	for i := 0; syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil; i++ {
		if i == 10 {
			f.Close()
			return nil, false
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.Truncate(0)
	f.WriteAt([]byte(strconv.Itoa(os.Getpid())), 0)
	return func() { f.Close() }, true
}

func isRunning() bool {
	f, err := os.Open(pidFile())
	if err != nil {
		return false
	}
	defer f.Close()
	return syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) != nil
}

func stopRunning() error {
	if !isRunning() {
		fmt.Println("Not running.")
		return nil
	}
	b, _ := os.ReadFile(pidFile())
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return err
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		return err
	}
	for i := 0; i < 30 && isRunning(); i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if isRunning() {
		return errors.New("it did not stop")
	}
	fmt.Println("Stopped.")
	return nil
}

func spawnBackground() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	c := exec.Command(exe, "background")
	c.Dir = "/"
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		return err
	}
	return c.Process.Release()
}

func writeAutostart(path, content string, on bool) error {
	if !on {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

func autostartOn() bool { _, err := os.Stat(autostartPath()); return err == nil }
