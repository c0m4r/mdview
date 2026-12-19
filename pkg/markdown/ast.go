// Package markdown implements a CommonMark parser with the GitHub Flavored
// Markdown extensions mdview needs (tables, task lists, strikethrough,
// footnotes, autolinks, alerts) plus ==highlight==.
//
// The parser never produces raw HTML. Inline HTML tags that carry meaning
// (<kbd>, <sub>, <b>, <a href>, ...) are mapped to typed nodes; everything
// else is dropped or reduced to plain text. Parsing time is linear in the
// input size and nesting depth is bounded, so hostile documents cannot stall
// the UI or exhaust the stack.
package markdown

// Align is the alignment of a table column.
type Align uint8

// Table column alignments.
const (
	AlignNone Align = iota
	AlignLeft
	AlignCenter
	AlignRight
)

// AlertKind identifies a GitHub-style alert blockquote (> [!NOTE]).
type AlertKind uint8

// Alert kinds.
const (
	AlertNone AlertKind = iota
	AlertNote
	AlertTip
	AlertImportant
	AlertWarning
	AlertCaution
)

// String returns the marker name of the alert ("NOTE", "TIP", ...).
func (a AlertKind) String() string {
	switch a {
	case AlertNote:
		return "NOTE"
	case AlertTip:
		return "TIP"
	case AlertImportant:
		return "IMPORTANT"
	case AlertWarning:
		return "WARNING"
	case AlertCaution:
		return "CAUTION"
	}
	return ""
}

// Block is a block-level node.
type Block interface{ isBlock() }

// Inline is an inline node.
type Inline interface{ isInline() }

// Document is the root of a parsed Markdown file.
type Document struct {
	Blocks []Block
	// Footnotes holds the footnotes that are referenced from the text,
	// ordered by their number (order of first reference).
	Footnotes []*Footnote
}

// Footnote is a footnote definition ([^label]: ...).
type Footnote struct {
	Label  string
	Index  int // 1-based number shown to the reader
	Blocks []Block
}

// Heading is an ATX (#) or setext heading.
type Heading struct {
	Level   int    // 1..6
	ID      string // GitHub-compatible, unique within the document
	Inlines []Inline
}

// Paragraph is a run of text.
type Paragraph struct {
	Inlines []Inline
}

// CodeBlock is a fenced or indented code block.
type CodeBlock struct {
	Info     string // full info string of a fenced block
	Language string // first word of Info, lower-cased and sanitized
	Content  string // code without the trailing newline
	Fenced   bool
}

// HTMLBlock is a raw HTML block. Only its text content is ever shown.
type HTMLBlock struct {
	Text string // visible text extracted from the HTML (may be empty)
}

// BlockQuote is a block quote, optionally a GitHub alert.
type BlockQuote struct {
	Alert  AlertKind
	Blocks []Block
}

// List is a bullet or ordered list.
type List struct {
	Ordered bool
	Start   int
	Tight   bool
	Items   []*ListItem
}

// ListItem is an item of a List.
type ListItem struct {
	Task    bool
	Checked bool
	Blocks  []Block
}

// Table is a GFM table.
type Table struct {
	Align  []Align
	Header []*TableCell
	Rows   [][]*TableCell // every row has len(Header) cells
}

// TableCell is a single table cell.
type TableCell struct {
	Inlines []Inline
}

// ThematicBreak is a horizontal rule.
type ThematicBreak struct{}

func (*Heading) isBlock()       {}
func (*Paragraph) isBlock()     {}
func (*CodeBlock) isBlock()     {}
func (*HTMLBlock) isBlock()     {}
func (*BlockQuote) isBlock()    {}
func (*List) isBlock()          {}
func (*Table) isBlock()         {}
func (*ThematicBreak) isBlock() {}

// Text is literal text.
type Text struct{ Content string }

// SoftBreak is a line ending inside a paragraph (rendered as a space).
type SoftBreak struct{}

// HardBreak is a forced line break.
type HardBreak struct{}

// Code is a code span.
type Code struct{ Content string }

// Emphasis is *emphasis* or <em>/<i>.
type Emphasis struct{ Children []Inline }

// Strong is **strong** or <strong>/<b>.
type Strong struct{ Children []Inline }

// Strikethrough is ~~text~~ or <del>/<s>.
type Strikethrough struct{ Children []Inline }

// Highlight is ==text== or <mark>.
type Highlight struct{ Children []Inline }

// Subscript is <sub>.
type Subscript struct{ Children []Inline }

// Superscript is <sup>.
type Superscript struct{ Children []Inline }

// Underline is <u> or <ins>.
type Underline struct{ Children []Inline }

// Kbd is <kbd>.
type Kbd struct{ Children []Inline }

// Link is a hyperlink. Destination is untrusted and must be validated by
// whoever acts on it.
type Link struct {
	Destination string
	Title       string
	Children    []Inline
}

// Image is an image reference. mdview never fetches images; renderers show
// a placeholder.
type Image struct {
	Destination string
	Title       string
	Alt         string
}

// FootnoteRef is a reference to a footnote ([^label]).
type FootnoteRef struct {
	Label string
	Index int
}

func (*Text) isInline()          {}
func (*SoftBreak) isInline()     {}
func (*HardBreak) isInline()     {}
func (*Code) isInline()          {}
func (*Emphasis) isInline()      {}
func (*Strong) isInline()        {}
func (*Strikethrough) isInline() {}
func (*Highlight) isInline()     {}
func (*Subscript) isInline()     {}
func (*Superscript) isInline()   {}
func (*Underline) isInline()     {}
func (*Kbd) isInline()           {}
func (*Link) isInline()          {}
func (*Image) isInline()         {}
func (*FootnoteRef) isInline()   {}

// Children returns the child inlines of container nodes and nil otherwise.
func Children(n Inline) []Inline {
	switch n := n.(type) {
	case *Emphasis:
		return n.Children
	case *Strong:
		return n.Children
	case *Strikethrough:
		return n.Children
	case *Highlight:
		return n.Children
	case *Subscript:
		return n.Children
	case *Superscript:
		return n.Children
	case *Underline:
		return n.Children
	case *Kbd:
		return n.Children
	case *Link:
		return n.Children
	}
	return nil
}

// HeadingItem is an entry of the document outline.
type HeadingItem struct {
	Level int
	Title string
	ID    string
}

// Headings returns every heading of the document in reading order.
func (d *Document) Headings() []HeadingItem {
	if d == nil {
		return nil
	}
	var items []HeadingItem
	var walk func([]Block)
	walk = func(blocks []Block) {
		for _, b := range blocks {
			switch b := b.(type) {
			case *Heading:
				items = append(items, HeadingItem{Level: b.Level, Title: PlainText(b.Inlines), ID: b.ID})
			case *BlockQuote:
				walk(b.Blocks)
			case *List:
				for _, it := range b.Items {
					walk(it.Blocks)
				}
			}
		}
	}
	walk(d.Blocks)
	return items
}
