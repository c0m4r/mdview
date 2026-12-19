package markdown

import (
	"sort"
	"strings"
	"unicode/utf8"
)

// The inline parser follows the CommonMark reference algorithm
// (commonmark.js) with a delimiter stack for emphasis and a bracket stack for
// links. Known quadratic corners of that algorithm are closed: closing
// backtick runs are looked up in a precomputed index, failed raw-HTML scans
// are memoized, link openers are deactivated in O(1), and nesting depth is
// capped.

type inlineKind uint8

const (
	iRoot inlineKind = iota
	iText
	iSoftBreak
	iHardBreak
	iCode
	iEmph
	iStrong
	iStrike
	iMark
	iLink
	iImage
	iFootnoteRef
	iHTML  // raw HTML tag, resolved by pairHTML during conversion
	iGroup // transparent container used once the depth limit is reached
)

type inode struct {
	kind                inlineKind
	parent, first, last *inode
	prev, next          *inode
	literal             string // text, code, image alt, footnote label
	dest, title         string
	index               int
	depth               int // nesting depth of formatting below this node
	tag                 *htmlTag
}

func (n *inode) appendChild(c *inode) {
	c.parent = n
	c.prev = n.last
	c.next = nil
	if n.last != nil {
		n.last.next = c
	} else {
		n.first = c
	}
	n.last = c
}

func (n *inode) unlink() {
	if n.prev != nil {
		n.prev.next = n.next
	} else if n.parent != nil {
		n.parent.first = n.next
	}
	if n.next != nil {
		n.next.prev = n.prev
	} else if n.parent != nil {
		n.parent.last = n.prev
	}
	n.parent, n.prev, n.next = nil, nil, nil
}

func (n *inode) insertAfter(c *inode) {
	c.parent = n.parent
	c.prev = n
	c.next = n.next
	if n.next != nil {
		n.next.prev = c
	} else if n.parent != nil {
		n.parent.last = c
	}
	n.next = c
}

type delimiter struct {
	cc                    byte
	numdelims, origdelims int
	node                  *inode
	prev, next            *delimiter
	canOpen, canClose     bool
}

type bracket struct {
	node         *inode
	prev         *bracket
	prevDelim    *delimiter
	index        int
	image        bool
	bracketAfter bool
	// seq is the number of links formed before this opener was pushed. A
	// link opener is inactive once another link has been formed after it
	// (no links inside links); comparing counters makes that O(1).
	seq int
}

type inlineParser struct {
	conv       *converter
	refmap     map[string]linkRef
	subject    string
	pos        int
	delimiters *delimiter
	brackets   *bracket
	linkSeq    int

	tickRuns map[int][]int // backtick run length -> start offsets

	noCommentEnd, noPIEnd, noCDATAEnd, noDeclEnd bool
}

var specialByte [256]bool

func init() {
	for _, c := range []byte("\n\\`*_~=[]!<&") {
		specialByte[c] = true
	}
}

// parse parses subject into a tree of inline nodes below a root node.
func (ip *inlineParser) parse(subject string) *inode {
	ip.subject = strings.Trim(subject, " \t\n")
	ip.pos = 0
	ip.delimiters = nil
	ip.brackets = nil
	ip.linkSeq = 0
	ip.tickRuns = nil
	ip.noCommentEnd, ip.noPIEnd, ip.noCDATAEnd, ip.noDeclEnd = false, false, false, false

	root := &inode{kind: iRoot}
	for ip.pos < len(ip.subject) {
		ip.parseInline(root)
	}
	ip.processEmphasis(nil)
	return root
}

func (ip *inlineParser) text(parent *inode, s string) *inode {
	n := &inode{kind: iText, literal: s}
	parent.appendChild(n)
	return n
}

func (ip *inlineParser) peek() int { return peek(ip.subject, ip.pos) }

func (ip *inlineParser) parseInline(parent *inode) {
	c := ip.subject[ip.pos]
	handled := false
	switch c {
	case '\n':
		handled = ip.parseNewline(parent)
	case '\\':
		handled = ip.parseBackslash(parent)
	case '`':
		handled = ip.parseBackticks(parent)
	case '*', '_', '~', '=':
		handled = ip.handleDelim(c, parent)
	case '[':
		handled = ip.parseOpenBracket(parent)
	case '!':
		handled = ip.parseBang(parent)
	case ']':
		handled = ip.parseCloseBracket(parent)
	case '<':
		handled = ip.parseAutolink(parent) || ip.parseHTMLTag(parent)
	case '&':
		handled = ip.parseEntity(parent)
	default:
		handled = ip.parseString(parent)
	}
	if !handled {
		ip.pos++
		ip.text(parent, string(c))
	}
}

func (ip *inlineParser) parseString(parent *inode) bool {
	start := ip.pos
	for ip.pos < len(ip.subject) && !specialByte[ip.subject[ip.pos]] {
		ip.pos++
	}
	if ip.pos == start {
		return false
	}
	ip.text(parent, ip.subject[start:ip.pos])
	return true
}

func (ip *inlineParser) parseNewline(parent *inode) bool {
	ip.pos++
	hard := false
	if last := parent.last; last != nil && last.kind == iText && strings.HasSuffix(last.literal, " ") {
		hard = strings.HasSuffix(last.literal, "  ")
		last.literal = strings.TrimRight(last.literal, " ")
	}
	if hard {
		parent.appendChild(&inode{kind: iHardBreak})
	} else {
		parent.appendChild(&inode{kind: iSoftBreak})
	}
	for ip.pos < len(ip.subject) && ip.subject[ip.pos] == ' ' {
		ip.pos++
	}
	return true
}

func (ip *inlineParser) parseBackslash(parent *inode) bool {
	ip.pos++
	switch c := ip.peek(); {
	case c == '\n':
		ip.pos++
		parent.appendChild(&inode{kind: iHardBreak})
		for ip.pos < len(ip.subject) && ip.subject[ip.pos] == ' ' {
			ip.pos++
		}
	case c >= 0 && isASCIIPunct(byte(c)):
		ip.text(parent, ip.subject[ip.pos:ip.pos+1])
		ip.pos++
	default:
		ip.text(parent, "\\")
	}
	return true
}

// findTickRun returns the start of the first backtick run of exactly n
// backticks starting at or after from, or -1.
func (ip *inlineParser) findTickRun(n, from int) int {
	if ip.tickRuns == nil {
		ip.tickRuns = make(map[int][]int)
		s := ip.subject
		for i := 0; i < len(s); {
			if s[i] != '`' {
				i++
				continue
			}
			j := i
			for j < len(s) && s[j] == '`' {
				j++
			}
			ip.tickRuns[j-i] = append(ip.tickRuns[j-i], i)
			i = j
		}
	}
	runs := ip.tickRuns[n]
	k := sort.SearchInts(runs, from)
	if k < len(runs) {
		return runs[k]
	}
	return -1
}

func (ip *inlineParser) parseBackticks(parent *inode) bool {
	start := ip.pos
	for ip.pos < len(ip.subject) && ip.subject[ip.pos] == '`' {
		ip.pos++
	}
	n := ip.pos - start
	closeAt := ip.findTickRun(n, ip.pos)
	if closeAt < 0 {
		ip.text(parent, ip.subject[start:ip.pos])
		return true
	}
	contents := strings.ReplaceAll(ip.subject[ip.pos:closeAt], "\n", " ")
	if len(contents) >= 2 && contents[0] == ' ' && contents[len(contents)-1] == ' ' && strings.Trim(contents, " ") != "" {
		contents = contents[1 : len(contents)-1]
	}
	parent.appendChild(&inode{kind: iCode, literal: contents})
	ip.pos = closeAt + n
	return true
}

func (ip *inlineParser) scanDelims(c byte) (n int, canOpen, canClose bool) {
	start := ip.pos
	for start+n < len(ip.subject) && ip.subject[start+n] == c {
		n++
	}
	before, after := '\n', '\n'
	if start > 0 {
		before, _ = utf8.DecodeLastRuneInString(ip.subject[:start])
	}
	if start+n < len(ip.subject) {
		after, _ = utf8.DecodeRuneInString(ip.subject[start+n:])
	}
	afterWS, afterP := isUnicodeSpace(after), isPunctRune(after)
	beforeWS, beforeP := isUnicodeSpace(before), isPunctRune(before)
	left := !afterWS && (!afterP || beforeWS || beforeP)
	right := !beforeWS && (!beforeP || afterWS || afterP)
	if c == '_' {
		canOpen = left && (!right || beforeP)
		canClose = right && (!left || afterP)
	} else {
		canOpen, canClose = left, right
	}
	return n, canOpen, canClose
}

func (ip *inlineParser) handleDelim(c byte, parent *inode) bool {
	n, canOpen, canClose := ip.scanDelims(c)
	node := ip.text(parent, ip.subject[ip.pos:ip.pos+n])
	ip.pos += n
	if (c == '~' || c == '=') && n != 2 {
		return true // only ~~strike~~ and ==mark== are recognized
	}
	if canOpen || canClose {
		d := &delimiter{cc: c, numdelims: n, origdelims: n, node: node, prev: ip.delimiters, canOpen: canOpen, canClose: canClose}
		if d.prev != nil {
			d.prev.next = d
		}
		ip.delimiters = d
	}
	return true
}

func (ip *inlineParser) removeDelimiter(d *delimiter) {
	if d.prev != nil {
		d.prev.next = d.next
	}
	if d.next == nil {
		ip.delimiters = d.prev
	} else {
		d.next.prev = d.prev
	}
}

func bottomIndex(d *delimiter) int {
	open := 0
	if d.canOpen {
		open = 1
	}
	switch d.cc {
	case '_':
		return open*3 + d.origdelims%3
	case '*':
		return 6 + open*3 + d.origdelims%3
	case '~':
		return 12 + open
	}
	return 14 + open
}

func (ip *inlineParser) processEmphasis(stackBottom *delimiter) {
	var openersBottom [16]*delimiter
	for i := range openersBottom {
		openersBottom[i] = stackBottom
	}
	// Find the first delimiter above stackBottom. Stopping at stackBottom
	// itself matters: otherwise a link with no delimiters inside would walk
	// the whole stack, which is quadratic over a long paragraph.
	closer := ip.delimiters
	for closer != nil && closer != stackBottom && closer.prev != stackBottom {
		closer = closer.prev
	}
	if closer == stackBottom {
		closer = nil
	}
	for closer != nil {
		if !closer.canClose {
			closer = closer.next
			continue
		}
		idx := bottomIndex(closer)
		opener := closer.prev
		found := false
		for opener != nil && opener != stackBottom && opener != openersBottom[idx] {
			if opener.cc == closer.cc && opener.canOpen {
				if closer.cc != '*' && closer.cc != '_' {
					found = true
					break
				}
				oddMatch := (closer.canOpen || opener.canClose) && closer.origdelims%3 != 0 &&
					(opener.origdelims+closer.origdelims)%3 == 0
				if !oddMatch {
					found = true
					break
				}
			}
			opener = opener.prev
		}
		oldCloser := closer
		if found {
			use := 1
			if closer.numdelims >= 2 && opener.numdelims >= 2 {
				use = 2
			}
			kind := iEmph
			switch {
			case closer.cc == '~':
				kind = iStrike
			case closer.cc == '=':
				kind = iMark
			case use == 2:
				kind = iStrong
			}
			openerInl, closerInl := opener.node, closer.node
			opener.numdelims -= use
			closer.numdelims -= use
			openerInl.literal = openerInl.literal[:len(openerInl.literal)-use]
			closerInl.literal = closerInl.literal[:len(closerInl.literal)-use]

			wrapper := &inode{kind: kind}
			depth := 0
			for t := openerInl.next; t != nil && t != closerInl; {
				next := t.next
				t.unlink()
				wrapper.appendChild(t)
				depth = max(depth, t.depth)
				t = next
			}
			if depth+1 > maxInlineDepth {
				wrapper.kind = iGroup // keep the grouping, drop the formatting
				wrapper.depth = depth
			} else {
				wrapper.depth = depth + 1
			}
			openerInl.insertAfter(wrapper)

			if opener.next != closer { // remove delimiters between opener and closer
				opener.next = closer
				closer.prev = opener
			}
			if opener.numdelims == 0 {
				openerInl.unlink()
				ip.removeDelimiter(opener)
			}
			if closer.numdelims == 0 {
				closerInl.unlink()
				next := closer.next
				ip.removeDelimiter(closer)
				closer = next
			}
		} else {
			closer = closer.next
			openersBottom[idx] = oldCloser.prev
			if !oldCloser.canOpen {
				ip.removeDelimiter(oldCloser)
			}
		}
	}
	for ip.delimiters != nil && ip.delimiters != stackBottom {
		ip.removeDelimiter(ip.delimiters)
	}
}

func (ip *inlineParser) addBracket(node *inode, index int, image bool) {
	if ip.brackets != nil {
		ip.brackets.bracketAfter = true
	}
	ip.brackets = &bracket{node: node, prev: ip.brackets, prevDelim: ip.delimiters, index: index, image: image, seq: ip.linkSeq}
}

func (ip *inlineParser) parseOpenBracket(parent *inode) bool {
	if ip.parseFootnoteRef(parent) {
		return true
	}
	start := ip.pos
	ip.pos++
	node := ip.text(parent, "[")
	ip.addBracket(node, start, false)
	return true
}

// parseFootnoteRef recognizes [^label] when label has a definition.
func (ip *inlineParser) parseFootnoteRef(parent *inode) bool {
	s := ip.subject
	if ip.conv == nil || ip.pos+2 >= len(s) || s[ip.pos+1] != '^' {
		return false
	}
	j := ip.pos + 2
	for j < len(s) && j-ip.pos-2 <= maxLabelLength {
		c := s[j]
		if c == ']' || c == '[' || c == ' ' || c == '\t' || c == '\n' {
			break
		}
		if c == '\\' {
			j++
		}
		j++
	}
	if j >= len(s) || s[j] != ']' || j == ip.pos+2 {
		return false
	}
	label := normalizeLabel(s[ip.pos+2 : j])
	idx, ok := ip.conv.footnoteIndex(label)
	if !ok {
		return false
	}
	parent.appendChild(&inode{kind: iFootnoteRef, literal: label, index: idx})
	ip.pos = j + 1
	return true
}

func (ip *inlineParser) parseBang(parent *inode) bool {
	start := ip.pos
	ip.pos++
	if ip.peek() != '[' {
		ip.text(parent, "!")
		return true
	}
	ip.pos++
	node := ip.text(parent, "![")
	ip.addBracket(node, start+1, true)
	return true
}

func (ip *inlineParser) spnl() {
	for ip.pos < len(ip.subject) && (ip.subject[ip.pos] == ' ' || ip.subject[ip.pos] == '\t') {
		ip.pos++
	}
	if ip.pos < len(ip.subject) && ip.subject[ip.pos] == '\n' {
		ip.pos++
		for ip.pos < len(ip.subject) && (ip.subject[ip.pos] == ' ' || ip.subject[ip.pos] == '\t') {
			ip.pos++
		}
	}
}

func isWhitespaceByte(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r'
}

func (ip *inlineParser) parseCloseBracket(parent *inode) bool {
	ip.pos++
	startpos := ip.pos
	opener := ip.brackets
	if opener == nil {
		ip.text(parent, "]")
		return true
	}
	if !opener.image && opener.seq != ip.linkSeq {
		ip.text(parent, "]")
		ip.brackets = opener.prev
		return true
	}
	isImage := opener.image
	savepos := ip.pos
	matched := false
	var dest, title string

	if ip.peek() == '(' {
		ip.pos++
		ip.spnl()
		if d, ok := parseLinkDestination(ip.subject, &ip.pos); ok {
			dest = d
			ip.spnl()
			if isWhitespaceByte(ip.subject[ip.pos-1]) {
				if t, ok := parseLinkTitle(ip.subject, &ip.pos); ok {
					title = t
				}
			}
			ip.spnl()
			if ip.peek() == ')' {
				ip.pos++
				matched = true
			}
		}
		if !matched {
			ip.pos = savepos
		}
	}

	if !matched && len(ip.refmap) > 0 {
		beforeLabel := ip.pos
		n := parseLinkLabel(ip.subject, &ip.pos)
		reflabel := ""
		if n > 2 {
			reflabel = ip.subject[beforeLabel : beforeLabel+n]
		} else if !opener.bracketAfter && startpos-opener.index <= maxLabelLength+2 {
			reflabel = ip.subject[opener.index:startpos]
		}
		if n == 0 {
			ip.pos = savepos
		}
		if reflabel != "" {
			if ref, ok := ip.refmap[normalizeLabel(reflabel)]; ok {
				dest, title = ref.dest, ref.title
				matched = true
			}
		}
		if !matched {
			ip.pos = savepos
		}
	}

	if !matched {
		ip.brackets = opener.prev
		ip.pos = startpos
		ip.text(parent, "]")
		return true
	}

	kind := iLink
	if isImage {
		kind = iImage
	}
	node := &inode{kind: kind, dest: dest, title: title}
	for t := opener.node.next; t != nil; {
		next := t.next
		t.unlink()
		node.appendChild(t)
		t = next
	}
	parent.appendChild(node)
	ip.processEmphasis(opener.prevDelim)
	ip.brackets = opener.prev
	opener.node.unlink()

	if isImage {
		node.literal = plainInodes(node.first)
		node.first, node.last = nil, nil
		return true
	}
	depth := 0
	for t := node.first; t != nil; t = t.next {
		depth = max(depth, t.depth)
	}
	if depth+1 > maxInlineDepth {
		flat := plainInodes(node.first)
		node.first, node.last = nil, nil
		node.appendChild(&inode{kind: iText, literal: flat})
		depth = 0
	}
	node.depth = depth + 1
	ip.linkSeq++ // deactivates all earlier link openers
	return true
}

// parseLinkLabel parses [label] at *pos and returns its length (0 if none).
func parseLinkLabel(s string, pos *int) int {
	i := *pos
	if i >= len(s) || s[i] != '[' {
		return 0
	}
	for j := i + 1; j < len(s) && j-i <= maxLabelLength+1; j++ {
		switch s[j] {
		case '\\':
			j++
		case '[':
			return 0
		case ']':
			*pos = j + 1
			return j + 1 - i
		}
	}
	return 0
}

// parseLinkDestination parses a link destination at *pos.
func parseLinkDestination(s string, pos *int) (string, bool) {
	i := *pos
	if i < len(s) && s[i] == '<' {
		for j := i + 1; j < len(s); j++ {
			switch c := s[j]; {
			case c == '\\' && j+1 < len(s) && isASCIIPunct(s[j+1]):
				j++
			case c == '>':
				*pos = j + 1
				return unescapeString(s[i+1 : j]), true
			case c == '<' || c == '\n':
				return "", false
			}
		}
		return "", false
	}
	j, parens := i, 0
loop:
	for j < len(s) {
		c := s[j]
		switch {
		case c == '\\' && j+1 < len(s) && isASCIIPunct(s[j+1]):
			j += 2
			continue
		case c == '(':
			parens++
			if parens > 32 {
				return "", false
			}
		case c == ')':
			if parens == 0 {
				break loop
			}
			parens--
		case c <= ' ' || c == 0x7f:
			break loop
		}
		j++
	}
	if (j == i && (j >= len(s) || s[j] != ')')) || parens != 0 {
		return "", false
	}
	*pos = j
	return unescapeString(s[i:j]), true
}

// parseLinkTitle parses a "title", 'title' or (title) at *pos.
func parseLinkTitle(s string, pos *int) (string, bool) {
	i := *pos
	if i >= len(s) {
		return "", false
	}
	var closeCh byte
	switch s[i] {
	case '"':
		closeCh = '"'
	case '\'':
		closeCh = '\''
	case '(':
		closeCh = ')'
	default:
		return "", false
	}
	for j := i + 1; j < len(s); j++ {
		c := s[j]
		switch {
		case c == '\\' && j+1 < len(s):
			j++
		case c == closeCh:
			*pos = j + 1
			return unescapeString(s[i+1 : j]), true
		case closeCh == ')' && c == '(':
			return "", false
		}
	}
	return "", false
}

// parseReference parses a link reference definition at the start of s and
// stores it in refmap. It returns the number of bytes consumed (0 if s does
// not start with a definition).
func parseReference(s string, refmap map[string]linkRef) int {
	pos := 0
	n := parseLinkLabel(s, &pos)
	if n == 0 || pos >= len(s) || s[pos] != ':' {
		return 0
	}
	rawLabel := s[:n]
	pos++
	skip := func() {
		for pos < len(s) && (s[pos] == ' ' || s[pos] == '\t') {
			pos++
		}
		if pos < len(s) && s[pos] == '\n' {
			pos++
			for pos < len(s) && (s[pos] == ' ' || s[pos] == '\t') {
				pos++
			}
		}
	}
	skip()
	dest, ok := parseLinkDestination(s, &pos)
	if !ok {
		return 0
	}
	beforeTitle := pos
	skip()
	title, hasTitle := "", false
	if pos != beforeTitle {
		title, hasTitle = parseLinkTitle(s, &pos)
	}
	if !hasTitle {
		pos = beforeTitle
	}
	atLineEnd := func() bool {
		p := pos
		for p < len(s) && (s[p] == ' ' || s[p] == '\t') {
			p++
		}
		if p >= len(s) || s[p] == '\n' {
			if p < len(s) {
				p++
			}
			pos = p
			return true
		}
		return false
	}
	if !atLineEnd() {
		if !hasTitle {
			return 0
		}
		// The title is not followed by a line end; the definition may still
		// be valid without it.
		title, pos = "", beforeTitle
		if !atLineEnd() {
			return 0
		}
	}
	label := normalizeLabel(rawLabel)
	if label == "" {
		return 0
	}
	if _, exists := refmap[label]; !exists {
		refmap[label] = linkRef{dest: dest, title: title}
	}
	return pos
}

func (ip *inlineParser) parseAutolink(parent *inode) bool {
	s := ip.subject[ip.pos:]
	if len(s) < 3 {
		return false
	}
	// URI autolink: <scheme:...>
	if isAlpha(s[1]) {
		i := 2
		for i < len(s) && i < 33 && (isAlnum(s[i]) || s[i] == '+' || s[i] == '.' || s[i] == '-') {
			i++
		}
		if i < len(s) && s[i] == ':' && i >= 3 {
			for j := i + 1; j < len(s); j++ {
				c := s[j]
				if c == '>' {
					uri := s[1:j]
					link := &inode{kind: iLink, dest: uri, depth: 1}
					link.appendChild(&inode{kind: iText, literal: uri})
					parent.appendChild(link)
					ip.pos += j + 1
					return true
				}
				if c == '<' || c <= ' ' || c == 0x7f {
					break
				}
			}
		}
	}
	// Email autolink: <local@domain>
	i := 1
	for i < len(s) && (isAlnum(s[i]) || strings.IndexByte(".!#$%&'*+/=?^_`{|}~-", s[i]) >= 0) {
		i++
	}
	if i == 1 || i >= len(s) || s[i] != '@' {
		return false
	}
	j := i + 1
	for {
		start := j
		for j < len(s) && j-start < 63 && (isAlnum(s[j]) || s[j] == '-') {
			j++
		}
		if j == start || s[start] == '-' || s[j-1] == '-' {
			return false
		}
		if j < len(s) && s[j] == '.' {
			j++
			continue
		}
		break
	}
	if j >= len(s) || s[j] != '>' {
		return false
	}
	addr := s[1:j]
	link := &inode{kind: iLink, dest: "mailto:" + addr, depth: 1}
	link.appendChild(&inode{kind: iText, literal: addr})
	parent.appendChild(link)
	ip.pos += j + 1
	return true
}

func (ip *inlineParser) parseHTMLTag(parent *inode) bool {
	s := ip.subject[ip.pos:]
	skipTo := func(prefix int, end string, memo *bool) bool {
		if *memo {
			return false
		}
		k := strings.Index(s[prefix:], end)
		if k < 0 {
			*memo = true
			return false
		}
		ip.pos += prefix + k + len(end) // comments and the like are dropped
		return true
	}
	switch {
	case strings.HasPrefix(s, "<!-->"):
		ip.pos += 5
		return true
	case strings.HasPrefix(s, "<!--->"):
		ip.pos += 6
		return true
	case strings.HasPrefix(s, "<!--"):
		return skipTo(4, "-->", &ip.noCommentEnd)
	case strings.HasPrefix(s, "<?"):
		return skipTo(2, "?>", &ip.noPIEnd)
	case strings.HasPrefix(s, "<![CDATA["):
		return skipTo(9, "]]>", &ip.noCDATAEnd)
	case len(s) > 2 && s[1] == '!' && isAlpha(s[2]):
		return skipTo(2, ">", &ip.noDeclEnd)
	}
	n, t := scanTag(s)
	if n == 0 {
		return false
	}
	parent.appendChild(&inode{kind: iHTML, tag: t})
	ip.pos += n
	return true
}

func (ip *inlineParser) parseEntity(parent *inode) bool {
	n, dec := matchEntity(ip.subject[ip.pos:])
	if n == 0 {
		return false
	}
	ip.text(parent, dec)
	ip.pos += n
	return true
}

// plainInodes returns the plain text of a sibling list and all descendants,
// walking iteratively so that arbitrarily deep groups are safe.
func plainInodes(first *inode) string {
	var b strings.Builder
	var stack []*inode
	n := first
	for n != nil || len(stack) > 0 {
		if n == nil {
			n = stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			continue
		}
		switch n.kind {
		case iText, iCode, iImage:
			b.WriteString(n.literal)
		case iSoftBreak, iHardBreak:
			b.WriteByte(' ')
		}
		if n.first != nil {
			if n.next != nil {
				stack = append(stack, n.next)
			}
			n = n.first
			continue
		}
		n = n.next
	}
	return b.String()
}
