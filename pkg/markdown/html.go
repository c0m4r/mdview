package markdown

import (
	"strings"
)

// maxTagScan bounds how far a single raw HTML tag may extend. Real inline
// tags are short; the bound keeps failed scans cheap on hostile input.
const maxTagScan = 512

// htmlTag is a scanned raw HTML open or closing tag.
type htmlTag struct {
	name        string // lower-case
	closing     bool
	selfClosing bool
	attrs       map[string]string // lower-case names, only the ones we use
}

var usefulAttrs = map[string]bool{"href": true, "src": true, "alt": true, "title": true}

// scanTag scans an open tag (<name attr="v">) or a closing tag (</name>) at
// the start of s, following the CommonMark raw HTML grammar. It returns the
// length of the tag, or 0.
func scanTag(s string) (int, *htmlTag) {
	if len(s) > maxTagScan {
		s = s[:maxTagScan]
	}
	if len(s) < 3 || s[0] != '<' {
		return 0, nil
	}
	i := 1
	t := &htmlTag{}
	if s[i] == '/' {
		t.closing = true
		i++
	}
	start := i
	if i >= len(s) || !isAlpha(s[i]) {
		return 0, nil
	}
	for i < len(s) && (isAlnum(s[i]) || s[i] == '-') {
		i++
	}
	t.name = strings.ToLower(s[start:i])
	if t.closing {
		i = skipHTMLSpace(s, i)
		if i < len(s) && s[i] == '>' {
			return i + 1, t
		}
		return 0, nil
	}
	for {
		j := skipHTMLSpace(s, i)
		if j >= len(s) {
			return 0, nil
		}
		switch s[j] {
		case '>':
			return j + 1, t
		case '/':
			if j+1 < len(s) && s[j+1] == '>' {
				t.selfClosing = true
				return j + 2, t
			}
			return 0, nil
		}
		if j == i { // attributes must be separated by whitespace
			return 0, nil
		}
		// attribute name
		if !isAlpha(s[j]) && s[j] != '_' && s[j] != ':' {
			return 0, nil
		}
		nameStart := j
		for j < len(s) && (isAlnum(s[j]) || s[j] == '_' || s[j] == '.' || s[j] == ':' || s[j] == '-') {
			j++
		}
		attrName := strings.ToLower(s[nameStart:j])
		value := ""
		k := skipHTMLSpace(s, j)
		if k < len(s) && s[k] == '=' {
			k = skipHTMLSpace(s, k+1)
			if k >= len(s) {
				return 0, nil
			}
			switch s[k] {
			case '"', '\'':
				q := s[k]
				end := strings.IndexByte(s[k+1:], q)
				if end < 0 {
					return 0, nil
				}
				value = s[k+1 : k+1+end]
				j = k + 1 + end + 1
			default:
				vs := k
				for k < len(s) && !strings.ContainsRune("\"'=<>` \t\n\r\f\v", rune(s[k])) {
					k++
				}
				if k == vs {
					return 0, nil
				}
				value = s[vs:k]
				j = k
			}
		}
		if usefulAttrs[attrName] {
			if t.attrs == nil {
				t.attrs = make(map[string]string, 2)
			}
			if _, dup := t.attrs[attrName]; !dup {
				t.attrs[attrName] = unescapeString(value)
			}
		}
		i = j
	}
}

func skipHTMLSpace(s string, i int) int {
	for i < len(s) {
		switch s[i] {
		case ' ', '\t', '\n', '\r', '\f', '\v':
			i++
		default:
			return i
		}
	}
	return i
}

// htmlBlockKind returns the CommonMark HTML block start condition (1-7) that
// line (starting at '<') satisfies, or 0.
func htmlBlockKind(line string) int {
	if len(line) < 2 || line[0] != '<' {
		return 0
	}
	lower := strings.ToLower(line[:min(len(line), 16)])
	for _, name := range []string{"pre", "script", "style", "textarea"} {
		if strings.HasPrefix(lower[1:], name) {
			rest := line[1+len(name):]
			if rest == "" || rest[0] == '>' || rest[0] == ' ' || rest[0] == '\t' {
				return 1
			}
		}
	}
	switch {
	case strings.HasPrefix(line, "<!--"):
		return 2
	case strings.HasPrefix(line, "<?"):
		return 3
	case strings.HasPrefix(line, "<![CDATA["):
		return 5
	case len(line) > 2 && line[1] == '!' && isAlpha(line[2]):
		return 4
	}
	i := 1
	if i < len(line) && line[i] == '/' {
		i++
	}
	start := i
	for i < len(line) && isAlnum(line[i]) {
		i++
	}
	if i > start && htmlBlockTags[strings.ToLower(line[start:i])] {
		rest := line[i:]
		if rest == "" || rest[0] == ' ' || rest[0] == '\t' || rest[0] == '>' || strings.HasPrefix(rest, "/>") {
			return 6
		}
	}
	if n, t := scanTag(line); n > 0 && isBlankString(line[n:]) {
		switch t.name {
		case "pre", "script", "style", "textarea":
		default:
			return 7
		}
	}
	return 0
}

// htmlBlockCloses reports whether line contains the end condition of an
// HTML block of kind 1-5.
func htmlBlockCloses(kind int, line string) bool {
	switch kind {
	case 1:
		l := strings.ToLower(line)
		return strings.Contains(l, "</pre>") || strings.Contains(l, "</script>") ||
			strings.Contains(l, "</style>") || strings.Contains(l, "</textarea>")
	case 2:
		return strings.Contains(line, "-->")
	case 3:
		return strings.Contains(line, "?>")
	case 4:
		return strings.Contains(line, ">")
	case 5:
		return strings.Contains(line, "]]>")
	}
	return false
}

var htmlBlockTags = map[string]bool{
	"address": true, "article": true, "aside": true, "base": true, "basefont": true,
	"blockquote": true, "body": true, "caption": true, "center": true, "col": true,
	"colgroup": true, "dd": true, "details": true, "dialog": true, "dir": true,
	"div": true, "dl": true, "dt": true, "fieldset": true, "figcaption": true,
	"figure": true, "footer": true, "form": true, "frame": true, "frameset": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"head": true, "header": true, "hr": true, "html": true, "iframe": true,
	"legend": true, "li": true, "link": true, "main": true, "menu": true,
	"menuitem": true, "nav": true, "noframes": true, "ol": true, "optgroup": true,
	"option": true, "p": true, "param": true, "search": true, "section": true,
	"summary": true, "table": true, "tbody": true, "td": true, "tfoot": true,
	"th": true, "thead": true, "title": true, "tr": true, "track": true, "ul": true,
}

// Tags whose end starts a new line of visible text.
var htmlLineBreakTags = map[string]bool{
	"br": true, "p": true, "div": true, "li": true, "tr": true, "h1": true, "h2": true,
	"h3": true, "h4": true, "h5": true, "h6": true, "summary": true, "blockquote": true,
	"pre": true, "table": true, "ul": true, "ol": true, "dt": true, "dd": true, "hr": true,
	"section": true, "article": true, "header": true, "footer": true, "details": true,
}

// htmlToText extracts what a reader would see from a raw HTML block:
// comments, scripts and styles are dropped, images become "[alt]", entities
// are decoded and whitespace is collapsed. It never returns markup.
func htmlToText(raw string) string {
	var b strings.Builder
	skipUntil := "" // closing tag of a <script>/<style> element being skipped
	for i := 0; i < len(raw); {
		c := raw[i]
		if c == '<' {
			if strings.HasPrefix(raw[i:], "<!--") {
				end := strings.Index(raw[i+4:], "-->")
				if end < 0 {
					break
				}
				i += 4 + end + 3
				continue
			}
			if n, t := scanTag(raw[i:]); n > 0 {
				i += n
				switch {
				case skipUntil != "":
					if t.closing && t.name == skipUntil {
						skipUntil = ""
					}
				case !t.closing && (t.name == "script" || t.name == "style"):
					skipUntil = t.name
				case t.name == "img" && !t.closing:
					if alt := strings.TrimSpace(t.attrs["alt"]); alt != "" {
						b.WriteString(" [" + alt + "] ")
					}
				case htmlLineBreakTags[t.name]:
					b.WriteByte('\n')
				}
				continue
			}
			if j := strings.IndexByte(raw[i:], '>'); j > 0 && (raw[i+1] == '!' || raw[i+1] == '?') {
				i += j + 1 // declaration or processing instruction
				continue
			}
		}
		if skipUntil != "" {
			i++
			continue
		}
		if c == '&' {
			if n, dec := matchEntity(raw[i:]); n > 0 {
				b.WriteString(dec)
				i += n
				continue
			}
		}
		b.WriteByte(c)
		i++
	}
	// Collapse whitespace within lines and drop empty lines.
	var out []string
	for _, line := range strings.Split(b.String(), "\n") {
		if f := strings.Fields(line); len(f) > 0 {
			out = append(out, strings.Join(f, " "))
		}
	}
	return strings.Join(out, "\n")
}
