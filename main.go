// Command mdview is a sandboxed Markdown viewer for the Linux desktop.
package main

// The sandbox is applied by a C constructor in pkg/sandbox before main runs;
// sandbox_enable.c in this directory switches it on for this binary. The
// import of "C" makes cgo compile that file.

import "C"

import (
	_ "embed"
	"flag"
	"fmt"
	"os"
	"runtime"

	"mdview/pkg/sandbox"
	"mdview/pkg/security"
	"mdview/pkg/ui"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

//go:embed welcome.md
var welcomeMarkdown string

// GTK must be driven from the main OS thread.
func init() { runtime.LockOSThread() }

func main() {
	showVersion := flag.Bool("version", false, "print version information and exit")
	// Read by the sandbox constructor before main runs; declared here so the
	// flag is accepted and documented.
	flag.Bool("no-sandbox", false, "run without the Landlock sandbox (for debugging or unusual setups)")
	check := flag.Bool("sandbox-check", false, "test the sandbox of this system and exit")
	flag.Usage = func() {
		_, _ = fmt.Fprintf(flag.CommandLine.Output(), "Usage: %s [options] [file.md]\n\nOptions:\n", os.Args[0])
		flag.PrintDefaults()
	}
	flag.Parse()

	st := sandbox.Current()
	if st.Landlock && st.Helper {
		security.OpenDenied = sandbox.OpenDocument
	}
	switch {
	case *showVersion:
		fmt.Printf("mdview %s (%s, %s/%s)\n", version, runtime.Version(), runtime.GOOS, runtime.GOARCH)
		return
	case *check:
		os.Exit(runSandboxCheck(st))
	}
	if st.Requested && !st.Landlock {
		fmt.Fprintf(os.Stderr, "mdview: warning: Landlock sandbox not active (kernel ABI %d) %s\n", st.LandlockABI, st.Error)
	}
	if st.RuleErrors > 0 {
		fmt.Fprintf(os.Stderr, "mdview: warning: the kernel rejected %d sandbox rules; some files may be unreadable\n", st.RuleErrors)
	}
	if flag.NArg() > 1 {
		fmt.Fprintln(os.Stderr, "mdview: only the first file is opened")
	}

	app, err := ui.NewApp(st)
	if err != nil {
		fmt.Fprintln(os.Stderr, "mdview:", err)
		os.Exit(1)
	}
	if flag.NArg() == 0 || app.LoadFile(flag.Arg(0), true) != nil {
		app.ShowWelcome(welcomeMarkdown)
	}
	app.Run()
}
