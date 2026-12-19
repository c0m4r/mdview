package syntax

import (
	"math/rand"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestHighlightGo(t *testing.T) {
	code := `package main
import "fmt"

func SafeWorker(id int) string {
	val := true
	// greeting
	return "Hello\nWorld"
}`

	tokens := Highlight(code, "go")
	if len(tokens) == 0 {
		t.Fatalf("expected tokens, got none")
	}

	foundPkg := false
	foundFunc := false
	foundFuncName := false
	foundConst := false
	foundEscape := false

	for _, tok := range tokens {
		switch tok.Type {
		case TokenKeyword:
			if tok.Value == "package" {
				foundPkg = true
			}
			if tok.Value == "func" {
				foundFunc = true
			}
		case TokenFunction:
			if tok.Value == "SafeWorker" {
				foundFuncName = true
			}
		case TokenConstant:
			if tok.Value == "true" {
				foundConst = true
			}
		case TokenStringEscape:
			if tok.Value == `\n` {
				foundEscape = true
			}
		}
	}

	if !foundPkg {
		t.Errorf("expected keyword 'package'")
	}
	if !foundFunc {
		t.Errorf("expected keyword 'func'")
	}
	if !foundFuncName {
		t.Errorf("expected function 'SafeWorker'")
	}
	if !foundConst {
		t.Errorf("expected constant 'true'")
	}
	if !foundEscape {
		t.Errorf("expected string escape '\\n'")
	}
}

func TestHighlightHTML(t *testing.T) {
	code := `<div class="container" id="main"><!-- comment -->Hello</div>`
	tokens := Highlight(code, "html")

	foundTag := false
	foundAttr := false
	foundComment := false

	for _, tok := range tokens {
		if tok.Type == TokenTag && tok.Value == "<div" {
			foundTag = true
		}
		if tok.Type == TokenAttribute && tok.Value == "class" {
			foundAttr = true
		}
		if tok.Type == TokenComment && tok.Value == "<!-- comment -->" {
			foundComment = true
		}
	}

	if !foundTag {
		t.Errorf("expected TokenTag '<div'")
	}
	if !foundAttr {
		t.Errorf("expected TokenAttribute 'class'")
	}
	if !foundComment {
		t.Errorf("expected TokenComment")
	}
}

func TestHighlightCSS(t *testing.T) {
	code := `.header { color: #ffffff; margin: 10px; }`
	tokens := Highlight(code, "css")

	foundSelector := false
	foundProp := false
	foundColor := false

	for _, tok := range tokens {
		if tok.Type == TokenFunction && tok.Value == ".header" {
			foundSelector = true
		}
		if tok.Type == TokenAttribute && tok.Value == "color" {
			foundProp = true
		}
		if tok.Type == TokenNumber && tok.Value == "#ffffff" {
			foundColor = true
		}
	}

	if !foundSelector {
		t.Errorf("expected selector '.header'")
	}
	if !foundProp {
		t.Errorf("expected property 'color'")
	}
	if !foundColor {
		t.Errorf("expected color 'ffffff'")
	}
}

func TestHighlightYAML(t *testing.T) {
	code := `name: mdview
secure: true
items:
  - first`
	tokens := Highlight(code, "yaml")

	foundKey := false
	foundBool := false
	foundDash := false

	for _, tok := range tokens {
		if tok.Type == TokenTypeIdent && tok.Value == "name" {
			foundKey = true
		}
		if tok.Type == TokenConstant && tok.Value == "true" {
			foundBool = true
		}
		if tok.Type == TokenOperator && tok.Value == "-" {
			foundDash = true
		}
	}

	if !foundKey {
		t.Errorf("expected YAML key 'name'")
	}
	if !foundBool {
		t.Errorf("expected YAML boolean 'true'")
	}
	if !foundDash {
		t.Errorf("expected YAML list dash '-'")
	}
}

func TestHighlightDockerfile(t *testing.T) {
	code := `FROM golang:1.27
WORKDIR /app
COPY . .
RUN go build`

	tokens := Highlight(code, "dockerfile")

	foundFrom := false
	foundWorkdir := false

	for _, tok := range tokens {
		if tok.Type == TokenKeyword && tok.Value == "FROM" {
			foundFrom = true
		}
		if tok.Type == TokenKeyword && tok.Value == "WORKDIR" {
			foundWorkdir = true
		}
	}

	if !foundFrom {
		t.Errorf("expected Docker command 'FROM'")
	}
	if !foundWorkdir {
		t.Errorf("expected Docker command 'WORKDIR'")
	}
}

var allLanguages = []string{
	"go", "python", "c", "cpp", "rust", "js", "ts", "java", "kotlin", "bash", "sql",
	"diff", "json", "html", "xml", "css", "scss", "yaml", "toml", "ini", "dockerfile",
	"makefile", "markdown", "unknown", "",
}

func joinTokens(toks []Token) string {
	var b strings.Builder
	for _, t := range toks {
		b.WriteString(t.Value)
	}
	return b.String()
}

// The renderer relies on the tokens adding up to exactly the input, and a
// lexer that stops advancing would hang the UI. Check both on tricky and
// random input for every language.
func TestHighlightPreservesTextAndTerminates(t *testing.T) {
	inputs := []string{
		"key: true  \n  - item\t\n\t-\tx\nk:\t'v'  ",
		"a = true  \n[sec]  \n# c\nb = \"x\"\t",
		"\"\\u\" '\\x' \"\\uZZZZ\" \"\\U0001F600\" `raw\nstr` \"\"\"tri\nple\"\"\"",
		"#$.0;>:/})@ .5 0x 1e+ 1e",
		"$@U9/<[.=_=@'*\t`\"",
		"FROM  x\n  RUN y\n# c",
		"x := 1\ntarget: dep\n\tcmd",
		"<a b=\"c\" d='e' f=g/><!-- x --></a><!-- open",
		".a { color: #fff; } @media x { }",
		"{\"a\": [1, -2.5e3, true, null]}",
		"/* unterminated",
		"\"unterminated\nnext",
		"\u017c\u00f3\u0142\u0107 \u65e5\u672c \U0001F680 \x00 \t",
	}
	r := rand.New(rand.NewSource(42))
	alphabet := []rune("abcxyzFROM \t\n\"'`\\/*#-<>=:;{}[]()@.$09_uUeE+\u0416\U0001F680")
	for i := 0; i < 2000; i++ {
		var b strings.Builder
		for j := r.Intn(80); j > 0; j-- {
			b.WriteRune(alphabet[r.Intn(len(alphabet))])
		}
		inputs = append(inputs, b.String())
	}
	for _, lang := range allLanguages {
		for _, in := range inputs {
			done := make(chan string, 1)
			go func() { done <- joinTokens(Highlight(in, lang)) }()
			select {
			case got := <-done:
				if got != in {
					t.Fatalf("%s: tokens do not add up to the input\n in:  %q\n out: %q", lang, in, got)
				}
			case <-time.After(2 * time.Second):
				t.Fatalf("%s: Highlight does not terminate on %q", lang, in)
			}
		}
	}
}

func FuzzHighlight(f *testing.F) {
	f.Add("func main() { x := \"a\\n\" }", "go")
	f.Add("<a href='x'>y</a>", "html")
	f.Add("k: v", "yaml")
	f.Fuzz(func(t *testing.T, code, lang string) {
		if !utf8.ValidString(code) {
			t.Skip("documents are always valid UTF-8 by the time they are highlighted")
		}
		if got := joinTokens(Highlight(code, lang)); got != code {
			t.Fatalf("tokens do not add up to the input: %q -> %q", code, got)
		}
	})
}

func TestHighlightSampleDocument(t *testing.T) {
	data, err := os.ReadFile("../../testdata/sample.md")
	if err != nil {
		t.Fatal(err)
	}
	var block []string
	lang, in := "", false
	for _, line := range strings.Split(string(data), "\n") {
		switch {
		case strings.HasPrefix(line, "```") && !in:
			in, lang, block = true, strings.TrimSpace(strings.TrimPrefix(line, "```")), nil
		case strings.HasPrefix(line, "```"):
			in = false
			code := strings.Join(block, "\n")
			if got := joinTokens(Highlight(code, lang)); got != code {
				t.Errorf("%s block changed by highlighting", lang)
			}
		case in:
			block = append(block, line)
		}
	}
}
