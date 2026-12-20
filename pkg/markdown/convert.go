package markdown

import (
	"strings"
)

// Parse parses Markdown source into a Document. It accepts any input; the
// result never contains raw HTML.
func Parse(input string) *Document {
	p := parseBlocks(CleanInput(input))
	c := &converter{p: p, fnIndex: make(map[string]int), fnBlocks: make(map[string][]Block)}
	c.ip = &inlineParser{conv: c, refmap: p.refmap}
	doc := &Document{Blocks: c.blocks(p.doc)}
	for i, label := range c.fnOrder {
		doc.Footnotes = append(doc.Footnotes, &Footnote{Label: label, Index: i + 1, Blocks: c.fnBlocks[label]})
	}
	return doc
}

// ParseCode returns a Document that shows input, the text of a source file,
// as one code block highlighted as lang. The text is cleaned as Parse
// cleans Markdown, so invisible controls cannot hide what the code does.
func ParseCode(input, lang string) *Document {
	code := strings.TrimSuffix(CleanInput(input), "\n")
	return &Document{Blocks: []Block{&CodeBlock{Info: lang, Language: lang, Content: code}}}
}

type converter struct {
	p        *parser
	ip       *inlineParser
	slugs    slugger
	fnIndex  map[string]int
	fnOrder  []string
	fnBlocks map[string][]Block
}

// footnoteIndex returns the number of a defined footnote, assigning numbers
// in order of first reference.
func (c *converter) footnoteIndex(label string) (int, bool) {
	if _, ok := c.p.footnotes[label]; !ok {
		return 0, false
	}
	if idx, ok := c.fnIndex[label]; ok {
		return idx, true
	}
	c.fnOrder = append(c.fnOrder, label)
	c.fnIndex[label] = len(c.fnOrder)
	return len(c.fnOrder), true
}

func (c *converter) blocks(parent *block) []Block {
	var out []Block
	for b := parent.first; b != nil; b = b.next {
		switch b.kind {
		case bParagraph:
			if inl := c.inlines(b.content.String()); !blankInlines(inl) {
				out = append(out, &Paragraph{Inlines: inl})
			}
		case bHeading:
			inl := c.inlines(b.content.String())
			out = append(out, &Heading{Level: b.level, Inlines: inl, ID: c.slugs.unique(PlainText(inl))})
		case bThematicBreak:
			out = append(out, &ThematicBreak{})
		case bCodeBlock:
			out = append(out, &CodeBlock{Info: b.info, Language: sanitizeLanguage(b.info), Content: b.literal, Fenced: b.fenced})
		case bHTMLBlock:
			if text := htmlToText(b.literal); text != "" {
				out = append(out, &HTMLBlock{Text: text})
			}
		case bBlockQuote:
			q := &BlockQuote{}
			if first := b.first; first != nil && first.kind == bParagraph {
				if kind, rest := detectAlert(first.content.String()); kind != AlertNone {
					q.Alert = kind
					first.content.Reset()
					first.content.WriteString(rest)
				}
			}
			q.Blocks = c.blocks(b)
			out = append(out, q)
		case bList:
			l := &List{Ordered: b.list.ordered, Start: b.list.start, Tight: b.list.tight}
			for item := b.first; item != nil; item = item.next {
				li := &ListItem{}
				if first := item.first; first != nil && first.kind == bParagraph {
					if checked, rest, ok := taskMarker(first.content.String()); ok {
						li.Task, li.Checked = true, checked
						first.content.Reset()
						first.content.WriteString(rest)
					}
				}
				li.Blocks = c.blocks(item)
				l.Items = append(l.Items, li)
			}
			out = append(out, l)
		case bTable:
			t := &Table{Align: b.align}
			for _, h := range b.header {
				t.Header = append(t.Header, &TableCell{Inlines: c.inlines(h)})
			}
			for _, row := range b.rows {
				cells := make([]*TableCell, len(b.header))
				for i := range cells {
					cells[i] = &TableCell{}
					if i < len(row) {
						cells[i].Inlines = c.inlines(row[i])
					}
				}
				t.Rows = append(t.Rows, cells)
			}
			out = append(out, t)
		case bFootnoteDef:
			if c.p.footnotes[b.label] == b {
				c.fnBlocks[b.label] = c.blocks(b)
			}
		}
	}
	return out
}

// blankInlines reports whether a paragraph would show nothing (for example
// when it consisted only of dropped HTML tags).
func blankInlines(inl []Inline) bool {
	for _, in := range inl {
		switch n := in.(type) {
		case *Text:
			if !isBlankString(n.Content) {
				return false
			}
		case *SoftBreak, *HardBreak:
		default:
			return false
		}
	}
	return true
}

// detectAlert recognizes a GitHub alert marker ("[!NOTE]") on the first line
// of a block quote and returns the remaining content.
func detectAlert(s string) (AlertKind, string) {
	first, rest, _ := strings.Cut(s, "\n")
	first = strings.TrimSpace(first)
	for kind := AlertNote; kind <= AlertCaution; kind++ {
		marker := "[!" + kind.String() + "]"
		if len(first) >= len(marker) && strings.EqualFold(first[:len(marker)], marker) {
			if after := strings.TrimSpace(first[len(marker):]); after != "" {
				rest = after + "\n" + rest
			}
			return kind, rest
		}
	}
	return AlertNone, s
}

// taskMarker recognizes a GFM task list marker ("[ ]" or "[x]").
func taskMarker(s string) (checked bool, rest string, ok bool) {
	if len(s) < 3 || s[0] != '[' || s[2] != ']' {
		return false, s, false
	}
	switch s[1] {
	case ' ':
	case 'x', 'X':
		checked = true
	default:
		return false, s, false
	}
	if len(s) > 3 && !isWhitespaceByte(s[3]) {
		return false, s, false
	}
	return checked, strings.TrimLeft(s[3:], " \t"), true
}

func (c *converter) inlines(s string) []Inline {
	root := c.ip.parse(s)
	return c.level(root.first, 0, false)
}

// level converts a sibling list of inline nodes.
func (c *converter) level(first *inode, depth int, inLink bool) []Inline {
	return finishLevel(c.paired(pairHTML(expandGroups(first)), depth, inLink), inLink)
}

// expandGroups flattens transparent groups into their parent's list. It is
// iterative because groups may nest without bound.
func expandGroups(n *inode) []*inode {
	var out []*inode
	var stack []*inode
	for n != nil || len(stack) > 0 {
		if n == nil {
			n = stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			continue
		}
		if n.kind == iGroup {
			if n.next != nil {
				stack = append(stack, n.next)
			}
			n = n.first
			continue
		}
		out = append(out, n)
		n = n.next
	}
	return out
}

// pnode is an inline node or an inline HTML element whose open and closing
// tags were matched among siblings.
type pnode struct {
	n    *inode
	tag  *htmlTag
	kids []*pnode
}

var pairedTags = map[string]bool{
	"b": true, "strong": true, "i": true, "em": true, "s": true, "strike": true,
	"del": true, "mark": true, "sub": true, "sup": true, "u": true, "ins": true,
	"kbd": true, "code": true, "a": true, "script": true, "style": true,
}

// pairHTML matches inline HTML open and closing tags among siblings. Tags
// without meaning for mdview, stray closing tags and unclosed open tags are
// dropped; their content stays.
func pairHTML(nodes []*inode) []*pnode {
	type open struct {
		at  int
		tag *htmlTag
	}
	var out []*pnode
	var stack []open
	for _, n := range nodes {
		if n.kind != iHTML {
			out = append(out, &pnode{n: n})
			continue
		}
		t := n.tag
		switch {
		case t.closing:
			j := len(stack) - 1
			for j >= 0 && stack[j].tag.name != t.name {
				j--
			}
			if j < 0 {
				continue
			}
			o := stack[j]
			stack = stack[:j]
			kids := append([]*pnode(nil), out[o.at:]...)
			out = append(out[:o.at], &pnode{tag: o.tag, kids: kids})
		case t.name == "br" || t.name == "img":
			out = append(out, &pnode{tag: t})
		case pairedTags[t.name] && !t.selfClosing && len(stack) < maxInlineDepth:
			stack = append(stack, open{at: len(out), tag: t})
		}
	}
	return out
}

func (c *converter) paired(list []*pnode, depth int, inLink bool) []Inline {
	var out []Inline
	for _, p := range list {
		if p.n != nil {
			out = c.node(out, p.n, depth, inLink)
			continue
		}
		t := p.tag
		switch t.name {
		case "br":
			out = append(out, &HardBreak{})
			continue
		case "img":
			out = append(out, &Image{Destination: t.attrs["src"], Title: t.attrs["title"], Alt: t.attrs["alt"]})
			continue
		case "script", "style":
			continue
		case "code":
			out = append(out, &Code{Content: PlainText(c.paired(p.kids, depth, inLink))})
			continue
		}
		childLink := inLink || t.name == "a"
		if depth >= maxInlineDepth {
			out = append(out, c.paired(p.kids, depth, childLink)...)
			continue
		}
		kids := finishLevel(c.paired(p.kids, depth+1, childLink), childLink)
		switch t.name {
		case "b", "strong":
			out = append(out, &Strong{Children: kids})
		case "i", "em":
			out = append(out, &Emphasis{Children: kids})
		case "s", "strike", "del":
			out = append(out, &Strikethrough{Children: kids})
		case "mark":
			out = append(out, &Highlight{Children: kids})
		case "sub":
			out = append(out, &Subscript{Children: kids})
		case "sup":
			out = append(out, &Superscript{Children: kids})
		case "u", "ins":
			out = append(out, &Underline{Children: kids})
		case "kbd":
			out = append(out, &Kbd{Children: kids})
		case "a":
			if href := t.attrs["href"]; href != "" && !inLink {
				out = append(out, &Link{Destination: href, Title: t.attrs["title"], Children: kids})
			} else {
				out = append(out, kids...)
			}
		default:
			out = append(out, kids...)
		}
	}
	return out
}

func (c *converter) node(out []Inline, n *inode, depth int, inLink bool) []Inline {
	switch n.kind {
	case iText:
		if n.literal != "" {
			out = append(out, &Text{Content: n.literal})
		}
	case iSoftBreak:
		out = append(out, &SoftBreak{})
	case iHardBreak:
		out = append(out, &HardBreak{})
	case iCode:
		out = append(out, &Code{Content: n.literal})
	case iImage:
		out = append(out, &Image{Destination: n.dest, Title: n.title, Alt: n.literal})
	case iFootnoteRef:
		out = append(out, &FootnoteRef{Label: n.literal, Index: n.index})
	case iLink:
		kids := c.level(n.first, depth+1, true)
		if inLink {
			out = append(out, kids...)
		} else {
			out = append(out, &Link{Destination: n.dest, Title: n.title, Children: kids})
		}
	case iEmph, iStrong, iStrike, iMark:
		if depth >= maxInlineDepth {
			return append(out, c.level(n.first, depth, inLink)...)
		}
		kids := c.level(n.first, depth+1, inLink)
		switch n.kind {
		case iEmph:
			out = append(out, &Emphasis{Children: kids})
		case iStrong:
			out = append(out, &Strong{Children: kids})
		case iStrike:
			out = append(out, &Strikethrough{Children: kids})
		default:
			out = append(out, &Highlight{Children: kids})
		}
	}
	return out
}

// finishLevel merges adjacent text nodes and, outside links, turns bare
// URLs into links (GFM extended autolinks).
func finishLevel(list []Inline, inLink bool) []Inline {
	var out []Inline
	var buf strings.Builder
	flush := func() {
		if buf.Len() == 0 {
			return
		}
		s := buf.String()
		buf.Reset()
		if inLink {
			out = append(out, &Text{Content: s})
		} else {
			out = append(out, linkify(s)...)
		}
	}
	for _, in := range list {
		if t, ok := in.(*Text); ok {
			buf.WriteString(t.Content)
			continue
		}
		flush()
		out = append(out, in)
	}
	flush()
	return out
}

// asciiLower lower-cases ASCII letters only, so byte offsets are preserved.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// linkify splits text at bare http://, https:// and www. URLs.
func linkify(s string) []Inline {
	lower := asciiLower(s)
	if !strings.Contains(lower, "http") && !strings.Contains(lower, "www.") && !strings.Contains(s, "@") {
		return []Inline{&Text{Content: s}}
	}
	var out []Inline
	last := 0
	emit := func(start, end int, dest string) {
		if start > last {
			out = append(out, &Text{Content: s[last:start]})
		}
		out = append(out, &Link{Destination: dest, Children: []Inline{&Text{Content: s[start:end]}}})
		last = end
	}
	for i := 0; i < len(s); i++ {
		switch lower[i] {
		case '@':
			start := i
			for start > last && isEmailLocal(s[start-1]) {
				start--
			}
			if start == i {
				continue
			}
			if end := matchEmailDomain(s, i+1); end > 0 {
				emit(start, end, "mailto:"+s[start:end])
				i = end - 1
			}
		case 'h', 'w':
			if i > 0 && !autolinkBoundary(s[i-1]) {
				continue
			}
			if n, dest := matchAutolink(s[i:], lower[i:]); n > 0 {
				emit(i, i+n, dest)
				i += n - 1
			}
		}
	}
	if last < len(s) {
		out = append(out, &Text{Content: s[last:]})
	}
	return out
}

func isEmailLocal(c byte) bool {
	return isAlnum(c) || c == '.' || c == '+' || c == '-' || c == '_'
}

// matchEmailDomain matches the domain of an extended email autolink starting
// at s[i] and returns the end offset, or 0.
func matchEmailDomain(s string, i int) int {
	end, dots := i, 0
	for end < len(s) && (isAlnum(s[end]) || s[end] == '-' || s[end] == '_' || (s[end] == '.' && end+1 < len(s) && isAlnum(s[end+1]))) {
		if s[end] == '.' {
			dots++
		}
		end++
	}
	if end == i || dots == 0 || s[end-1] == '-' || s[end-1] == '_' {
		return 0
	}
	return end
}

func autolinkBoundary(c byte) bool {
	return isWhitespaceByte(c) || c == '*' || c == '_' || c == '~' || c == '('
}

// matchAutolink matches an extended autolink at the start of s (lower is
// s lower-cased) and returns its length and destination.
func matchAutolink(s, lower string) (int, string) {
	prefix := ""
	switch {
	case strings.HasPrefix(lower, "https://"):
		prefix = "https://"
	case strings.HasPrefix(lower, "http://"):
		prefix = "http://"
	case strings.HasPrefix(lower, "www."):
	default:
		return 0, ""
	}
	domainEnd := len(prefix)
	for domainEnd < len(s) && (isAlnum(s[domainEnd]) || s[domainEnd] == '.' || s[domainEnd] == '-' || s[domainEnd] == '_') {
		domainEnd++
	}
	if !validDomain(strings.TrimRight(s[len(prefix):domainEnd], ".")) {
		return 0, ""
	}
	end := domainEnd
	for end < len(s) && !isWhitespaceByte(s[end]) && s[end] != '<' {
		end++
	}
	// Trim trailing punctuation, unbalanced parentheses and entity-like
	// suffixes, as GFM specifies.
trim:
	for end > len(prefix) {
		c := s[end-1]
		switch {
		case strings.IndexByte("?!.,:*_~'\"", c) >= 0:
			end--
		case c == ')' && strings.Count(s[:end], ")") > strings.Count(s[:end], "("):
			end--
		case c == ';':
			k := end - 2
			for k >= 0 && isAlnum(s[k]) {
				k--
			}
			if k < 0 || k == end-2 || s[k] != '&' {
				break trim
			}
			end = k
		default:
			break trim
		}
	}
	if end <= len(prefix) || !validDomain(s[len(prefix):min(end, domainEnd)]) {
		return 0, ""
	}
	if prefix == "" {
		return end, "http://" + s[:end]
	}
	return end, s[:end]
}

// validDomain implements the GFM "valid domain" rule: dot-separated
// segments of alphanumerics, '-' and '_', at least one dot, and no '_' in
// the last two segments.
func validDomain(d string) bool {
	parts := strings.Split(d, ".")
	if len(parts) < 2 {
		return false
	}
	for i, p := range parts {
		if p == "" {
			return false
		}
		if i >= len(parts)-2 && strings.Contains(p, "_") {
			return false
		}
	}
	return true
}
