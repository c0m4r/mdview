package markdown

import (
	"strings"
	"testing"
)

func TestParseStructure(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"atx headings", "# Heading 1\n## Heading 2\n### Heading 3",
			`(h1#heading-1 "Heading 1")(h2#heading-2 "Heading 2")(h3#heading-3 "Heading 3")`},
		{"setext headings", "My Title\n========\n\nSub Title\n---------",
			`(h1#my-title "My Title")(h2#sub-title "Sub Title")`},
		{"closing hashes", "## Title ##\n# #hash", `(h2#title "Title")(h1#hash "#hash")`},
		{"nested lists", "- a\n  - b\n    - c\n- d",
			`(ul (li (p "a")(ul (li (p "b")(ul (li (p "c")))))) (li (p "d")))`},
		{"ordered after bullet", "- one\n- two\n1. three\n2. four",
			`(ul (li (p "one")) (li (p "two")))(ol1 (li (p "three")) (li (p "four")))`},
		{"ordered start", "3. c\n4. d", `(ol3 (li (p "c")) (li (p "d")))`},
		{"loose list", "1. a\n\n2. b", `(ol1:loose (li (p "a")) (li (p "b")))`},
		{"list item with code", "- item\n\n      code\n- next",
			`(ul:loose (li (p "item")(code: "code")) (li (p "next")))`},
		{"ref def inside code stays", "```\n[foo]: bar\n```\n\n[foo]", `(code: "[foo]: bar")(p "[foo]")`},
		{"soft and hard breaks", "one\ntwo  \nthree\\\nfour",
			`(p "one" SB "two" BR "three" BR "four")`},
		{"fenced code with info", "~~~ Go {.x}\nfunc main() {}\n~~~", `(code:go "func main() {}")`},
		{"indented code and tabs", "    indented\n\tline2\n\npara", `(code: "indented\nline2")(p "para")`},
		{"thematic break vs setext", "a\n***\nb\n- - -", `(p "a")(hr)(p "b")(hr)`},
		{"block quote lazy", "> a\nb\n\n> c", `(quote (p "a" SB "b"))(quote (p "c"))`},
		{"task list", "- [ ] todo\n- [x] done\n- [y] not a task",
			`(ul (li[ ] (p "todo")) (li[x] (p "done")) (li (p "[y] not a task")))`},
		{"alerts", "> [!WARNING]\n> Be careful\n\n> [!tip] inline", `(quote:WARNING (p "Be careful"))(quote:TIP (p "inline"))`},
		{"not an alert", "> [!UNKNOWN]\n> x", `(quote (p "[!UNKNOWN]" SB "x"))`},
		{"html block", "<!-- hidden -->\n<div align=\"center\">\n<img src=\"logo.png\" alt=\"Logo\">\n<h1>Proj &amp; co</h1>\n</div>\n\nAfter",
			`(html "[Logo]\nProj & co")(p "After")`},
		{"script block dropped", "<script>\nalert(1)\n</script>\n\nok", `(p "ok")`},
		{"footnotes", "Text[^b] and[^a] and [^b] and [^none].\n\n[^a]: First *note*.\n[^b]: Second.\n    Continued.",
			`(p "Text" (fnref1) " and" (fnref2) " and " (fnref1) " and [^none].")(fn1 (p "Second." SB "Continued."))(fn2 (p "First " (emphasis "note") "."))`},
		{"unreferenced footnote dropped", "Hi\n\n[^x]: never used", `(p "Hi")`},
	}
	for _, c := range cases {
		if got := dump(Parse(c.in)); got != c.want {
			t.Errorf("%s:\n got  %s\n want %s", c.name, got, c.want)
		}
	}
}

func TestParseInlines(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"emphasis", "*a **b** c* and _intra_word_ and snake_case_name",
			`(p (emphasis "a " (strong "b") " c") " and " (emphasis "intra_word") " and snake_case_name")`},
		{"strike and highlight", "~~gone~~ ~one~ ==mark== a == b",
			`(p (strikethrough "gone") " ~one~ " (highlight "mark") " a == b")`},
		{"code spans", "`a` `` b ` c `` ```x", "(p (code \"a\") \" \" (code \"b ` c\") \" ```x\")"},
		{"link with formatting", "[**bold** and `code`](https://example.com/a_(b)) after",
			`(p (a "https://example.com/a_(b)" (strong "bold") " and " (code "code")) " after")`},
		{"link title and angle dest", `[a](<my file.md> "T") [b](x 'y')`,
			`(p (a "my file.md" t="T" "a") " " (a "x" t="y" "b"))`},
		{"no links in links", "[a [b](c) d](e)", `(p "[a " (a "c" "b") " d](e)")`},
		{"reference links", "[ref]: /url \"Title\"\n\n[ref], [text][REF], [ref][] and [missing]",
			`(p (a "/url" t="Title" "ref") ", " (a "/url" t="Title" "text") ", " (a "/url" t="Title" "ref") " and [missing]")`},
		{"image alt is plain", "![alt *text*](img.png \"t\")", `(p (img "img.png" "alt text"))`},
		{"autolinks", "<https://auto.link/x> <foo@bar.example>",
			`(p (a "https://auto.link/x" "https://auto.link/x") " " (a "mailto:foo@bar.example" "foo@bar.example"))`},
		{"extended autolinks", "Visit www.commonmark.org/help, (see https://x.org/a_(b)) or mail me@example.com. Not http://localhost.",
			`(p "Visit " (a "http://www.commonmark.org/help" "www.commonmark.org/help") ", (see " (a "https://x.org/a_(b)" "https://x.org/a_(b)") ") or mail " (a "mailto:me@example.com" "me@example.com") ". Not http://localhost.")`},
		{"no autolink inside link text", "[see https://a.org](https://b.org)", `(p (a "https://b.org" "see https://a.org"))`},
		{"entities", "&copy; &mdash; &#35; &#x1F600; &#0; &bogus; &ampx;", "(p \"© — # 😀 \uFFFD &bogus; &ampx;\")"},
		{"escapes", `\*not\* \[x\] \\`, `(p "*not* [x] \\")`},
		{"inline html", `<kbd>Ctrl</kbd>+<b>bold</b> <a href="https://x.org">site</a> <span>s</span> <script>bad()</script><br>end`,
			`(p (kbd "Ctrl") "+" (strong "bold") " " (a "https://x.org" "site") " s " BR "end")`},
		{"html in nested formatting", "> quote **bold <mark>m</mark>** <sub>x</sub><sup>y</sup> <ins>u</ins> <del>d</del>",
			`(quote (p "quote " (strong "bold " (highlight "m")) " " (subscript "x") (superscript "y") " " (underline "u") " " (strikethrough "d")))`},
		{"inline html image", `<img src="a.png" alt="A"> <!-- c --> x`, `(p (img "a.png" "A") "  x")`},
		{"unmatched html tags dropped", "<b>open <i>x</b> </em> y", `(p (strong "open x") "  y")`},
	}
	for _, c := range cases {
		if got := dump(Parse(c.in)); got != c.want {
			t.Errorf("%s:\n got  %s\n want %s", c.name, got, c.want)
		}
	}
}

func TestTables(t *testing.T) {
	in := "| Syntax | Description | X |\n| :--- | ---: | :-: |\n| Pipe \\| char | `a \\| b` | **z** |\n| short |\n| 1 | 2 | 3 | 4 |\nafter"
	want := `(table (th "Syntax") (th "Description") (th "X") (tr (td "Pipe | char") (td (code "a | b")) (td (strong "z"))) (tr (td "short") (td ) (td )) (tr (td "1") (td "2") (td "3")) (tr (td "after") (td ) (td )))`
	doc := Parse(in)
	if got := dump(doc); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	tbl := doc.Blocks[0].(*Table)
	if tbl.Align[0] != AlignLeft || tbl.Align[1] != AlignRight || tbl.Align[2] != AlignCenter {
		t.Errorf("alignments = %v", tbl.Align)
	}

	for _, c := range []struct{ in, want string }{
		{"| a | b |\n| --- |\n| x |", `(p "| a | b |" SB "| --- |" SB "| x |")`},         // column count mismatch
		{"para\n| a |\n| - |\n> quote", `(p "para")(table (th "a"))(quote (p "quote"))`}, // paragraph before, quote ends it
		{"a | b\n--|--\n\nnext", `(table (th "a") (th "b"))(p "next")`},
	} {
		if got := dump(Parse(c.in)); got != c.want {
			t.Errorf("%q:\n got  %s\n want %s", c.in, got, c.want)
		}
	}
}

func TestHeadingIDs(t *testing.T) {
	doc := Parse("## Żółć\n## Żółć\n## Hello  World!\n## **Bold** `code`\n## 🔒 Security\n## !!!\n## !!!\n- ## In list")
	var ids []string
	for _, h := range doc.Headings() {
		ids = append(ids, h.ID)
	}
	want := "żółć żółć-1 hello--world bold-code -security heading heading-1 in-list"
	if got := strings.Join(ids, " "); got != want {
		t.Errorf("ids = %q, want %q", got, want)
	}
	if h := doc.Headings()[3]; h.Title != "Bold code" || h.Level != 2 {
		t.Errorf("outline entry = %+v", h)
	}
}

func TestSlugify(t *testing.T) {
	for in, want := range map[string]string{
		"Heading 1":        "heading-1",
		"Subtitle 1.1":     "subtitle-11",
		"C++ & Go_lang":    "c--go_lang",
		"Ünïcödé Straße":   "ünïcödé-straße",
		"  trimmed  ":      "trimmed",
		"emoji 🚀 rocket":   "emoji--rocket",
		"Ελληνικά κείμενο": "ελληνικά-κείμενο",
	} {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCleanInput(t *testing.T) {
	in := "a\r\nb\rc\x00d\x07e\u202Eevil\u202C\u2066x\u2069\uFEFF"
	if got := CleanInput("\uFEFF" + in); got != "a\nb\nc\uFFFDdeevilx\uFEFF" {
		t.Errorf("CleanInput = %q", got)
	}
	// Link text cannot be visually reversed with bidi overrides.
	doc := Parse("[\u202Egnp.exe](https://example.com)")
	if got := dump(doc); got != `(p (a "https://example.com" "gnp.exe"))` {
		t.Errorf("bidi in link text: %s", got)
	}
}

func TestPlainTextAndChildren(t *testing.T) {
	doc := Parse("Hello *wor**ld*** `x` ![img](a.png)[^1]\n\n[^1]: n")
	p := doc.Blocks[0].(*Paragraph)
	if got := PlainText(p.Inlines); got != "Hello world x img[1]" {
		t.Errorf("PlainText = %q", got)
	}
}

// Pathological inputs adapted from cmark's test suite. Each must parse
// quickly; a quadratic algorithm would take minutes on some of them.
func TestPathologicalInputs(t *testing.T) {
	r := strings.Repeat
	var nestedLists strings.Builder
	for i := 0; i < 1000; i++ {
		nestedLists.WriteString(r("  ", i) + "* a\n")
	}
	var backticks strings.Builder
	for i := 1; i < 2000; i++ {
		backticks.WriteString("e" + r("`", i))
	}
	cases := map[string]string{
		"nested strong emph":         r("*a **a ", 50000) + "b" + r(" a** a*", 50000),
		"emph closers no openers":    r("a_ ", 100000),
		"emph openers no closers":    r("_a ", 100000),
		"link closers no openers":    r("a]", 100000),
		"link openers no closers":    r("[a", 100000),
		"mismatched openers closers": r("*a_ ", 100000),
		"openers closers multiple 3": "a**b" + r("c* ", 100000),
		"link openers emph closers":  r("[ a_", 100000),
		"pattern [ (](":              r("[ (](", 80000),
		"pattern ![[]()":             r("![[]()", 100000),
		"nested brackets":            r("[", 50000) + "a" + r("]", 50000),
		"nested block quotes":        r("> ", 50000) + "a",
		"deeply nested lists":        nestedLists.String(),
		"backticks":                  backticks.String(),
		"unclosed links A":           r("[a](<b", 50000),
		"unclosed links B":           r("[a](b", 50000),
		"unclosed comments":          "</" + r("<!--", 100000),
		"unclosed tags":              r("<a x='y' ", 50000),
		"unclosed attribute quotes":  r(`<a x="`, 50000) + r(`<b y='`, 50000),
		"star runs":                  r("*", 200000) + "a" + r("*", 200000),
		"inline html nesting":        r("<b>", 50000) + "x" + r("</b>", 50000),
		"many references":            r("[a]: /u\n", 20000) + r("[a] ", 20000),
		"footnote refs":              "[^1]: x\n\n" + r("[^1][^2", 50000),
		"table rows":                 "| a | b |\n|---|---|\n" + r("| x | y |\n", 50000),
		"many table columns":         r("|a", 5000) + "|\n" + r("|-", 5000) + "|\n" + r("|x", 5000) + "|\n",
		"autolink candidates":        r("http://a.b/( ", 50000) + r("www.x ", 50000) + r("a@b ", 50000),
		"entities":                   r("&#x", 50000) + r("&amp", 50000),
		"backslashes at line ends":   r("a\\\n", 50000),
		"html block type 1 unclosed": "<pre>\n" + r("x\n", 100000),
		"emphasis nesting depth":     r("*a ", 5000) + r("a* ", 5000),
	}
	for name, in := range cases {
		doc := Parse(in)
		if doc == nil {
			t.Errorf("%s: nil document", name)
		}
		_ = dump(doc) // walks the whole tree without exhausting the stack
	}
}

func TestDepthIsBounded(t *testing.T) {
	var maxDepth func([]Inline) int
	maxDepth = func(in []Inline) int {
		d := 0
		for _, n := range in {
			if c := Children(n); c != nil {
				d = max(d, 1+maxDepth(c))
			}
		}
		return d
	}
	for _, in := range []string{
		strings.Repeat("*", 10000) + "a" + strings.Repeat("*", 10000),
		strings.Repeat("<b>", 1000) + "x" + strings.Repeat("</b>", 1000),
		strings.Repeat("[", 1000) + "a" + strings.Repeat("](u)", 1000),
	} {
		p, ok := Parse(in).Blocks[0].(*Paragraph)
		if !ok {
			t.Fatalf("expected paragraph for %.20q", in)
		}
		if d := maxDepth(p.Inlines); d > 2*maxInlineDepth+1 {
			t.Errorf("inline depth %d exceeds the bound for %.20q", d, in)
		}
	}
	var blockDepth func([]Block) int
	blockDepth = func(bs []Block) int {
		d := 0
		for _, b := range bs {
			switch b := b.(type) {
			case *BlockQuote:
				d = max(d, 1+blockDepth(b.Blocks))
			case *List:
				for _, it := range b.Items {
					d = max(d, 2+blockDepth(it.Blocks))
				}
			}
		}
		return d
	}
	if d := blockDepth(Parse(strings.Repeat(">", 10000) + " a").Blocks); d > maxBlockDepth {
		t.Errorf("block depth %d exceeds %d", d, maxBlockDepth)
	}
}

func FuzzParse(f *testing.F) {
	for _, seed := range []string{
		"# h\n\n- a\n  - b\n\n> [!NOTE]\n> x", "| a | b |\n|---|:-:|\n| `x` | **y** |",
		"[a](<b> \"c\") ![d](e) <f@g.h> www.x.y [^1]\n\n[^1]: z", "```go\nx\n```\n    code\n<div>\n</div>",
		"*a **b** _c_* ~~d~~ ==e== <kbd>f</kbd> &amp; \\* `g`", "1. a\n\n   b\n2) c\n- [ ] d",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, in string) {
		doc := Parse(in)
		_ = doc.Headings()
		_ = dump(doc)
	})
}

func TestParseCode(t *testing.T) {
	// Markdown syntax stays literal; line endings and invisible controls are
	// cleaned as in Markdown documents.
	doc := ParseCode("#!/bin/sh\r\n# not a heading\r\necho \u202e[x](y)\n", "sh")
	if len(doc.Blocks) != 1 || len(doc.Footnotes) != 0 || len(doc.Headings()) != 0 {
		t.Fatalf("ParseCode gave %d blocks, %d footnotes, %d headings", len(doc.Blocks), len(doc.Footnotes), len(doc.Headings()))
	}
	cb, ok := doc.Blocks[0].(*CodeBlock)
	if !ok {
		t.Fatalf("block is %T, want *CodeBlock", doc.Blocks[0])
	}
	if want := "#!/bin/sh\n# not a heading\necho [x](y)"; cb.Content != want || cb.Language != "sh" {
		t.Errorf("ParseCode = %q (%s), want %q (sh)", cb.Content, cb.Language, want)
	}
	if cb := ParseCode("", "go").Blocks[0].(*CodeBlock); cb.Content != "" {
		t.Errorf("empty file gave %q", cb.Content)
	}
}
