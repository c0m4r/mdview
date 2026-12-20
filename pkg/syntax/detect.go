package syntax

import (
	"path"
	"path/filepath"
	"strings"
)

// fileNames maps the names of files that have no telling extension to the
// language Highlight knows them by.
var fileNames = map[string]string{
	"Makefile": "makefile", "makefile": "makefile", "GNUmakefile": "makefile", "BSDmakefile": "makefile",
	"Dockerfile": "dockerfile", "dockerfile": "dockerfile", "Containerfile": "dockerfile",
	"PKGBUILD": "bash", "APKBUILD": "bash",
	".bashrc": "bash", ".bash_profile": "bash", ".bash_login": "bash", ".bash_logout": "bash",
	".bash_aliases": "bash", ".profile": "sh",
	".zshrc": "zsh", ".zshenv": "zsh", ".zprofile": "zsh", ".zlogin": "zsh", ".zlogout": "zsh",
	".editorconfig": "ini", ".gitconfig": "ini", ".gitmodules": "ini",
	"Cargo.lock": "toml", "Pipfile": "toml",
}

// extensions maps file extensions to the language Highlight knows them by.
var extensions = map[string]string{
	".go": "go",
	".py": "python", ".pyw": "python", ".pyi": "python",
	".c": "c", ".h": "c",
	".cc": "cpp", ".cpp": "cpp", ".cxx": "cpp", ".c++": "cpp",
	".hh": "cpp", ".hpp": "cpp", ".hxx": "cpp", ".h++": "cpp",
	".rs": "rust",
	".js": "javascript", ".mjs": "javascript", ".cjs": "javascript", ".jsx": "jsx",
	".ts": "typescript", ".mts": "typescript", ".cts": "typescript", ".tsx": "tsx",
	".java": "java", ".kt": "kotlin", ".kts": "kotlin", ".scala": "scala",
	".sh": "sh", ".bash": "bash", ".ksh": "sh", ".zsh": "zsh",
	".sql":  "sql",
	".json": "json", ".jsonl": "json", ".geojson": "json", ".webmanifest": "json",
	".html": "html", ".htm": "html", ".xhtml": "html",
	".xml": "xml", ".xsd": "xml", ".xsl": "xml", ".xslt": "xml", ".plist": "xml",
	".rss": "xml", ".atom": "xml", ".svg": "svg",
	".css": "css", ".less": "css", ".scss": "scss",
	".yaml": "yaml", ".yml": "yaml",
	".toml": "toml",
	".ini":  "ini", ".cfg": "ini", ".desktop": "ini",
	".service": "ini", ".socket": "ini", ".timer": "ini", ".mount": "ini", ".target": "ini",
	".diff": "diff", ".patch": "diff",
	".dockerfile": "dockerfile",
	".mk":         "makefile", ".mak": "makefile",
}

// textExtensions are documents mdview reads as Markdown whatever their
// first line says.
var textExtensions = map[string]bool{
	".md": true, ".markdown": true, ".mdown": true, ".mkd": true, ".mkdn": true,
	".mdwn": true, ".mdx": true, ".txt": true, ".text": true,
}

// interpreters maps the program of a "#!" line to a language.
var interpreters = map[string]string{
	"sh": "sh", "dash": "sh", "ash": "sh", "ksh": "sh", "mksh": "sh",
	"bash": "bash", "zsh": "zsh",
	"python": "python", "pypy": "python",
	"node": "javascript", "nodejs": "javascript", "deno": "javascript", "bun": "javascript",
	"ts-node": "typescript",
	"make":    "makefile", "gmake": "makefile",
}

// FileLanguage returns the language of a source file, as Highlight names
// it, from its name or, failing that, from a "#!" first line. It returns ""
// for Markdown and plain text, and for files in languages Highlight does
// not know.
func FileLanguage(name, content string) string {
	base := filepath.Base(name)
	if lang, ok := fileNames[base]; ok {
		return lang
	}
	if strings.HasPrefix(base, "Dockerfile.") || strings.HasPrefix(base, "Containerfile.") {
		return "dockerfile"
	}
	ext := strings.ToLower(filepath.Ext(base))
	if lang, ok := extensions[ext]; ok {
		return lang
	}
	if textExtensions[ext] {
		return ""
	}
	return shebangLanguage(content)
}

// shebangLanguage reads the interpreter of a script from its "#!" line:
// "#!/bin/bash", "#!/usr/bin/env python3", "#!/usr/bin/env -S deno run".
func shebangLanguage(content string) string {
	rest, ok := strings.CutPrefix(content, "#!")
	if !ok {
		return ""
	}
	line, _, _ := strings.Cut(rest, "\n")
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return ""
	}
	prog := path.Base(fields[0])
	if prog == "env" {
		prog = ""
		for _, f := range fields[1:] {
			if !strings.HasPrefix(f, "-") && !strings.Contains(f, "=") {
				prog = path.Base(f)
				break
			}
		}
	}
	// python3, python3.12
	return interpreters[strings.TrimRight(prog, "0123456789.")]
}
