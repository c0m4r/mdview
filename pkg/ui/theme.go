package ui

import (
	"fmt"

	"mdview/pkg/markdown"
	"mdview/pkg/render"
	"mdview/pkg/syntax"
)

// Theme is a color palette for the viewer.
type Theme struct {
	Dark                  bool
	Bg, Fg, Muted, Border string
	Headings              [6]string
	Link                  string
	CodeBg, CodeHeaderBg  string
	CodeFg, CodeBorder    string
	LineNumber            string
	ButtonHoverBg         string
	QuoteBar              string
	MarkBg, MarkFg        string
	SearchBg, SearchFg    string
	SearchActiveBg        string
	SearchActiveFg        string
	TableHeadBg           string
	TableBorder           string
	Alerts                map[markdown.AlertKind]string
	Syntax                syntax.ThemeStyles
}

// DarkTheme is the default, GitHub-dark inspired palette.
func DarkTheme() Theme {
	return Theme{
		Dark: true, Bg: "#0d1117", Fg: "#c9d1d9", Muted: "#8b949e", Border: "#30363d",
		Headings: [6]string{"#f0f6fc", "#e6edf3", "#d5dce4", "#c9d1d9", "#b1bac4", "#8b949e"},
		Link:     "#58a6ff", CodeBg: "#161b22", CodeHeaderBg: "#1c2128", CodeFg: "#e6edf3",
		CodeBorder: "#30363d", LineNumber: "#6e7681", ButtonHoverBg: "#30363d",
		QuoteBar: "#3d444d", MarkBg: "#6e5600", MarkFg: "#ffffff",
		SearchBg: "#9e6a03", SearchFg: "#ffffff", SearchActiveBg: "#f0883e", SearchActiveFg: "#0d1117",
		TableHeadBg: "#161b22", TableBorder: "#545d68",
		Alerts: map[markdown.AlertKind]string{
			markdown.AlertNote: "#58a6ff", markdown.AlertTip: "#3fb950", markdown.AlertImportant: "#a371f7",
			markdown.AlertWarning: "#d29922", markdown.AlertCaution: "#f85149",
		},
		Syntax: syntax.DarkTheme(),
	}
}

// LightTheme is the GitHub-light inspired palette.
func LightTheme() Theme {
	return Theme{
		Dark: false, Bg: "#ffffff", Fg: "#1f2328", Muted: "#59636e", Border: "#d1d9e0",
		Headings: [6]string{"#0f172a", "#1e293b", "#273449", "#334155", "#475569", "#59636e"},
		Link:     "#0969da", CodeBg: "#f6f8fa", CodeHeaderBg: "#eaeef2", CodeFg: "#1f2328",
		CodeBorder: "#d1d9e0", LineNumber: "#818b98", ButtonHoverBg: "#d8dee4",
		QuoteBar: "#d1d9e0", MarkBg: "#fff8c5", MarkFg: "#1f2328",
		SearchBg: "#ffd33d", SearchFg: "#1f2328", SearchActiveBg: "#fb8f44", SearchActiveFg: "#ffffff",
		TableHeadBg: "#f6f8fa", TableBorder: "#afb8c1",
		Alerts: map[markdown.AlertKind]string{
			markdown.AlertNote: "#0969da", markdown.AlertTip: "#1a7f37", markdown.AlertImportant: "#8250df",
			markdown.AlertWarning: "#9a6700", markdown.AlertCaution: "#cf222e",
		},
		Syntax: syntax.LightTheme(),
	}
}

// TagStyle describes a GtkTextTag. Zero values leave a property unset.
type TagStyle struct {
	Foreground, Background string
	ParagraphBackground    string
	Family                 string
	Bold, Italic           bool
	Underline, Strike      bool
	Scale                  float64
	PixelsAbove            int
	PixelsBelow            int
	Rise                   int // in Pango units
	NoWrap                 bool
	Tight                  bool // no spacing between lines
}

// NamedStyle pairs a tag name with its style. Order matters: tags defined
// later take precedence when two set the same property.
type NamedStyle struct {
	Name  string
	Style TagStyle
}

const pangoScale = 1024

// CodePad is the room above the first and below the last line of a code
// block, in pixels, at a font size.
func CodePad(fontPt int) int { return max(fontPt*2/3, 4) }

// TagStyles returns the styles of every renderer tag at a font size, lowest
// priority first.
func (t Theme) TagStyles(fontPt int) []NamedStyle {
	scales := [6]float64{2.0, 1.55, 1.3, 1.15, 1.05, 1.0}
	above := [6]int{14, 12, 10, 8, 6, 6}
	var s []NamedStyle
	add := func(name string, st TagStyle) { s = append(s, NamedStyle{name, st}) }

	for i := 0; i < 6; i++ {
		add(render.HeadingTag(i+1), TagStyle{Foreground: t.Headings[i], Bold: true, Scale: scales[i], PixelsAbove: above[i], PixelsBelow: 4})
	}
	add(render.TagEmpty, TagStyle{Foreground: t.Muted, Italic: true})
	add(render.TagQuote, TagStyle{Foreground: t.Muted})
	add(render.TagHTMLBlock, TagStyle{Foreground: t.Muted})
	add(render.TagRule, TagStyle{Foreground: t.Border, NoWrap: true, PixelsAbove: 4, PixelsBelow: 4})
	add(render.TagTableBorder, TagStyle{Family: "monospace", Foreground: t.TableBorder, NoWrap: true, Tight: true})
	add(render.TagTableCell, TagStyle{Family: "monospace", NoWrap: true, Tight: true})
	add(render.TagTableHeader, TagStyle{Family: "monospace", Bold: true, Foreground: t.Headings[1], Background: t.TableHeadBg, NoWrap: true, Tight: true})
	// The views draw the frame and the header of a code block themselves
	// (App.applyTheme hands them the colors). The header goes into an empty
	// line, which these margins make high enough for it.
	headerPad := max(fontPt*5/12, 3)
	add(render.TagCodeHeader, TagStyle{PixelsAbove: headerPad, PixelsBelow: headerPad})
	add(render.TagCodeBlock, TagStyle{Family: "monospace", Foreground: t.CodeFg, NoWrap: true, Tight: true})
	add(render.TagCodeWrap, TagStyle{Family: "monospace", Foreground: t.CodeFg, Tight: true})
	add(render.TagCodeTop, TagStyle{PixelsAbove: CodePad(fontPt)})
	add(render.TagCodeBottom, TagStyle{PixelsBelow: CodePad(fontPt)})
	for tok := syntax.TokenText; tok <= syntax.TokenAttribute; tok++ {
		st := t.Syntax[tok]
		add(render.SyntaxTag(tok), TagStyle{Family: "monospace", Foreground: st.Foreground, Bold: st.Bold, Italic: st.Italic})
	}
	for kind := markdown.AlertNote; kind <= markdown.AlertCaution; kind++ {
		add(render.AlertTag(kind), TagStyle{Foreground: t.Alerts[kind], Bold: true})
	}
	add(render.TagListMarker, TagStyle{Family: "monospace", Foreground: t.Muted, Bold: true})
	add(render.TagTaskMarker, TagStyle{Foreground: t.Link, Scale: 1.15})
	add(render.TagTaskDone, TagStyle{Foreground: t.Muted, Strike: true})
	add(render.TagBold, TagStyle{Bold: true})
	add(render.TagItalic, TagStyle{Italic: true})
	add(render.TagStrike, TagStyle{Strike: true})
	add(render.TagUnderline, TagStyle{Underline: true})
	add(render.TagSub, TagStyle{Scale: 0.75, Rise: -3 * pangoScale})
	add(render.TagSup, TagStyle{Scale: 0.75, Rise: 5 * pangoScale})
	add(render.TagCode, TagStyle{Family: "monospace", Background: t.CodeBg, Foreground: t.CodeFg})
	add(render.TagKbd, TagStyle{Family: "monospace", Background: t.CodeHeaderBg, Foreground: t.CodeFg, Bold: true, Scale: 0.9})
	add(render.TagMark, TagStyle{Background: t.MarkBg, Foreground: t.MarkFg})
	add(render.TagImage, TagStyle{Foreground: t.Muted, Italic: true})
	add(render.TagFootnoteLabel, TagStyle{Family: "monospace", Foreground: t.Muted})
	add(render.TagFootnoteRef, TagStyle{Scale: 0.8, Rise: 4 * pangoScale, Bold: true})
	add(render.TagLink, TagStyle{Foreground: t.Link, Underline: true})
	return s
}

// CSS returns the stylesheet for the window at a given font size.
func (t Theme) CSS(fontPt int) string {
	// "textview border" is the window with the line numbers of a code box;
	// themes draw a line along it with a background image.
	return fmt.Sprintf(`textview, textview text, textview border { background-color: %[1]s; background-image: none; color: %[2]s; border: none; box-shadow: none; }
textview { font-size: %[3]dpt; }
textview text selection { background-color: %[4]s; color: %[1]s; }
textview.mdview-code, textview.mdview-code text, textview.mdview-code border { background-color: %[6]s; }
.mdview-status { border-top: 1px solid %[5]s; padding: 2px 6px; }
.mdview-status label { font-size: 9pt; }
`, t.Bg, t.Fg, fontPt, t.Link, t.Border, t.CodeBg)
}
