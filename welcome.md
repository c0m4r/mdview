# Welcome to mdview

*A sandboxed, native Markdown viewer for Linux.*

Open a file with **Ctrl+O**, drop one onto this window, or start `mdview file.md`.
Scripts and other source files (`.sh`, `.py`, `.go`, `.yaml`, …) open as highlighted code.
Press **Ctrl+T** for the table of contents and **Ctrl+F** to search.

> [!TIP]
> Turn on **live reload** with <kbd>Ctrl</kbd>+<kbd>Shift</kbd>+<kbd>R</kbd>: the
> page refreshes whenever you save the file in your editor and keeps its place.

## How mdview protects you

- **No web engine.** Documents are drawn as native GTK text. There is no DOM
  and no JavaScript, and raw HTML is never rendered.
- **No network requests.** Images appear as placeholders, so a document cannot
  load tracking pixels.
- **Checked links.** Only `http`, `https`, `mailto`, in-page anchors and local
  documents can be followed. Web links show their real address and ask before
  opening; hovering a link shows its target in the status bar.
- **Kernel sandbox.** On Linux with Landlock, mdview cannot change your files,
  read the hidden files and folders of your home folder (keys, passwords,
  settings), start programs or use the network; on recent kernels it cannot
  reach D-Bus either. The shield button in the header bar shows what is
  active.
- **Bounded work.** Files are limited to 10 MB, and the parser runs in linear
  time, so a hostile document cannot freeze the window.

## What it renders

| Feature | Syntax | Notes |
| :--- | :---: | :--- |
| Headings | `#` … `######`, `===` | with anchors and an outline |
| Emphasis | `*em*` `**strong**` `~~del~~` `==mark==` | nests freely |
| Lists | `-`, `1.`, `- [x]` | nested, task lists |
| Tables | GFM pipes | alignment, escaped `\|` |
| Code | fences and indented blocks | highlighting and a copy button |
| Notes | `[^1]` footnotes, `> [!NOTE]` alerts | GitHub style |

Nested lists keep their structure:

1. First step
   - a detail
     - a finer detail
2. Second step
   - [x] done
   - [ ] still to do

```go
package main

import "fmt"

// Greet returns a friendly message.
func Greet(name string) string {
	return fmt.Sprintf("Hello, %s!", name)
}
```

Footnotes work too.[^sandbox]

[^sandbox]: Run `mdview --sandbox-check` to test the sandbox on your system.

---

<kbd>Ctrl</kbd>+<kbd>+</kbd> and <kbd>Ctrl</kbd>+<kbd>-</kbd> zoom, and
<kbd>Alt</kbd>+<kbd>←</kbd> goes back after following a link.
