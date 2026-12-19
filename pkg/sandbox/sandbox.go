// Package sandbox reports and uses the process sandbox that sandbox.c sets
// up before the Go runtime starts. See sandbox.c for the design.
//
// A binary opts in by defining the C symbol mdview_sandbox_enabled (see
// sandbox_enable.c in the main package); other binaries that link this
// package, such as test binaries, are never sandboxed.
package sandbox

/*
#cgo CFLAGS: -O2 -Wall -Wextra -Wno-unused-parameter -D_FORTIFY_SOURCE=2 -fstack-protector-strong
#include <stdlib.h>
#include "sandbox.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"unsafe"
)

// Status describes what the sandbox enforces.
type Status struct {
	Requested        bool // not disabled with --no-sandbox
	NoNewPrivs       bool
	LandlockABI      int
	Landlock         bool
	HomePrivate      bool // hidden entries of the home folder are unreadable
	FilesystemWrites bool // writes are blocked
	Exec             bool // running programs is blocked
	NetworkTCP       bool
	NetworkUDP       bool
	UnixSockets      bool // D-Bus and other pathname UNIX sockets are blocked
	AbstractSockets  bool
	Signals          bool
	Seccomp          bool // user namespaces, io_uring, bpf, ptrace... denied
	AllThreads       bool
	Helper           bool // link helper process available
	RuleErrors       int
	Error            string
}

// Current returns the sandbox status of this process.
func Current() Status {
	s := C.mdview_sandbox_get_status()
	return Status{
		Requested:        s.requested != 0,
		NoNewPrivs:       s.no_new_privs != 0,
		LandlockABI:      int(s.landlock_abi),
		Landlock:         s.landlock != 0,
		HomePrivate:      s.home_private != 0,
		FilesystemWrites: s.fs_write_blocked != 0,
		Exec:             s.exec_blocked != 0,
		NetworkTCP:       s.net_tcp != 0,
		NetworkUDP:       s.net_udp != 0,
		UnixSockets:      s.unix_sockets != 0,
		AbstractSockets:  s.abstract_unix != 0,
		Signals:          s.signals != 0,
		Seccomp:          s.seccomp != 0,
		AllThreads:       s.all_threads != 0,
		Helper:           s.broker != 0,
		RuleErrors:       int(s.rule_errors),
		Error:            C.GoString(&s.error[0]),
	}
}

// Summary is a one-line description for the status bar.
func (s Status) Summary() string {
	switch {
	case !s.Requested:
		return "⚠ Not sandboxed (--no-sandbox)"
	case s.Landlock && s.AllThreads:
		return fmt.Sprintf("\U0001f512 Sandboxed (Landlock ABI %d)", s.LandlockABI)
	case s.Landlock:
		return "\U0001f512 Partially sandboxed"
	case s.NoNewPrivs:
		return "⚠ No Landlock (kernel too old?)"
	}
	return "⚠ Not sandboxed"
}

// Details lists every protection and whether it is active.
func (s Status) Details() []string {
	mark := func(on bool, what string) string {
		if on {
			return "✔ " + what
		}
		return "✘ " + what
	}
	lines := []string{
		mark(s.NoNewPrivs, "No privilege escalation (PR_SET_NO_NEW_PRIVS)"),
		mark(s.Landlock, fmt.Sprintf("Landlock sandbox (kernel ABI %d)", s.LandlockABI)),
		mark(s.Landlock && s.AllThreads, "Applies to every thread of the process"),
		mark(s.HomePrivate, "Hidden files and folders of the home folder unreadable (~/.ssh, ~/.config...)"),
		mark(s.FilesystemWrites, "File writes, deletions and renames blocked"),
		mark(s.Exec, "Starting programs blocked (only sandboxed image decoders may run)"),
		mark(s.NetworkTCP, "TCP network access blocked"),
		mark(s.NetworkUDP, "UDP network access blocked"),
		mark(s.UnixSockets, "D-Bus and other local sockets blocked (ABI 9+)"),
		mark(s.AbstractSockets, "Abstract UNIX sockets blocked (ABI 6+, Wayland)"),
		mark(s.Signals, "Signals to other processes blocked (ABI 6+)"),
		mark(s.Seccomp, "Network sockets, user namespaces, io_uring, bpf and ptrace blocked (seccomp)"),
		mark(s.Helper, "Helper process for opening links"),
	}
	if s.RuleErrors > 0 {
		lines = append(lines, fmt.Sprintf("%d sandbox rules were rejected by the kernel", s.RuleErrors))
	}
	if s.Error != "" {
		lines = append(lines, "Error: "+s.Error)
	}
	return lines
}

func errnoErr(rc C.int) error {
	if rc == 0 {
		return nil
	}
	return syscall.Errno(rc)
}

// OpenURL hands an http, https or mailto URL to the desktop's default
// handler via xdg-open, without a shell. Under Landlock the helper process
// starts xdg-open so that the browser does not inherit the sandbox.
func OpenURL(url string) error {
	if strings.IndexByte(url, 0) >= 0 {
		return errors.New("invalid URL")
	}
	curl := C.CString(url)
	defer C.free(unsafe.Pointer(curl))
	if err := errnoErr(C.mdview_url_allowed(curl)); err != nil {
		return fmt.Errorf("only http, https and mailto links can be opened: %w", err)
	}
	if Current().Landlock {
		if err := errnoErr(C.mdview_broker_open_url(curl)); err != nil {
			return fmt.Errorf("could not open the link: %w", err)
		}
		return nil
	}
	cmd := exec.Command("xdg-open", url)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("could not start xdg-open: %w", err)
	}
	go func() { _ = cmd.Wait() }() // reap the child
	return nil
}

// OpenDocument asks the helper process to open a document that the sandbox
// lets the viewer read but not open: Landlock ties the permission for a
// single file to the file, not to its name, so it is lost when an editor
// saves by replacing the file. The helper only opens regular files that
// were named on the command line or lie directly in the home folder and are
// not hidden. path must be absolute.
func OpenDocument(path string) (*os.File, error) {
	if strings.IndexByte(path, 0) >= 0 {
		return nil, syscall.EINVAL
	}
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))
	fd := C.int(-1)
	if err := errnoErr(C.mdview_broker_open_document(cpath, &fd)); err != nil {
		return nil, err
	}
	_ = syscall.SetNonblock(int(fd), false) // opened non-blocking in case it was a FIFO
	return os.NewFile(uintptr(fd), path), nil
}

// X11TCPPort returns the TCP port used by an X11 DISPLAY value, or -1 for
// local displays.
func X11TCPPort(display string) int {
	c := C.CString(display)
	defer C.free(unsafe.Pointer(c))
	return int(C.mdview_x11_tcp_port(c))
}
