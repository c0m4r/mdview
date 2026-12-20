package syntax

import (
	"strings"
	"unicode"
)

// lexers holds the languages that have a lexer of their own; the others
// are described by GetLanguageDef.
var lexers = map[string]func(string) []Token{
	"diff": highlightDiff, "patch": highlightDiff,
	"json": highlightJSON,
	"html": highlightHTML, "xml": highlightHTML, "svg": highlightHTML,
	"css": highlightCSS, "scss": highlightCSS,
	"yaml": highlightYAML, "yml": highlightYAML,
	"toml": highlightTOML, "ini": highlightTOML,
	"dockerfile": highlightDockerfile, "docker": highlightDockerfile,
	"makefile": highlightMakefile, "make": highlightMakefile,
	"markdown": highlightMarkdownCode, "md": highlightMarkdownCode,
}

// Highlight tokenizes code into styled tokens based on language.
func Highlight(code string, lang string) []Token {
	lang = strings.ToLower(strings.TrimSpace(lang))
	if lex, ok := lexers[lang]; ok {
		return lex(code)
	}

	langDef := GetLanguageDef(lang)
	if langDef == nil {
		return []Token{{Type: TokenText, Value: code}}
	}

	return tokenizeGeneric(code, langDef)
}

func tokenizeGeneric(code string, lang *LanguageDef) []Token {
	var tokens []Token
	runes := []rune(code)
	n := len(runes)
	i := 0
	lastKeyword := ""
	lineComment := []rune(lang.LineComment)
	blockBeg := []rune(lang.BlockCommentBeg)
	blockEnd := []rune(lang.BlockCommentEnd)

	emit := func(tokType TokenType, val string) {
		if val != "" {
			tokens = append(tokens, Token{Type: tokType, Value: val})
		}
	}

	for i < n {
		r := runes[i]

		// Whitespace
		if unicode.IsSpace(r) {
			start := i
			for i < n && unicode.IsSpace(runes[i]) {
				i++
			}
			emit(TokenText, string(runes[start:i]))
			continue
		}

		// Line comments
		if len(lineComment) > 0 && hasPrefixRunes(runes[i:], lineComment) {
			start := i
			for i < n && runes[i] != '\n' {
				i++
			}
			emit(TokenComment, string(runes[start:i]))
			lastKeyword = ""
			continue
		}

		// Block comments
		if len(blockBeg) > 0 && hasPrefixRunes(runes[i:], blockBeg) {
			start := i
			i += len(blockBeg)
			for i < n && !hasPrefixRunes(runes[i:], blockEnd) {
				i++
			}
			if i < n {
				i += len(blockEnd)
			}
			emit(TokenComment, string(runes[start:i]))
			lastKeyword = ""
			continue
		}

		// Raw strings in Go: `...`
		if lang.SupportsRawStr && r == '`' {
			start := i
			i++
			for i < n && runes[i] != '`' {
				i++
			}
			if i < n {
				i++
			}
			emit(TokenString, string(runes[start:i]))
			lastKeyword = ""
			continue
		}

		// Triple-quoted strings in Python: """ or '''
		if lang.Name == "Python" && (r == '"' || r == '\'') && i+2 < n && runes[i+1] == r && runes[i+2] == r {
			delim := []rune{r, r, r}
			start := i
			i += 3
			for i < n && !hasPrefixRunes(runes[i:], delim) {
				if runes[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				i++
			}
			if i < n {
				i += 3
			}
			emit(TokenString, string(runes[start:i]))
			lastKeyword = ""
			continue
		}

		// Standard strings with escape sequence highlighting
		if isStringDelim(r, lang.StringDelims) {
			delim := r
			emit(TokenString, string(delim))
			i++

			var strChunk strings.Builder
			flushChunk := func() {
				if strChunk.Len() > 0 {
					emit(TokenString, strChunk.String())
					strChunk.Reset()
				}
			}

			for i < n && runes[i] != delim {
				if runes[i] == '\\' && i+1 < n {
					flushChunk()
					escLen := 2
					// \xHH, \uHHHH and \UHHHHHHHH escapes
					switch runes[i+1] {
					case 'x', 'X':
						if hexRun(runes, i+2, 2) {
							escLen = 4
						}
					case 'u':
						if hexRun(runes, i+2, 4) {
							escLen = 6
						}
					case 'U':
						if hexRun(runes, i+2, 8) {
							escLen = 10
						}
					}
					emit(TokenStringEscape, string(runes[i:i+escLen]))
					i += escLen
					continue
				}
				if runes[i] == '\n' && delim != '`' {
					break // only template literals span lines
				}
				strChunk.WriteRune(runes[i])
				i++
			}
			flushChunk()

			if i < n && runes[i] == delim {
				emit(TokenString, string(delim))
				i++
			}
			lastKeyword = ""
			continue
		}

		// Preprocessor or Decorator
		if lang.Preprocessor && (r == '#' || (lang.Name == "Python" && r == '@')) {
			start := i
			i++
			for i < n && (unicode.IsLetter(runes[i]) || runes[i] == '_' || runes[i] == '.') {
				i++
			}
			emit(TokenPreprocessor, string(runes[start:i]))
			lastKeyword = ""
			continue
		}

		// Numbers
		if unicode.IsDigit(r) || (r == '.' && i+1 < n && unicode.IsDigit(runes[i+1])) {
			start := i
			if r == '0' && i+1 < n && (runes[i+1] == 'x' || runes[i+1] == 'X' || runes[i+1] == 'b' || runes[i+1] == 'B') {
				i += 2
				for i < n && (isHexDigit(runes[i]) || runes[i] == '_') {
					i++
				}
			} else {
				seenDot := r == '.'
				if seenDot {
					i++
				}
				for i < n {
					cur := runes[i]
					if unicode.IsDigit(cur) || cur == '_' {
						i++
					} else if cur == '.' && !seenDot {
						seenDot = true
						i++
					} else if cur == 'e' || cur == 'E' {
						i++
						if i < n && (runes[i] == '+' || runes[i] == '-') {
							i++
						}
					} else {
						break
					}
				}
			}
			emit(TokenNumber, string(runes[start:i]))
			lastKeyword = ""
			continue
		}

		// Identifiers (Keywords, Constants, Types, Functions, Builtins)
		if unicode.IsLetter(r) || r == '_' || r == '$' {
			start := i
			for i < n && (unicode.IsLetter(runes[i]) || unicode.IsDigit(runes[i]) || runes[i] == '_' || runes[i] == '$') {
				i++
			}
			word := string(runes[start:i])
			lookup := word
			if lang.Name == "SQL" {
				lookup = strings.ToLower(word)
			}

			// Peek forward to see if followed by '(' (indicating a function call)
			peek := i
			for peek < n && unicode.IsSpace(runes[peek]) && runes[peek] != '\n' {
				peek++
			}
			isFollowedByParen := (peek < n && runes[peek] == '(')

			isDecl := false
			for _, decl := range lang.DeclaresFunc {
				if lastKeyword == decl {
					isDecl = true
					break
				}
			}

			if lang.Keywords != nil && lang.Keywords[lookup] {
				emit(TokenKeyword, word)
				lastKeyword = lookup
			} else if lang.Constants != nil && lang.Constants[lookup] {
				emit(TokenConstant, word)
				lastKeyword = ""
			} else if isDecl || (isFollowedByParen && lang.Types != nil && !lang.Types[lookup] && lang.Keywords != nil && !lang.Keywords[lookup]) {
				emit(TokenFunction, word)
				lastKeyword = ""
			} else if lang.Types != nil && lang.Types[lookup] {
				emit(TokenTypeIdent, word)
				lastKeyword = ""
			} else if lang.Builtins != nil && lang.Builtins[lookup] {
				emit(TokenBuiltin, word)
				lastKeyword = ""
			} else {
				emit(TokenText, word)
				lastKeyword = ""
			}
			continue
		}

		// Operators & Delimiters
		if isOperatorChar(r) {
			start := i
			for i < n && isOperatorChar(runes[i]) {
				i++
			}
			emit(TokenOperator, string(runes[start:i]))
			continue
		}

		// Punctuation
		if isPunctuationChar(r) {
			emit(TokenPunctuation, string(r))
			i++
			continue
		}

		emit(TokenText, string(r))
		i++
	}

	return tokens
}

func hasPrefixRunes(runes []rune, prefix []rune) bool {
	if len(runes) < len(prefix) {
		return false
	}
	for idx, pr := range prefix {
		if runes[idx] != pr {
			return false
		}
	}
	return true
}

func isStringDelim(r rune, delims []rune) bool {
	for _, d := range delims {
		if r == d {
			return true
		}
	}
	return false
}

// hexRun reports whether runes[start:start+count] are all hex digits.
func hexRun(runes []rune, start, count int) bool {
	if start+count > len(runes) {
		return false
	}
	for _, r := range runes[start : start+count] {
		if !isHexDigit(r) {
			return false
		}
	}
	return true
}

func isHexDigit(r rune) bool {
	return (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')
}

func isOperatorChar(r rune) bool {
	switch r {
	case '+', '-', '*', '/', '%', '=', '!', '<', '>', '&', '|', '^', '~', '?', ':', '.':
		return true
	default:
		return false
	}
}

func isPunctuationChar(r rune) bool {
	switch r {
	case '(', ')', '{', '}', '[', ']', ';', ',':
		return true
	default:
		return false
	}
}

// highlightHTML highlights HTML, XML, and SVG.
func highlightHTML(code string) []Token {
	var tokens []Token
	runes := []rune(code)
	n := len(runes)
	i := 0

	for i < n {
		r := runes[i]

		// Comment <!-- ... -->
		if r == '<' && i+3 < n && runes[i+1] == '!' && runes[i+2] == '-' && runes[i+3] == '-' {
			start := i
			i += 4
			for i+2 < n && (runes[i] != '-' || runes[i+1] != '-' || runes[i+2] != '>') {
				i++
			}
			if i+2 < n {
				i += 3
			}
			tokens = append(tokens, Token{Type: TokenComment, Value: string(runes[start:i])})
			continue
		}

		// HTML Tag: <tag ...> or </tag>
		if r == '<' {
			start := i
			i++
			if i < n && runes[i] == '/' {
				i++
			}
			for i < n && (unicode.IsLetter(runes[i]) || unicode.IsDigit(runes[i]) || runes[i] == '-' || runes[i] == ':') {
				i++
			}
			tokens = append(tokens, Token{Type: TokenTag, Value: string(runes[start:i])})

			// Parse inside tag attributes
			for i < n && runes[i] != '>' {
				if unicode.IsSpace(runes[i]) {
					wStart := i
					for i < n && unicode.IsSpace(runes[i]) {
						i++
					}
					tokens = append(tokens, Token{Type: TokenText, Value: string(runes[wStart:i])})
					continue
				}

				// Attribute name
				if unicode.IsLetter(runes[i]) || runes[i] == '@' || runes[i] == ':' {
					aStart := i
					i++
					for i < n && (unicode.IsLetter(runes[i]) || unicode.IsDigit(runes[i]) || runes[i] == '-' || runes[i] == '_' || runes[i] == ':' || runes[i] == '.') {
						i++
					}
					tokens = append(tokens, Token{Type: TokenAttribute, Value: string(runes[aStart:i])})
					continue
				}

				// Equals sign
				if runes[i] == '=' {
					tokens = append(tokens, Token{Type: TokenOperator, Value: "="})
					i++
					continue
				}

				// Attribute value in quotes
				if runes[i] == '"' || runes[i] == '\'' {
					quote := runes[i]
					qStart := i
					i++
					for i < n && runes[i] != quote {
						i++
					}
					if i < n {
						i++
					}
					tokens = append(tokens, Token{Type: TokenString, Value: string(runes[qStart:i])})
					continue
				}

				if runes[i] == '/' && i+1 < n && runes[i+1] == '>' {
					tokens = append(tokens, Token{Type: TokenTag, Value: "/>"})
					i += 2
					break
				}

				tokens = append(tokens, Token{Type: TokenText, Value: string(runes[i])})
				i++
			}

			if i < n && runes[i] == '>' {
				tokens = append(tokens, Token{Type: TokenTag, Value: ">"})
				i++
			}
			continue
		}

		// Text content between tags
		tStart := i
		for i < n && runes[i] != '<' {
			i++
		}
		tokens = append(tokens, Token{Type: TokenText, Value: string(runes[tStart:i])})
	}

	return tokens
}

// highlightCSS highlights CSS and SCSS.
func highlightCSS(code string) []Token {
	var tokens []Token
	runes := []rune(code)
	n := len(runes)
	i := 0
	inBlock := false

	for i < n {
		r := runes[i]

		if unicode.IsSpace(r) {
			start := i
			for i < n && unicode.IsSpace(runes[i]) {
				i++
			}
			tokens = append(tokens, Token{Type: TokenText, Value: string(runes[start:i])})
			continue
		}

		// Comment /* ... */
		if r == '/' && i+1 < n && runes[i+1] == '*' {
			start := i
			i += 2
			for i+1 < n && (runes[i] != '*' || runes[i+1] != '/') {
				i++
			}
			if i+1 < n {
				i += 2
			}
			tokens = append(tokens, Token{Type: TokenComment, Value: string(runes[start:i])})
			continue
		}

		if r == '{' {
			inBlock = true
			tokens = append(tokens, Token{Type: TokenPunctuation, Value: "{"})
			i++
			continue
		}
		if r == '}' {
			inBlock = false
			tokens = append(tokens, Token{Type: TokenPunctuation, Value: "}"})
			i++
			continue
		}

		// Inside style block: property: value;
		if inBlock {
			if unicode.IsLetter(r) || r == '-' {
				start := i
				for i < n && (unicode.IsLetter(runes[i]) || runes[i] == '-') {
					i++
				}
				tokens = append(tokens, Token{Type: TokenAttribute, Value: string(runes[start:i])})
				continue
			}
			if r == ':' {
				tokens = append(tokens, Token{Type: TokenOperator, Value: ":"})
				i++
				continue
			}
			if r == ';' {
				tokens = append(tokens, Token{Type: TokenPunctuation, Value: ";"})
				i++
				continue
			}
			if r == '#' { // Hex color e.g. #ff00ff
				start := i
				i++
				for i < n && isHexDigit(runes[i]) {
					i++
				}
				tokens = append(tokens, Token{Type: TokenNumber, Value: string(runes[start:i])})
				continue
			}
			if unicode.IsDigit(r) {
				start := i
				for i < n && (unicode.IsDigit(runes[i]) || runes[i] == '.' || unicode.IsLetter(runes[i]) || runes[i] == '%') {
					i++
				}
				tokens = append(tokens, Token{Type: TokenNumber, Value: string(runes[start:i])})
				continue
			}
			if r == '"' || r == '\'' {
				q := r
				start := i
				i++
				for i < n && runes[i] != q {
					i++
				}
				if i < n {
					i++
				}
				tokens = append(tokens, Token{Type: TokenString, Value: string(runes[start:i])})
				continue
			}
		} else {
			// Outside block: Selectors
			if r == '.' || r == '#' {
				start := i
				i++
				for i < n && (unicode.IsLetter(runes[i]) || unicode.IsDigit(runes[i]) || runes[i] == '-' || runes[i] == '_') {
					i++
				}
				tokens = append(tokens, Token{Type: TokenFunction, Value: string(runes[start:i])})
				continue
			}
			if r == '@' { // @media, @import
				start := i
				for i < n && !unicode.IsSpace(runes[i]) && runes[i] != '{' {
					i++
				}
				tokens = append(tokens, Token{Type: TokenPreprocessor, Value: string(runes[start:i])})
				continue
			}
			if unicode.IsLetter(r) {
				start := i
				for i < n && (unicode.IsLetter(runes[i]) || runes[i] == '-') {
					i++
				}
				tokens = append(tokens, Token{Type: TokenTag, Value: string(runes[start:i])})
				continue
			}
		}

		tokens = append(tokens, Token{Type: TokenText, Value: string(r)})
		i++
	}

	return tokens
}

// highlightYAML highlights YAML files.
func highlightYAML(code string) []Token {
	var tokens []Token
	lines := strings.Split(code, "\n")
	for lIdx, line := range lines {
		runes := []rune(line)
		n := len(runes)
		i := 0

		// Indentation
		for i < n && (runes[i] == ' ' || runes[i] == '\t') {
			i++
		}
		if i > 0 {
			tokens = append(tokens, Token{Type: TokenText, Value: string(runes[:i])})
		}

		// Comment
		if i < n && runes[i] == '#' {
			tokens = append(tokens, Token{Type: TokenComment, Value: string(runes[i:])})
			if lIdx < len(lines)-1 {
				tokens = append(tokens, Token{Type: TokenText, Value: "\n"})
			}
			continue
		}

		// List dash
		if i < n && runes[i] == '-' && (i+1 == n || unicode.IsSpace(runes[i+1])) {
			tokens = append(tokens, Token{Type: TokenOperator, Value: "-"})
			i++
			if i < n && unicode.IsSpace(runes[i]) {
				tokens = append(tokens, Token{Type: TokenText, Value: string(runes[i])})
				i++
			}
		}

		// Key: value
		colonIdx := -1
		for j := i; j < n; j++ {
			if runes[j] == ':' && (j+1 == n || unicode.IsSpace(runes[j+1])) {
				colonIdx = j
				break
			}
		}

		if colonIdx != -1 {
			keyStr := string(runes[i:colonIdx])
			tokens = append(tokens, Token{Type: TokenTypeIdent, Value: keyStr})
			tokens = append(tokens, Token{Type: TokenOperator, Value: ":"})
			i = colonIdx + 1

			// Remainder is value
			if i < n {
				tokens = appendValue(tokens, string(runes[i:]), "true", "false", "null", "yes", "no", "~")
			}
		} else {
			tokens = append(tokens, Token{Type: TokenText, Value: string(runes[i:])})
		}

		if lIdx < len(lines)-1 {
			tokens = append(tokens, Token{Type: TokenText, Value: "\n"})
		}
	}
	return tokens
}

// appendValue appends a key's value, keeping surrounding whitespace as plain
// text so that the tokens still add up to the original line.
func appendValue(tokens []Token, val string, constants ...string) []Token {
	core := strings.TrimSpace(val)
	if core == "" {
		return append(tokens, Token{Type: TokenText, Value: val})
	}
	lead := val[:strings.Index(val, core)]
	trail := val[len(lead)+len(core):]
	typ := TokenText
	switch {
	case strings.HasPrefix(core, "\"") || strings.HasPrefix(core, "'"):
		typ = TokenString
	case core[0] >= '0' && core[0] <= '9' || (len(core) > 1 && (core[0] == '-' || core[0] == '+') && core[1] >= '0' && core[1] <= '9'):
		typ = TokenNumber
	default:
		for _, c := range constants {
			if core == c {
				typ = TokenConstant
			}
		}
	}
	tokens = append(tokens, Token{Type: TokenText, Value: lead}, Token{Type: typ, Value: core})
	if trail != "" {
		tokens = append(tokens, Token{Type: TokenText, Value: trail})
	}
	return tokens
}

// highlightTOML highlights TOML and INI files.
func highlightTOML(code string) []Token {
	var tokens []Token
	lines := strings.Split(code, "\n")
	for lIdx, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
			tokens = append(tokens, Token{Type: TokenComment, Value: line})
		} else if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			tokens = append(tokens, Token{Type: TokenPreprocessor, Value: line})
		} else if strings.Contains(line, "=") {
			key, val, _ := strings.Cut(line, "=")
			tokens = append(tokens, Token{Type: TokenTypeIdent, Value: key})
			tokens = append(tokens, Token{Type: TokenOperator, Value: "="})
			tokens = appendValue(tokens, val, "true", "false")
		} else {
			tokens = append(tokens, Token{Type: TokenText, Value: line})
		}

		if lIdx < len(lines)-1 {
			tokens = append(tokens, Token{Type: TokenText, Value: "\n"})
		}
	}
	return tokens
}

// highlightDockerfile highlights Dockerfiles.
func highlightDockerfile(code string) []Token {
	commands := map[string]bool{
		"FROM": true, "RUN": true, "CMD": true, "LABEL": true, "MAINTAINER": true,
		"EXPOSE": true, "ENV": true, "ADD": true, "COPY": true, "ENTRYPOINT": true,
		"VOLUME": true, "USER": true, "WORKDIR": true, "ARG": true, "ONBUILD": true,
		"STOPSIGNAL": true, "HEALTHCHECK": true, "SHELL": true,
	}
	var tokens []Token
	lines := strings.Split(code, "\n")
	for lIdx, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			tokens = append(tokens, Token{Type: TokenComment, Value: line})
		} else {
			parts := strings.Fields(line)
			if len(parts) > 0 && commands[strings.ToUpper(parts[0])] {
				cmd := parts[0]
				cmdIdx := strings.Index(line, cmd)
				if cmdIdx > 0 {
					tokens = append(tokens, Token{Type: TokenText, Value: line[:cmdIdx]})
				}
				tokens = append(tokens, Token{Type: TokenKeyword, Value: cmd})
				tokens = append(tokens, Token{Type: TokenText, Value: line[cmdIdx+len(cmd):]})
			} else {
				tokens = append(tokens, Token{Type: TokenText, Value: line})
			}
		}
		if lIdx < len(lines)-1 {
			tokens = append(tokens, Token{Type: TokenText, Value: "\n"})
		}
	}
	return tokens
}

// highlightMakefile highlights Makefiles.
func highlightMakefile(code string) []Token {
	var tokens []Token
	lines := strings.Split(code, "\n")
	for lIdx, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			tokens = append(tokens, Token{Type: TokenComment, Value: line})
		} else if strings.Contains(line, ":=") || strings.Contains(line, "?=") || strings.Contains(line, "+=") || (strings.Contains(line, "=") && !strings.Contains(line, ":")) {
			// Variable assignment
			tokens = append(tokens, Token{Type: TokenTypeIdent, Value: line})
		} else if strings.Contains(line, ":") && !strings.HasPrefix(line, "\t") {
			// Target rule
			idx := strings.Index(line, ":")
			tokens = append(tokens, Token{Type: TokenFunction, Value: line[:idx]})
			tokens = append(tokens, Token{Type: TokenOperator, Value: ":"})
			tokens = append(tokens, Token{Type: TokenText, Value: line[idx+1:]})
		} else {
			tokens = append(tokens, Token{Type: TokenText, Value: line})
		}
		if lIdx < len(lines)-1 {
			tokens = append(tokens, Token{Type: TokenText, Value: "\n"})
		}
	}
	return tokens
}

// highlightMarkdownCode highlights Markdown inside a code block.
func highlightMarkdownCode(code string) []Token {
	var tokens []Token
	lines := strings.Split(code, "\n")
	for lIdx, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			tokens = append(tokens, Token{Type: TokenFunction, Value: line})
		} else if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") || strings.HasPrefix(trimmed, "+ ") {
			tokens = append(tokens, Token{Type: TokenOperator, Value: line[:2]})
			tokens = append(tokens, Token{Type: TokenText, Value: line[2:]})
		} else if strings.HasPrefix(trimmed, ">") {
			tokens = append(tokens, Token{Type: TokenComment, Value: line})
		} else {
			tokens = append(tokens, Token{Type: TokenText, Value: line})
		}
		if lIdx < len(lines)-1 {
			tokens = append(tokens, Token{Type: TokenText, Value: "\n"})
		}
	}
	return tokens
}

// highlightJSON highlights JSON syntax.
func highlightJSON(code string) []Token {
	var tokens []Token
	runes := []rune(code)
	n := len(runes)
	i := 0

	for i < n {
		r := runes[i]
		if unicode.IsSpace(r) {
			start := i
			for i < n && unicode.IsSpace(runes[i]) {
				i++
			}
			tokens = append(tokens, Token{Type: TokenText, Value: string(runes[start:i])})
			continue
		}

		if r == '"' {
			start := i
			i++
			for i < n && runes[i] != '"' {
				if runes[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				i++
			}
			if i < n {
				i++
			}
			strVal := string(runes[start:i])

			peek := i
			for peek < n && unicode.IsSpace(runes[peek]) {
				peek++
			}
			if peek < n && runes[peek] == ':' {
				tokens = append(tokens, Token{Type: TokenTypeIdent, Value: strVal})
			} else {
				tokens = append(tokens, Token{Type: TokenString, Value: strVal})
			}
			continue
		}

		if unicode.IsDigit(r) || r == '-' {
			start := i
			i++
			for i < n && (unicode.IsDigit(runes[i]) || runes[i] == '.' || runes[i] == 'e' || runes[i] == 'E' || runes[i] == '+' || runes[i] == '-') {
				i++
			}
			tokens = append(tokens, Token{Type: TokenNumber, Value: string(runes[start:i])})
			continue
		}

		if unicode.IsLetter(r) {
			start := i
			for i < n && unicode.IsLetter(runes[i]) {
				i++
			}
			word := string(runes[start:i])
			if word == "true" || word == "false" || word == "null" {
				tokens = append(tokens, Token{Type: TokenConstant, Value: word})
			} else {
				tokens = append(tokens, Token{Type: TokenText, Value: word})
			}
			continue
		}

		if isPunctuationChar(r) || r == ':' {
			tokens = append(tokens, Token{Type: TokenPunctuation, Value: string(r)})
			i++
			continue
		}

		tokens = append(tokens, Token{Type: TokenText, Value: string(r)})
		i++
	}

	return tokens
}

// highlightDiff highlights unified diffs.
func highlightDiff(code string) []Token {
	var tokens []Token
	lines := strings.Split(code, "\n")
	for idx, line := range lines {
		t := TokenText
		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			t = TokenString // Green addition
		} else if strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---") {
			t = TokenKeyword // Red deletion
		} else if strings.HasPrefix(line, "@@") {
			t = TokenPreprocessor // Purple hunk
		} else if strings.HasPrefix(line, "---") || strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "diff ") {
			t = TokenTypeIdent // Orange header
		}
		val := line
		if idx < len(lines)-1 {
			val += "\n"
		}
		tokens = append(tokens, Token{Type: t, Value: val})
	}
	return tokens
}
