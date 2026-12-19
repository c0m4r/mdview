package syntax

// TokenType represents a lexical token type for code highlighting.
type TokenType int

const (
	TokenText TokenType = iota
	TokenKeyword
	TokenTypeIdent
	TokenFunction
	TokenConstant
	TokenBuiltin
	TokenString
	TokenStringEscape
	TokenNumber
	TokenComment
	TokenOperator
	TokenPunctuation
	TokenPreprocessor
	TokenTag
	TokenAttribute
)

// Token represents a highlighted piece of code text.
type Token struct {
	Type  TokenType
	Value string
}

// TokenStyle defines color and font properties for a token in a theme.
type TokenStyle struct {
	Foreground string // Hex color, e.g. "#0550ae"
	Bold       bool
	Italic     bool
}

// ThemeStyles maps token types to styling properties.
type ThemeStyles map[TokenType]TokenStyle

// LightTheme returns GitHub-inspired clean light syntax highlighting styles.
func LightTheme() ThemeStyles {
	return ThemeStyles{
		TokenText:         TokenStyle{Foreground: "#24292f"},
		TokenKeyword:      TokenStyle{Foreground: "#cf222e", Bold: true},   // Red/purple keyword
		TokenTypeIdent:    TokenStyle{Foreground: "#953800", Bold: true},   // Brown/orange type
		TokenFunction:     TokenStyle{Foreground: "#8250df", Bold: true},   // Purple function
		TokenConstant:     TokenStyle{Foreground: "#0550ae", Bold: true},   // Blue constant / boolean
		TokenBuiltin:      TokenStyle{Foreground: "#0550ae"},               // Blue builtin
		TokenString:       TokenStyle{Foreground: "#0a3069"},               // Dark blue string
		TokenStringEscape: TokenStyle{Foreground: "#0550ae", Bold: true},   // Bright escape
		TokenNumber:       TokenStyle{Foreground: "#0550ae"},               // Blue number
		TokenComment:      TokenStyle{Foreground: "#6e7781", Italic: true}, // Gray italic comment
		TokenOperator:     TokenStyle{Foreground: "#cf222e"},               // Red operator
		TokenPunctuation:  TokenStyle{Foreground: "#57606a"},               // Muted punctuation
		TokenPreprocessor: TokenStyle{Foreground: "#8250df", Bold: true},   // Purple directive
		TokenTag:          TokenStyle{Foreground: "#116329", Bold: true},   // Green tag
		TokenAttribute:    TokenStyle{Foreground: "#953800"},               // Orange attribute
	}
}

// DarkTheme returns GitHub Dark / One Dark inspired syntax highlighting styles.
func DarkTheme() ThemeStyles {
	return ThemeStyles{
		TokenText:         TokenStyle{Foreground: "#c9d1d9"},
		TokenKeyword:      TokenStyle{Foreground: "#ff7b72", Bold: true},   // Coral keyword
		TokenTypeIdent:    TokenStyle{Foreground: "#ffa657", Bold: true},   // Orange type
		TokenFunction:     TokenStyle{Foreground: "#d2a8ff", Bold: true},   // Lavender function
		TokenConstant:     TokenStyle{Foreground: "#79c0ff", Bold: true},   // Light blue constant
		TokenBuiltin:      TokenStyle{Foreground: "#79c0ff"},               // Light blue builtin
		TokenString:       TokenStyle{Foreground: "#a5d6ff"},               // Soft blue string
		TokenStringEscape: TokenStyle{Foreground: "#79c0ff", Bold: true},   // Bright escape
		TokenNumber:       TokenStyle{Foreground: "#79c0ff"},               // Light blue number
		TokenComment:      TokenStyle{Foreground: "#8b949e", Italic: true}, // Slate gray italic comment
		TokenOperator:     TokenStyle{Foreground: "#ff7b72"},               // Coral operator
		TokenPunctuation:  TokenStyle{Foreground: "#8b949e"},               // Muted punctuation
		TokenPreprocessor: TokenStyle{Foreground: "#d2a8ff", Bold: true},   // Lavender directive
		TokenTag:          TokenStyle{Foreground: "#7ee787", Bold: true},   // Emerald tag
		TokenAttribute:    TokenStyle{Foreground: "#ffa657"},               // Orange attribute
	}
}
