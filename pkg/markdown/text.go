package markdown

import (
	"html"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// CleanInput prepares untrusted text for parsing: it normalizes line endings,
// replaces NUL with U+FFFD (as CommonMark requires), drops other C0/C1
// control characters except tab and newline, and removes the Unicode
// bidirectional embedding/override/isolate controls that can be used to make
// text (for example a link label) display differently from what it is
// ("Trojan Source"). A leading byte order mark is removed as well.
func CleanInput(input string) string {
	input = strings.TrimPrefix(input, "\uFEFF")
	var b strings.Builder
	b.Grow(len(input))
	for i := 0; i < len(input); {
		r, size := utf8.DecodeRuneInString(input[i:])
		i += size
		switch {
		case r == '\r':
			if i < len(input) && input[i] == '\n' {
				continue // CRLF: the LF follows
			}
			b.WriteByte('\n')
		case r == 0:
			b.WriteRune(utf8.RuneError)
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case unicode.IsControl(r) || isBidiControl(r):
			// dropped
		default:
			b.WriteRune(r) // invalid bytes arrive here as U+FFFD
		}
	}
	return b.String()
}

func isBidiControl(r rune) bool {
	return (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069)
}

func isASCIIPunct(c byte) bool {
	return (c >= '!' && c <= '/') || (c >= ':' && c <= '@') || (c >= '[' && c <= '`') || (c >= '{' && c <= '~')
}

// isPunctRune implements the CommonMark definition of a Unicode punctuation
// character (general categories P and S).
func isPunctRune(r rune) bool {
	if r < utf8.RuneSelf {
		return isASCIIPunct(byte(r))
	}
	return unicode.IsPunct(r) || unicode.IsSymbol(r)
}

// isUnicodeSpace implements the CommonMark definition of Unicode whitespace.
func isUnicodeSpace(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\f', '\r':
		return true
	}
	return unicode.Is(unicode.Zs, r)
}

func isSpaceOrTab(c int) bool { return c == ' ' || c == '\t' }

// peek returns the byte at i or -1 past the end.
func peek(s string, i int) int {
	if i < len(s) {
		return int(s[i])
	}
	return -1
}

func isBlankString(s string) bool {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ' ', '\t', '\n', '\r', '\f', '\v':
		default:
			return false
		}
	}
	return true
}

// matchEntity reports the length of an HTML entity at the start of s and its
// decoded value. Only complete, known entities are recognized.
func matchEntity(s string) (int, string) {
	if len(s) < 3 || s[0] != '&' {
		return 0, ""
	}
	i := 1
	if s[i] == '#' {
		i++
		base, maxDigits := 10, 7
		if i < len(s) && (s[i] == 'x' || s[i] == 'X') {
			i++
			base, maxDigits = 16, 6
		}
		start := i
		for i < len(s) && i-start < maxDigits && isDigitBase(s[i], base) {
			i++
		}
		if i == start || i >= len(s) || s[i] != ';' {
			return 0, ""
		}
		v, err := strconv.ParseUint(s[start:i], base, 32)
		r := rune(v)
		if err != nil || r == 0 || r > unicode.MaxRune || (r >= 0xD800 && r <= 0xDFFF) {
			r = utf8.RuneError
		}
		return i + 1, string(r)
	}
	start := i
	for i < len(s) && i-start < 32 && (isAlpha(s[i]) || (i > start && isDigit(s[i]))) {
		i++
	}
	if i-start < 2 || i >= len(s) || s[i] != ';' {
		return 0, ""
	}
	raw := s[:i+1]
	dec := html.UnescapeString(raw)
	// html.UnescapeString also accepts legacy entities without a semicolon
	// as a prefix ("&ampx;" -> "&x;"); a real entity decodes to at most two
	// code points.
	if dec == raw || utf8.RuneCountInString(dec) > 2 {
		return 0, ""
	}
	return len(raw), dec
}

func isDigitBase(c byte, base int) bool {
	if base == 16 {
		return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
	}
	return isDigit(c)
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
func isAlpha(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }
func isAlnum(c byte) bool { return isAlpha(c) || isDigit(c) }

// unescapeString resolves backslash escapes and entities, as done for link
// destinations, link titles and info strings.
func unescapeString(s string) string {
	if strings.IndexByte(s, '\\') < 0 && strings.IndexByte(s, '&') < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		c := s[i]
		if c == '\\' && i+1 < len(s) && isASCIIPunct(s[i+1]) {
			b.WriteByte(s[i+1])
			i += 2
			continue
		}
		if c == '&' {
			if n, dec := matchEntity(s[i:]); n > 0 {
				b.WriteString(dec)
				i += n
				continue
			}
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}

// normalizeLabel implements CommonMark link label normalization: strip the
// brackets, trim, collapse internal whitespace and case-fold.
func normalizeLabel(raw string) string {
	if len(raw) >= 2 && raw[0] == '[' && raw[len(raw)-1] == ']' {
		raw = raw[1 : len(raw)-1]
	}
	// Go has no full case folding; ß is the one common character whose
	// fold expands ("ß" and "ẞ" both match "SS").
	folded := strings.ToUpper(strings.ToLower(strings.Join(strings.Fields(raw), " ")))
	return strings.ReplaceAll(folded, "ß", "SS")
}

// PlainText returns the text a reader sees for a run of inlines.
func PlainText(inlines []Inline) string {
	var b strings.Builder
	writePlain(&b, inlines, 0)
	return b.String()
}

func writePlain(b *strings.Builder, inlines []Inline, depth int) {
	if depth > maxInlineDepth {
		return
	}
	for _, in := range inlines {
		switch n := in.(type) {
		case *Text:
			b.WriteString(n.Content)
		case *Code:
			b.WriteString(n.Content)
		case *SoftBreak, *HardBreak:
			b.WriteByte(' ')
		case *Image:
			b.WriteString(n.Alt)
		case *FootnoteRef:
			b.WriteString("[" + strconv.Itoa(n.Index) + "]")
		default:
			writePlain(b, Children(in), depth+1)
		}
	}
}

// Slugify converts heading text into an anchor ID the way GitHub does:
// lower-case, drop everything except letters, marks, numbers, connector
// punctuation, '-' and ' ', then turn spaces into hyphens. Non-ASCII letters
// are kept, so "Żółć" becomes "żółć".
func Slugify(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	for _, r := range strings.ToLower(strings.TrimSpace(text)) {
		switch {
		case r == ' ':
			b.WriteByte('-')
		case r == '-' || unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.Is(unicode.M, r) || unicode.Is(unicode.Pc, r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// slugger hands out unique heading IDs within one document.
type slugger struct{ seen map[string]int }

func (s *slugger) unique(text string) string {
	base := Slugify(text)
	if base == "" {
		base = "heading"
	}
	if s.seen == nil {
		s.seen = make(map[string]int)
	}
	slug := base
	for {
		if _, taken := s.seen[slug]; !taken {
			break
		}
		s.seen[base]++
		slug = base + "-" + strconv.Itoa(s.seen[base])
	}
	s.seen[slug] = 0
	return slug
}

// sanitizeLanguage reduces an info string to a safe language identifier.
func sanitizeLanguage(info string) string {
	word := info
	if i := strings.IndexAny(word, " \t{"); i >= 0 {
		word = word[:i]
	}
	word = strings.ToLower(word)
	var b strings.Builder
	for i := 0; i < len(word) && b.Len() < 32; i++ {
		c := word[i]
		if isAlnum(c) || c == '+' || c == '#' || c == '-' || c == '_' || c == '.' {
			b.WriteByte(c)
		}
	}
	return b.String()
}
