// Package render lays out a parsed Markdown document as styled plain text
// for a GtkTextBuffer: one string plus tag ranges, link ranges, anchors and
// the places of code blocks and block quotes, all in character (code point)
// offsets. It has no GTK dependency so the layout can be tested on its own.
//
// The text holds only what the document says. What merely decorates it (the
// header and the line numbers of a code block, the bar of a block quote) is
// described by Output.Codes and Output.Quotes and drawn by the UI, so that
// selecting and copying text never picks any of it up.
package render

import (
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"mdview/pkg/markdown"
	"mdview/pkg/syntax"
)

// Tag names used by the renderer. The UI theme defines how each looks.
const (
	TagBold          = "bold"
	TagItalic        = "italic"
	TagStrike        = "strike"
	TagUnderline     = "underline"
	TagMark          = "mark"
	TagSub           = "sub"
	TagSup           = "sup"
	TagKbd           = "kbd"
	TagCode          = "code_inline"
	TagLink          = "link"
	TagImage         = "image"
	TagFootnoteRef   = "footnote_ref"
	TagFootnoteLabel = "footnote_label"
	TagCodeHeader    = "code_header" // the empty line the header of a code block is drawn in
	TagCodeBlock     = "code_block"
	TagCodeWrap      = "code_wrap"   // lines of a code block too tall for a box: they wrap
	TagCodeTop       = "code_top"    // first line of a code block in the text: padding above
	TagCodeBottom    = "code_bottom" // last line: padding below
	TagQuote         = "quote"
	TagListMarker    = "list_marker"
	TagTaskMarker    = "task_marker"
	TagTaskDone      = "task_done"
	TagTableBorder   = "table_border"
	TagTableHeader   = "table_header"
	TagTableCell     = "table_cell"
	TagRule          = "hr"
	TagHTMLBlock     = "html_block"
	TagEmpty         = "empty_doc"

	// Margin tags are generated: "lm:<px>" sets the left margin of a line
	// and "ind:<px>" its first-line indent (negative for hanging markers).
	MarginPrefix = "lm:"
	IndentPrefix = "ind:"
)

// KnownTags lists every fixed tag the renderer can emit (margin and indent
// tags are generated on demand).
func KnownTags() []string {
	tags := []string{
		TagBold, TagItalic, TagStrike, TagUnderline, TagMark, TagSub, TagSup, TagKbd, TagCode,
		TagLink, TagImage, TagFootnoteRef, TagFootnoteLabel, TagCodeHeader, TagCodeBlock, TagCodeWrap, TagCodeTop,
		TagCodeBottom, TagQuote, TagListMarker, TagTaskMarker, TagTaskDone, TagTableBorder,
		TagTableHeader, TagTableCell, TagRule, TagHTMLBlock, TagEmpty,
	}
	for level := 1; level <= 6; level++ {
		tags = append(tags, HeadingTag(level))
	}
	for a := markdown.AlertNote; a <= markdown.AlertCaution; a++ {
		tags = append(tags, AlertTag(a))
	}
	for t := syntax.TokenText; t <= syntax.TokenAttribute; t++ {
		tags = append(tags, SyntaxTag(t))
	}
	return tags
}

// HeadingTag returns the tag of a heading level (h1..h6).
func HeadingTag(level int) string { return "h" + strconv.Itoa(min(max(level, 1), 6)) }

// AlertTag returns the tag used for the title of an alert.
func AlertTag(a markdown.AlertKind) string { return "alert_" + strings.ToLower(a.String()) }

// SyntaxTag returns the tag of a syntax highlighting token type.
func SyntaxTag(t syntax.TokenType) string {
	switch t {
	case syntax.TokenKeyword:
		return "syn_kw"
	case syntax.TokenTypeIdent:
		return "syn_type"
	case syntax.TokenFunction:
		return "syn_fn"
	case syntax.TokenConstant:
		return "syn_const"
	case syntax.TokenBuiltin:
		return "syn_builtin"
	case syntax.TokenString:
		return "syn_str"
	case syntax.TokenStringEscape:
		return "syn_esc"
	case syntax.TokenNumber:
		return "syn_num"
	case syntax.TokenComment:
		return "syn_comment"
	case syntax.TokenOperator:
		return "syn_op"
	case syntax.TokenPunctuation:
		return "syn_punct"
	case syntax.TokenPreprocessor:
		return "syn_prep"
	case syntax.TokenTag:
		return "syn_tag"
	case syntax.TokenAttribute:
		return "syn_attr"
	}
	return "syn_text"
}

// Span applies Tag to the characters [Start, End).
type Span struct {
	Start, End int
	Tag        string
}

// Link marks the characters [Start, End) as a link to URL (untrusted).
type Link struct {
	Start, End int
	URL        string
}

// Code is a code block. The text has an empty line for its header at Header
// and then the lines of code, [Start, End), with nothing added to them; a
// block too wide for the view has a box in their place instead.
//
// The UI draws the frame, the label, a copy button and the line numbers:
// the numbers go into the left margin of the lines, which is Gutter pixels
// wider than that of the header. Widgets are not used for any of this, they
// make GtkTextView layout very slow in documents with many code blocks.
type Code struct {
	Header     int
	Start, End int    // Start == End, the offset of the box, if Box >= 0
	Box        int    // index into Output.Boxes, or -1
	Label      string // the language in upper case
	Gutter     int
	Source     string // the code, as the copy button puts it on the clipboard
}

// Quote is a block quote: the lines [Start, End), whose left margin leaves
// room for a bar that the UI draws X pixels from the left edge of the view.
type Quote struct {
	Start, End int
	X          int
	Alert      markdown.AlertKind // colors the bar; AlertNone for a plain quote
}

// BoxPlaceholder stands for a box in the text of the document. GTK uses
// the same character for the anchor of an embedded widget.
const BoxPlaceholder = "\uFFFC"

// Box is a block that scrolls horizontally on its own instead of widening
// the whole document: a table or the body of a code block that does not fit
// in the view. The text holds a single BoxPlaceholder at Offset, on a line
// of its own; Out is the content of the box, laid out without margins.
type Box struct {
	Offset int
	Out    *Output
	Code   bool // a code block (otherwise a table)
	Gutter int  // width of the line number gutter of a code block in pixels
}

// Output is a laid-out document.
type Output struct {
	Text    string
	Length  int // in characters
	Spans   []Span
	Links   []Link // sorted by Start, non-overlapping
	Anchors map[string]int
	Codes   []Code  // sorted by Header, non-overlapping
	Quotes  []Quote // sorted by Start; nested quotes follow the one around them
	Boxes   []Box   // sorted by Offset
	// Breakpoints are the view widths at which a table or code block
	// starts to fit inline (sorted, unique): when the width crosses one,
	// the document has to be laid out again.
	Breakpoints []int
}

// NeedsRelayout reports whether a layout made for view width from differs
// from the one for width to.
func (o *Output) NeedsRelayout(from, to int) bool {
	lo, hi := min(from, to), max(from, to)
	i := sort.SearchInts(o.Breakpoints, lo+1)
	return i < len(o.Breakpoints) && o.Breakpoints[i] <= hi
}

// LinkAt returns the URL of the link covering a buffer offset.
func (o *Output) LinkAt(offset int) (string, bool) {
	i := sort.Search(len(o.Links), func(i int) bool { return o.Links[i].End > offset })
	if i < len(o.Links) && o.Links[i].Start <= offset {
		return o.Links[i].URL, true
	}
	return "", false
}

// Options control the geometry of the layout.
type Options struct {
	CharWidth   int // width of a monospace character in pixels
	QuoteIndent int // extra left margin of block quotes in pixels
	// BaseMargin is the text view's own left (and right) margin. A margin
	// tag replaces it, so it is added to every generated margin.
	BaseMargin int
	// Width is the width of the view in pixels. Tables and code blocks that
	// fit stay in the text; wider ones become boxes. 0 makes every table
	// and code block a box.
	Width int
	// LineHeight is the height of a line of monospace text in pixels. A
	// table or code block taller than maxBoxHeight stays in the text, and
	// the long lines of such a code block wrap. 0 sets no limit.
	LineHeight int
}

// maxBoxHeight is the tallest box, in pixels. A box is one line of the main
// view, and Pango measures lines in 1/1024 pixels in an int32: a box over
// 2097151 pixels high overflows, and the page cannot be drawn.
const maxBoxHeight = 1 << 20

// Render lays out doc.
func Render(doc *markdown.Document, opts Options) *Output {
	if opts.CharWidth <= 0 {
		opts.CharWidth = 8
	}
	if opts.QuoteIndent <= 0 {
		opts.QuoteIndent = 3 * opts.CharWidth
	}
	b := newBuilder(opts)
	if doc == nil || (len(doc.Blocks) == 0 && len(doc.Footnotes) == 0) {
		b.write("(empty document)\n", TagEmpty)
		return b.output()
	}
	b.blocks(doc.Blocks, false, 0)
	if len(doc.Footnotes) > 0 {
		b.write("\n")
		b.rule()
		b.write("Footnotes\n", HeadingTag(4))
		for _, fn := range doc.Footnotes {
			n := strconv.Itoa(fn.Index)
			b.anchor("fn:" + n)
			marker := n + "."
			width := utf8.RuneCountInString(marker) + 1
			b.beginItem(width)
			start := b.pos
			b.write(pad(marker, width), TagFootnoteLabel, TagLink)
			b.links = append(b.links, Link{Start: start, End: start + len(marker), URL: "#fnref:" + n})
			b.itemBody(fn.Blocks, true, 1)
			b.endItem(width)
		}
	}
	return b.output()
}

type builder struct {
	opts    Options
	text    strings.Builder
	pos     int
	spans   []Span
	lastTag map[string]int // tag -> index of its most recent span
	links   []Link
	anchors map[string]int
	codes   []Code
	quotes  []Quote
	boxes   []Box
	boxed   bool // lays out the content of a box
	wrap    bool // lays out a code block too tall for a box
	// view widths at which a block switches between inline and box
	breakpoints []int

	// line state
	lm, pendingIndent int
	lineStart, lineLm int
	lineIndent        int
	atLineStart       bool
	bulletDepth       int
	noBreaks          bool // table cells stay on one line
}

func newBuilder(opts Options) *builder {
	return &builder{opts: opts, lastTag: make(map[string]int), anchors: make(map[string]int), atLineStart: true}
}

func (b *builder) output() *Output {
	sort.Ints(b.breakpoints)
	bp := b.breakpoints[:0]
	for i, w := range b.breakpoints {
		if i == 0 || w != b.breakpoints[i-1] {
			bp = append(bp, w)
		}
	}
	return &Output{Text: b.text.String(), Length: b.pos, Spans: b.spans, Links: b.links, Anchors: b.anchors,
		Codes: b.codes, Quotes: b.quotes, Boxes: b.boxes, Breakpoints: bp}
}

// wide lays out a block that does not wrap (a table or the body of a code
// block): in the text if it fits in the view, otherwise as a box, which it
// reports. gutter is the room left of the lines of a code block.
func (b *builder) wide(code bool, gutter int, fill func(c *builder)) (boxed bool) {
	c := newBuilder(b.opts)
	c.boxed = true
	c.bulletDepth = b.bulletDepth
	fill(c)
	inline := func(wrap bool) bool {
		b.lm += gutter
		b.wrap = wrap
		fill(b)
		b.wrap = false
		b.lm -= gutter
		return false
	}
	if b.opts.LineHeight > 0 && (strings.Count(c.text.String(), "\n")+1)*b.opts.LineHeight > maxBoxHeight {
		return inline(true)
	}
	if b.opts.Width > 0 {
		need := b.blockWidth(c) + gutter
		b.breakpoints = append(b.breakpoints, need)
		if need <= b.opts.Width {
			return inline(false)
		}
	}
	b.box(code, gutter, c)
	return true
}

// blockWidth estimates the view width a block needs to fit inline: its
// widest line in monospace characters, the margin before it, the right
// margin of the view and some slack.
func (b *builder) blockWidth(c *builder) int {
	chars := 0
	for _, line := range strings.Split(c.text.String(), "\n") {
		chars = max(chars, columns(line))
	}
	return 2*b.opts.BaseMargin + b.lm + (chars+2)*b.opts.CharWidth
}

// columns is the display width of a line with tabs expanded to 8 columns.
func columns(line string) int {
	w := 0
	for _, r := range line {
		if r == '\t' {
			w += 8 - w%8
		} else {
			w += runeWidth(r)
		}
	}
	return w
}

// box puts the block laid out in c into its own box and a placeholder
// line for it into b. Anchors inside the box point at the placeholder.
func (b *builder) box(code bool, gutter int, c *builder) {
	out := c.output()
	// The last line of a box ends with a newline that would show up as an
	// empty line in its own view.
	if strings.HasSuffix(out.Text, "\n") {
		out.Text = out.Text[:len(out.Text)-1]
		out.Length--
		spans := out.Spans[:0]
		for _, s := range out.Spans {
			s.End = min(s.End, out.Length)
			if s.Start < s.End {
				spans = append(spans, s)
			}
		}
		out.Spans = spans
	}

	if b.atLineStart {
		b.startLine()
	}
	offset := b.pos
	for id := range out.Anchors {
		b.anchor(id)
	}
	out.Anchors = nil
	b.raw(BoxPlaceholder)
	b.write("\n")
	b.boxes = append(b.boxes, Box{Offset: offset, Out: out, Code: code, Gutter: gutter})
}

func (b *builder) span(start, end int, tag string) {
	if start >= end || tag == "" {
		return
	}
	if i, ok := b.lastTag[tag]; ok && b.spans[i].End == start {
		b.spans[i].End = end
		return
	}
	b.lastTag[tag] = len(b.spans)
	b.spans = append(b.spans, Span{Start: start, End: end, Tag: tag})
}

func (b *builder) startLine() {
	b.atLineStart = false
	b.lineStart = b.pos
	b.lineLm = b.lm
	b.lineIndent = b.pendingIndent
	b.pendingIndent = 0
}

func (b *builder) endLine() {
	if b.lineLm > 0 {
		b.span(b.lineStart, b.pos, MarginPrefix+strconv.Itoa(b.opts.BaseMargin+b.lineLm))
	}
	if b.lineIndent != 0 {
		b.span(b.lineStart, b.pos, IndentPrefix+strconv.Itoa(b.lineIndent))
	}
	b.atLineStart = true
}

// raw appends text without line handling.
func (b *builder) raw(s string, tags ...string) {
	if s == "" {
		return
	}
	start := b.pos
	b.text.WriteString(s)
	b.pos += utf8.RuneCountInString(s)
	for _, t := range tags {
		b.span(start, b.pos, t)
	}
}

// write appends text, starting lines (and their margins) as needed.
func (b *builder) write(s string, tags ...string) {
	for s != "" {
		if b.atLineStart {
			b.startLine()
		}
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			b.raw(s, tags...)
			return
		}
		b.raw(s[:i+1], tags...)
		b.endLine()
		s = s[i+1:]
	}
}

func (b *builder) anchor(id string) {
	if _, dup := b.anchors[id]; !dup {
		b.anchors[id] = b.pos
	}
}

// child renders into a separate builder so the result can be measured
// before it is appended.
func (b *builder) child() *builder {
	c := newBuilder(b.opts)
	c.atLineStart = false // inline content only
	return c
}

func (b *builder) appendChild(c *builder) {
	if b.atLineStart {
		b.startLine()
	}
	off := b.pos
	for _, s := range c.spans {
		b.span(s.Start+off, s.End+off, s.Tag)
	}
	for _, l := range c.links {
		b.links = append(b.links, Link{Start: l.Start + off, End: l.End + off, URL: l.URL})
	}
	for id, at := range c.anchors {
		if _, dup := b.anchors[id]; !dup {
			b.anchors[id] = at + off
		}
	}
	b.text.WriteString(c.text.String())
	b.pos += c.pos
}

func (b *builder) blocks(blocks []markdown.Block, tight bool, depth int) {
	for i, blk := range blocks {
		if i > 0 && !tight {
			b.write("\n")
		}
		b.block(blk, tight, depth)
	}
}

func (b *builder) block(blk markdown.Block, tight bool, depth int) {
	switch n := blk.(type) {
	case *markdown.Heading:
		b.anchor(n.ID)
		b.inlines(n.Inlines, []string{HeadingTag(n.Level)}, false)
		b.write("\n", HeadingTag(n.Level))
	case *markdown.Paragraph:
		b.inlines(n.Inlines, nil, false)
		b.write("\n")
	case *markdown.CodeBlock:
		b.codeBlock(n)
	case *markdown.HTMLBlock:
		b.write(n.Text+"\n", TagHTMLBlock)
	case *markdown.BlockQuote:
		b.quote(n, depth)
	case *markdown.List:
		b.list(n, depth)
	case *markdown.Table:
		if len(n.Header) > 0 {
			b.wide(false, 0, func(c *builder) { c.table(n) })
		}
	case *markdown.ThematicBreak:
		b.rule()
	}
}

func (b *builder) rule() {
	b.write(strings.Repeat("─", 60)+"\n", TagRule)
}

func (b *builder) codeBlock(cb *markdown.CodeBlock) {
	label := strings.ToUpper(cb.Language)
	if label == "" {
		label = "CODE"
	}
	if !b.atLineStart {
		b.write("\n")
	}
	code := Code{Header: b.pos, Box: -1, Label: label, Gutter: b.gutterWidth(cb), Source: cb.Content}
	b.write("\n", TagCodeHeader)
	code.Start = b.pos
	if b.wide(true, code.Gutter, func(c *builder) { c.codeBody(cb) }) {
		code.Box = len(b.boxes) - 1
		code.Start = b.boxes[code.Box].Offset
		code.End = code.Start
	} else {
		code.End = b.pos
	}
	b.codes = append(b.codes, code)
}

// gutterWidth is the room for the line numbers of a code block: a column
// on each side of the number and one more before the code. Two digits are
// the least, so that most blocks of a document line up.
func (b *builder) gutterWidth(cb *markdown.CodeBlock) int {
	lines := strings.Count(cb.Content, "\n") + 1
	return (max(len(strconv.Itoa(lines)), 2) + 3) * b.opts.CharWidth
}

// codeBody lays out the lines of a code block, and nothing else: a line
// that is selected and copied is the line of the document.
func (b *builder) codeBody(cb *markdown.CodeBlock) {
	start, last, second := b.pos, b.pos, -1
	code := TagCodeBlock
	if b.wrap {
		code = TagCodeWrap
	}
	for _, tok := range syntax.Highlight(cb.Content, cb.Language) {
		tag := SyntaxTag(tok.Type)
		for i, part := range strings.Split(tok.Value, "\n") {
			if i > 0 {
				b.write("\n", code)
				last = b.pos
				if second < 0 {
					second = b.pos
				}
			}
			b.write(part, code, tag)
		}
	}
	b.write("\n", code)
	if b.boxed {
		return // the view of a box has margins of its own
	}
	if second < 0 {
		second = b.pos
	}
	b.span(start, second, TagCodeTop)
	b.span(last, b.pos, TagCodeBottom)
}

// quoteBarColumns is the room a block quote leaves for its bar, in
// monospace characters.
const quoteBarColumns = 2

func (b *builder) quote(q *markdown.BlockQuote, depth int) {
	oldLm := b.lm
	if !b.atLineStart {
		b.write("\n")
	}
	at := len(b.quotes)
	b.quotes = append(b.quotes, Quote{Start: b.pos, X: b.opts.BaseMargin + b.lm + b.opts.QuoteIndent, Alert: q.Alert})
	b.lm += b.opts.QuoteIndent + quoteBarColumns*b.opts.CharWidth
	start := b.pos
	if q.Alert != markdown.AlertNone {
		name := q.Alert.String()
		b.write(alertIcons[q.Alert]+" "+name[:1]+strings.ToLower(name[1:])+"\n", AlertTag(q.Alert), TagBold)
	}
	b.blocks(q.Blocks, false, depth+1)
	if q.Alert == markdown.AlertNone {
		b.span(start, b.pos, TagQuote)
	}
	b.lm = oldLm
	if b.pos == start {
		b.quotes = b.quotes[:at] // an empty quote shows nothing
		return
	}
	b.quotes[at].End = b.pos
}

var alertIcons = map[markdown.AlertKind]string{
	markdown.AlertNote:      "ℹ️",
	markdown.AlertTip:       "\U0001f4a1",
	markdown.AlertImportant: "\U0001f4ac",
	markdown.AlertWarning:   "⚠️",
	markdown.AlertCaution:   "\U0001f6d1",
}

var bullets = []string{"•", "◦", "▪"}

func (b *builder) list(l *markdown.List, depth int) {
	markers := make([]string, len(l.Items))
	width := 0
	for i, it := range l.Items {
		switch {
		case it.Task && it.Checked:
			markers[i] = "☑"
		case it.Task:
			markers[i] = "☐"
		case l.Ordered:
			markers[i] = strconv.Itoa(l.Start+i) + "."
		default:
			markers[i] = bullets[b.bulletDepth%len(bullets)]
		}
		width = max(width, utf8.RuneCountInString(markers[i])+1)
	}
	b.bulletDepth++
	for i, it := range l.Items {
		if i > 0 && !l.Tight {
			b.write("\n")
		}
		b.beginItem(width)
		tag := TagListMarker
		if it.Task {
			tag = TagTaskMarker
		}
		b.write(pad(markers[i], width), tag)
		start := b.pos
		b.itemBody(it.Blocks, l.Tight, depth+1)
		if it.Task && it.Checked {
			b.span(start, b.pos, TagTaskDone)
		}
		b.endItem(width)
	}
	b.bulletDepth--
}

// beginItem prepares a line whose marker hangs in the left margin.
func (b *builder) beginItem(markerChars int) {
	px := markerChars * b.opts.CharWidth
	b.lm += px
	b.pendingIndent = -px
}

func (b *builder) endItem(markerChars int) {
	b.lm -= markerChars * b.opts.CharWidth
	b.pendingIndent = 0
}

// itemBody renders the blocks of a list item or footnote; a leading
// paragraph continues the marker line.
func (b *builder) itemBody(blocks []markdown.Block, tight bool, depth int) {
	if len(blocks) == 0 {
		b.write("\n")
		return
	}
	if _, ok := blocks[0].(*markdown.Paragraph); !ok {
		b.write("\n")
	}
	b.blocks(blocks, tight, depth)
}

func pad(s string, width int) string {
	return s + strings.Repeat(" ", max(width-utf8.RuneCountInString(s), 0))
}

func (b *builder) inlines(inlines []markdown.Inline, tags []string, inLink bool) {
	for _, in := range inlines {
		b.inline(in, tags, inLink)
	}
}

func with(tags []string, tag string) []string {
	return append(append(make([]string, 0, len(tags)+1), tags...), tag)
}

func (b *builder) inline(in markdown.Inline, tags []string, inLink bool) {
	switch n := in.(type) {
	case *markdown.Text:
		b.write(n.Content, tags...)
	case *markdown.SoftBreak:
		b.write(" ", tags...)
	case *markdown.HardBreak:
		if b.noBreaks {
			b.write(" ", tags...)
		} else {
			b.write("\n", tags...)
		}
	case *markdown.Code:
		b.write(n.Content, with(tags, TagCode)...)
	case *markdown.Emphasis:
		b.inlines(n.Children, with(tags, TagItalic), inLink)
	case *markdown.Strong:
		b.inlines(n.Children, with(tags, TagBold), inLink)
	case *markdown.Strikethrough:
		b.inlines(n.Children, with(tags, TagStrike), inLink)
	case *markdown.Highlight:
		b.inlines(n.Children, with(tags, TagMark), inLink)
	case *markdown.Subscript:
		b.inlines(n.Children, with(tags, TagSub), inLink)
	case *markdown.Superscript:
		b.inlines(n.Children, with(tags, TagSup), inLink)
	case *markdown.Underline:
		b.inlines(n.Children, with(tags, TagUnderline), inLink)
	case *markdown.Kbd:
		k := with(tags, TagKbd)
		b.write(" ", k...)
		b.inlines(n.Children, k, inLink)
		b.write(" ", k...)
	case *markdown.Link:
		start := b.pos
		b.inlines(n.Children, with(tags, TagLink), true)
		if !inLink && b.pos > start {
			b.links = append(b.links, Link{Start: start, End: b.pos, URL: n.Destination})
		}
	case *markdown.Image:
		alt := n.Alt
		if alt == "" {
			alt = "image"
		}
		start := b.pos
		b.write("\U0001f5bc "+alt, with(tags, TagImage)...)
		if !inLink && n.Destination != "" {
			b.links = append(b.links, Link{Start: start, End: b.pos, URL: n.Destination})
		}
	case *markdown.FootnoteRef:
		idx := strconv.Itoa(n.Index)
		b.anchor("fnref:" + idx)
		start := b.pos
		b.write("["+idx+"]", with(tags, TagFootnoteRef)...)
		if !inLink {
			b.links = append(b.links, Link{Start: start, End: b.pos, URL: "#fn:" + idx})
		}
	}
}

func (b *builder) table(t *markdown.Table) {
	cols := len(t.Header)
	if cols == 0 {
		return
	}
	render := func(cell *markdown.TableCell, tag string) (*builder, int) {
		c := b.child()
		c.noBreaks = true
		c.inlines(cell.Inlines, []string{tag}, false)
		return c, displayWidth(c.text.String())
	}
	widths := make([]int, cols)
	head := make([]*builder, cols)
	headW := make([]int, cols)
	for i, h := range t.Header {
		head[i], headW[i] = render(h, TagTableHeader)
		widths[i] = max(widths[i], headW[i], 3)
	}
	rows := make([][]*builder, len(t.Rows))
	rowW := make([][]int, len(t.Rows))
	for r, row := range t.Rows {
		rows[r], rowW[r] = make([]*builder, cols), make([]int, cols)
		for i, cell := range row {
			rows[r][i], rowW[r][i] = render(cell, TagTableCell)
			widths[i] = max(widths[i], rowW[r][i])
		}
	}
	border := func(left, mid, right string) {
		var s strings.Builder
		s.WriteString(left)
		for i, w := range widths {
			s.WriteString(strings.Repeat("─", w+2))
			if i < cols-1 {
				s.WriteString(mid)
			}
		}
		s.WriteString(right + "\n")
		b.write(s.String(), TagTableBorder)
	}
	line := func(cells []*builder, cellW []int, tag string) {
		b.write("│", TagTableBorder)
		for i := 0; i < cols; i++ {
			padding := widths[i] - cellW[i]
			left := 0
			switch t.Align[i] {
			case markdown.AlignCenter:
				left = padding / 2
			case markdown.AlignRight:
				left = padding
			}
			b.write(" "+strings.Repeat(" ", left), tag)
			b.appendChild(cells[i])
			b.write(strings.Repeat(" ", padding-left)+" ", tag)
			b.write("│", TagTableBorder)
		}
		b.write("\n")
	}
	border("┌", "┬", "┐")
	line(head, headW, TagTableHeader)
	border("├", "┼", "┤")
	for r := range rows {
		line(rows[r], rowW[r], TagTableCell)
	}
	border("└", "┴", "┘")
}

// displayWidth estimates how many monospace cells a string occupies.
func displayWidth(s string) int {
	w := 0
	for _, r := range s {
		w += runeWidth(r)
	}
	return w
}

func runeWidth(r rune) int {
	switch {
	case r == 0 || r == '\u200b' || r == '\u200d' || (r >= 0x0300 && r <= 0x036f) ||
		(r >= 0xfe00 && r <= 0xfe0f) || (r >= 0x1f3fb && r <= 0x1f3ff):
		return 0
	case (r >= 0x1100 && r <= 0x115f) || (r >= 0x2e80 && r <= 0xa4cf) || (r >= 0xac00 && r <= 0xd7a3) ||
		(r >= 0xf900 && r <= 0xfaff) || (r >= 0xfe30 && r <= 0xfe4f) || (r >= 0xff00 && r <= 0xff60) ||
		(r >= 0xffe0 && r <= 0xffe6) || (r >= 0x1f300 && r <= 0x1faff) || (r >= 0x20000 && r <= 0x3fffd):
		return 2
	}
	return 1
}
