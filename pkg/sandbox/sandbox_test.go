package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestTestBinaryIsNotSandboxed(t *testing.T) {
	if st := Current(); st.Requested || st.Landlock || st.Helper {
		t.Fatalf("test binaries must not be sandboxed: %+v", st)
	}
}

func TestX11TCPPort(t *testing.T) {
	for display, want := range map[string]int{
		":0": -1, ":1.0": -1, "unix:0": -1, "": -1, "/tmp/launch/org.x:0": -1,
		"localhost:10.0": 6010, "127.0.0.1:0": 6000, "host:3": 6003, "host:x": -1,
	} {
		if got := X11TCPPort(display); got != want {
			t.Errorf("X11TCPPort(%q) = %d, want %d", display, got, want)
		}
	}
}

func TestOpenURLPolicy(t *testing.T) {
	for _, bad := range []string{"file:///etc/passwd", "javascript:alert(1)", "https://a b", "https://x\x7f", "-x"} {
		if err := OpenURL(bad); err == nil {
			t.Errorf("OpenURL(%q) accepted", bad)
		}
	}
}

// TestSandboxEnforcement builds the real mdview binary and runs its
// --sandbox-check self-test, which probes the restrictions from several OS
// threads and exercises the helper process.
func TestSandboxEnforcement(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the mdview binary")
	}
	bin := filepath.Join(t.TempDir(), "mdview")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Dir = "../.."
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	out, err := exec.Command(bin, "--sandbox-check").CombinedOutput()
	t.Logf("%s", out)
	if strings.Contains(string(out), "Landlock sandbox (kernel ABI 0)") {
		t.Skip("Landlock is not available on this kernel")
	}
	if err != nil {
		t.Fatalf("sandbox self-test failed: %v", err)
	}

	out, err = exec.Command(bin, "--no-sandbox", "--sandbox-check").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "not sandboxed") {
		t.Errorf("--no-sandbox self-test: %v\n%s", err, out)
	}

	// The rules for the home folder, probed in one made for the purpose. It
	// lies in the folder for temporary files, which the sandbox allows
	// reading: the home folder must be left out of that.
	home := t.TempDir()
	for name, content := range map[string]string{
		".ssh/id_ed25519":              "not a real key\n",
		".config/gtk-3.0/settings.ini": "[Settings]\n",
		"notes.md":                     "# Notes\n",
		"Documents/doc.md":             "# Document\n",
	} {
		path := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(".ssh", filepath.Join(home, "keys")); err != nil {
		t.Fatal(err)
	}
	check := exec.Command(bin, "--sandbox-check")
	check.Env = []string{"HOME=" + home}
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); name != "HOME" && !strings.HasPrefix(name, "XDG_") || name == "XDG_RUNTIME_DIR" {
			check.Env = append(check.Env, kv)
		}
	}
	out, err = check.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Errorf("sandbox self-test in a prepared home folder failed: %v", err)
	}
	for _, want := range []string{
		"PASS reading a hidden file of the home folder (~/.ssh/id_ed25519) is blocked",
		"PASS getting it from the helper is blocked",
		"PASS reading a hidden file through a visible link (~/keys/id_ed25519) is blocked",
		"PASS reading a document in a folder of the home folder works",
		"PASS getting a file the helper is not meant for is blocked",
		"PASS the helper opens a document directly in the home folder",
		"PASS reading the GTK settings works",
	} {
		if !strings.Contains(string(out), want) {
			t.Errorf("self-test output lacks %q", want)
		}
	}
}
