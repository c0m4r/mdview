package markdown

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestCommonMarkSpec checks the parser against the CommonMark spec examples.
// It is opt-in because the spec is not vendored:
//
//	curl -LO https://spec.commonmark.org/0.31.2/spec.json
//	MDVIEW_SPEC_JSON=$PWD/spec.json go test -run CommonMarkSpec ./pkg/markdown/
//
// Examples that rely on raw HTML pass-through are skipped (mdview never
// emits raw HTML by design), as are the few where GFM extensions
// intentionally change the result.
func TestCommonMarkSpec(t *testing.T) {
	path := os.Getenv("MDVIEW_SPEC_JSON")
	if path == "" {
		t.Skip("set MDVIEW_SPEC_JSON to the path of spec.json to run")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var examples []struct {
		Markdown string `json:"markdown"`
		HTML     string `json:"html"`
		Example  int    `json:"example"`
		Section  string `json:"section"`
	}
	if err := json.Unmarshal(data, &examples); err != nil {
		t.Fatal(err)
	}
	passed, skipped := 0, 0
	for _, ex := range examples {
		if specSkip(ex.Section, ex.Markdown, ex.HTML) {
			skipped++
			continue
		}
		got := refHTML(Parse(ex.Markdown))
		if normalizeHTML(got) != normalizeHTML(ex.HTML) {
			t.Errorf("example %d (%s)\ninput:    %q\nexpected: %q\ngot:      %q", ex.Example, ex.Section, ex.Markdown, ex.HTML, got)
			continue
		}
		passed++
	}
	t.Logf("passed %d, skipped %d, total %d", passed, skipped, len(examples))
}

func specSkip(section, md, html string) bool {
	if section == "HTML blocks" || section == "Raw HTML" {
		return true
	}
	// Raw HTML in the input that the reference passes through.
	for _, tag := range []string{"<a ", "<a>", "</a>", "<b", "</b", "<i", "<p", "</p", "<d", "</d", "<!", "<?", "<e", "</e", "<x", "<h", "</h", "<s", "</s", "<t", "</t", "<m", "<u", "<c", "<pre", "<foo"} {
		if strings.Contains(html, tag) && strings.Contains(md, tag) {
			return true
		}
	}
	// GFM extensions: strikethrough, extended (URL and email) autolinks,
	// tasks, and mdview's ==highlight==.
	return strings.Contains(md, "~~") || strings.Contains(md, "www.") ||
		(strings.Contains(md, "http") && !strings.Contains(md, "<http") && !strings.Contains(md, "](http")) ||
		strings.Contains(md, "[ ]") || strings.Contains(md, "[x]") || strings.Contains(md, "==") ||
		(strings.Contains(md, "@") && !strings.Contains(html, "mailto:"))
}

func normalizeHTML(s string) string {
	return strings.ReplaceAll(s, "\n", "")
}

func refEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;").Replace(s)
}

// refURI percent-encodes a destination like commonmark.js (mdurl.encode).
func refURI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '%' && i+2 < len(s) && isDigitBase(s[i+1], 16) && isDigitBase(s[i+2], 16):
			b.WriteByte(c)
		case isAlnum(c) || strings.IndexByte(";/?:@&=+$,-_.!~*'()#", c) >= 0:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func refHTML(d *Document) string {
	var b strings.Builder
	refBlocks(&b, d.Blocks, false)
	return b.String()
}

func refBlocks(b *strings.Builder, blocks []Block, tight bool) {
	for _, bl := range blocks {
		switch n := bl.(type) {
		case *Heading:
			fmt.Fprintf(b, "<h%d>", n.Level)
			refInlines(b, n.Inlines)
			fmt.Fprintf(b, "</h%d>\n", n.Level)
		case *Paragraph:
			if tight {
				refInlines(b, n.Inlines)
			} else {
				b.WriteString("<p>")
				refInlines(b, n.Inlines)
				b.WriteString("</p>\n")
			}
		case *CodeBlock:
			b.WriteString("<pre><code")
			if f := strings.Fields(n.Info); len(f) > 0 {
				b.WriteString(` class="language-` + refEscape(f[0]) + `"`)
			}
			b.WriteString(">" + refEscape(n.Content))
			if n.Content != "" {
				b.WriteString("\n")
			}
			b.WriteString("</code></pre>\n")
		case *BlockQuote:
			b.WriteString("<blockquote>\n")
			refBlocks(b, n.Blocks, false)
			b.WriteString("</blockquote>\n")
		case *List:
			tag := "ul"
			if n.Ordered {
				tag = "ol"
			}
			b.WriteString("<" + tag)
			if n.Ordered && n.Start != 1 {
				b.WriteString(` start="` + strconv.Itoa(n.Start) + `"`)
			}
			b.WriteString(">\n")
			for _, it := range n.Items {
				b.WriteString("<li>")
				refBlocks(b, it.Blocks, n.Tight)
				b.WriteString("</li>\n")
			}
			b.WriteString("</" + tag + ">\n")
		case *ThematicBreak:
			b.WriteString("<hr />\n")
		}
	}
}

func refInlines(b *strings.Builder, inlines []Inline) {
	for _, in := range inlines {
		switch n := in.(type) {
		case *Text:
			b.WriteString(refEscape(n.Content))
		case *SoftBreak:
			b.WriteString("\n")
		case *HardBreak:
			b.WriteString("<br />\n")
		case *Code:
			b.WriteString("<code>" + refEscape(n.Content) + "</code>")
		case *Emphasis:
			b.WriteString("<em>")
			refInlines(b, n.Children)
			b.WriteString("</em>")
		case *Strong:
			b.WriteString("<strong>")
			refInlines(b, n.Children)
			b.WriteString("</strong>")
		case *Link:
			b.WriteString(`<a href="` + refEscape(refURI(n.Destination)) + `"`)
			if n.Title != "" {
				b.WriteString(` title="` + refEscape(n.Title) + `"`)
			}
			b.WriteString(">")
			refInlines(b, n.Children)
			b.WriteString("</a>")
		case *Image:
			b.WriteString(`<img src="` + refEscape(refURI(n.Destination)) + `" alt="` + refEscape(n.Alt) + `"`)
			if n.Title != "" {
				b.WriteString(` title="` + refEscape(n.Title) + `"`)
			}
			b.WriteString(" />")
		default:
			refInlines(b, Children(in))
		}
	}
}
