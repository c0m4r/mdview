# mdview 🚀

<img src="mdview.png" alt="mdview logo">

**mdview** is a fast, lightweight, and secure native Markdown viewer GUI designed for Linux desktops (GNOME, KDE Plasma, XFCE, Sway, Hyprland, i3, MATE, Cinnamon, etc.), running natively on both **Wayland** and **X11**.

Built in **Go 1.27.1** with **ZERO third-party Go dependencies** and Linux **Landlock LSM sandboxing**.

---

## 🌟 Highlights & Key Features

- **Zero Third-Party Go Dependencies**:
  The `go.mod` file contains **zero** external modules. Immune to supply chain attacks, dependency bloat, and unexpected upstream breakage.
- **Any Linux Desktop (Wayland & X11 Native)**:
  Uses standard Linux GTK3 Cgo bindings directly. Full support for system scaling (HiDPI), font anti-aliasing, Wayland subsurfaces, touchpads, and dark/light system integration.
- **Built-in Advanced Markdown Engine**:
  Linear $O(N)$ parser and AST supporting CommonMark and GitHub Flavored Markdown (GFM):
  - Headings ($H_1$ to $H_6$) and Setext headings (`===` and `---`) with automatic anchor marks
  - Bold, Italic, Bold-Italic, Strikethrough, Highlight (`==text==`), Inline Code
  - Keyboard shortcut tags (`<kbd>Ctrl</kbd>`), Subscript (`<sub>`), Superscript (`<sup>`)
  - Full HTML entity unescaping (`&copy;`, `&mdash;`, `&trade;`, `&bull;`, `&rarr;`, etc.)
  - Reference-style links (`[text][ref]`) and shortcut links (`[ref]`) with definition maps
  - Footnotes (`[^1]` reference and `[^1]: description` definitions)
  - Fenced code blocks with language identifiers and indented code blocks (4 spaces / tab)
  - Blockquotes with indentation levels
  - Nested unordered lists with bullets (`•`, `◦`, `▪`) and ordered lists
  - GFM Task Lists (`[ ]` todo, `[x]` done)
  - GFM Tables with alignment, escaped pipe (`\|`) awareness, inline cell formatting, and Unicode borders
  - Horizontal rules (`---`, `***`, `___`)
  - Clickable links and informative image placeholders
- **Multi-Language Syntax Highlighting & Code Blocks**:
  Built-in lexical highlighters with function detection and string escapes. Every code block is a framed card with a header (language on the left, copy button on the right) and an editor-style gutter of line numbers:
  - **Embedded Copy Button**: The **Copy** button in the header of every code block copies the raw code directly to the clipboard, with temporary **✓ Copied** visual feedback.
  - **Clean Manual Selection**: Line numbers, the header and the bars of block quotes are drawn around the text instead of being part of it, so code selected by hand and copied (`Ctrl + C` or middle-click paste) is exactly the code — no line numbers, no gutter spacing.
  - **Go**, **Python**, **C / C++**, **Rust**, **JavaScript / TypeScript**, **Java / Kotlin**
  - **HTML / XML / SVG**, **CSS / SCSS**, **YAML**, **TOML / INI**, **JSON**
  - **Shell / Bash**, **SQL**, **Dockerfile**, **Makefile**, **Diff / Patch**, **Markdown**
- **Source Files Open as Code**:
  A file in one of the languages above (`deploy.sh`, `main.go`, `config.yaml`, `Makefile`, `Dockerfile`, `PKGBUILD`, …) is shown as a single highlighted code block instead of being read as Markdown. The language comes from the file name or, for scripts without an extension, from the `#!` line (`#!/usr/bin/env python3`). Markdown, `.txt` and other files are rendered as Markdown as before.
- **Table of Contents / Document Outline (Ctrl + T)**:
  Interactive popover menu in the HeaderBar listing all document headings ($H_1$, $H_2$, $H_3$) with click-to-scroll navigation.
- **Live Auto-Reload on File Change (Ctrl + Shift + R)**:
  Real-time file modification watcher. When editing files in Vim, Neovim, VS Code, or Nano, the preview updates automatically upon saving while **preserving your exact scroll position**.
- **Drag & Drop File Loading**:
  Drag markdown files directly from your file manager (Nautilus, Dolphin, Thunar) and drop them onto `mdview` to open instantly.
- **GitHub-Style Alert Callouts**:
  Native support for GitHub-style blockquote alerts: `> [!NOTE]`, `> [!TIP]`, `> [!IMPORTANT]`, `> [!WARNING]`, and `> [!CAUTION]` with distinct icons and colored accent bars.
- **Theme Support**:
  - GitHub-inspired Dark Mode (default)
  - Clean Light Mode
  - Instant theme toggle via HeaderBar button
- **Document Search (Ctrl + F)**:
  - Live in-document search with match counter (`X of Y matches`)
  - Next / Previous match navigation
  - Highlighted search matches
  - `Escape` dismisses search and clears highlights
- **Zoom & Font Scaling**:
  - `Ctrl + +` / `Ctrl + =`: Zoom in
  - `Ctrl + -`: Zoom out
  - `Ctrl + 0`: Reset zoom
- **Document Navigation History**:
  - Back (`Alt + Left`) and Forward (`Alt + Right`) buttons for browsing between linked documents
- **Status Bar**:
  - Live file name and full path
  - File size in KB / MB
  - Word count and estimated reading time
  - Active security and auto-reload status badge

---

## 🔒 Security Architecture & Threat Model

`mdview` is engineered from the ground up to view untrusted markdown documents safely:

### 1. No Browser Engine / Zero Web Attack Surface
Most markdown viewers rely on Electron or WebKitGTK. Browser engines carry millions of lines of code with recurring CVEs, DOM injection risks, CSS exfiltration, tracking pixels, and Cross-Site Scripting (XSS).
`mdview` renders markdown directly into native `GtkTextView` text buffers. There is **no DOM and no JavaScript engine**, and the viewer makes **no network requests**: images are shown as placeholders, and the sandbox below takes network access away altogether. Raw HTML tags are strictly neutralized.

### 2. Process Sandbox (Landlock + seccomp)
On Linux 5.13 and later, `mdview` confines itself with **Landlock** and a **seccomp** filter. Both are set up before the Go runtime and GTK start their first thread, so they cover **every thread** of the process. A bug in the parser, or in a library the viewer uses, is left with this:

| | What the viewer may do |
| :--- | :--- |
| **Read** | System folders (`/usr`, `/etc`, …), `/tmp`, removable media (`/mnt`, `/media`, `/run/media`), the visible files and folders of your home folder, and the folder of every file named on the command line. Nothing else. |
| **Not read** | The hidden files and folders of your home folder: `~/.ssh`, `~/.gnupg`, `~/.config`, `~/.mozilla`, shell histories and so on, and `~/snap`. The only exceptions are the theme, icon and font settings that GTK needs to draw the window. |
| **Write** | Nothing, apart from a private temporary folder that is removed on exit, `/dev/shm` and the dconf runtime folder. Files cannot be created, changed, renamed or deleted anywhere else. |
| **Run programs** | None, apart from GTK's image decoders (glycin), which stay inside the sandbox. |
| **Network** | None. Network sockets cannot be created at all (seccomp); kernels with Landlock ABI 4 (TCP) and ABI 10 (UDP) enforce it a second time. |
| **Other processes** | No D-Bus or other local sockets apart from the display server (Landlock ABI 9+), no signals to other processes (ABI 6+), and no `ptrace`, user namespaces, `io_uring` or `bpf`. |

The shield button in the header bar shows which of these protections are active on your kernel, and `mdview --sandbox-check` tests them from several threads.

What the sandbox does **not** do:
- Folders can be *listed* everywhere in your home folder, because the file dialog needs that. The viewer can therefore see the names of hidden files, but not their contents.
- Hidden files *inside* a visible folder (`~/projects/app/.env`) are readable like the rest of that folder.
- A file named on the command line is always readable. In a hidden folder that covers just the file; elsewhere it covers the file's folder, so that links to the documents next to it work.
- With an X11 display reached over TCP (`ssh -X`) network sockets stay available; Landlock then limits TCP to the display's port where the kernel can (ABI 4+).
- X11 does not isolate applications from each other. Use Wayland if you view documents you do not trust.
- On kernels without Landlock there is no sandbox. `mdview` says so on start and in the status bar.

Two things the viewer needs but must not be able to do itself are done by a small **helper process**, which is forked before the sandbox is applied and checks every request against a fixed policy: handing a confirmed `http`, `https` or `mailto` link to `xdg-open`, and opening a document that lies directly in your home folder (or was named on the command line) after an editor replaced it on save. Landlock ties the permission for a single file to the file, not to its name.

When the viewer starts, the terminal may show this line:

```
WARNING: Glycin running without sandbox. Bubblewrap (bwrap) doesn't work in the environment.
```

This is expected. glycin, the library GTK uses to decode images and icons, normally runs each decoder in a bubblewrap sandbox of its own. bubblewrap needs user namespaces, which the seccomp filter denies (Landlock would not let it set up its mounts either), so glycin runs the decoders directly. They are child processes of the viewer and inherit its Landlock rules, seccomp filter and `PR_SET_NO_NEW_PRIVS`, so they can reach no more than the viewer itself. glycin writes the line straight to the terminal, so the viewer cannot hide it.

GTK settings are not saved under the sandbox either, because dconf saves them over D-Bus: the file dialog does not remember its size or sort order. The viewer hides dconf's warnings about these failed saves.

### 3. Process Hardening (`PR_SET_NO_NEW_PRIVS`)
Enforces `prctl(PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0)`. The application and any child processes are prevented from gaining elevated privileges (e.g. via SUID binaries).

### 4. Hyperlink Defense & Interactive Confirmation
- Dangerous URL schemes (`javascript:`, `data:`, `file:`, `vbscript:`, `shell:`, `php:`) are strictly blocked.
- Relative markdown links (e.g. `[Other Doc](ch2.md)`) are path-validated, canonicalized, and opened safely within the viewer.
- Anchor links (`#heading-id`) smoothly scroll within the document.
- External web URLs (`http://`, `https://`, `mailto:`) **prompt the user with a modal security confirmation dialog** displaying the destination URL. Upon explicit user confirmation, the helper process outside the sandbox passes the URL to `xdg-open` directly—**never** through a shell (`sh -c` is never invoked).

### 5. Memory Bounds & DoS Resistance
- **Max File Size Limit**: 10 MB default limit prevents out-of-memory DoS bombs.
- **File Mode Verification**: Checks `FileInfo.Mode().IsRegular()`. Explicitly refuses to open character/block device files (`/dev/zero`, `/dev/urandom`), FIFOs, pipes, and sockets.
- **Null Byte Detection**: Rejects file paths containing poison null bytes (`\x00`).
- **ReDoS Immunity**: Markdown parsing is linear $O(N)$ with bounded nesting depth, eliminating catastrophic regex backtracking.

---

## ⌨️ Keyboard Shortcuts

| Shortcut | Action |
| :--- | :--- |
| `Ctrl + O` | Open file via native file dialog |
| `Ctrl + R` or `F5` | Reload current document |
| `Ctrl + Shift + R` | Toggle Live Auto-Reload on save |
| `Ctrl + T` | Toggle Document Outline / Table of Contents |
| `Ctrl + F` | Toggle search bar |
| `Enter` (in search) | Next match |
| `Shift + Enter` (in search) | Previous match |
| `Esc` | Close search bar & clear highlights |
| `Ctrl + Shift + C` | Copy raw document markdown |
| `F11` | Toggle Fullscreen |
| `Ctrl + +` or `Ctrl + =` | Zoom in (increase font) |
| `Ctrl + -` | Zoom out (decrease font) |
| `Ctrl + 0` | Reset zoom |
| `Alt + Left` | Navigate back |
| `Alt + Right` | Navigate forward |
| `Ctrl + C` | Copy selected text |
| `Ctrl + Q` or `Ctrl + W` | Quit application |

---

## 🛠️ Building & Running

### Requirements
- **Go**: 1.27.1 (or Go 1.21+ with auto-toolchain)
- **GTK3 development headers**: `libgtk-3-dev` (Debian/Ubuntu) or `gtk3-devel` (Fedora/RHEL) or `gtk3` (Arch Linux)
- **pkg-config**

### Build
```bash
make build
```
Or directly with `go`:
```bash
go build -trimpath -ldflags="-s -w" -o mdview .
```

### Run Tests
```bash
make test
```

### Run
```bash
# View sample or open with welcome document
./mdview

# View a specific markdown file
./mdview /path/to/document.md

# Run with custom sandbox override (if running inside constrained container)
./mdview --no-sandbox /path/to/document.md

# Test what the sandbox enforces on this system
./mdview --sandbox-check
```

### System Installation (Optional)
```bash
sudo make install
```
This installs:
- Binary to `/usr/local/bin/mdview`
- Desktop entry to `/usr/local/share/applications/mdview.desktop`
- Scalable SVG icon to `/usr/local/share/icons/hicolor/scalable/apps/mdview.svg`
