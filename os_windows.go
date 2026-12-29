package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	advapi32 = syscall.NewLazyDLL("advapi32.dll")

	pSeq          = user32.NewProc("GetClipboardSequenceNumber")
	pOpen         = user32.NewProc("OpenClipboard")
	pClose        = user32.NewProc("CloseClipboard")
	pEmpty        = user32.NewProc("EmptyClipboard")
	pGet          = user32.NewProc("GetClipboardData")
	pSet          = user32.NewProc("SetClipboardData")
	pHas          = user32.NewProc("IsClipboardFormatAvailable")
	pRegister     = user32.NewProc("RegisterClipboardFormatW")
	pMessageBox   = user32.NewProc("MessageBoxW")
	pAlloc        = kernel32.NewProc("GlobalAlloc")
	pFree         = kernel32.NewProc("GlobalFree")
	pLock         = kernel32.NewProc("GlobalLock")
	pUnlock       = kernel32.NewProc("GlobalUnlock")
	pSize         = kernel32.NewProc("GlobalSize")
	pMove         = kernel32.NewProc("RtlMoveMemory")
	pMutex        = kernel32.NewProc("CreateMutexW")
	pOpenMutex    = kernel32.NewProc("OpenMutexW")
	pCreateEvent  = kernel32.NewProc("CreateEventW")
	pOpenEvent    = kernel32.NewProc("OpenEventW")
	pSetEvent     = kernel32.NewProc("SetEvent")
	pConsoleList  = kernel32.NewProc("GetConsoleProcessList")
	pRegSetValue  = advapi32.NewProc("RegSetValueExW")
	pRegDelete    = advapi32.NewProc("RegDeleteValueW")
	pRegCreateKey = advapi32.NewProc("RegCreateKeyExW")
)

const (
	cfUnicodeText = 13
	instanceName  = `Local\UnwrapCopy.running`
	stopName      = `Local\UnwrapCopy.stop`
)

func utf16(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

type winClipboard struct{ private []uintptr }

func openClipboard() (Clipboard, error) {
	c := &winClipboard{}
	// Password managers mark what they copy with these.
	for _, n := range []string{"ExcludeClipboardContentFromMonitorProcessing", "Clipboard Viewer Ignore"} {
		f, _, _ := pRegister.Call(uintptr(unsafe.Pointer(utf16(n))))
		c.private = append(c.private, f)
	}
	return c, nil
}

func (*winClipboard) Interval() time.Duration { return 80 * time.Millisecond }
func (*winClipboard) Seq() uint64             { r, _, _ := pSeq.Call(); return uint64(r) }

// open waits its turn: only one program can have the clipboard open.
func (*winClipboard) open() bool {
	for i := 0; i < 40; i++ {
		if r, _, _ := pOpen.Call(0); r != 0 {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

func (c *winClipboard) Read() (string, bool) {
	for _, f := range c.private {
		if r, _, _ := pHas.Call(f); r != 0 {
			return "", false
		}
	}
	if r, _, _ := pHas.Call(cfUnicodeText); r == 0 {
		return "", false
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if !c.open() {
		return "", false
	}
	defer pClose.Call()
	h, _, _ := pGet.Call(cfUnicodeText)
	if h == 0 {
		return "", false
	}
	size, _, _ := pSize.Call(h)
	p, _, _ := pLock.Call(h)
	if p == 0 || size < 2 {
		return "", false
	}
	defer pUnlock.Call(h)
	buf := make([]uint16, size/2)
	pMove.Call(uintptr(unsafe.Pointer(&buf[0])), p, uintptr(len(buf)*2))
	return syscall.UTF16ToString(buf), true
}

func (c *winClipboard) Write(text string, seq uint64) error {
	u, err := syscall.UTF16FromString(strings.ReplaceAll(text, "\n", "\r\n"))
	if err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if !c.open() {
		return errors.New("another program is holding the clipboard")
	}
	defer pClose.Call()
	if c.Seq() != seq {
		return errors.New("the clipboard changed in the meantime")
	}
	h, _, _ := pAlloc.Call(2 /* GMEM_MOVEABLE */, uintptr(len(u)*2))
	if h == 0 {
		return errors.New("out of memory")
	}
	p, _, _ := pLock.Call(h)
	pMove.Call(p, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)*2))
	pUnlock.Call(h)
	pEmpty.Call()
	if r, _, e := pSet.Call(cfUnicodeText, h); r == 0 {
		pFree.Call(h)
		return e
	}
	return nil
}

func lock() (func(), bool) {
	h, _, e := pMutex.Call(0, 0, uintptr(unsafe.Pointer(utf16(instanceName))))
	if h == 0 {
		return nil, false
	}
	if e == syscall.ERROR_ALREADY_EXISTS {
		syscall.CloseHandle(syscall.Handle(h))
		return nil, false
	}
	ev, _, _ := pCreateEvent.Call(0, 1, 0, uintptr(unsafe.Pointer(utf16(stopName))))
	go func() {
		syscall.WaitForSingleObject(syscall.Handle(ev), syscall.INFINITE)
		os.Exit(0)
	}()
	return func() { syscall.CloseHandle(syscall.Handle(h)) }, true
}

func isRunning() bool {
	h, _, e := pOpenMutex.Call(0x100000 /* SYNCHRONIZE */, 0, uintptr(unsafe.Pointer(utf16(instanceName))))
	if h == 0 {
		return e == syscall.ERROR_ACCESS_DENIED // a copy started as administrator
	}
	syscall.CloseHandle(syscall.Handle(h))
	return true
}

func stopRunning() error {
	if !isRunning() {
		fmt.Println("Not running.")
		return nil
	}
	h, _, e := pOpenEvent.Call(2 /* EVENT_MODIFY_STATE */, 0, uintptr(unsafe.Pointer(utf16(stopName))))
	if e == syscall.ERROR_ACCESS_DENIED {
		return errors.New("it was started as administrator, so stop it from an administrator terminal")
	}
	if h == 0 {
		return e
	}
	pSetEvent.Call(h)
	syscall.CloseHandle(syscall.Handle(h))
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
	c.Dir = os.TempDir() // don't keep the current folder in use
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000 /* CREATE_NO_WINDOW */ | syscall.CREATE_NEW_PROCESS_GROUP}
	if err := c.Start(); err != nil {
		return err
	}
	return c.Process.Release()
}

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

func openRunKey() (syscall.Handle, error) {
	var h syscall.Handle
	r, _, _ := pRegCreateKey.Call(syscall.HKEY_CURRENT_USER, uintptr(unsafe.Pointer(utf16(runKey))), 0, 0, 0,
		syscall.KEY_READ|syscall.KEY_WRITE, 0, uintptr(unsafe.Pointer(&h)), 0)
	if r != 0 {
		return 0, syscall.Errno(r)
	}
	return h, nil
}

func setAutostart(on bool) error {
	k, err := openRunKey()
	if err != nil {
		return err
	}
	defer syscall.RegCloseKey(k)
	name := uintptr(unsafe.Pointer(utf16("UnwrapCopy")))
	if !on {
		if r, _, _ := pRegDelete.Call(uintptr(k), name); r != 0 && syscall.Errno(r) != syscall.ERROR_FILE_NOT_FOUND {
			return syscall.Errno(r)
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	v, _ := syscall.UTF16FromString(`"` + exe + `" start`)
	if r, _, _ := pRegSetValue.Call(uintptr(k), name, 0, syscall.REG_SZ, uintptr(unsafe.Pointer(&v[0])), uintptr(len(v)*2)); r != 0 {
		return syscall.Errno(r)
	}
	return nil
}

func autostartOn() bool {
	k, err := openRunKey()
	if err != nil {
		return false
	}
	defer syscall.RegCloseKey(k)
	return syscall.RegQueryValueEx(k, utf16("UnwrapCopy"), nil, nil, nil, nil) == nil
}

// doubleClicked reports whether the program was opened from Explorer: it then
// has no console, or (before Windows 11 24H2) one to itself.
func doubleClicked() bool {
	var ids [2]uint32
	n, _, _ := pConsoleList.Call(uintptr(unsafe.Pointer(&ids[0])), 2)
	if n == 0 {
		st, err := os.Stdout.Stat()
		return err != nil || st == nil
	}
	return n == 1
}

func messageBox(text string, flags uintptr) uintptr {
	r, _, _ := pMessageBox.Call(0, uintptr(unsafe.Pointer(utf16(text))), uintptr(unsafe.Pointer(utf16("UnwrapCopy"))), flags|0x10000)
	return r
}

func setupDialog() {
	const yesNo, info, warn, question, yes = 4, 0x40, 0x30, 0x20, 6
	if isRunning() && autostartOn() {
		if messageBox("UnwrapCopy is running and starts when you log in.\n\nStop it and remove it from login?", yesNo|question|0x100) == yes {
			setAutostart(false)
			stopRunning()
		}
		return
	}
	if messageBox("Text you copy from Claude Code will paste without the broken lines and extra spaces.\n\n"+
		"Run UnwrapCopy in the background and start it when you log in?\n\n"+
		"To undo this later, open UnwrapCopy again. Keep the file where it is now.", yesNo|question) != yes {
		return
	}
	err := setAutostart(true)
	if err == nil {
		err = start()
	}
	if err != nil {
		messageBox("That didn't work: "+err.Error(), warn)
		return
	}
	messageBox("UnwrapCopy is running. Copy from Claude Code as usual.", info)
}

var wslDirs struct {
	at   time.Time
	dirs []string
}

// extraConfigDirs finds Claude Code inside WSL distros that are already
// running. It never starts one.
func extraConfigDirs() []string {
	if time.Since(wslDirs.at) < 30*time.Second {
		return wslDirs.dirs
	}
	wslDirs.at, wslDirs.dirs = time.Now(), nil
	wsl := filepath.Join(os.Getenv("SystemRoot"), "System32", "wsl.exe")
	c := exec.Command(wsl, "--list", "--running", "--quiet")
	c.Env = append(os.Environ(), "WSL_UTF8=1")
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
	timer := time.AfterFunc(2*time.Second, func() {
		if c.Process != nil {
			c.Process.Kill()
		}
	})
	defer timer.Stop()
	out, err := c.Output()
	if err != nil {
		return nil
	}
	for _, name := range strings.Fields(strings.ReplaceAll(string(out), "\x00", "")) {
		if strings.HasPrefix(name, "docker-desktop") {
			continue
		}
		base := `\\wsl.localhost\` + name
		wslDirs.dirs = append(wslDirs.dirs, base+`\root\.claude`)
		homes, _ := os.ReadDir(base + `\home`)
		for _, h := range homes {
			wslDirs.dirs = append(wslDirs.dirs, base+`\home\`+h.Name()+`\.claude`)
		}
	}
	return wslDirs.dirs
}
