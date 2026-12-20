// Package ui is the GTK 3 front end of mdview.
//
// All methods run on the GTK main thread: they are called from main before
// the event loop starts or from GTK callbacks, never from other goroutines.
package ui

/*
#cgo pkg-config: gtk+-3.0
#cgo CFLAGS: -O2 -Wall -Wno-unused-parameter
#include <stdlib.h>
#include "bridge.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"mdview/pkg/markdown"
	"mdview/pkg/render"
	"mdview/pkg/sandbox"
	"mdview/pkg/security"
	"mdview/pkg/syntax"
)

const (
	defaultFontPt = 12
	minFontPt     = 8
	maxFontPt     = 32
	welcomeTitle  = "Welcome"
	sideMargin    = 40 // pixels left and right of the text
)

// App holds the state of the viewer window.
type App struct {
	ui      *C.AppUI
	sandbox sandbox.Status

	path    string // "" while the welcome page is shown
	welcome string
	meta    *security.FileMeta
	source  string
	lang    string // language of a source file shown as code; "" for Markdown
	doc     *markdown.Document
	out     *render.Output
	// view width out was laid out for
	renderWidth int

	history    []string
	historyIdx int

	fontPt     int
	theme      Theme
	autoReload bool
	statusMeta string
}

var current *App

func cstr(s string) *C.char { return C.CString(s) }
func free(p *C.char)        { C.free(unsafe.Pointer(p)) }

func gbool(b bool) C.gboolean {
	if b {
		return C.TRUE
	}
	return C.FALSE
}

// NewApp initializes GTK and builds the window.
func NewApp(st sandbox.Status) (*App, error) {
	ui := C.ui_init(sideMargin, gbool(st.UnixSockets))
	if ui == nil {
		return nil, errors.New("cannot initialize GTK: is a display (WAYLAND_DISPLAY or DISPLAY) available?")
	}
	app := &App{ui: ui, sandbox: st, fontPt: defaultFontPt, theme: DarkTheme(), historyIdx: -1}
	current = app
	app.applyTheme()
	app.updateStatus()
	return app, nil
}

// Run enters the GTK main loop.
func (a *App) Run() { C.ui_run() }

// ShowWelcome displays a built-in document.
func (a *App) ShowWelcome(content string) {
	a.welcome = content
	a.display("", nil, content, true, -1)
}

// LoadFile reads, parses and shows a file.
func (a *App) LoadFile(path string, addToHistory bool) error {
	content, meta, err := security.SafeReadFile(path, security.DefaultMaxFileSize)
	if err != nil {
		a.showError("Cannot open "+filepath.Base(path), a.explain(err))
		return err
	}
	a.display(meta.Path, meta, string(content), addToHistory, -1)
	return nil
}

// explain adds a hint to errors caused by the sandbox.
func (a *App) explain(err error) string {
	msg := err.Error()
	if a.sandbox.Landlock && security.IsPermissionError(err) {
		msg += "\n\nThe sandbox only allows reading the documents in your home folder (not its hidden files " +
			"and folders), removable media, /tmp, system folders and the folders of files named on the " +
			"command line. Start mdview with the file as an argument, or use --no-sandbox."
	}
	return msg
}

func (a *App) display(path string, meta *security.FileMeta, source string, addToHistory bool, keepOffset int) {
	a.path, a.meta, a.source = path, meta, source
	a.doc, a.lang = parseDocument(path, source)
	if addToHistory {
		if a.historyIdx < len(a.history)-1 {
			a.history = a.history[:a.historyIdx+1]
		}
		a.history = append(a.history, path)
		a.historyIdx = len(a.history) - 1
	}
	C.ui_set_nav_buttons(a.ui, gbool(a.historyIdx > 0), gbool(a.historyIdx < len(a.history)-1))

	title, subtitle := welcomeTitle, "mdview"
	if meta != nil {
		title, subtitle = meta.BaseName, filepath.Dir(meta.Path)
	}
	ct, cs := cstr(title), cstr(subtitle)
	C.ui_set_title(a.ui, ct, cs)
	free(ct)
	free(cs)

	a.renderDocument(keepOffset)
	a.updateStatus()
	a.watch()
}

// parseDocument parses a file: a source file in a language the
// highlighter knows becomes one code block, anything else is Markdown.
func parseDocument(path, source string) (*markdown.Document, string) {
	if path != "" {
		if lang := syntax.FileLanguage(path, source); lang != "" {
			return markdown.ParseCode(source, lang), lang
		}
	}
	return markdown.Parse(source), ""
}

// renderDocument lays out the current document and puts it on screen.
func (a *App) renderDocument(keepOffset int) {
	charWidth := int(C.ui_monospace_width(a.ui))
	if charWidth <= 0 {
		charWidth = a.fontPt * 8 / 10
	}
	width := int(C.ui_view_width(a.ui))
	out := render.Render(a.doc, render.Options{CharWidth: charWidth, QuoteIndent: 2 * charWidth, BaseMargin: sideMargin,
		Width: width, LineHeight: int(C.ui_line_height(a.ui))})
	a.out, a.renderWidth = out, width

	text := cstr(out.Text)
	C.ui_buffer_set(a.ui, text)
	free(text)
	for _, bx := range out.Boxes {
		t := newTagArgs(bx.Out.Spans)
		btext := cstr(bx.Out.Text)
		C.ui_buffer_add_box(a.ui, C.int(bx.Offset), gbool(bx.Code), C.int(bx.Gutter), btext, t.names(), t.count(), t.spans(), t.spanCount())
		free(btext)
		t.free()
	}
	t := newTagArgs(out.Spans)
	C.ui_buffer_apply_tags(a.ui, t.names(), t.count(), t.spans(), t.spanCount())
	t.free()
	// What the view draws around the text.
	for _, c := range out.Codes {
		label := cstr(c.Label)
		C.ui_buffer_add_code(a.ui, C.int(c.Header), C.int(c.Start), C.int(c.End), C.int(c.Box), C.int(c.Gutter), label)
		free(label)
	}
	for _, q := range out.Quotes {
		C.ui_buffer_add_quote(a.ui, C.int(q.Start), C.int(q.End), C.int(q.X), C.int(q.Alert))
	}
	C.ui_layout_boxes(a.ui)

	C.ui_toc_clear(a.ui)
	for _, h := range a.doc.Headings() {
		title := cstr(h.Title)
		offset, ok := out.Anchors[h.ID]
		if !ok {
			offset = -1
		}
		C.ui_toc_add(a.ui, C.int(h.Level), title, C.int(offset))
		free(title)
	}

	C.ui_scroll_to_offset(a.ui, C.int(max(0, min(keepOffset, out.Length))))
}

// tagArgs holds spans in the form the C side takes: tag names and
// (start, end, name index) triples.
type tagArgs struct {
	nameList []*C.char
	triples  []C.int
}

func newTagArgs(spans []render.Span) *tagArgs {
	t := &tagArgs{triples: make([]C.int, 0, 3*len(spans))}
	index := make(map[string]int)
	for _, s := range spans {
		i, ok := index[s.Tag]
		if !ok {
			i = len(t.nameList)
			index[s.Tag] = i
			t.nameList = append(t.nameList, cstr(s.Tag))
		}
		t.triples = append(t.triples, C.int(s.Start), C.int(s.End), C.int(i))
	}
	return t
}

func (t *tagArgs) names() **C.char {
	if len(t.nameList) == 0 {
		return nil
	}
	return (**C.char)(unsafe.Pointer(&t.nameList[0]))
}

func (t *tagArgs) spans() *C.int {
	if len(t.triples) == 0 {
		return nil
	}
	return (*C.int)(unsafe.Pointer(&t.triples[0]))
}

func (t *tagArgs) count() C.int     { return C.int(len(t.nameList)) }
func (t *tagArgs) spanCount() C.int { return C.int(len(t.triples) / 3) }

func (t *tagArgs) free() {
	for _, n := range t.nameList {
		free(n)
	}
}

// output returns the layout shown by the main view (box < 0) or by a box.
func (a *App) output(box int) *render.Output {
	switch {
	case a.out == nil:
		return nil
	case box < 0:
		return a.out
	case box < len(a.out.Boxes):
		return a.out.Boxes[box].Out
	}
	return nil
}

func (a *App) reload(keepPosition bool) {
	if a.path == "" {
		if a.welcome != "" {
			a.display("", nil, a.welcome, false, -1)
		}
		return
	}
	offset := -1
	if keepPosition {
		offset = int(C.ui_top_offset(a.ui))
	}
	content, meta, err := security.SafeReadFile(a.path, security.DefaultMaxFileSize)
	if err != nil {
		if a.autoReload && errors.Is(err, os.ErrNotExist) {
			a.flash("File removed; showing the last version")
			return
		}
		a.showError("Cannot reload "+filepath.Base(a.path), a.explain(err))
		return
	}
	a.display(meta.Path, meta, string(content), false, offset)
}

func (a *App) watch() {
	if a.autoReload && a.path != "" {
		p := cstr(a.path)
		C.ui_watch_file(a.ui, p)
		free(p)
	} else {
		C.ui_watch_file(a.ui, nil)
	}
}

func (a *App) navigate(delta int) {
	idx := a.historyIdx + delta
	if idx < 0 || idx >= len(a.history) {
		return
	}
	target := a.history[idx]
	if target == "" {
		a.historyIdx = idx
		a.display("", nil, a.welcome, false, -1)
		return
	}
	content, meta, err := security.SafeReadFile(target, security.DefaultMaxFileSize)
	if err != nil {
		a.showError("Cannot open "+filepath.Base(target), a.explain(err))
		return
	}
	a.historyIdx = idx
	a.display(meta.Path, meta, string(content), false, -1)
}

func (a *App) applyTheme() {
	t := a.theme
	allocs := []*C.char{}
	str := func(s string) *C.char {
		c := cstr(s)
		allocs = append(allocs, c)
		return c
	}
	// What the views draw themselves: code blocks and the bars of quotes.
	style := C.UiStyle{
		code_bg:         str(t.CodeBg),
		code_header_bg:  str(t.CodeHeaderBg),
		code_border:     str(t.CodeBorder),
		code_label:      str(t.Muted),
		line_number:     str(t.LineNumber),
		button_hover_bg: str(t.ButtonHoverBg),
		button_hover_fg: str(t.Fg),
		success:         str(t.Alerts[markdown.AlertTip]),
		code_pad:        C.int(CodePad(a.fontPt)),
	}
	style.quote_bars[markdown.AlertNone] = str(t.QuoteBar)
	for kind := markdown.AlertNote; kind <= markdown.AlertCaution; kind++ {
		style.quote_bars[kind] = str(t.Alerts[kind])
	}
	C.ui_set_theme(a.ui, str(t.CSS(a.fontPt)), gbool(t.Dark), str(t.SearchBg), str(t.SearchFg),
		str(t.SearchActiveBg), str(t.SearchActiveFg), &style)
	for _, p := range allocs {
		free(p)
	}
	for _, ns := range t.TagStyles(a.fontPt) {
		defineTag(a.ui, ns.Name, ns.Style)
	}
}

func defineTag(ui *C.AppUI, name string, st TagStyle) {
	var allocs []*C.char
	opt := func(s string) *C.char {
		if s == "" {
			return nil
		}
		c := cstr(s)
		allocs = append(allocs, c)
		return c
	}
	cs := C.UiTagStyle{
		foreground:           opt(st.Foreground),
		background:           opt(st.Background),
		paragraph_background: opt(st.ParagraphBackground),
		family:               opt(st.Family),
		bold:                 C.int(b2i(st.Bold)),
		italic:               C.int(b2i(st.Italic)),
		underline:            C.int(b2i(st.Underline)),
		strike:               C.int(b2i(st.Strike)),
		no_wrap:              C.int(b2i(st.NoWrap)),
		scale:                C.double(st.Scale),
		pixels_above:         C.int(st.PixelsAbove),
		pixels_below:         C.int(st.PixelsBelow),
		rise:                 C.int(st.Rise),
		tight:                C.int(b2i(st.Tight)),
	}
	cname := cstr(name)
	C.ui_define_tag(ui, cname, &cs)
	free(cname)
	for _, p := range allocs {
		free(p)
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (a *App) zoom(delta int) {
	switch {
	case delta == 0:
		a.fontPt = defaultFontPt
	case delta > 0:
		a.fontPt = min(a.fontPt+1, maxFontPt)
	default:
		a.fontPt = max(a.fontPt-1, minFontPt)
	}
	offset := int(C.ui_top_offset(a.ui))
	a.applyTheme()
	if a.doc != nil {
		a.renderDocument(offset) // margins depend on the font size
	}
}

func (a *App) toggleTheme() {
	if a.theme.Dark {
		a.theme = LightTheme()
	} else {
		a.theme = DarkTheme()
	}
	a.applyTheme()
}

func (a *App) updateStatus() {
	file := "Built-in welcome page"
	meta := ""
	if a.meta != nil {
		file = a.meta.Path
		if a.lang != "" {
			meta = fmt.Sprintf("%s  •  %d lines", formatFileSize(a.meta.SizeBytes), a.meta.LineCount)
		} else {
			minutes := a.meta.WordCount/200 + 1
			meta = fmt.Sprintf("%s  •  %d words  •  ~%d min read", formatFileSize(a.meta.SizeBytes), a.meta.WordCount, minutes)
		}
	}
	a.statusMeta = meta
	sec := a.sandbox.Summary()
	if a.autoReload {
		sec = "⟳ Auto-reload  •  " + sec
	}
	cf, cm, cs := cstr(file), cstr(meta), cstr(sec)
	C.ui_set_status(a.ui, cf, cm, cs)
	free(cf)
	free(cm)
	free(cs)
}

// flash shows a transient message in the middle of the status bar.
func (a *App) flash(msg string) {
	c := cstr(msg)
	C.ui_set_status(a.ui, nil, c, nil)
	free(c)
}

func (a *App) showError(title, msg string) { a.message(true, title, msg) }

func (a *App) message(isError bool, title, msg string) {
	ct, cm := cstr(title), cstr(msg)
	C.ui_show_message(a.ui, gbool(isError), ct, cm)
	free(ct)
	free(cm)
}

func (a *App) scrollToAnchor(id string) bool {
	if a.out == nil {
		return false
	}
	for _, candidate := range []string{id, strings.TrimPrefix(id, "user-content-"), strings.ToLower(id), markdown.Slugify(id)} {
		if off, ok := a.out.Anchors[candidate]; ok {
			C.ui_scroll_to_offset(a.ui, C.int(off))
			return true
		}
	}
	return false
}

func (a *App) handleLink(raw string) {
	link, err := security.ValidateAndClassifyLink(raw, a.path)
	if err != nil {
		a.showError("Link blocked", err.Error())
		return
	}
	switch link.Type {
	case security.URLTypeAnchor:
		if !a.scrollToAnchor(link.Sanitized) {
			a.flash("Section “#" + link.Sanitized + "” not found")
		}
	case security.URLTypeRelativeDoc:
		if a.LoadFile(link.ResolvedDoc, true) == nil && link.Fragment != "" {
			a.scrollToAnchor(link.Fragment)
		}
	case security.URLTypeExternalWeb, security.URLTypeMailto:
		cu, ch := cstr(link.Sanitized), cstr(link.Host)
		ok := C.ui_confirm_link(a.ui, cu, ch) != 0
		free(cu)
		free(ch)
		if ok {
			if err := sandbox.OpenURL(link.Sanitized); err != nil {
				a.showError("Cannot open the link", err.Error())
			}
		}
	}
}

func (a *App) copyMarkdown() {
	if a.source == "" {
		return
	}
	c := cstr(a.source)
	C.ui_copy_text(a.ui, c)
	free(c)
	if a.lang != "" {
		a.flash("✓ Source copied to the clipboard")
	} else {
		a.flash("✓ Markdown source copied to the clipboard")
	}
}

func (a *App) showSecurityInfo() {
	var b strings.Builder
	b.WriteString(strings.Join(a.sandbox.Details(), "\n"))
	b.WriteString("\n\nAlways on:\n" +
		"• No web engine: documents are drawn as native text, scripts never run\n" +
		"• No network requests: images are shown as placeholders\n" +
		"• Links are checked (http, https, mailto, local documents) and web links need confirmation\n" +
		"• Files are read with a 10 MB limit; devices, pipes and binary files are refused\n" +
		"• The Markdown parser runs in linear time with bounded nesting")
	if !a.sandbox.Requested {
		b.WriteString("\n\nThe sandbox was disabled with --no-sandbox.")
	}
	a.message(false, "Security and sandbox", b.String())
}

// snapshot lets pending events run for ms milliseconds and saves the window
// as a PNG. It reports false if the window could not be drawn or saved
// (test support).
func (a *App) snapshot(ms int, path string) bool {
	C.ui_process_events(C.int(ms))
	p := cstr(path)
	defer free(p)
	return C.ui_snapshot(a.ui, p) != 0
}

func (a *App) snapshotEvents(ms int) { C.ui_process_events(C.int(ms)) }

// geometry describes the main view and its boxes (test support).
type geometry struct {
	viewWidth                   int
	hscroll, hoverflow, vscroll float64
	boxWidths                   []int
	boxHeights, lineHeights     []int // allocated height of each box, height of its line
}

func (a *App) boxGeometry() geometry {
	var value, overflow, vvalue C.double
	C.ui_test_hscroll(a.ui, &value, &overflow, &vvalue)
	g := geometry{viewWidth: int(C.ui_test_view_width(a.ui)), hscroll: float64(value), hoverflow: float64(overflow), vscroll: float64(vvalue)}
	for i := 0; i < int(C.ui_test_box_count(a.ui)); i++ {
		var allocated, line C.int
		C.ui_test_box_height(a.ui, C.int(i), &allocated, &line)
		g.boxWidths = append(g.boxWidths, int(C.ui_test_box_width(a.ui, C.int(i))))
		g.boxHeights = append(g.boxHeights, int(allocated))
		g.lineHeights = append(g.lineHeights, int(line))
	}
	return g
}

// scrollBox sends a smooth scroll event to a box and returns how far the
// page and the box moved (test support).
func (a *App) scrollBox(box int, dx, dy float64) (page, inner float64) {
	var p, i C.double
	C.ui_test_scroll_box(a.ui, C.int(box), C.double(dx), C.double(dy), &p, &i)
	return float64(p), float64(i)
}

// boxLineAt returns the line of a box drawn at height y of the box, or -1
// where the box is not laid out (test support).
func (a *App) boxLineAt(box, y int) int {
	return int(C.ui_test_box_line_at(a.ui, C.int(box), C.int(y)))
}

// scrollToBox scrolls the page so that height y of a box is at height at
// of the visible part of the main view (test support).
func (a *App) scrollToBox(box, y, at int) {
	C.ui_test_scroll_to_box(a.ui, C.int(box), C.int(y), C.int(at))
}

// selectText selects characters of the main view (box < 0) or of a box the
// way dragging over them does and, with copyIt, copies them as Ctrl+C does
// (test support).
func (a *App) selectText(box, start, end int, copyIt bool) {
	C.ui_test_select(a.ui, C.int(box), C.int(start), C.int(end), gbool(copyIt))
}

// clipboard returns the text a paste would get: from the clipboard or, with
// primary, from the selection (test support).
func (a *App) clipboard(primary bool) string {
	p := C.ui_test_clipboard(a.ui, gbool(primary))
	if p == nil {
		return ""
	}
	defer C.g_free(C.gpointer(unsafe.Pointer(p)))
	return C.GoString(p)
}

// codeFrame describes where the main view draws a code block, in the
// coordinates of its text (test support).
type codeFrame struct {
	x, y, width, height int
	buttonX, buttonY    int // the middle of the copy button
}

func (a *App) codeFrame(code int) codeFrame {
	var x, y, w, h, bx, by C.int
	C.ui_test_code_frame(a.ui, C.int(code), &x, &y, &w, &h, &bx, &by)
	return codeFrame{int(x), int(y), int(w), int(h), int(bx), int(by)}
}

// resize asks for another size of the window (test support).
func (a *App) resize(width, height int) {
	C.ui_test_resize(a.ui, C.int(width), C.int(height))
}

// pointer moves the pointer to a point of the text of the main view and,
// with click, clicks there (test support).
func (a *App) pointer(x, y int, click bool) {
	C.ui_test_pointer(a.ui, C.int(x), C.int(y), gbool(click))
}

func idle() bool { return C.gtk_events_pending() == 0 }

func formatFileSize(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	return fmt.Sprintf("%.2f MB", float64(n)/(1024*1024))
}

//export go_on_reload
func go_on_reload() { current.reload(true) }

//export go_on_back
func go_on_back() { current.navigate(-1) }

//export go_on_forward
func go_on_forward() { current.navigate(1) }

//export go_on_toggle_auto_reload
func go_on_toggle_auto_reload() {
	a := current
	a.autoReload = !a.autoReload
	C.ui_set_auto_reload(a.ui, gbool(a.autoReload))
	a.watch()
	a.updateStatus()
	if a.autoReload && a.path != "" {
		a.reload(true)
	}
}

//export go_on_zoom
func go_on_zoom(delta C.int) { current.zoom(int(delta)) }

//export go_on_toggle_theme
func go_on_toggle_theme() { current.toggleTheme() }

//export go_on_security_info
func go_on_security_info() { current.showSecurityInfo() }

//export go_on_link_clicked
func go_on_link_clicked(box, offset C.int) {
	out := current.output(int(box))
	if out == nil {
		return
	}
	if url, ok := out.LinkAt(int(offset)); ok {
		current.handleLink(url)
	}
}

//export go_on_hover
func go_on_hover(box, offset, code C.int) {
	a := current
	msg := a.statusMeta
	if a.out != nil && code >= 0 && int(code) < len(a.out.Codes) {
		msg = "Copy this code block to the clipboard"
	} else if out := a.output(int(box)); out != nil {
		if url, ok := out.LinkAt(int(offset)); ok {
			msg = "→ " + url // always show where a link really goes
		}
	}
	a.flash(msg)
}

//export go_on_copy_code
func go_on_copy_code(code C.int) {
	a := current
	if a.out == nil || code < 0 || int(code) >= len(a.out.Codes) {
		return
	}
	c := cstr(a.out.Codes[code].Source)
	C.ui_copy_text(a.ui, c)
	free(c)
	a.flash("\u2713 Code copied to the clipboard")
}

//export go_on_file_selected
func go_on_file_selected(path *C.char) { _ = current.LoadFile(C.GoString(path), true) }

//export go_on_copy_markdown
func go_on_copy_markdown() { current.copyMarkdown() }

//export go_on_file_changed
func go_on_file_changed() {
	if current.autoReload {
		current.reload(true)
	}
}

//export go_on_view_width
func go_on_view_width(width C.int) {
	a := current
	if a.doc != nil && a.out != nil && a.out.NeedsRelayout(a.renderWidth, int(width)) {
		a.renderDocument(int(C.ui_top_offset(a.ui)))
		return
	}
	C.ui_layout_boxes(a.ui)
}

//export go_on_quit
func go_on_quit() {
	C.ui_watch_file(current.ui, nil)
	C.ui_quit()
}
