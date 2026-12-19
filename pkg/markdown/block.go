package markdown

import (
	"strings"
)

// The block parser follows the CommonMark reference algorithm
// (commonmark.js): every line is matched against the open container blocks,
// then against block starts, and the remainder is added to the innermost leaf.

const (
	codeIndent     = 4
	maxBlockDepth  = 32  // deeper containers are treated as plain text
	maxInlineDepth = 48  // deeper inline nesting is left as literal text
	maxLabelLength = 999 // link label limit from the CommonMark spec
)

type blockKind uint8

const (
	bDocument blockKind = iota
	bBlockQuote
	bList
	bItem
	bFootnoteDef
	bParagraph
	bHeading
	bThematicBreak
	bCodeBlock
	bHTMLBlock
	bTable
)

type listData struct {
	ordered      bool
	bulletChar   byte
	start        int
	delimiter    byte
	padding      int
	markerOffset int
	tight        bool
}

type block struct {
	kind                    blockKind
	parent                  *block
	first, last, prev, next *block
	open                    bool
	depth                   int
	startLine, endLine      int

	content strings.Builder // accumulated text of leaf blocks

	level       int // heading
	fenced      bool
	fenceChar   byte
	fenceLength int
	fenceOffset int
	info        string
	literal     string
	htmlKind    int
	list        listData
	align       []Align
	header      []string
	rows        [][]string
	label       string // footnote definition
}

func (b *block) appendChild(c *block) {
	c.parent = b
	c.prev = b.last
	c.next = nil
	if b.last != nil {
		b.last.next = c
	} else {
		b.first = c
	}
	b.last = c
}

func (b *block) unlink() {
	if b.prev != nil {
		b.prev.next = b.next
	} else if b.parent != nil {
		b.parent.first = b.next
	}
	if b.next != nil {
		b.next.prev = b.prev
	} else if b.parent != nil {
		b.parent.last = b.prev
	}
	b.parent, b.prev, b.next = nil, nil, nil
}

func (b *block) insertAfter(c *block) {
	c.parent = b.parent
	c.prev = b
	c.next = b.next
	if b.next != nil {
		b.next.prev = c
	} else if b.parent != nil {
		b.parent.last = c
	}
	b.next = c
}

type linkRef struct {
	dest, title string
}

type parser struct {
	doc, tip, oldtip     *block
	lastMatchedContainer *block

	line                             string
	lineNumber                       int
	offset, column                   int
	nextNonspace, nextNonspaceColumn int
	indent                           int
	indented, blank                  bool
	partiallyConsumedTab, allClosed  bool
	lastLineLength                   int

	refmap    map[string]linkRef
	footnotes map[string]*block
}

func acceptsLines(k blockKind) bool {
	return k == bParagraph || k == bCodeBlock || k == bHTMLBlock || k == bTable
}

func canContain(parent, child blockKind) bool {
	switch parent {
	case bDocument, bBlockQuote, bItem, bFootnoteDef:
		return child != bItem
	case bList:
		return child == bItem
	}
	return false
}

// parseBlocks runs the block phase over the whole input.
func parseBlocks(input string) *parser {
	p := &parser{
		refmap:    make(map[string]linkRef),
		footnotes: make(map[string]*block),
	}
	p.doc = &block{kind: bDocument, open: true, startLine: 1}
	p.tip = p.doc
	p.oldtip = p.doc
	p.allClosed = true
	p.lastMatchedContainer = p.doc

	lines := strings.Split(input, "\n")
	if strings.HasSuffix(input, "\n") {
		lines = lines[:len(lines)-1]
	}
	for _, ln := range lines {
		p.incorporateLine(ln)
	}
	for p.tip != nil {
		p.finalize(p.tip, len(lines))
	}
	return p
}

func (p *parser) findNextNonspace() {
	i, cols := p.offset, p.column
scan:
	for i < len(p.line) {
		switch p.line[i] {
		case ' ':
			cols++
		case '\t':
			cols += 4 - cols%4
		default:
			break scan
		}
		i++
	}
	p.blank = i >= len(p.line)
	p.nextNonspace = i
	p.nextNonspaceColumn = cols
	p.indent = cols - p.column
	p.indented = p.indent >= codeIndent
}

func (p *parser) advanceNextNonspace() {
	p.offset = p.nextNonspace
	p.column = p.nextNonspaceColumn
	p.partiallyConsumedTab = false
}

func (p *parser) advanceOffset(count int, columns bool) {
	for count > 0 && p.offset < len(p.line) {
		if p.line[p.offset] == '\t' {
			charsToTab := 4 - p.column%4
			if columns {
				p.partiallyConsumedTab = charsToTab > count
				adv := min(charsToTab, count)
				p.column += adv
				if !p.partiallyConsumedTab {
					p.offset++
				}
				count -= adv
			} else {
				p.partiallyConsumedTab = false
				p.column += charsToTab
				p.offset++
				count--
			}
		} else {
			p.partiallyConsumedTab = false
			p.offset++
			p.column++
			count--
		}
	}
}

func (p *parser) addLine() {
	if p.tip.kind == bTable {
		rest := p.line[min(p.offset, len(p.line)):]
		if !isBlankString(rest) {
			p.tip.rows = append(p.tip.rows, splitTableRow(rest))
		}
		return
	}
	if p.partiallyConsumedTab {
		p.offset++ // skip over the tab
		p.tip.content.WriteString(strings.Repeat(" ", 4-p.column%4))
	}
	if p.offset < len(p.line) {
		p.tip.content.WriteString(p.line[p.offset:])
	}
	p.tip.content.WriteByte('\n')
}

func (p *parser) addChild(kind blockKind, offset int) *block {
	for !canContain(p.tip.kind, kind) {
		p.finalize(p.tip, p.lineNumber-1)
	}
	b := &block{kind: kind, open: true, startLine: p.lineNumber, depth: p.tip.depth + 1}
	p.tip.appendChild(b)
	p.tip = b
	return b
}

func (p *parser) closeUnmatchedBlocks() {
	if p.allClosed {
		return
	}
	for p.oldtip != p.lastMatchedContainer {
		parent := p.oldtip.parent
		p.finalize(p.oldtip, p.lineNumber-1)
		p.oldtip = parent
	}
	p.allClosed = true
}

// maybeSpecial reports whether a line could start a block other than a
// paragraph (a cheap pre-check before trying all block starts).
func maybeSpecial(line string, i int) bool {
	if i >= len(line) {
		return false
	}
	switch c := line[i]; c {
	case '#', '`', '~', '*', '+', '_', '=', '<', '>', '-', '|', ':', '[':
		return true
	default:
		return isDigit(c)
	}
}

func (p *parser) incorporateLine(ln string) {
	allMatched := true
	container := p.doc
	p.oldtip = p.tip
	p.offset, p.column = 0, 0
	p.blank = false
	p.partiallyConsumedTab = false
	p.lineNumber++
	p.line = ln

	for container.last != nil && container.last.open {
		container = container.last
		p.findNextNonspace()
		switch p.continueBlock(container) {
		case 1:
			allMatched = false
		case 2:
			return // closing code fence consumed the line
		}
		if !allMatched {
			container = container.parent
			break
		}
	}

	p.allClosed = container == p.oldtip
	p.lastMatchedContainer = container

	matchedLeaf := container.kind != bParagraph && container.kind != bTable && acceptsLines(container.kind)
	for !matchedLeaf {
		p.findNextNonspace()
		if !p.indented && !maybeSpecial(ln, p.nextNonspace) {
			p.advanceNextNonspace()
			break
		}
		res := p.tryBlockStarts(container)
		if res == 0 {
			p.advanceNextNonspace()
			break
		}
		container = p.tip
		if res == 2 {
			matchedLeaf = true
		}
	}

	if !p.allClosed && !p.blank && p.tip.kind == bParagraph {
		p.addLine() // lazy paragraph continuation
	} else {
		p.closeUnmatchedBlocks()
		if acceptsLines(container.kind) {
			p.addLine()
			if container.kind == bHTMLBlock && container.htmlKind >= 1 && container.htmlKind <= 5 &&
				htmlBlockCloses(container.htmlKind, ln[min(p.offset, len(ln)):]) {
				p.lastLineLength = len(ln)
				p.finalize(container, p.lineNumber)
			}
		} else if p.offset < len(ln) && !p.blank {
			p.addChild(bParagraph, p.offset)
			p.advanceNextNonspace()
			p.addLine()
		}
	}
	p.lastLineLength = len(ln)
}

// continueBlock returns 0 if the block matches the line, 1 if it does not,
// and 2 if the line was fully consumed (closing fence).
func (p *parser) continueBlock(b *block) int {
	switch b.kind {
	case bDocument, bList:
		return 0
	case bBlockQuote:
		if !p.indented && peek(p.line, p.nextNonspace) == '>' {
			p.advanceNextNonspace()
			p.advanceOffset(1, false)
			if isSpaceOrTab(peek(p.line, p.offset)) {
				p.advanceOffset(1, true)
			}
			return 0
		}
		return 1
	case bItem:
		if p.blank {
			if b.first == nil {
				return 1 // blank line after an empty list item
			}
			p.advanceNextNonspace()
		} else if p.indent >= b.list.markerOffset+b.list.padding {
			p.advanceOffset(b.list.markerOffset+b.list.padding, true)
		} else {
			return 1
		}
		return 0
	case bFootnoteDef:
		if p.indent >= 4 {
			p.advanceOffset(4, true)
			return 0
		}
		if p.blank {
			return 0
		}
		return 1
	case bHeading, bThematicBreak:
		return 1
	case bCodeBlock:
		if b.fenced {
			if p.indent <= 3 && peek(p.line, p.nextNonspace) == int(b.fenceChar) {
				n := 0
				for p.nextNonspace+n < len(p.line) && p.line[p.nextNonspace+n] == b.fenceChar {
					n++
				}
				if n >= b.fenceLength && isBlankString(p.line[p.nextNonspace+n:]) {
					p.lastLineLength = len(p.line)
					p.finalize(b, p.lineNumber)
					return 2
				}
			}
			for i := b.fenceOffset; i > 0 && isSpaceOrTab(peek(p.line, p.offset)); i-- {
				p.advanceOffset(1, true)
			}
			return 0
		}
		if p.indent >= codeIndent {
			p.advanceOffset(codeIndent, true)
		} else if p.blank {
			p.advanceNextNonspace()
		} else {
			return 1
		}
		return 0
	case bHTMLBlock:
		if p.blank && (b.htmlKind == 6 || b.htmlKind == 7) {
			return 1
		}
		return 0
	case bParagraph, bTable:
		if p.blank {
			return 1
		}
		return 0
	}
	return 1
}

func (p *parser) finalize(b *block, line int) {
	above := b.parent
	b.open = false
	b.endLine = line
	switch b.kind {
	case bParagraph:
		s := b.content.String()
		consumed := false
		for len(s) > 0 && s[0] == '[' {
			n := parseReference(s, p.refmap)
			if n == 0 {
				break
			}
			s = s[n:]
			consumed = true
		}
		if consumed {
			b.content.Reset()
			b.content.WriteString(s)
			if isBlankString(s) {
				b.unlink()
			}
		}
	case bCodeBlock:
		s := b.content.String()
		b.content.Reset()
		if b.fenced {
			firstLine, rest, _ := strings.Cut(s, "\n")
			b.info = unescapeString(strings.TrimSpace(firstLine))
			b.literal = strings.TrimSuffix(rest, "\n")
		} else {
			lines := strings.Split(s, "\n")
			for len(lines) > 0 && isBlankString(lines[len(lines)-1]) {
				lines = lines[:len(lines)-1]
			}
			b.literal = strings.Join(lines, "\n")
			b.endLine = b.startLine + max(len(lines)-1, 0)
		}
	case bHTMLBlock:
		b.literal = strings.TrimRight(b.content.String(), " \n")
		b.content.Reset()
	case bList:
		tight := true
		for item := b.first; item != nil && tight; item = item.next {
			if item.next != nil && endsWithBlankLine(item) {
				tight = false
				break
			}
			for sub := item.first; sub != nil; sub = sub.next {
				if sub.next != nil && endsWithBlankLine(sub) {
					tight = false
					break
				}
			}
		}
		b.list.tight = tight
		if b.last != nil {
			b.endLine = b.last.endLine
		}
	case bItem, bFootnoteDef:
		if b.last != nil {
			b.endLine = b.last.endLine
		} else {
			b.endLine = b.startLine
		}
	}
	p.tip = above
}

func endsWithBlankLine(b *block) bool {
	return b.next != nil && b.endLine != b.next.startLine-1
}

// blockStarts lists the block start functions in CommonMark order.
var blockStarts = []func(*parser, *block) int{
	startBlockQuote,
	startATXHeading,
	startFencedCode,
	startFootnoteDef,
	startHTMLBlock,
	startSetextHeading,
	startTable,
	startThematicBreak,
	startListItem,
	startIndentedCode,
}

// tryBlockStarts tries every block start. It returns 0 if none matched, 1
// for a new container and 2 for a new leaf block.
func (p *parser) tryBlockStarts(container *block) int {
	for _, start := range blockStarts {
		if res := start(p, container); res != 0 {
			return res
		}
	}
	return 0
}

func startBlockQuote(p *parser, container *block) int {
	if p.indented || peek(p.line, p.nextNonspace) != '>' || container.depth+1 > maxBlockDepth {
		return 0
	}
	p.advanceNextNonspace()
	p.advanceOffset(1, false)
	if isSpaceOrTab(peek(p.line, p.offset)) {
		p.advanceOffset(1, true)
	}
	p.closeUnmatchedBlocks()
	p.addChild(bBlockQuote, p.nextNonspace)
	return 1
}

func startATXHeading(p *parser, _ *block) int {
	if p.indented {
		return 0
	}
	s := p.line[p.nextNonspace:]
	level := 0
	for level < len(s) && s[level] == '#' {
		level++
	}
	if level == 0 || level > 6 || (level < len(s) && s[level] != ' ' && s[level] != '\t') {
		return 0
	}
	p.advanceNextNonspace()
	p.advanceOffset(level, false)
	p.closeUnmatchedBlocks()
	h := p.addChild(bHeading, p.nextNonspace)
	h.level = level
	h.content.WriteString(stripClosingHashes(p.line[p.offset:]))
	p.advanceOffset(len(p.line)-p.offset, false)
	return 2
}

// stripClosingHashes removes an optional closing sequence of '#'.
func stripClosingHashes(s string) string {
	s = strings.TrimRight(s, " \t")
	end := len(s)
	for end > 0 && s[end-1] == '#' {
		end--
	}
	if end == len(s) {
		return s
	}
	if end == 0 {
		return ""
	}
	if s[end-1] == ' ' || s[end-1] == '\t' {
		return strings.TrimRight(s[:end], " \t")
	}
	return s
}

func startFencedCode(p *parser, _ *block) int {
	if p.indented {
		return 0
	}
	s := p.line[p.nextNonspace:]
	if len(s) < 3 || (s[0] != '`' && s[0] != '~') {
		return 0
	}
	c := s[0]
	n := 0
	for n < len(s) && s[n] == c {
		n++
	}
	if n < 3 || (c == '`' && strings.IndexByte(s[n:], '`') >= 0) {
		return 0
	}
	p.closeUnmatchedBlocks()
	b := p.addChild(bCodeBlock, p.nextNonspace)
	b.fenced = true
	b.fenceLength = n
	b.fenceChar = c
	b.fenceOffset = p.indent
	p.advanceNextNonspace()
	p.advanceOffset(n, false)
	return 2
}

// startFootnoteDef recognizes "[^label]: text" (GFM footnote definition).
func startFootnoteDef(p *parser, container *block) int {
	if p.indented || container.depth+1 > maxBlockDepth {
		return 0
	}
	s := p.line[p.nextNonspace:]
	if !strings.HasPrefix(s, "[^") {
		return 0
	}
	i := 2
	for i < len(s) && i-2 <= maxLabelLength {
		c := s[i]
		if c == ']' || c == ' ' || c == '\t' || c == '[' {
			break
		}
		if c == '\\' && i+1 < len(s) {
			i++
		}
		i++
	}
	if i == 2 || i+1 >= len(s) || s[i] != ']' || s[i+1] != ':' {
		return 0
	}
	label := normalizeLabel(s[2:i])
	p.advanceNextNonspace()
	p.advanceOffset(i+2, false)
	for isSpaceOrTab(peek(p.line, p.offset)) {
		p.advanceOffset(1, true)
	}
	p.closeUnmatchedBlocks()
	b := p.addChild(bFootnoteDef, p.nextNonspace)
	b.label = label
	if _, dup := p.footnotes[label]; !dup {
		p.footnotes[label] = b
	}
	return 1
}

func startHTMLBlock(p *parser, container *block) int {
	if p.indented || peek(p.line, p.nextNonspace) != '<' {
		return 0
	}
	kind := htmlBlockKind(p.line[p.nextNonspace:])
	if kind == 0 {
		return 0
	}
	if kind == 7 && (container.kind == bParagraph || (!p.allClosed && !p.blank && p.tip.kind == bParagraph)) {
		return 0 // type 7 cannot interrupt a paragraph
	}
	p.closeUnmatchedBlocks()
	b := p.addChild(bHTMLBlock, p.offset)
	b.htmlKind = kind
	return 2
}

func startSetextHeading(p *parser, container *block) int {
	if p.indented || container.kind != bParagraph {
		return 0
	}
	s := strings.TrimRight(p.line[p.nextNonspace:], " \t")
	if s == "" || (s[0] != '=' && s[0] != '-') || strings.Trim(s, s[:1]) != "" {
		return 0
	}
	p.closeUnmatchedBlocks()
	content := container.content.String()
	for len(content) > 0 && content[0] == '[' {
		n := parseReference(content, p.refmap)
		if n == 0 {
			break
		}
		content = content[n:]
	}
	if isBlankString(content) {
		container.content.Reset()
		container.content.WriteString(content)
		return 0
	}
	h := &block{kind: bHeading, open: true, startLine: container.startLine, depth: container.depth}
	if s[0] == '=' {
		h.level = 1
	} else {
		h.level = 2
	}
	h.content.WriteString(content)
	container.insertAfter(h)
	container.unlink()
	p.tip = h
	p.advanceOffset(len(p.line)-p.offset, false)
	return 2
}

// startTable turns a paragraph whose last line is a header row into a GFM
// table when the current line is a matching delimiter row.
func startTable(p *parser, container *block) int {
	if p.indented || container.kind != bParagraph {
		return 0
	}
	align, ok := parseDelimiterRow(p.line[p.nextNonspace:])
	if !ok {
		return 0
	}
	content := strings.TrimSuffix(container.content.String(), "\n")
	prefix, headerLine := "", content
	if i := strings.LastIndexByte(content, '\n'); i >= 0 {
		prefix, headerLine = content[:i+1], content[i+1:]
	}
	header := splitTableRow(headerLine)
	if len(header) != len(align) {
		return 0
	}
	p.closeUnmatchedBlocks()
	t := &block{kind: bTable, open: true, align: align, header: header}
	if prefix != "" {
		container.content.Reset()
		container.content.WriteString(prefix)
		parent := container.parent
		p.finalize(container, p.lineNumber-2)
		t.depth = parent.depth + 1
		t.startLine = p.lineNumber - 1
		parent.appendChild(t)
	} else {
		t.depth = container.depth
		t.startLine = container.startLine
		container.insertAfter(t)
		container.unlink()
	}
	p.tip = t
	p.advanceOffset(len(p.line)-p.offset, false)
	return 2
}

func startThematicBreak(p *parser, _ *block) int {
	if p.indented || !isThematicBreak(p.line[p.nextNonspace:]) {
		return 0
	}
	p.closeUnmatchedBlocks()
	p.addChild(bThematicBreak, p.nextNonspace)
	p.advanceOffset(len(p.line)-p.offset, false)
	return 2
}

func isThematicBreak(s string) bool {
	if s == "" || (s[0] != '*' && s[0] != '-' && s[0] != '_') {
		return false
	}
	c, n := s[0], 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case c:
			n++
		case ' ', '\t':
		default:
			return false
		}
	}
	return n >= 3
}

func startListItem(p *parser, container *block) int {
	if (p.indented && container.kind != bList) || container.depth+2 > maxBlockDepth {
		return 0
	}
	data, ok := p.parseListMarker(container)
	if !ok {
		return 0
	}
	p.closeUnmatchedBlocks()
	if p.tip.kind != bList || !listsMatch(p.tip.list, data) {
		l := p.addChild(bList, p.nextNonspace)
		l.list = data
	}
	item := p.addChild(bItem, p.nextNonspace)
	item.list = data
	return 1
}

func listsMatch(a, b listData) bool {
	return a.ordered == b.ordered && a.delimiter == b.delimiter && a.bulletChar == b.bulletChar
}

func (p *parser) parseListMarker(container *block) (listData, bool) {
	data := listData{tight: true, markerOffset: p.indent}
	if p.indent >= 4 {
		return data, false
	}
	rest := p.line[p.nextNonspace:]
	markerLen := 0
	switch {
	case rest != "" && (rest[0] == '*' || rest[0] == '+' || rest[0] == '-'):
		data.bulletChar = rest[0]
		markerLen = 1
	default:
		n := 0
		for n < len(rest) && n < 9 && isDigit(rest[n]) {
			n++
		}
		if n == 0 || n >= len(rest) || (rest[n] != '.' && rest[n] != ')') {
			return data, false
		}
		start := 0
		for _, d := range rest[:n] {
			start = start*10 + int(d-'0')
		}
		if container.kind == bParagraph && start != 1 {
			return data, false
		}
		data.ordered = true
		data.start = start
		data.delimiter = rest[n]
		markerLen = n + 1
	}
	if next := peek(p.line, p.nextNonspace+markerLen); next != -1 && next != ' ' && next != '\t' {
		return data, false
	}
	if container.kind == bParagraph && isBlankString(p.line[p.nextNonspace+markerLen:]) {
		return data, false // an empty item cannot interrupt a paragraph
	}
	p.advanceNextNonspace()
	p.advanceOffset(markerLen, true)
	spacesStartCol, spacesStartOffset := p.column, p.offset
	for {
		p.advanceOffset(1, true)
		if p.column-spacesStartCol >= 5 || !isSpaceOrTab(peek(p.line, p.offset)) {
			break
		}
	}
	blankItem := peek(p.line, p.offset) == -1
	spacesAfterMarker := p.column - spacesStartCol
	if spacesAfterMarker >= 5 || spacesAfterMarker < 1 || blankItem {
		data.padding = markerLen + 1
		p.column = spacesStartCol
		p.offset = spacesStartOffset
		p.partiallyConsumedTab = false
		if isSpaceOrTab(peek(p.line, p.offset)) {
			p.advanceOffset(1, true)
		}
	} else {
		data.padding = markerLen + spacesAfterMarker
	}
	return data, true
}

func startIndentedCode(p *parser, _ *block) int {
	if !p.indented || p.tip.kind == bParagraph || p.tip.kind == bTable || p.blank {
		return 0
	}
	p.advanceOffset(codeIndent, true)
	p.closeUnmatchedBlocks()
	p.addChild(bCodeBlock, p.offset)
	return 2
}

// parseDelimiterRow parses a GFM table delimiter row such as "| :-- | --: |".
func parseDelimiterRow(s string) ([]Align, bool) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "|") {
		return nil, false
	}
	cells := splitTableRow(s)
	if len(cells) == 0 {
		return nil, false
	}
	align := make([]Align, len(cells))
	for i, c := range cells {
		left := strings.HasPrefix(c, ":")
		right := strings.HasSuffix(c, ":") && len(c) > 1
		dashes := strings.TrimSuffix(strings.TrimPrefix(c, ":"), ":")
		if dashes == "" || strings.Trim(dashes, "-") != "" {
			return nil, false
		}
		switch {
		case left && right:
			align[i] = AlignCenter
		case right:
			align[i] = AlignRight
		case left:
			align[i] = AlignLeft
		}
	}
	return align, true
}

// splitTableRow splits a table row on unescaped pipes. "\|" becomes a
// literal pipe; other backslash escapes are kept for the inline parser.
func splitTableRow(s string) []string {
	s = strings.TrimPrefix(strings.TrimSpace(s), "|")
	if strings.HasSuffix(s, "|") {
		bs := 0
		for i := len(s) - 2; i >= 0 && s[i] == '\\'; i-- {
			bs++
		}
		if bs%2 == 0 {
			s = s[:len(s)-1]
		}
	}
	var cells []string
	var cur strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s):
			if s[i+1] == '|' {
				cur.WriteByte('|')
			} else {
				cur.WriteByte(c)
				cur.WriteByte(s[i+1])
			}
			i++
		case c == '|':
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
		default:
			cur.WriteByte(c)
		}
	}
	return append(cells, strings.TrimSpace(cur.String()))
}
