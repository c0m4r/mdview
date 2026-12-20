package render

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"mdview/pkg/markdown"
)

var opts = Options{CharWidth: 10, QuoteIndent: 30}

func renderString(t *testing.T, src string) *Output {
	t.Helper()
	out := Render(markdown.Parse(src), opts)
	checkInvariants(t, out)
	return out
}

func finalText(out *Output) []rune { return []rune(out.Text) }

func checkInvariants(t *testing.T, out *Output) {
	t.Helper()
	if got := utf8.RuneCountInString(out.Text); got != out.Length {
		t.Fatalf("Length = %d, text has %d characters", out.Length, got)
	}
	for _, s := range out.Spans {
		if s.Start < 0 || s.End > out.Length || s.Start >= s.End {
			t.Fatalf("bad span %+v (length %d)", s, out.Length)
		}
	}
	for i, l := range out.Links {
		if l.Start >= l.End || l.End > out.Length || (i > 0 && out.Links[i-1].End > l.Start) {
			t.Fatalf("bad link %+v", l)
		}
	}
	text := finalText(out)
	lineStart := func(off int) bool { return off == 0 || (off <= len(text) && text[off-1] == '\n') }
	for i, c := range out.Codes {
		// An empty header line, then the lines of code and nothing else.
		if c.Header < 0 || c.Start != c.Header+1 || !lineStart(c.Header) || text[c.Header] != '\n' ||
			(i > 0 && out.Codes[i-1].End > c.Header) || c.Gutter <= 0 || c.Label == "" {
			t.Fatalf("bad code block %+v", c)
		}
		if c.Box >= 0 {
			if c.Box >= len(out.Boxes) || !out.Boxes[c.Box].Code || out.Boxes[c.Box].Offset != c.Start || c.End != c.Start ||
				out.Boxes[c.Box].Out.Text != c.Source || out.Boxes[c.Box].Gutter != c.Gutter {
				t.Fatalf("bad boxed code block %+v", c)
			}
		} else if c.End > out.Length || string(text[c.Start:min(max(c.End, c.Start), len(text))]) != c.Source+"\n" {
			t.Fatalf("code block %+v does not hold its code", c)
		}
	}
	for i, q := range out.Quotes {
		if q.Start >= q.End || q.End > out.Length || !lineStart(q.Start) || !lineStart(q.End) || q.X <= 0 ||
			(i > 0 && out.Quotes[i-1].Start > q.Start) {
			t.Fatalf("bad quote %+v", q)
		}
	}
	placeholders := strings.Count(out.Text, BoxPlaceholder)
	if placeholders != len(out.Boxes) {
		t.Fatalf("%d placeholders for %d boxes", placeholders, len(out.Boxes))
	}
	for i, bx := range out.Boxes {
		if string(text[bx.Offset]) != BoxPlaceholder || (i > 0 && out.Boxes[i-1].Offset >= bx.Offset) {
			t.Fatalf("box %d at offset %d is not on its placeholder", i, bx.Offset)
		}
		if bx.Offset+1 >= len(text) || text[bx.Offset+1] != '\n' {
			t.Fatalf("box %d is not followed by a line break", i)
		}
		if (strings.HasSuffix(bx.Out.Text, "\n") && !bx.Code) || len(bx.Out.Boxes) != 0 || len(bx.Out.Codes) != 0 ||
			len(bx.Out.Quotes) != 0 || (bx.Gutter > 0) != bx.Code {
			t.Fatalf("box %d: trailing newline, nested blocks or gutter %d: %q", i, bx.Gutter, bx.Out.Text)
		}
		checkInvariants(t, bx.Out)
	}
}

// boxText returns the text of every box, one box per line group.
func boxText(out *Output) string {
	var parts []string
	for _, bx := range out.Boxes {
		parts = append(parts, bx.Out.Text)
	}
	return strings.Join(parts, "\n")
}

// offsetOf returns the buffer offset of the first occurrence of needle.
func offsetOf(t *testing.T, out *Output, needle string) int {
	t.Helper()
	text := string(finalText(out))
	idx := strings.Index(text, needle)
	if idx < 0 {
		t.Fatalf("%q not found", needle)
	}
	return utf8.RuneCountInString(text[:idx])
}

// tagsAt returns the tags covering the first occurrence of needle.
func tagsAt(t *testing.T, out *Output, needle string) map[string]bool {
	t.Helper()
	return tagsAtOffset(out, offsetOf(t, out, needle))
}

func tagsAtOffset(out *Output, off int) map[string]bool {
	tags := map[string]bool{}
	for _, s := range out.Spans {
		if s.Start <= off && off < s.End {
			tags[s.Tag] = true
		}
	}
	return tags
}

func lineOf(t *testing.T, out *Output, needle string) string {
	t.Helper()
	for _, line := range strings.Split(out.Text, "\n") {
		if strings.Contains(line, needle) {
			return line
		}
	}
	t.Fatalf("%q not found", needle)
	return ""
}

func TestNestedListsAreIndented(t *testing.T) {
	out := renderString(t, "- a\n  - b\n    - c\n- d\n1. one\n2. two")
	a, b, c := tagsAt(t, out, "a"), tagsAt(t, out, "b"), tagsAt(t, out, "c")
	if !a["lm:20"] || !a["ind:-20"] || !b["lm:40"] || !c["lm:60"] {
		t.Errorf("margins: a=%v b=%v c=%v", a, b, c)
	}
	if !strings.Contains(out.Text, "\u2022 a\n\u25e6 b\n\u25aa c\n\u2022 d\n") {
		t.Errorf("bullets: %q", out.Text)
	}
	if !strings.Contains(out.Text, "1. one\n2. two") {
		t.Errorf("ordered list after bullets: %q", out.Text)
	}
}

func TestSoftBreaksBecomeSpaces(t *testing.T) {
	out := renderString(t, "wrapped at\neighty columns  \nhard")
	if !strings.HasPrefix(out.Text, "wrapped at eighty columns\nhard\n") {
		t.Errorf("text = %q", out.Text)
	}
}

func TestInheritedInlineStyles(t *testing.T) {
	out := renderString(t, "> quote **bold <mark>m</mark> <sub>s</sub>**")
	for _, needle := range []string{"m s", "s\n"} {
		tags := tagsAt(t, out, needle)
		if !tags[TagBold] || !tags[TagQuote] {
			t.Errorf("%q lost inherited tags: %v", needle, tags)
		}
	}
	if !tagsAt(t, out, "m ")[TagMark] || !tagsAt(t, out, "s\n")[TagSub] {
		t.Error("mark/sub tag missing")
	}
	// The bar of the quote is drawn by the UI: the line is only indented.
	if len(out.Quotes) != 1 || out.Quotes[0] != (Quote{Start: 0, End: out.Length, X: 30}) {
		t.Errorf("quotes = %+v", out.Quotes)
	}
	if lineOf(t, out, "quote") != "quote bold m s" || !tagsAt(t, out, "quote")["lm:50"] {
		t.Errorf("quoted line %q with tags %v", lineOf(t, out, "quote"), tagsAt(t, out, "quote"))
	}
}

func TestLinksKeepFormatting(t *testing.T) {
	out := renderString(t, "see [**bold** `code`](https://example.com/a_(b)) and [![badge](b.svg)](https://ci)")
	if tags := tagsAt(t, out, "bold"); !tags[TagBold] || !tags[TagLink] {
		t.Errorf("bold link tags = %v", tags)
	}
	if tags := tagsAt(t, out, "code"); !tags[TagCode] || !tags[TagLink] {
		t.Errorf("code link tags = %v", tags)
	}
	if url, ok := out.LinkAt(offsetOf(t, out, "code")); !ok || url != "https://example.com/a_(b)" {
		t.Errorf("LinkAt = %q, %v", url, ok)
	}
	if _, ok := out.LinkAt(1); ok {
		t.Error("plain text reported as link")
	}
	if len(out.Links) != 2 || out.Links[1].URL != "https://ci" {
		t.Errorf("image inside link should not add its own link: %+v", out.Links)
	}
}

func TestHeadingAnchorsAndCodeBlocks(t *testing.T) {
	out := renderString(t, "# Title\n\n```go\nx := 1\ny := 2\n```\n\n## Title\n\n~~~\nz\n~~~")
	text := finalText(out)
	if len(out.Codes) != 2 || out.Codes[0].Source != "x := 1\ny := 2" || out.Codes[1].Source != "z" {
		t.Fatalf("codes = %+v", out.Codes)
	}
	if out.Codes[0].Label != "GO" || out.Codes[1].Label != "CODE" {
		t.Errorf("labels = %q, %q", out.Codes[0].Label, out.Codes[1].Label)
	}
	if off := out.Anchors["title-1"]; string(text[off:off+5]) != "Title" || off < out.Codes[0].End {
		t.Errorf("anchor title-1 points at offset %d", off)
	}
	// Without a view width every block is a box, holding the code alone.
	if len(out.Boxes) != 2 || out.Boxes[0].Out.Text != "x := 1\ny := 2" || out.Codes[1].Box != 1 {
		t.Fatalf("code body: %+v", out.Boxes)
	}
	if strings.Contains(out.Text, "x := 1") {
		t.Errorf("code body also in the main text: %q", out.Text)
	}
	if out.Text != "Title\n\n\n"+BoxPlaceholder+"\n\nTitle\n\n\n"+BoxPlaceholder+"\n" {
		t.Errorf("text = %q", out.Text)
	}
	if tags := tagsAt(t, out.Boxes[0].Out, ":="); !tags[TagCodeBlock] || !tags["syn_op"] {
		t.Errorf("code tags = %v", tags)
	}
}

// What is selected in a code block has to be the code: no line numbers, no
// label, no button. The UI draws those from Output.Codes.
func TestCodeBlocksHoldOnlyTheCode(t *testing.T) {
	wide := Options{CharWidth: 10, QuoteIndent: 30, BaseMargin: 40, Width: 2000}
	long := strings.TrimSuffix(strings.Repeat("line\n", 120), "\n")
	src := "Text.\n\n```go\nfunc main() {\n\tprintln(\"\u017c\u00f3\u0142w\")\n}\n```\n\n" +
		"```\none line\n```\n\n```c\n" + long + "\n```\n\n```\n```\n\n```sh\nls\n\n```\n\n" +
		"- item\n\n  > ```py\n  > pass\n  > ```\n"
	out := Render(markdown.Parse(src), wide)
	checkInvariants(t, out)
	if len(out.Boxes) != 0 || len(out.Codes) != 6 {
		t.Fatalf("%d boxes, %d code blocks", len(out.Boxes), len(out.Codes))
	}
	want := "Text.\n\n\nfunc main() {\n\tprintln(\"\u017c\u00f3\u0142w\")\n}\n\n\none line\n\n\n" + long + "\n\n\n\n\n\nls\n\n\n\u2022 item\n\n\npass\n"
	if out.Text != want {
		t.Errorf("text = %q\nwant   %q", out.Text, want)
	}
	text := finalText(out)
	spans := func(tag string) (got []string) {
		for _, s := range out.Spans {
			if s.Tag == tag {
				got = append(got, string(text[s.Start:s.End]))
			}
		}
		return got
	}
	// The header is an empty line of its own; the first and the last line
	// of the code carry the padding of the block.
	if got := spans(TagCodeHeader); len(got) != 6 || strings.Join(got, "") != "\n\n\n\n\n\n" {
		t.Errorf("header lines = %q", got)
	}
	tops, bottoms := spans(TagCodeTop), spans(TagCodeBottom)
	if strings.Join(tops, "|") != "func main() {\n|one line\n|line\n|\n|ls\n|pass\n" {
		t.Errorf("first lines = %q", tops)
	}
	if strings.Join(bottoms, "|") != "}\n|one line\n|line\n|\n|\n|pass\n" {
		t.Errorf("last lines = %q", bottoms)
	}
	// Line numbers go into the margin: two digits at least, three for the
	// long block, with a column on each side and one before the code.
	var gutters, margins []int
	for _, c := range out.Codes {
		gutters = append(gutters, c.Gutter)
		for _, s := range out.Spans {
			if rest, ok := strings.CutPrefix(s.Tag, MarginPrefix); ok && s.Start <= c.Start && c.Start < s.End {
				px, _ := strconv.Atoi(rest)
				margins = append(margins, px)
			}
		}
		if hdr := c.Header; tagsAtOffset(out, hdr)[MarginPrefix+strconv.Itoa(margins[len(margins)-1])] {
			t.Errorf("the header of %q is indented like its lines", c.Source)
		}
	}
	if fmt.Sprint(gutters) != "[50 50 60 50 50 50]" {
		t.Errorf("gutters = %v", gutters)
	}
	// Margin of the view, then (in the list and the quote: 20 + 30 + 20), the
	// gutter.
	if fmt.Sprint(margins) != "[90 90 100 90 90 160]" {
		t.Errorf("margins of the lines = %v", margins)
	}
	if q := out.Quotes; len(q) != 1 || q[0].X != 40+20+30 || q[0].Start != out.Codes[5].Header || q[0].End != out.Length {
		t.Errorf("quotes = %+v, code %+v", out.Quotes, out.Codes[5])
	}
	// The gutter counts towards the width a block needs.
	narrow := wide
	narrow.Width = 2*40 + 50 + (len("\tprintln(\"zolw\")")+7+2)*10 - 1
	if out := Render(markdown.Parse("```go\nfunc main() {\n\tprintln(\"zolw\")\n}\n```"), narrow); len(out.Boxes) != 1 || out.Codes[0].Box != 0 {
		t.Errorf("a block 1 px too wide should be a box: %+v", out.Codes)
	} else if out.Breakpoints[0] != narrow.Width+1 || out.Boxes[0].Out.Text != out.Codes[0].Source {
		t.Errorf("breakpoints %v for width %d, box %q", out.Breakpoints, narrow.Width, out.Boxes[0].Out.Text)
	}
}

func TestQuotes(t *testing.T) {
	out := renderString(t, "> outer\n>\n> > [!TIP]\n> > inner\n>\n> end\n\nplain\n\n>\n\n> [!CAUTION]\n> c")
	if strings.ContainsRune(out.Text, '\u258e') {
		t.Errorf("quote bars in the text: %q", out.Text)
	}
	want := "outer\n\n\U0001f4a1 Tip\ninner\n\nend\n\nplain\n\n\n\U0001f6d1 Caution\nc\n"
	if out.Text != want {
		t.Errorf("text = %q\nwant   %q", out.Text, want)
	}
	if len(out.Quotes) != 3 {
		t.Fatalf("quotes = %+v", out.Quotes)
	}
	text := finalText(out)
	q := out.Quotes
	if got := string(text[q[0].Start:q[0].End]); got != "outer\n\n\U0001f4a1 Tip\ninner\n\nend\n" || q[0].X != 30 || q[0].Alert != markdown.AlertNone {
		t.Errorf("outer quote %+v = %q", q[0], got)
	}
	if got := string(text[q[1].Start:q[1].End]); got != "\U0001f4a1 Tip\ninner\n" || q[1].X != 30+20+30 || q[1].Alert != markdown.AlertTip {
		t.Errorf("inner quote %+v = %q", q[1], got)
	}
	if got := string(text[q[2].Start:q[2].End]); got != "\U0001f6d1 Caution\nc\n" || q[2].Alert != markdown.AlertCaution {
		t.Errorf("alert %+v = %q", q[2], got)
	}
	if !tagsAt(t, out, "outer")["lm:50"] || !tagsAt(t, out, "inner")["lm:100"] || !tagsAt(t, out, "outer")[TagQuote] {
		t.Errorf("margins: outer %v, inner %v", tagsAt(t, out, "outer"), tagsAt(t, out, "inner"))
	}
}

func TestTableColumnsAlign(t *testing.T) {
	out := renderString(t, "| a | Wide header | \u65e5\u672c |\n|:-|:-:|-:|\n| <kbd>K</kbd> | `x` | **b** |\n| long cell value | y<br>z | 1 |")
	if len(out.Boxes) != 1 || out.Text != BoxPlaceholder+"\n" {
		t.Fatalf("table is not a box: %q", out.Text)
	}
	table := out.Boxes[0].Out
	var widths []int
	for _, line := range strings.Split(table.Text, "\n") {
		widths = append(widths, displayWidth(line))
	}
	if len(widths) != 6 {
		t.Fatalf("table has %d lines:\n%s", len(widths), table.Text)
	}
	for _, w := range widths {
		if w != widths[0] {
			t.Fatalf("table lines differ in width %v:\n%s", widths, table.Text)
		}
	}
	if !tagsAt(t, table, "Wide")[TagTableHeader] || !tagsAt(t, table, "long")[TagTableCell] {
		t.Error("table tags missing")
	}
}

func TestWideBlocksAreBoxes(t *testing.T) {
	src := "- item\n\n  | a | b |\n  |---|---|\n  | [x](https://e.com) | y[^n] |\n\n> ```\n> quoted code\n> ```\n\n[^n]: note"
	out := renderString(t, src)
	if len(out.Boxes) != 2 {
		t.Fatalf("boxes: %+v", out.Boxes)
	}
	// The placeholder line keeps the margin of the list item and the bar
	// of the quote.
	table, code := out.Boxes[0], out.Boxes[1]
	tags := map[string]bool{}
	for _, s := range out.Spans {
		if s.Start <= table.Offset && table.Offset < s.End {
			tags[s.Tag] = true
		}
	}
	if !tags["lm:20"] {
		t.Errorf("table placeholder tags = %v", tags)
	}
	if !strings.HasPrefix(out.Text, "\u2022 item\n\n"+BoxPlaceholder+"\n") {
		t.Errorf("table should follow the item text on a line of its own: %q", out.Text)
	}
	if !strings.Contains(boxText(out), "quoted code") || strings.Contains(out.Text, "quoted code") {
		t.Errorf("quoted code is not in its box: %q / %q", out.Text, boxText(out))
	}
	// The box of the quoted code is indented like the quote.
	if tags := tagsAtOffset(out, code.Offset); !tags["lm:50"] || len(out.Quotes) != 1 || out.Quotes[0].End != code.Offset+2 {
		t.Errorf("box of the quoted code: tags %v, quotes %+v", tags, out.Quotes)
	}
	if url, ok := table.Out.LinkAt(offsetOf(t, table.Out, "x ")); !ok || url != "https://e.com" {
		t.Errorf("link in table = %q, %v", url, ok)
	}
	if out.Anchors["fnref:1"] != table.Offset {
		t.Errorf("footnote reference in a table should anchor at the table (%d), got %d", table.Offset, out.Anchors["fnref:1"])
	}
	if code.Out.Text != "quoted code" || code.Gutter != 50 || out.Codes[0].Box != 1 {
		t.Errorf("code box = %q, gutter %d, code %+v", code.Out.Text, code.Gutter, out.Codes)
	}
}

func TestOnlyBlocksWiderThanTheViewAreBoxes(t *testing.T) {
	src := "```\nshort\n```\n\n```\n" + strings.Repeat("x", 100) + "\n```\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n> ```\n> " + strings.Repeat("y", 50) + "\n> ```"
	narrow := Options{CharWidth: 10, QuoteIndent: 30, BaseMargin: 40, Width: 600}
	out := Render(markdown.Parse(src), narrow)
	checkInvariants(t, out)
	if len(out.Boxes) != 2 || !strings.Contains(out.Boxes[0].Out.Text, "xxxx") || !strings.Contains(out.Boxes[1].Out.Text, "yyyy") {
		t.Fatalf("want the long code line and the quoted code as boxes: %+v", out.Boxes)
	}
	if !strings.Contains(out.Text, "short") || !strings.Contains(out.Text, "\u2502 a ") {
		t.Errorf("narrow blocks should stay inline: %q", out.Text)
	}
	// The short code block needs 2*40 (margins) + (5 gutter + 5 + 2)*10, the
	// quoted one 2*40 + 30 (quote) + 2*10 (bar) + (5+50+2)*10.
	if c := out.Codes; len(c) != 3 || c[0].Box >= 0 || c[1].Box != 0 || c[2].Box != 1 || c[0].End-c[0].Start != len("short\n") {
		t.Errorf("codes = %+v", out.Codes)
	}
	if len(out.Breakpoints) != 4 || out.Breakpoints[0] != 200 || out.Breakpoints[2] != 700 {
		t.Errorf("breakpoints = %v", out.Breakpoints)
	}
	if !out.NeedsRelayout(600, 2000) || out.NeedsRelayout(600, 610) || out.NeedsRelayout(2000, 1900) {
		t.Errorf("NeedsRelayout with breakpoints %v", out.Breakpoints)
	}

	wide := narrow
	wide.Width = 2000
	if out := Render(markdown.Parse(src), wide); len(out.Boxes) != 0 {
		t.Errorf("everything fits in 2000 px: %d boxes", len(out.Boxes))
	}
}

// A box is one line of the main view, and GTK cannot lay out a line taller
// than about two million pixels: a block taller than that stays in the text,
// and the long lines of code wrap instead of making the page wider.
func TestBlocksTooTallForABox(t *testing.T) {
	wideLine := strings.Repeat("x", 100)
	code := strings.Repeat("short\n", 99) + wideLine
	opts := Options{CharWidth: 10, QuoteIndent: 30, BaseMargin: 40, Width: 600, LineHeight: 20}
	if out := Render(markdown.ParseCode(code, "sh"), opts); len(out.Boxes) != 1 {
		t.Fatalf("100 lines of 20 px fit in a box: got %d boxes", len(out.Boxes))
	}
	opts.LineHeight = maxBoxHeight/100 + 1
	out := Render(markdown.ParseCode(code, "sh"), opts)
	checkInvariants(t, out)
	if len(out.Boxes) != 0 || len(out.Codes) != 1 || len(out.Breakpoints) != 0 {
		t.Fatalf("want the code in the text: %d boxes, codes %+v, breakpoints %v", len(out.Boxes), out.Codes, out.Breakpoints)
	}
	c := out.Codes[0]
	if got := string(finalText(out)[c.Start:c.End]); got != code+"\n" {
		t.Errorf("code in the text = %q", got)
	}
	for _, s := range out.Spans {
		if s.Tag == TagCodeBlock {
			t.Fatalf("a line of the block does not wrap: %+v", s)
		}
	}
	if !hasSpan(out, TagCodeWrap, c.End-len(wideLine)-1, c.End-1) {
		t.Errorf("the wide line is not tagged %s: %+v", TagCodeWrap, out.Spans)
	}
}

func hasSpan(out *Output, tag string, start, end int) bool {
	for _, s := range out.Spans {
		if s.Tag == tag && s.Start <= start && s.End >= end {
			return true
		}
	}
	return false
}

func TestAlertsTasksFootnotes(t *testing.T) {
	out := renderString(t, "> [!WARNING]\n> Careful[^n]\n\n- [x] done\n- [ ] todo\n\n[^n]: The note.")
	if tags := tagsAt(t, out, "Warning"); !tags["alert_warning"] {
		t.Errorf("alert title tags = %v", tags)
	}
	if !tagsAt(t, out, "done")[TagTaskDone] || tagsAt(t, out, "todo")[TagTaskDone] {
		t.Error("task tags")
	}
	if url, ok := out.LinkAt(offsetOf(t, out, "[1]") + 1); !ok || url != "#fn:1" {
		t.Errorf("footnote ref link = %q", url)
	}
	if _, ok := out.Anchors["fn:1"]; !ok {
		t.Error("footnote anchor missing")
	}
	if !strings.Contains(out.Text, "The note.") {
		t.Error("footnote text missing")
	}
}

func TestEmptyAndSample(t *testing.T) {
	if out := renderString(t, ""); !strings.Contains(out.Text, "empty") {
		t.Errorf("empty doc = %q", out.Text)
	}
	data, err := os.ReadFile("../../testdata/sample.md")
	if err != nil {
		t.Fatal(err)
	}
	out := renderString(t, string(data))
	if len(out.Codes) == 0 || len(out.Links) == 0 || len(out.Anchors) == 0 {
		t.Errorf("sample rendered without code blocks/links/anchors: %d %d %d", len(out.Codes), len(out.Links), len(out.Anchors))
	}
}

// Every tag the renderer emits must be one the UI theme knows about.
func TestTagsAreKnown(t *testing.T) {
	data, _ := os.ReadFile("../../testdata/sample.md")
	src := string(data) + "\n\n> [!NOTE]\n> n\n\n> [!TIP]\n> t\n\n> [!IMPORTANT]\n> i\n\n> [!CAUTION]\n> c\n\n" +
		"~~s~~ <u>u</u> <sup>p</sup> ![i](x) ###### h6\n\n<div>html</div>\n\n- [x] t\n\n```diff\n+a\n```\n```python\n@dec\n```"
	known := map[string]bool{}
	for _, tag := range KnownTags() {
		known[tag] = true
	}
	out := renderString(t, src)
	spans := out.Spans
	for _, bx := range out.Boxes {
		spans = append(spans, bx.Out.Spans...)
	}
	for _, s := range spans {
		if !known[s.Tag] && !strings.HasPrefix(s.Tag, MarginPrefix) && !strings.HasPrefix(s.Tag, IndentPrefix) {
			t.Errorf("unknown tag %q", s.Tag)
		}
	}
}

func TestHostileInputRenders(t *testing.T) {
	for _, src := range []string{
		strings.Repeat("> ", 1000) + "deep",
		strings.Repeat("- ", 500) + "x",
		strings.Repeat("*a ", 3000) + strings.Repeat("a* ", 3000),
		"| " + strings.Repeat("a |", 3000) + "\n|" + strings.Repeat("-|", 3000),
	} {
		renderString(t, src)
	}
}
