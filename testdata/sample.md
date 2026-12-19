# Advanced Markdown Test Document
*Demonstrating Enhanced Parser and Multi-Language Syntax Highlighting*

Setext Heading Level 1
======================

Setext Heading Level 2
----------------------

## 1. Inline Enhancements

- **Bold**, *Italic*, ***Bold & Italic***, and ~~Strikethrough~~
- Highlighting: ==important notice== and <mark>marked text</mark>
- Keyboard shortcut styling: Press <kbd>Ctrl</kbd> + <kbd>Shift</kbd> + <kbd>P</kbd> or <kbd>Esc</kbd>
- Subscript and Superscript: H<sub>2</sub>O and E = mc<sup>2</sup>
- HTML Entities: Copyright &copy; 2026 &mdash; All &lt;rights&gt; reserved &trade;&bull;&rarr;
- Footnote reference: Secure parsing in action.[^security-note]

---

## 2. Multi-Language Syntax Highlighting

### Go
```go
package main

import (
    "fmt"
    "time"
)

// WorkerProcess processes jobs concurrently
func WorkerProcess(id int, jobs <-chan string) {
    for job := range jobs {
        fmt.Printf("[Worker %d] Processing: %s (at %v)\n", id, job, time.Now())
    }
}

func main() {
    ch := make(chan string, 5)
    go WorkerProcess(1, ch)
    ch <- "First task\nSecond line"
    close(ch)
}
```

### Rust
```rust
use std::collections::HashMap;

#[derive(Debug, Clone)]
pub struct Session {
    pub token: String,
    pub active: bool,
}

fn validate_session(sess: &Option<Session>) -> Result<bool, &'static str> {
    match sess {
        Some(s) if s.active => Ok(true),
        _ => Err("Invalid session"),
    }
}
```

### HTML / XML / SVG
```html
<!DOCTYPE html>
<html lang="en">
  <head>
    <meta charset="utf-8">
    <title>Secure Markdown</title>
  </head>
  <body>
    <!-- Main UI Container -->
    <div id="app" class="reader-container" data-mode="secure">
      <h1>Hello Web</h1>
    </div>
  </body>
</html>
```

### CSS
```css
/* Dark theme variables */
.reader-container {
    background-color: #0d1117;
    color: #c9d1d9;
    font-size: 14pt;
    margin: 24px auto;
    padding: 12px;
}

h1.title {
    font-weight: bold;
    color: #58a6ff;
}
```

### YAML
```yaml
application: mdview
version: "1.0.0"
environment: production
security:
  landlock: true
  no_new_privs: true
  max_file_size_mb: 10
features:
  - syntax_highlighting
  - full_commonmark
  - dark_mode
```

### Dockerfile
```dockerfile
FROM golang:1.27-alpine AS builder
WORKDIR /src
COPY . .
RUN go build -trimpath -ldflags="-s -w" -o /bin/mdview .

FROM alpine:latest
RUN apk add --no-cache gtk+3.0
COPY --from=builder /bin/mdview /usr/local/bin/mdview
ENTRYPOINT ["/usr/local/bin/mdview"]
```

### Unified Diff
```diff
--- a/config.yaml
+++ b/config.yaml
@@ -1,4 +1,4 @@
 name: mdview
-sandbox: false
+sandbox: true
 version: 1.0.0
```

---

## 3. Tables with Formatting & Escaped Pipes

| Option | Shortcut | Type & Pipe \| Syntax | Status |
| :--- | :---: | :---: | ---: |
| Open File | <kbd>Ctrl+O</kbd> | `OpenFile(path)` | **Ready** |
| Find Text | <kbd>Ctrl+F</kbd> | `Search(query)` | **Active** |
| Zoom In | <kbd>Ctrl++</kbd> | `Zoom(+1)` | **Active** |
| Toggle Theme | Button | `Light \| Dark` | **Active** |

---

## 4. Reference Links

Visit [The Official Go Site][go-url] or read the [Go Documentation][go-docs].

[go-url]: https://golang.org "The Go Programming Language"
[go-docs]: https://golang.org/doc "Documentation"

---

[^security-note]: Verified by Linux Landlock LSM rules and PR_SET_NO_NEW_PRIVS sandboxing.
