package security

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestValidateFilePath(t *testing.T) {
	p, err := ValidateFilePath("test.md")
	if err != nil || !filepath.IsAbs(p) {
		t.Fatalf("ValidateFilePath(test.md) = %q, %v", p, err)
	}
	if _, err := ValidateFilePath("evil\x00path.md"); err == nil {
		t.Error("NUL byte accepted")
	}
	if _, err := ValidateFilePath(""); err == nil {
		t.Error("empty path accepted")
	}
}

func writeFile(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSafeReadFile(t *testing.T) {
	content := "# Hello Security\nThis is a test document with words."
	p := writeFile(t, "doc.md", content)

	data, meta, err := SafeReadFile(p, 1<<20)
	if err != nil {
		t.Fatalf("SafeReadFile: %v", err)
	}
	if string(data) != content {
		t.Errorf("content = %q", data)
	}
	if meta.WordCount != 10 || meta.LineCount != 2 || meta.BaseName != "doc.md" || meta.SizeBytes != int64(len(content)) {
		t.Errorf("meta = %+v", meta)
	}

	if _, _, err := SafeReadFile(p, 5); err == nil {
		t.Error("size limit not enforced")
	}
	if _, _, err := SafeReadFile(t.TempDir(), 1<<20); err == nil {
		t.Error("directory accepted")
	}
	if _, _, err := SafeReadFile("/dev/zero", 1<<20); err == nil {
		t.Error("device file accepted")
	}
}

// Under the sandbox a helper process opens some documents that the viewer
// itself is denied.
func TestSafeReadFileOpenDenied(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root is not bound by file permissions")
	}
	p := writeFile(t, "doc.md", "# Held open")
	other := writeFile(t, "other.md", "# Another file")
	held, err := os.Open(p) // what a more privileged helper can still get
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Close() }()
	if err := os.Chmod(p, 0); err != nil {
		t.Fatal(err)
	}
	defer func() { OpenDenied = nil }()

	if _, _, err := SafeReadFile(p, 0); !IsPermissionError(err) {
		t.Fatalf("without a helper: err = %v, want a permission error", err)
	}

	calls := 0
	OpenDenied = func(string) (*os.File, error) {
		calls++
		return nil, syscall.EACCES
	}
	if _, _, err := SafeReadFile(p, 0); !IsPermissionError(err) || calls != 1 {
		t.Errorf("helper refuses: err = %v after %d calls, want a permission error after 1", err, calls)
	}
	if _, _, err := SafeReadFile(filepath.Join(t.TempDir(), "missing.md"), 0); err == nil || calls != 1 {
		t.Errorf("missing file: err = %v after %d calls; the helper is only for permission errors", err, calls)
	}

	OpenDenied = func(path string) (*os.File, error) {
		if path != p {
			t.Errorf("helper asked for %q, want %q", path, p)
		}
		fd, err := syscall.Dup(int(held.Fd()))
		if err != nil {
			return nil, err
		}
		return os.NewFile(uintptr(fd), path), nil
	}
	if data, meta, err := SafeReadFile(p, 0); err != nil || string(data) != "# Held open" || meta.Path != p {
		t.Errorf("helper opens the file: %q, %+v, %v", data, meta, err)
	}

	// A file other than the one that was checked is not accepted.
	OpenDenied = func(string) (*os.File, error) { return os.Open(other) }
	if _, _, err := SafeReadFile(p, 0); err == nil {
		t.Error("a different file from the helper was accepted")
	}
}

func TestSafeReadFileRejectsFIFOWithoutBlocking(t *testing.T) {
	p := filepath.Join(t.TempDir(), "fifo.md")
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := SafeReadFile(p, 1<<20)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "pipe") {
			t.Errorf("FIFO: err = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("SafeReadFile blocked on a FIFO")
	}
}

func TestSafeReadFileSymlinkAndBinary(t *testing.T) {
	target := writeFile(t, "real.md", "hello")
	link := filepath.Join(t.TempDir(), "link.md")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	data, meta, err := SafeReadFile(link, 1<<20)
	if err != nil || string(data) != "hello" || meta.Path != link {
		t.Errorf("symlink read = %q, %+v, %v", data, meta, err)
	}

	bin := writeFile(t, "image.png", "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	if _, _, err := SafeReadFile(bin, 1<<20); err == nil {
		t.Error("binary file accepted")
	}

	bad := writeFile(t, "bad.md", "ok \xff\xfe end")
	data, _, err = SafeReadFile(bad, 1<<20)
	if err != nil || string(data) != "ok \ufffd end" {
		t.Errorf("invalid UTF-8 = %q, %v", data, err)
	}
}

func TestValidateAndClassifyLink(t *testing.T) {
	cases := []struct {
		link, doc string
		typ       URLType
		sanitized string
		resolved  string
		fragment  string
	}{
		{link: "https://golang.org/doc", typ: URLTypeExternalWeb, sanitized: "https://golang.org/doc"},
		{link: "HTTP://Example.com", typ: URLTypeExternalWeb, sanitized: "http://Example.com"},
		{link: "//example.com/x", typ: URLTypeExternalWeb, sanitized: "https://example.com/x"},
		{link: "mailto:security@example.com", typ: URLTypeMailto, sanitized: "mailto:security@example.com"},
		{link: "#architecture", typ: URLTypeAnchor, sanitized: "architecture"},
		{link: "#%C5%BC%C3%B3%C5%82%C4%87", typ: URLTypeAnchor, sanitized: "żółć"},
		{link: "guide.md", doc: "/home/user/docs/intro.md", typ: URLTypeRelativeDoc, resolved: "/home/user/docs/guide.md"},
		{link: "../README#install", doc: "/home/user/docs/intro.md", typ: URLTypeRelativeDoc, resolved: "/home/user/README", fragment: "install"},
		{link: "my%20notes.md", doc: "/d/x.md", typ: URLTypeRelativeDoc, resolved: "/d/my notes.md"},
	}
	for _, c := range cases {
		got, err := ValidateAndClassifyLink(c.link, c.doc)
		if err != nil {
			t.Errorf("%q: unexpected error %v", c.link, err)
			continue
		}
		if got.Type != c.typ || (c.sanitized != "" && got.Sanitized != c.sanitized) ||
			got.ResolvedDoc != c.resolved || got.Fragment != c.fragment {
			t.Errorf("%q: got %+v", c.link, got)
		}
	}

	for _, bad := range []string{
		"javascript:alert(1)",
		"JaVaScRiPt:alert(1)",
		"data:text/html,<script>alert(1)</script>",
		"file:///etc/passwd",
		"vbscript:msgbox",
		"https://example.com/foo\r\nBar: baz",
		"https://exa\u202emple.com",
		"https://example.com/\u200b",
		"http:///nohost",
		"",
	} {
		if _, err := ValidateAndClassifyLink(bad, "/home/user/a.md"); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if _, err := ValidateAndClassifyLink("image.png", "/home/user/a.md"); err == nil {
		t.Error("non-document relative link accepted")
	}
	if _, err := ValidateAndClassifyLink("other.md", ""); err == nil {
		t.Error("relative link without a base document accepted")
	}
}
