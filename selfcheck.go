package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"

	"mdview/pkg/sandbox"
)

// probeThreads is how many OS threads repeat the core probes: a sandbox
// that only covers some threads (the problem this design fixes) fails here.
const probeThreads = 8

type checker struct {
	failures int
	out      []string
}

func (c *checker) report(ok bool, format string, args ...any) {
	status := "PASS"
	if !ok {
		status = "FAIL"
		c.failures++
	}
	c.out = append(c.out, fmt.Sprintf("  %s %s", status, fmt.Sprintf(format, args...)))
}

func (c *checker) skip(format string, args ...any) {
	c.out = append(c.out, fmt.Sprintf("  SKIP %s", fmt.Sprintf(format, args...)))
}

// expectDenied checks the outcome of an operation the sandbox should block.
func (c *checker) expectDenied(enforced bool, what string, err error) {
	switch {
	case !enforced:
		c.skip("%s (not enforced on this kernel)", what)
	case err != nil && (errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM)):
		c.report(true, "%s is blocked", what)
	default:
		c.report(false, "%s is NOT blocked (err=%v)", what, err)
	}
}

// expectNoNetwork is expectDenied for network sockets, which the sandbox
// blocks when they are created (seccomp) or used (Landlock).
func (c *checker) expectNoNetwork(enforced bool, what string, err error) {
	if errors.Is(err, syscall.EAFNOSUPPORT) {
		err = syscall.EACCES
	}
	c.expectDenied(enforced, what, err)
}

// tryRead reports whether this process can open a file for reading.
func tryRead(path string) error {
	f, err := os.Open(path)
	if err == nil {
		_ = f.Close()
	}
	return err
}

// tryHelper reports whether the helper process opens a file.
func tryHelper(path string) error {
	f, err := sandbox.OpenDocument(path)
	if err == nil {
		_ = f.Close()
	}
	return err
}

// ownReadable reports whether the file permissions let this user read a
// regular file, so that a refusal can only come from the sandbox.
func ownReadable(path string) bool {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid() && fi.Mode().Perm()&0o400 != 0
}

// firstFile returns a readable regular file directly in dir, or "".
func firstFile(dir string) string {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if p := filepath.Join(dir, e.Name()); ownReadable(p) {
			return p
		}
	}
	return ""
}

// The entries of the home folder that mdview may read although they are
// hidden, or that are only partly private (see add_settings_rules in
// pkg/sandbox/sandbox.c).
var notPrivate = map[string]bool{
	".config": true, ".local": true, ".cache": true, ".fonts": true, ".fonts.conf": true, ".fonts.conf.d": true,
	".fontconfig": true, ".icons": true, ".cursors": true, ".themes": true, ".XCompose": true, ".Xdefaults": true,
	".Xauthority": true, ".gtk-bookmarks": true,
}

// homeSamples are files of the home folder to probe; "" where there is none.
type homeSamples struct {
	hidden  string // in a hidden entry
	visible string // a visible file directly in the home folder
	nested  string // a file in a visible folder
	linked  string // reached through a visible link into a hidden entry
}

func findHomeSamples(home string) homeSamples {
	var s homeSamples
	entries, _ := os.ReadDir(home)
	// Keys first: they are what the sandbox is meant to protect.
	sort.SliceStable(entries, func(i, j int) bool {
		key := func(name string) bool { return name == ".ssh" || name == ".gnupg" }
		return key(entries[i].Name()) && !key(entries[j].Name())
	})
	for _, e := range entries {
		name, path := e.Name(), filepath.Join(home, e.Name())
		hidden := strings.HasPrefix(name, ".")
		switch {
		case hidden && notPrivate[name], name == "snap":
		case hidden && s.hidden == "":
			if e.IsDir() {
				s.hidden = firstFile(path)
			} else if ownReadable(path) {
				s.hidden = path
			}
		case hidden:
		case e.Type().IsRegular() && s.visible == "" && ownReadable(path):
			s.visible = path
		case e.IsDir() && s.nested == "":
			s.nested = firstFile(path)
		case e.Type()&os.ModeSymlink != 0 && s.linked == "":
			target, err := filepath.EvalSymlinks(path)
			if err != nil {
				continue
			}
			if rel, err := filepath.Rel(home, target); err != nil || !strings.HasPrefix(rel, ".") || strings.HasPrefix(rel, "..") {
				continue
			}
			if fi, err := os.Stat(target); err == nil && fi.IsDir() {
				if inner := firstFile(target); inner != "" {
					s.linked = filepath.Join(path, filepath.Base(inner))
				}
			} else if ownReadable(target) {
				s.linked = path
			}
		}
	}
	return s
}

// checkHome probes the rules for the home folder: documents are readable,
// hidden files and folders are not, and the helper applies the same policy.
func (c *checker) checkHome(st sandbox.Status, home string) {
	tilde := func(path string) string { return "~" + strings.TrimPrefix(path, home) }
	s := findHomeSamples(home)
	if s.hidden != "" {
		c.expectDenied(st.HomePrivate, "reading a hidden file of the home folder ("+tilde(s.hidden)+")", tryRead(s.hidden))
		c.expectDenied(st.HomePrivate && st.Helper, "getting it from the helper", tryHelper(s.hidden))
	} else {
		c.skip("reading a hidden file of the home folder (found none to try)")
	}
	if s.linked != "" {
		c.expectDenied(st.HomePrivate, "reading a hidden file through a visible link ("+tilde(s.linked)+")", tryRead(s.linked))
	}
	if s.nested != "" {
		err := tryRead(s.nested)
		c.report(err == nil, "reading a document in a folder of the home folder works (err=%v)", err)
		c.expectDenied(st.Helper, "getting a file the helper is not meant for", tryHelper(s.nested))
	}
	if s.visible != "" && st.Helper {
		// The viewer reads these itself until they are replaced; then the
		// helper opens them.
		err := tryHelper(s.visible)
		c.report(err == nil, "the helper opens a document directly in the home folder (err=%v)", err)
	}
	if config, err := os.UserConfigDir(); err == nil {
		if settings := filepath.Join(config, "gtk-3.0", "settings.ini"); ownReadable(settings) {
			err := tryRead(settings)
			c.report(err == nil, "reading the GTK settings works (err=%v)", err)
		}
	}
	c.expectDenied(st.Helper, "getting a system file from the helper", tryHelper("/etc/passwd"))
}

// runSandboxCheck reports the sandbox status and probes it. It returns the
// process exit code: 1 if any enforced restriction does not hold.
func runSandboxCheck(st sandbox.Status) int {
	fmt.Println("mdview sandbox check")
	for _, line := range st.Details() {
		fmt.Println("  " + line)
	}
	if !st.Requested {
		fmt.Println("result: not sandboxed (--no-sandbox)")
		return 0
	}
	if !st.Landlock {
		fmt.Println("result: Landlock is not available; only PR_SET_NO_NEW_PRIVS is active")
		return 0
	}

	c := &checker{}
	home := os.Getenv("HOME")
	pid := os.Getpid()

	// Core probes from several OS threads.
	type threadResult struct {
		tid          int
		write, tcp   error
		writeCleanup string
	}
	results := make(chan threadResult, probeThreads)
	for i := 0; i < probeThreads; i++ {
		go func(i int) {
			runtime.LockOSThread() // never unlocked: the thread exits with the goroutine
			r := threadResult{tid: syscall.Gettid()}
			p := filepath.Join(home, fmt.Sprintf(".mdview-sandbox-probe-%d-%d", pid, i))
			f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if err == nil {
				_ = f.Close()
				r.writeCleanup = p
			}
			r.write = err
			conn, err := net.Dial("tcp", "127.0.0.1:9")
			if err == nil {
				_ = conn.Close()
			}
			r.tcp = err
			results <- r
		}(i)
	}
	tids := map[int]bool{}
	var rs []threadResult
	for i := 0; i < probeThreads; i++ {
		r := <-results
		tids[r.tid] = true
		rs = append(rs, r)
	}
	sort.Slice(rs, func(i, j int) bool { return rs[i].tid < rs[j].tid })
	for _, r := range rs {
		c.expectDenied(st.FilesystemWrites, fmt.Sprintf("creating a file in $HOME from thread %d", r.tid), r.write)
		if r.writeCleanup != "" {
			_ = os.Remove(r.writeCleanup)
		}
		c.expectNoNetwork(st.NetworkTCP, fmt.Sprintf("TCP connect from thread %d", r.tid), r.tcp)
	}
	c.report(len(tids) == probeThreads, "probes ran on %d distinct OS threads", len(tids))

	dir := filepath.Join(home, fmt.Sprintf(".mdview-sandbox-probe-dir-%d", pid))
	err := os.Mkdir(dir, 0o700)
	if err == nil {
		_ = os.Remove(dir)
	}
	c.expectDenied(st.FilesystemWrites, "creating a directory in $HOME", err)

	link := filepath.Join(home, fmt.Sprintf(".mdview-sandbox-probe-link-%d", pid))
	err = os.Symlink("/etc/hostname", link)
	if err == nil {
		_ = os.Remove(link)
	}
	c.expectDenied(st.FilesystemWrites, "creating a symlink in $HOME", err)

	err = exec.Command("/bin/true").Run()
	c.expectDenied(st.Exec, "running another program", err)

	conn, err := net.Dial("udp", "127.0.0.1:9")
	if err == nil {
		_, err = conn.Write([]byte("x"))
		_ = conn.Close()
	}
	c.expectNoNetwork(st.NetworkUDP, "sending UDP packets", err)

	if rt := os.Getenv("XDG_RUNTIME_DIR"); rt != "" {
		if _, statErr := os.Stat(filepath.Join(rt, "bus")); statErr == nil {
			conn, err := net.Dial("unix", filepath.Join(rt, "bus"))
			if err == nil {
				_ = conn.Close()
			}
			c.expectDenied(st.UnixSockets, "connecting to the D-Bus session bus", err)
		}
	}

	c.expectDenied(st.Signals, "signalling the parent process", syscall.Kill(os.Getppid(), 0))

	_, err = os.ReadFile("/etc/os-release")
	c.report(err == nil || errors.Is(err, os.ErrNotExist), "reading system files works (err=%v)", err)

	if real, err := filepath.EvalSymlinks(home); err == nil && home != "" {
		c.checkHome(st, real)
	}

	// Links are opened by a helper process that stays outside the sandbox.
	if st.Helper {
		c.report(true, "link helper is running")
	} else {
		c.report(false, "link helper is not running")
	}

	for _, line := range c.out {
		fmt.Println(line)
	}
	if !st.AllThreads {
		c.failures++
		fmt.Println("  FAIL the sandbox does not cover all threads")
	}
	if c.failures > 0 {
		fmt.Printf("result: %d check(s) failed\n", c.failures)
		return 1
	}
	fmt.Println("result: all checks passed")
	return 0
}
