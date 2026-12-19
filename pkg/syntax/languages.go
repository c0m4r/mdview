package syntax

import (
	"strings"
)

// LanguageDef defines language-specific keywords and syntax characteristics.
type LanguageDef struct {
	Name            string
	Keywords        map[string]bool
	Types           map[string]bool
	Constants       map[string]bool
	Builtins        map[string]bool
	LineComment     string
	BlockCommentBeg string
	BlockCommentEnd string
	StringDelims    []rune
	SupportsRawStr  bool
	Preprocessor    bool
	DeclaresFunc    []string // e.g. ["func"], ["def"], ["fn"]
}

var (
	goKeywords = map[string]bool{
		"break": true, "case": true, "chan": true, "const": true, "continue": true,
		"default": true, "defer": true, "else": true, "fallthrough": true, "for": true,
		"func": true, "go": true, "goto": true, "if": true, "import": true,
		"interface": true, "map": true, "package": true, "range": true, "return": true,
		"select": true, "struct": true, "switch": true, "type": true, "var": true,
	}
	goTypes = map[string]bool{
		"bool": true, "byte": true, "complex64": true, "complex128": true,
		"error": true, "float32": true, "float64": true, "int": true, "int8": true,
		"int16": true, "int32": true, "int64": true, "rune": true, "string": true,
		"uint": true, "uint8": true, "uint16": true, "uint32": true, "uint64": true,
		"uintptr": true, "any": true, "comparable": true,
	}
	goConstants = map[string]bool{
		"true": true, "false": true, "iota": true, "nil": true,
	}
	goBuiltins = map[string]bool{
		"append": true, "cap": true, "close": true, "complex": true, "copy": true,
		"delete": true, "imag": true, "len": true, "make": true, "new": true,
		"panic": true, "print": true, "println": true, "real": true, "recover": true,
		"clear": true, "min": true, "max": true,
	}

	pyKeywords = map[string]bool{
		"and": true, "as": true, "assert": true, "async": true, "await": true,
		"break": true, "class": true, "continue": true, "def": true, "del": true,
		"elif": true, "else": true, "except": true, "finally": true, "for": true,
		"from": true, "global": true, "if": true, "import": true, "in": true,
		"is": true, "lambda": true, "nonlocal": true, "not": true, "or": true,
		"pass": true, "raise": true, "return": true, "try": true, "while": true,
		"with": true, "yield": true, "match": true, "case": true,
	}
	pyTypes = map[string]bool{
		"int": true, "float": true, "str": true, "bool": true, "list": true,
		"dict": true, "set": true, "tuple": true, "bytes": true, "object": true,
		"Optional": true, "Union": true, "Any": true, "List": true, "Dict": true,
	}
	pyConstants = map[string]bool{
		"True": true, "False": true, "None": true, "self": true, "cls": true,
	}
	pyBuiltins = map[string]bool{
		"print": true, "len": true, "range": true, "enumerate": true, "zip": true,
		"open": true, "isinstance": true, "issubclass": true, "type": true,
		"map": true, "filter": true, "sum": true, "min": true, "max": true,
		"super": true, "repr": true, "getattr": true, "setattr": true, "hasattr": true,
	}

	cKeywords = map[string]bool{
		"auto": true, "break": true, "case": true, "const": true, "continue": true,
		"default": true, "do": true, "else": true, "enum": true, "extern": true,
		"for": true, "goto": true, "if": true, "inline": true, "register": true,
		"restrict": true, "return": true, "sizeof": true, "static": true,
		"struct": true, "switch": true, "typedef": true, "union": true, "volatile": true,
		"while": true, "class": true, "public": true, "private": true, "protected": true,
		"template": true, "typename": true, "namespace": true, "using": true, "virtual": true,
		"override": true, "final": true, "constexpr": true, "decltype": true, "noexcept": true,
	}
	cTypes = map[string]bool{
		"char": true, "double": true, "float": true, "int": true, "long": true,
		"short": true, "signed": true, "unsigned": true, "void": true, "bool": true,
		"size_t": true, "ssize_t": true, "int8_t": true, "int16_t": true,
		"int32_t": true, "int64_t": true, "uint8_t": true, "uint16_t": true,
		"uint32_t": true, "uint64_t": true, "uintptr_t": true, "std": true,
	}
	cConstants = map[string]bool{
		"NULL": true, "nullptr": true, "true": true, "false": true,
	}

	rustKeywords = map[string]bool{
		"as": true, "async": true, "await": true, "break": true, "const": true,
		"continue": true, "crate": true, "dyn": true, "else": true, "enum": true,
		"extern": true, "fn": true, "for": true, "if": true,
		"impl": true, "in": true, "let": true, "loop": true, "match": true,
		"mod": true, "move": true, "mut": true, "pub": true, "ref": true,
		"return": true, "static": true, "struct": true,
		"super": true, "trait": true, "type": true, "unsafe": true,
		"use": true, "where": true, "while": true,
	}
	rustTypes = map[string]bool{
		"bool": true, "char": true, "str": true, "u8": true, "u16": true, "u32": true,
		"u64": true, "u128": true, "usize": true, "i8": true, "i16": true, "i32": true,
		"i64": true, "i128": true, "isize": true, "f32": true, "f64": true,
		"String": true, "Vec": true, "Option": true, "Result": true, "Box": true,
		"Rc": true, "Arc": true,
	}
	rustConstants = map[string]bool{
		"true": true, "false": true, "Some": true, "None": true, "Ok": true, "Err": true,
		"self": true, "Self": true,
	}

	jsKeywords = map[string]bool{
		"async": true, "await": true, "break": true, "case": true, "catch": true,
		"class": true, "const": true, "continue": true, "debugger": true, "default": true,
		"delete": true, "do": true, "else": true, "export": true, "extends": true,
		"finally": true, "for": true, "function": true, "if": true, "import": true,
		"in": true, "instanceof": true, "let": true, "new": true, "return": true,
		"super": true, "switch": true, "this": true, "throw": true, "try": true,
		"typeof": true, "var": true, "void": true, "while": true, "with": true,
		"yield": true, "interface": true, "type": true, "implements": true, "from": true,
	}
	jsTypes = map[string]bool{
		"string": true, "number": true, "boolean": true, "symbol": true, "any": true,
		"void": true, "never": true, "unknown": true, "Array": true, "Object": true,
		"Promise": true, "Map": true, "Set": true,
	}
	jsConstants = map[string]bool{
		"true": true, "false": true, "null": true, "undefined": true, "NaN": true, "Infinity": true,
	}
	jsBuiltins = map[string]bool{
		"console": true, "window": true, "document": true, "Math": true, "JSON": true,
		"parseInt": true, "parseFloat": true, "setTimeout": true, "clearTimeout": true,
	}

	shKeywords = map[string]bool{
		"if": true, "then": true, "else": true, "elif": true, "fi": true,
		"case": true, "esac": true, "for": true, "while": true, "until": true,
		"do": true, "done": true, "in": true, "function": true, "select": true,
		"time": true, "return": true, "exit": true, "export": true, "local": true,
	}
	shBuiltins = map[string]bool{
		"echo": true, "printf": true, "read": true, "cd": true, "pwd": true,
		"set": true, "unset": true, "test": true, "exec": true, "source": true,
		"sudo": true, "cat": true, "grep": true, "sed": true, "awk": true, "curl": true,
	}

	sqlKeywords = map[string]bool{
		"select": true, "from": true, "where": true, "and": true, "or": true, "not": true,
		"insert": true, "into": true, "values": true, "update": true, "set": true,
		"delete": true, "join": true, "left": true, "right": true, "inner": true,
		"outer": true, "on": true, "group": true, "by": true, "order": true,
		"having": true, "limit": true, "offset": true, "create": true, "table": true,
		"alter": true, "drop": true, "index": true, "as": true, "distinct": true,
		"union": true, "all": true, "in": true, "is": true, "null": true, "like": true,
		"primary": true, "key": true, "foreign": true, "references": true, "cascade": true,
		"exists": true, "between": true, "case": true, "when": true, "then": true, "end": true,
	}
	sqlBuiltins = map[string]bool{
		"count": true, "sum": true, "avg": true, "min": true, "max": true,
		"coalesce": true, "now": true, "concat": true, "upper": true, "lower": true,
	}

	javaKeywords = map[string]bool{
		"abstract": true, "assert": true, "boolean": true, "break": true, "byte": true,
		"case": true, "catch": true, "char": true, "class": true, "const": true,
		"continue": true, "default": true, "do": true, "double": true, "else": true,
		"enum": true, "extends": true, "final": true, "finally": true, "float": true,
		"for": true, "goto": true, "if": true, "implements": true, "import": true,
		"instanceof": true, "int": true, "interface": true, "long": true, "native": true,
		"new": true, "package": true, "private": true, "protected": true, "public": true,
		"return": true, "short": true, "static": true, "strictfp": true, "super": true,
		"switch": true, "synchronized": true, "this": true, "throw": true, "throws": true,
		"transient": true, "try": true, "void": true, "volatile": true, "while": true,
		"record": true, "yield": true, "var": true, "sealed": true, "permits": true,
	}
	javaConstants = map[string]bool{
		"true": true, "false": true, "null": true,
	}
)

// GetLanguageDef returns the language configuration for a given name/alias.
func GetLanguageDef(lang string) *LanguageDef {
	lang = strings.ToLower(strings.TrimSpace(lang))
	switch lang {
	case "go", "golang":
		return &LanguageDef{
			Name:            "Go",
			Keywords:        goKeywords,
			Types:           goTypes,
			Constants:       goConstants,
			Builtins:        goBuiltins,
			LineComment:     "//",
			BlockCommentBeg: "/*",
			BlockCommentEnd: "*/",
			StringDelims:    []rune{'"', '\''},
			SupportsRawStr:  true,
			DeclaresFunc:    []string{"func"},
		}
	case "python", "py":
		return &LanguageDef{
			Name:         "Python",
			Keywords:     pyKeywords,
			Types:        pyTypes,
			Constants:    pyConstants,
			Builtins:     pyBuiltins,
			LineComment:  "#",
			StringDelims: []rune{'"', '\''},
			Preprocessor: true,
			DeclaresFunc: []string{"def"},
		}
	case "c", "cpp", "c++", "cxx", "h", "hpp":
		return &LanguageDef{
			Name:            "C/C++",
			Keywords:        cKeywords,
			Types:           cTypes,
			Constants:       cConstants,
			LineComment:     "//",
			BlockCommentBeg: "/*",
			BlockCommentEnd: "*/",
			StringDelims:    []rune{'"', '\''},
			Preprocessor:    true,
		}
	case "rust", "rs":
		return &LanguageDef{
			Name:            "Rust",
			Keywords:        rustKeywords,
			Types:           rustTypes,
			Constants:       rustConstants,
			LineComment:     "//",
			BlockCommentBeg: "/*",
			BlockCommentEnd: "*/",
			StringDelims:    []rune{'"'},
			Preprocessor:    true,
			DeclaresFunc:    []string{"fn"},
		}
	case "javascript", "js", "typescript", "ts", "jsx", "tsx":
		return &LanguageDef{
			Name:            "JavaScript/TypeScript",
			Keywords:        jsKeywords,
			Types:           jsTypes,
			Constants:       jsConstants,
			Builtins:        jsBuiltins,
			LineComment:     "//",
			BlockCommentBeg: "/*",
			BlockCommentEnd: "*/",
			StringDelims:    []rune{'"', '\'', '`'},
			DeclaresFunc:    []string{"function"},
		}
	case "java", "kotlin", "kt", "scala":
		return &LanguageDef{
			Name:            "Java",
			Keywords:        javaKeywords,
			Constants:       javaConstants,
			LineComment:     "//",
			BlockCommentBeg: "/*",
			BlockCommentEnd: "*/",
			StringDelims:    []rune{'"', '\''},
			Preprocessor:    true, // for @Annotations
		}
	case "bash", "sh", "zsh", "shell":
		return &LanguageDef{
			Name:         "Shell",
			Keywords:     shKeywords,
			Builtins:     shBuiltins,
			LineComment:  "#",
			StringDelims: []rune{'"', '\''},
		}
	case "sql":
		return &LanguageDef{
			Name:            "SQL",
			Keywords:        sqlKeywords,
			Builtins:        sqlBuiltins,
			LineComment:     "--",
			BlockCommentBeg: "/*",
			BlockCommentEnd: "*/",
			StringDelims:    []rune{'\'', '"'},
		}
	default:
		return nil
	}
}
