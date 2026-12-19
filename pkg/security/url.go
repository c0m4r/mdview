package security

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"unicode"
)

// URLType describes the category of a validated link.
type URLType int

// Link categories.
const (
	URLTypeUnknown URLType = iota
	URLTypeExternalWeb
	URLTypeMailto
	URLTypeAnchor
	URLTypeRelativeDoc
)

// ValidatedLink is a link target that passed ValidateAndClassifyLink.
type ValidatedLink struct {
	Type        URLType
	Original    string
	Sanitized   string // URL to hand to the browser, or the anchor ID
	Host        string // host of web links, shown to the user before opening
	ResolvedDoc string // absolute path for URLTypeRelativeDoc
	Fragment    string // anchor inside ResolvedDoc, if any
}

// documentExtensions lists the file types mdview opens when a document links
// to another local file. Files without an extension (README, LICENSE) are
// accepted too.
var documentExtensions = map[string]bool{
	".md": true, ".markdown": true, ".mdown": true, ".mkd": true, ".mkdn": true,
	".mdwn": true, ".txt": true, ".text": true,
}

// checkLinkChars rejects control and invisible formatting characters, which
// can smuggle line breaks into arguments or disguise where a link points.
func checkLinkChars(link string) error {
	for _, r := range link {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return errors.New("link contains control or invisible formatting characters")
		}
	}
	return nil
}

// ValidateAndClassifyLink checks an untrusted link target from a document
// located at currentDocPath (empty for the built-in welcome page) and
// classifies it. Only http, https, mailto, in-document anchors and relative
// links to local text documents are accepted.
func ValidateAndClassifyLink(rawLink, currentDocPath string) (*ValidatedLink, error) {
	link := strings.TrimSpace(rawLink)
	if link == "" {
		return nil, errors.New("empty link target")
	}
	if err := checkLinkChars(link); err != nil {
		return nil, err
	}
	if strings.HasPrefix(link, "#") {
		frag := link[1:]
		if dec, err := url.PathUnescape(frag); err == nil {
			frag = dec
		}
		return &ValidatedLink{Type: URLTypeAnchor, Original: rawLink, Sanitized: frag}, nil
	}

	parsed, err := url.Parse(link)
	if err != nil {
		return nil, fmt.Errorf("malformed URL: %w", err)
	}
	switch scheme := strings.ToLower(parsed.Scheme); scheme {
	case "http", "https":
		if parsed.Host == "" {
			return nil, errors.New("web link has no host")
		}
		return &ValidatedLink{Type: URLTypeExternalWeb, Original: rawLink, Sanitized: parsed.String(), Host: parsed.Hostname()}, nil
	case "mailto":
		if parsed.Opaque == "" && parsed.Path == "" {
			return nil, errors.New("mailto link has no address")
		}
		return &ValidatedLink{Type: URLTypeMailto, Original: rawLink, Sanitized: parsed.String()}, nil
	case "":
		// handled below
	default:
		return nil, fmt.Errorf("blocked link scheme %q: only http, https and mailto links can be opened", scheme+":")
	}

	if parsed.Host != "" { // protocol-relative "//host/path"
		parsed.Scheme = "https"
		return &ValidatedLink{Type: URLTypeExternalWeb, Original: rawLink, Sanitized: parsed.String(), Host: parsed.Hostname()}, nil
	}
	if parsed.Path == "" {
		if parsed.Fragment != "" {
			return &ValidatedLink{Type: URLTypeAnchor, Original: rawLink, Sanitized: parsed.Fragment}, nil
		}
		return nil, errors.New("link has no target")
	}
	if currentDocPath == "" {
		return nil, errors.New("relative links can only be followed from a document opened from disk")
	}
	target := parsed.Path
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(currentDocPath), target)
	}
	resolved, err := ValidateFilePath(target)
	if err != nil {
		return nil, fmt.Errorf("invalid link path: %w", err)
	}
	if ext := strings.ToLower(filepath.Ext(resolved)); ext != "" && !documentExtensions[ext] {
		return nil, fmt.Errorf("%q is not a Markdown or text document", filepath.Base(resolved))
	}
	return &ValidatedLink{
		Type:        URLTypeRelativeDoc,
		Original:    rawLink,
		Sanitized:   parsed.Path,
		ResolvedDoc: resolved,
		Fragment:    parsed.Fragment,
	}, nil
}
