package markdown

import (
	"fmt"
	"strings"
)

// dump renders a document as a compact S-expression for assertions.
func dump(d *Document) string {
	var b strings.Builder
	dumpBlocks(&b, d.Blocks)
	for _, fn := range d.Footnotes {
		fmt.Fprintf(&b, "(fn%d ", fn.Index)
		dumpBlocks(&b, fn.Blocks)
		b.WriteString(")")
	}
	return b.String()
}

func dumpBlocks(b *strings.Builder, blocks []Block) {
	for _, bl := range blocks {
		switch n := bl.(type) {
		case *Heading:
			fmt.Fprintf(b, "(h%d#%s ", n.Level, n.ID)
			dumpInlines(b, n.Inlines)
			b.WriteString(")")
		case *Paragraph:
			b.WriteString("(p ")
			dumpInlines(b, n.Inlines)
			b.WriteString(")")
		case *CodeBlock:
			fmt.Fprintf(b, "(code:%s %q)", n.Language, n.Content)
		case *HTMLBlock:
			fmt.Fprintf(b, "(html %q)", n.Text)
		case *BlockQuote:
			b.WriteString("(quote")
			if n.Alert != AlertNone {
				b.WriteString(":" + n.Alert.String())
			}
			b.WriteString(" ")
			dumpBlocks(b, n.Blocks)
			b.WriteString(")")
		case *List:
			if n.Ordered {
				fmt.Fprintf(b, "(ol%d", n.Start)
			} else {
				b.WriteString("(ul")
			}
			if !n.Tight {
				b.WriteString(":loose")
			}
			for _, it := range n.Items {
				b.WriteString(" (li")
				if it.Task {
					if it.Checked {
						b.WriteString("[x]")
					} else {
						b.WriteString("[ ]")
					}
				}
				b.WriteString(" ")
				dumpBlocks(b, it.Blocks)
				b.WriteString(")")
			}
			b.WriteString(")")
		case *Table:
			b.WriteString("(table")
			for _, c := range n.Header {
				b.WriteString(" (th ")
				dumpInlines(b, c.Inlines)
				b.WriteString(")")
			}
			for _, row := range n.Rows {
				b.WriteString(" (tr")
				for _, c := range row {
					b.WriteString(" (td ")
					dumpInlines(b, c.Inlines)
					b.WriteString(")")
				}
				b.WriteString(")")
			}
			b.WriteString(")")
		case *ThematicBreak:
			b.WriteString("(hr)")
		}
	}
}

func dumpInlines(b *strings.Builder, inlines []Inline) {
	for i, in := range inlines {
		if i > 0 {
			b.WriteString(" ")
		}
		switch n := in.(type) {
		case *Text:
			fmt.Fprintf(b, "%q", n.Content)
		case *SoftBreak:
			b.WriteString("SB")
		case *HardBreak:
			b.WriteString("BR")
		case *Code:
			fmt.Fprintf(b, "(code %q)", n.Content)
		case *Link:
			fmt.Fprintf(b, "(a %q", n.Destination)
			if n.Title != "" {
				fmt.Fprintf(b, " t=%q", n.Title)
			}
			b.WriteString(" ")
			dumpInlines(b, n.Children)
			b.WriteString(")")
		case *Image:
			fmt.Fprintf(b, "(img %q %q)", n.Destination, n.Alt)
		case *FootnoteRef:
			fmt.Fprintf(b, "(fnref%d)", n.Index)
		default:
			name := strings.ToLower(strings.TrimPrefix(fmt.Sprintf("%T", in), "*markdown."))
			b.WriteString("(" + name + " ")
			dumpInlines(b, Children(in))
			b.WriteString(")")
		}
	}
}
