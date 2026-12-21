package main

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit
#import <AppKit/AppKit.h>
#include <stdlib.h>
#include <string.h>

static long pbSeq(void) { @autoreleasepool { return [NSPasteboard generalPasteboard].changeCount; } }

static char *pbRead(void) {
	@autoreleasepool {
		NSPasteboard *pb = [NSPasteboard generalPasteboard];
		// Password managers mark what they copy with these.
		if ([pb availableTypeFromArray:@[ @"org.nspasteboard.ConcealedType", @"org.nspasteboard.TransientType" ]]) return NULL;
		NSString *s = [pb stringForType:NSPasteboardTypeString];
		return s ? strdup(s.UTF8String) : NULL;
	}
}

static int pbWrite(const char *text) {
	@autoreleasepool {
		NSString *s = [NSString stringWithUTF8String:text];
		if (!s) return 0;
		NSPasteboard *pb = [NSPasteboard generalPasteboard];
		[pb clearContents];
		return [pb setString:s forType:NSPasteboardTypeString];
	}
}
*/
import "C"

import (
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"
)

type macClipboard struct{}

func openClipboard() (Clipboard, error)      { return macClipboard{}, nil }
func (macClipboard) Interval() time.Duration { return 120 * time.Millisecond }
func (macClipboard) Seq() uint64             { return uint64(C.pbSeq()) }

func (macClipboard) Read() (string, bool) {
	p := C.pbRead()
	if p == nil {
		return "", false
	}
	defer C.free(unsafe.Pointer(p))
	return C.GoString(p), true
}

func (c macClipboard) Write(text string, seq uint64) error {
	p := C.CString(text)
	defer C.free(unsafe.Pointer(p))
	if c.Seq() != seq {
		return errors.New("the clipboard changed in the meantime")
	}
	if C.pbWrite(p) == 0 {
		return errors.New("the clipboard refused the text")
	}
	return nil
}

func autostartPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", "io.github.boazcohenj.unwrapcopy.plist")
}

func setAutostart(on bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	var esc strings.Builder
	xml.EscapeText(&esc, []byte(exe))
	return writeAutostart(autostartPath(), `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>io.github.boazcohenj.unwrapcopy</string>
<key>ProgramArguments</key><array><string>`+esc.String()+`</string><string>background</string></array>
<key>RunAtLoad</key><true/>
</dict></plist>
`, on)
}
