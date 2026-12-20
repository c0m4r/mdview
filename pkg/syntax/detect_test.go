package syntax

import "testing"

func TestFileLanguage(t *testing.T) {
	for _, tc := range []struct{ name, content, want string }{
		{"/home/u/run.sh", "", "sh"},
		{"build.BASH", "", "bash"},
		{"main.go", "", "go"},
		{"lib.rs", "", "rust"},
		{"app.tsx", "", "tsx"},
		{"x.hpp", "", "cpp"},
		{"q.sql", "", "sql"},
		{"cfg.yml", "", "yaml"},
		{"mdview.desktop", "", "ini"},
		{"fix.patch", "", "diff"},
		{"/src/Makefile", "", "makefile"},
		{"rules.mk", "", "makefile"},
		{"Dockerfile.dev", "", "dockerfile"},
		{"PKGBUILD", "", "bash"},
		{".bashrc", "", "bash"},
		// No telling name: the "#!" line decides.
		{"deploy", "#!/bin/bash\necho hi\n", "bash"},
		{"tool", "#!/usr/bin/env python3\n", "python"},
		{"tool", "#!/usr/bin/env python3.12", "python"},
		{"srv", "#! /usr/bin/env -S deno run --allow-net\n", "javascript"},
		{"x.cgi", "#!/usr/bin/env LC_ALL=C sh\n", "sh"},
		{"rules", "#!/usr/bin/make -f\n", "makefile"},
		{"script.unknownext", "#!/bin/zsh\n", "zsh"},
		// Documents stay Markdown, even with a "#!" line.
		{"README.md", "#!/bin/bash\n", ""},
		{"notes.txt", "#!/bin/sh\n", ""},
		{"README", "# Title\n", ""},
		{"LICENSE", "MIT License\n", ""},
		// Interpreters and languages Highlight does not know.
		{"x.pl", "#!/usr/bin/perl\n", ""},
		{"t", "#!/usr/bin/env\n", ""},
		{"t", "#!\n", ""},
		{"t", "", ""},
	} {
		if got := FileLanguage(tc.name, tc.content); got != tc.want {
			t.Errorf("FileLanguage(%q, %q) = %q, want %q", tc.name, tc.content, got, tc.want)
		}
	}
}

// Every language FileLanguage can answer must be one Highlight knows, or the
// file would be shown as an unhighlighted code block.
func TestFileLanguagesAreHighlighted(t *testing.T) {
	var langs []string
	for _, m := range []map[string]string{fileNames, extensions, interpreters} {
		for _, lang := range m {
			langs = append(langs, lang)
		}
	}
	langs = append(langs, "dockerfile") // Dockerfile.* and Containerfile.*
	for _, lang := range langs {
		if lexers[lang] == nil && GetLanguageDef(lang) == nil {
			t.Errorf("Highlight does not know %q", lang)
		}
	}
}
