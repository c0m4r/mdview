package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mdview/pkg/markdown"
	"mdview/pkg/render"
	"mdview/pkg/sandbox"
)

func TestThemesDefineEveryTag(t *testing.T) {
	for name, theme := range map[string]Theme{"dark": DarkTheme(), "light": LightTheme()} {
		defined := map[string]bool{}
		for _, ns := range theme.TagStyles(12) {
			if defined[ns.Name] {
				t.Errorf("%s: tag %q defined twice", name, ns.Name)
			}
			defined[ns.Name] = true
		}
		for _, tag := range render.KnownTags() {
			if !defined[tag] {
				t.Errorf("%s theme has no style for tag %q", name, tag)
			}
		}
		// Links must win over heading colors, so they come later.
		pos := map[string]int{}
		for i, ns := range theme.TagStyles(12) {
			pos[ns.Name] = i
		}
		if pos[render.TagLink] < pos[render.HeadingTag(1)] || pos[render.TagMark] < pos[render.TagQuote] {
			t.Errorf("%s: tag priorities are wrong", name)
		}
		if css := theme.CSS(14); !strings.Contains(css, "font-size: 14pt") || !strings.Contains(css, theme.Bg) {
			t.Errorf("%s: CSS = %q", name, css)
		}
	}
}

func TestFormatFileSize(t *testing.T) {
	for n, want := range map[int64]string{500: "500 B", 2048: "2.0 KB", 3 << 20: "3.00 MB"} {
		if got := formatFileSize(n); got != want {
			t.Errorf("formatFileSize(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestParseDocument(t *testing.T) {
	script := "#!/bin/bash\n# Title?\necho hi\n"
	for _, tc := range []struct{ path, lang string }{
		{"/tmp/run.sh", "sh"},
		{"/tmp/deploy", "bash"}, // from the "#!" line
		{"/tmp/notes.md", ""},
		{"", ""}, // the welcome page is always Markdown
	} {
		doc, lang := parseDocument(tc.path, script)
		if lang != tc.lang {
			t.Errorf("%q: language %q, want %q", tc.path, lang, tc.lang)
		}
		_, isCode := doc.Blocks[0].(*markdown.CodeBlock)
		if isCode != (tc.lang != "") {
			t.Errorf("%q: first block is %T", tc.path, doc.Blocks[0])
		}
	}
}

// TestRenderInWindow opens a real window, so it only runs when asked to:
//
//	MDVIEW_GUI_TESTS=1 go test ./pkg/ui/
func TestRenderInWindow(t *testing.T) {
	if os.Getenv("MDVIEW_GUI_TESTS") == "" {
		t.Skip("set MDVIEW_GUI_TESTS=1 to run tests that open a window")
	}
	app, err := NewApp(sandbox.Current())
	if err != nil {
		t.Skip(err)
	}
	file := os.Getenv("MDVIEW_GUI_FILE")
	if file == "" {
		file = "../../testdata/sample.md"
	}
	if err := app.LoadFile(file, true); err != nil {
		t.Fatal(err)
	}
	dir := os.Getenv("MDVIEW_SNAPSHOT_DIR")
	if dir == "" {
		dir = t.TempDir()
	}
	if !app.snapshot(1500, filepath.Join(dir, "dark.png")) {
		t.Error("snapshot failed")
	}
	if app.out == nil || (os.Getenv("MDVIEW_GUI_FILE") == "" && (len(app.out.Codes) == 0 || len(app.doc.Headings()) == 0)) {
		t.Fatal("sample document was not rendered")
	}
	checkNoHorizontalScroll(t, app)
	start := time.Now()
	app.reload(true)
	t.Logf("reload and render took %v", time.Since(start))
	app.zoom(1)
	app.toggleTheme()
	app.reload(true)
	app.snapshot(1000, filepath.Join(dir, "light.png"))
	if app.historyIdx != 0 || len(app.history) != 1 {
		t.Errorf("history = %v (%d)", app.history, app.historyIdx)
	}
}

// checkNoHorizontalScroll verifies that tables and code blocks fit in the
// window as boxes, so the document itself never scrolls sideways.
func checkNoHorizontalScroll(t *testing.T, app *App) {
	t.Helper()
	g := app.boxGeometry()
	if len(g.boxWidths) != len(app.out.Boxes) {
		t.Errorf("%d boxes in the window, %d rendered", len(g.boxWidths), len(app.out.Boxes))
	}
	if g.hscroll != 0 || g.hoverflow > 0 {
		t.Errorf("main view scrolls horizontally: position %v, overflow %v", g.hscroll, g.hoverflow)
	}
	width := g.viewWidth
	for i, w := range g.boxWidths {
		if w <= 0 || w > width {
			t.Errorf("box %d is %d px wide in a %d px view", i, w, width)
		}
		// A line shorter than its box lets the box cover the text below.
		if g.boxHeights[i] <= 1 || g.lineHeights[i] < g.boxHeights[i] {
			t.Errorf("box %d is %d px high, its line %d px", i, g.boxHeights[i], g.lineHeights[i])
		}
	}
}

// TestWideBlocksScroll opens a document with a table and a code line wider
// than the window: the page must stay in place and each box must scroll on
// its own, while vertical scrolling over a box still moves the page.
func TestWideBlocksScroll(t *testing.T) {
	if os.Getenv("MDVIEW_GUI_TESTS") == "" {
		t.Skip("set MDVIEW_GUI_TESTS=1 to run tests that open a window")
	}
	app, err := NewApp(sandbox.Current())
	if err != nil {
		t.Skip(err)
	}
	var doc strings.Builder
	doc.WriteString("> A quote first, as in the report that showed the bug.\n\nIntro paragraph.\n\n")
	doc.WriteString("|" + strings.Repeat(" wide column header |", 12) + "\n|" + strings.Repeat("---|", 12) + "\n")
	for i := 0; i < 5; i++ {
		doc.WriteString("|" + strings.Repeat(" [cell](https://example.com) |", 12) + "\n")
	}
	doc.WriteString("\n- item\n\n  ```go\n  x := \"" + strings.Repeat("long ", 80) + "\"\n  ```\n\n")
	for i := 0; i < 80; i++ {
		doc.WriteString("Paragraph to make the page scroll.\n\n")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "wide.md")
	if err := os.WriteFile(path, []byte(doc.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := app.LoadFile(path, true); err != nil {
		t.Fatal(err)
	}
	snapDir := os.Getenv("MDVIEW_SNAPSHOT_DIR")
	if snapDir == "" {
		snapDir = dir
	}
	app.snapshot(1000, filepath.Join(snapDir, "wide.png"))
	if len(app.out.Boxes) != 2 {
		t.Fatalf("want a table box and a code box, got %d", len(app.out.Boxes))
	}
	checkNoHorizontalScroll(t, app)
	if g := app.boxGeometry(); g.vscroll > 0 {
		t.Errorf("document opened scrolled down by %v px", g.vscroll)
	}

	// Documents opened one after another in a new window must each start at
	// the top, with every box on a line of its height. This sequence used to
	// leave the view scrolled down and a code box covered by the table above.
	seq, err := NewApp(sandbox.Current())
	if err != nil {
		t.Fatal(err)
	}
	tail := strings.Repeat("Paragraph to make the page scroll.\n\n", 80)
	wide := "|" + strings.Repeat(" wide column header |", 12) + "\n|" + strings.Repeat("---|", 12) + "\n|" + strings.Repeat(" c |", 12) + "\n"
	for i, src := range []string{
		"Intro\n\n- item\n\n  ```go\n  x := \"" + strings.Repeat("long ", 80) + "\"\n  ```\n\n" + tail,
		"Intro\n\n" + wide + "\n```go\nx := 1\n```\n\n" + tail,
		"Intro\n\n```go\nx := 1\n```\n\nMid\n\n```go\ny := 2\n```\n\n" + tail,
		"Intro\n\n```go\nx := 1\n```\n\n" + strings.Repeat("P.\n\n", 12),
		"Intro\n\n```go\nx := 1\n```\n\n" + tail,
		"Intro\n\n" + wide + "\n```go\nx := 1\n```\n\n" + tail,
	} {
		p := filepath.Join(dir, fmt.Sprintf("next%d.md", i))
		if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := seq.LoadFile(p, true); err != nil {
			t.Fatal(err)
		}
		seq.snapshot(700, filepath.Join(snapDir, fmt.Sprintf("seq%d.png", i)))
		checkNoHorizontalScroll(t, seq)
		if g := seq.boxGeometry(); g.vscroll > 0 {
			t.Errorf("document %d opened scrolled down by %v px", i, g.vscroll)
		}
	}
	current = app

	// Horizontal first: a vertical scroll of the page decelerates
	// kinetically for a while.
	page, inner := app.scrollBox(0, 3, 0.5)
	if inner <= 0 || page != 0 {
		t.Errorf("horizontal scroll over the table: page moved %v, table %v", page, inner)
	}
	page, inner = app.scrollBox(0, 0.5, 3)
	if page <= 0 || inner != 0 {
		t.Errorf("vertical scroll over the table: page moved %v, table %v", page, inner)
	}
	app.snapshot(300, filepath.Join(snapDir, "wide-scrolled.png"))

	// Resizing the window resizes the boxes.
	app.zoom(1)
	app.snapshotEvents(500)
	checkNoHorizontalScroll(t, app)
}

// TestTallCodeBox opens a script of thousands of lines, some of them wider
// than the window, so that it becomes one box much taller than cairo can
// draw in one piece. Such a box used to stay empty, and the window around it
// failed to draw too; now only the part of it near the window is laid out.
// Each line must stay at its place in the box wherever the page is scrolled.
func TestTallCodeBox(t *testing.T) {
	if os.Getenv("MDVIEW_GUI_TESTS") == "" {
		t.Skip("set MDVIEW_GUI_TESTS=1 to run tests that open a window")
	}
	app, err := NewApp(sandbox.Current())
	if err != nil {
		t.Skip(err)
	}
	const lines = 4000
	var src strings.Builder
	src.WriteString("#!/bin/sh\n")
	for i := 1; i < lines; i++ {
		fmt.Fprintf(&src, "echo %d", i)
		if i%7 == 0 {
			src.WriteString(" # " + strings.Repeat("wide ", 40))
		}
		src.WriteString("\n")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "tall.sh")
	if err := os.WriteFile(path, []byte(src.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := app.LoadFile(path, true); err != nil {
		t.Fatal(err)
	}
	snapDir := os.Getenv("MDVIEW_SNAPSHOT_DIR")
	if snapDir == "" {
		snapDir = dir
	}
	if !app.snapshot(1000, filepath.Join(snapDir, "tall-top.png")) {
		t.Error("the window could not be drawn")
	}
	if len(app.out.Boxes) != 1 {
		t.Fatalf("want the script in one box, got %d boxes", len(app.out.Boxes))
	}
	checkNoHorizontalScroll(t, app)
	if h := app.boxGeometry().boxHeights[0]; h <= 32767 {
		t.Fatalf("the box is %d px high: the test needs one taller than cairo draws", h)
	}

	// Where the lines start in the box, and how high they are.
	first, lineHeight := -1, 0
	for y := 0; y < 300 && lineHeight == 0; y++ {
		switch line := app.boxLineAt(0, y); {
		case line == 1 && first < 0:
			first = y
		case line == 2 && first >= 0:
			lineHeight = y - first
		}
	}
	if first < 0 || lineHeight <= 0 {
		t.Fatalf("cannot find the lines at the top of the box: first at %d, %d px high", first, lineHeight)
	}
	for _, line := range []int{1000, 2500, lines - 1} {
		y := first + (line-1)*lineHeight + lineHeight/2
		for _, at := range []int{40, 400} {
			app.scrollToBox(0, y, at)
			app.snapshotEvents(300)
			if got := app.boxLineAt(0, y); got != line {
				t.Errorf("line %d, %d px below the top of the window: line %d is there", line, at, got)
			}
		}
	}
	if !app.snapshot(300, filepath.Join(snapDir, "tall-end.png")) {
		t.Error("the window could not be drawn at the end of the script")
	}
	checkNoHorizontalScroll(t, app)

	// The box still scrolls sideways by itself, and the page vertically.
	page, inner := app.scrollBox(0, 3, 0.5)
	if inner <= 0 || page != 0 {
		t.Errorf("horizontal scroll over the box: page moved %v, box %v", page, inner)
	}
	page, inner = app.scrollBox(0, 0.5, -3)
	if page >= 0 || inner != 0 {
		t.Errorf("vertical scroll over the box: page moved %v, box %v", page, inner)
	}
}

// TestBoxesFollowTheWindow gives a window another width than the one its
// document was laid out for, first before the window is on the screen: a
// tiling window manager does that to every new window. The line of a box
// used to stay as wide as the box had been, so the page scrolled sideways.
func TestBoxesFollowTheWindow(t *testing.T) {
	if os.Getenv("MDVIEW_GUI_TESTS") == "" {
		t.Skip("set MDVIEW_GUI_TESTS=1 to run tests that open a window")
	}
	app, err := NewApp(sandbox.Current())
	if err != nil {
		t.Skip(err)
	}
	var doc strings.Builder
	doc.WriteString("Intro\n\n|" + strings.Repeat(" wide column header |", 12) + "\n|" + strings.Repeat("---|", 12) + "\n")
	doc.WriteString("|" + strings.Repeat(" c |", 12) + "\n\n")
	doc.WriteString("- item\n\n  ```go\n  x := \"" + strings.Repeat("long ", 80) + "\"\n  ```\n\n")
	doc.WriteString("> ```sh\n> echo short\n> ```\n\n")
	doc.WriteString(strings.Repeat("Paragraph to make the page scroll.\n\n", 80))
	path := filepath.Join(t.TempDir(), "resize.md")
	if err := os.WriteFile(path, []byte(doc.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := app.LoadFile(path, true); err != nil {
		t.Fatal(err)
	}
	if len(app.out.Boxes) != 2 || len(app.out.Codes) != 2 {
		t.Fatalf("want a table box, a code box and a code block in the text, got %d boxes, %d code blocks",
			len(app.out.Boxes), len(app.out.Codes))
	}
	// Where the window manager decides, the window keeps its size: the
	// checks hold for any size.
	for _, width := range []int{700, 1000, 660, 900} {
		app.resize(width, 800)
		app.snapshotEvents(500)
		checkNoHorizontalScroll(t, app)
		if t.Failed() {
			t.Fatalf("after asking for a window of %d px: %+v", width, app.boxGeometry())
		}
	}
}

// TestAutoReload checks that GFileMonitor picks up a rewritten file, also
// when an editor replaces it by renaming a new file over it.
func TestAutoReload(t *testing.T) {
	if os.Getenv("MDVIEW_GUI_TESTS") == "" {
		t.Skip("set MDVIEW_GUI_TESTS=1 to run tests that open a window")
	}
	app, err := NewApp(sandbox.Current())
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "doc.md")
	if err := os.WriteFile(path, []byte("# One\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := app.LoadFile(path, true); err != nil {
		t.Fatal(err)
	}
	go_on_toggle_auto_reload()
	if err := os.WriteFile(path, []byte("# Two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	app.snapshot(800, filepath.Join(dir, "x.png"))
	if !strings.Contains(app.source, "Two") {
		t.Fatalf("in-place write not picked up: %q", app.source)
	}
	tmp := filepath.Join(dir, ".doc.md.swp")
	if err := os.WriteFile(tmp, []byte("# Three\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
	app.snapshot(800, filepath.Join(dir, "y.png"))
	if !strings.Contains(app.source, "Three") {
		t.Fatalf("atomic replace not picked up: %q", app.source)
	}
	go_on_toggle_auto_reload()
}

// TestCodeBlocks checks that what is copied out of a code block is the code:
// the line numbers and the header are drawn around the text, so a selection
// made by hand holds neither. It also clicks a copy button.
func TestCodeBlocks(t *testing.T) {
	if os.Getenv("MDVIEW_GUI_TESTS") == "" {
		t.Skip("set MDVIEW_GUI_TESTS=1 to run tests that open a window")
	}
	app, err := NewApp(sandbox.Current())
	if err != nil {
		t.Skip(err)
	}
	const short = "package main\n\nfunc main() {\n\tprintln(\"hi\")\n}"
	wide := "x := \"" + strings.Repeat("long ", 80) + "\"\ny := 2\n\nz := 3"
	src := "Before.\n\n```go\n" + short + "\n```\n\nBetween.\n\n```go\n" + wide + "\n```\n\n" +
		"> Quoted:\n>\n> ```sh\n> echo one\n> echo two\n> ```\n\nAfter.\n"
	dir := t.TempDir()
	path := filepath.Join(dir, "code.md")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := app.LoadFile(path, true); err != nil {
		t.Fatal(err)
	}
	snapDir := os.Getenv("MDVIEW_SNAPSHOT_DIR")
	if snapDir == "" {
		snapDir = dir
	}
	app.snapshot(1000, filepath.Join(snapDir, "code.png"))
	out := app.out
	if len(out.Codes) != 3 || out.Codes[0].Box >= 0 || out.Codes[1].Box != 0 || out.Codes[2].Box >= 0 || len(out.Quotes) != 1 {
		t.Fatalf("want a block in the text, one in a box and a quoted one: %+v, %+v", out.Codes, out.Quotes)
	}
	checkNoHorizontalScroll(t, app)

	// Selections made by hand: all of a block, some of its lines, a block
	// with the text around it, a block in a box and one in a quote.
	first, boxed, quoted := out.Codes[0], out.Codes[1], out.Codes[2]
	text := []rune(out.Text)
	second := first.Start + len([]rune("package main\n"))
	for _, c := range []struct {
		name            string
		box, start, end int
		want            string
	}{
		{"whole block", -1, first.Start, first.End, short + "\n"},
		{"some lines", -1, second, first.End - len("\n}\n"), "\nfunc main() {\n\tprintln(\"hi\")"},
		{"block and text around it", -1, 0, boxed.Header, "Before.\n\n\n" + short + "\n\nBetween.\n\n"},
		{"block in a box", boxed.Box, 0, out.Boxes[boxed.Box].Out.Length, wide},
		{"lines in a box", boxed.Box, len([]rune(wide)) - len("y := 2\n\nz := 3"), len([]rune(wide)), "y := 2\n\nz := 3"},
		{"quoted block", -1, quoted.Start, quoted.End, "echo one\necho two\n"},
		{"quote", -1, out.Quotes[0].Start, quoted.Header, "Quoted:\n\n"},
	} {
		app.selectText(c.box, c.start, c.end, true)
		if got := app.clipboard(false); got != c.want {
			t.Errorf("%s: Ctrl+C copied %q, want %q", c.name, got, c.want)
		}
		if got := app.clipboard(true); got != c.want {
			t.Errorf("%s: the selection holds %q, want %q", c.name, got, c.want)
		}
	}
	if string(text[first.Header:first.Start]) != "\n" {
		t.Errorf("the header line should be empty: %q", string(text[first.Header:first.Start]))
	}
	app.selectText(-1, 0, quoted.Header, false)
	app.snapshot(300, filepath.Join(snapDir, "code-selected.png"))
	app.selectText(-1, 0, 0, false)

	// Frames: as wide as the text column, the boxed one around its box.
	g := app.boxGeometry()
	for i, c := range out.Codes {
		f := app.codeFrame(i)
		if quotedBlock := i == 2; (!quotedBlock && f.x != sideMargin) || (quotedBlock && f.x <= out.Quotes[0].X) {
			t.Errorf("code block %d starts at x = %d (margin %d, quote bar at %d)", i, f.x, sideMargin, out.Quotes[0].X)
		}
		if f.x+f.width != g.viewWidth-sideMargin || f.height <= 0 {
			t.Errorf("code block %d: frame %+v in a view %d px wide", i, f, g.viewWidth)
		}
		if c.Box >= 0 && (g.boxWidths[c.Box] != f.width-2 || g.boxHeights[c.Box] >= f.height) {
			t.Errorf("box of code block %d is %d x %d px in a frame of %d x %d", i, g.boxWidths[c.Box], g.boxHeights[c.Box], f.width, f.height)
		}
	}

	// The copy button: hovering says what it does, a click copies the block
	// without touching the selection.
	app.selectText(-1, 0, 7, true)
	f := app.codeFrame(0)
	app.pointer(f.buttonX, f.buttonY, false)
	app.snapshot(200, filepath.Join(snapDir, "code-hover.png"))
	app.pointer(f.buttonX, f.buttonY, true)
	if got := app.clipboard(false); got != short {
		t.Errorf("copy button copied %q, want %q", got, short)
	}
	if got := app.clipboard(true); got != "Before." {
		t.Errorf("the click on the copy button changed the selection to %q", got)
	}
	app.snapshot(200, filepath.Join(snapDir, "code-copied.png"))
	app.pointer(f.x+f.width/2, f.y+f.height-4, true) // not on a button
	if got := app.clipboard(false); got != short {
		t.Errorf("a click next to the button changed the clipboard to %q", got)
	}
	app.snapshot(1700, filepath.Join(snapDir, "code-after.png")) // "Copied" is gone again

	f = app.codeFrame(1)
	app.pointer(f.buttonX, f.buttonY, true)
	if got := app.clipboard(false); got != wide {
		t.Errorf("copy button of the boxed block copied %q", got)
	}
	app.zoom(1)
	app.toggleTheme()
	app.snapshot(700, filepath.Join(snapDir, "code-light.png"))
	checkNoHorizontalScroll(t, app)
}
