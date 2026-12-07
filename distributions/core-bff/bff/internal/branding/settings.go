package branding

// RHAISTRAT-3163 POC: documents ConfigMap key expectations for admin branding settings
// (dashboard-branding-settings) and validation core-bff applies before persisting. The
// dashboard operator consumes identical keys and re-validates; both sides must stay in sync.

import (
	"errors"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxNameRunes caps product or portal name length after whitespace is trimmed.
	MaxNameRunes = 64
	// MaxAboutTextRunes caps about-text length.
	MaxAboutTextRunes = 1000
)

// Slot marks a single on-disk brand asset. FormName is how the slot appears in the admin API
// (multipart field name and files map key in responses); Base is the ConfigMap entry stem without
// a file extension.
type Slot struct {
	FormName   string
	Base       string
	Extensions []string
	Favicon    bool
}

// Slots enumerates all file slots in UI order.
var Slots = []Slot{
	{FormName: "logoLight", Base: "logo-light", Extensions: []string{".svg", ".png"}},
	{FormName: "logoDark", Base: "logo-dark", Extensions: []string{".svg", ".png"}},
	{FormName: "favicon", Base: "favicon", Extensions: []string{".svg", ".png", ".ico"}, Favicon: true},
	{FormName: "portalLogoLight", Base: "portal-logo-light", Extensions: []string{".svg", ".png"}},
	{FormName: "portalLogoDark", Base: "portal-logo-dark", Extensions: []string{".svg", ".png"}},
	{FormName: "portalFavicon", Base: "portal-favicon", Extensions: []string{".svg", ".png", ".ico"}, Favicon: true},
}

// SlotByFormName looks up the slot whose admin API name matches name.
func SlotByFormName(name string) (Slot, bool) {
	for _, s := range Slots {
		if s.FormName == name {
			return s, true
		}
	}
	return Slot{}, false
}

// SlotForKey maps a ConfigMap key to its slot when key matches one of that slot's permitted
// filenames.
func SlotForKey(key string) (Slot, bool) {
	for _, s := range Slots {
		if s.Accepts(key) {
			return s, true
		}
	}
	return Slot{}, false
}

// Key builds the ConfigMap key for this slot using ext (".svg", ".png", or ".ico").
func (s Slot) Key(ext string) string { return s.Base + ext }

// Accepts is true when key matches any filename this slot permits.
func (s Slot) Accepts(key string) bool {
	for _, ext := range s.Extensions {
		if key == s.Key(ext) {
			return true
		}
	}
	return false
}

// ExtensionFor yields a lower-case extension from fileName when this slot permits that type.
// The basename portion of fileName is discarded; only its suffix matters.
func (s Slot) ExtensionFor(fileName string) (string, bool) {
	ext := strings.ToLower(path.Ext(fileName))
	for _, allowed := range s.Extensions {
		if ext == allowed {
			return ext, true
		}
	}
	return "", false
}

// ContentTypeFor maps a branding asset filename to an approved Content-Type.
func ContentTypeFor(name string) (string, bool) {
	ct, ok := contentTypes[strings.ToLower(path.Ext(name))]
	return ct, ok
}

// CheckName and CheckAboutText expose these errors. Message strings are stable and omit the
// user-supplied value, so UIs can surface them safely.
var (
	ErrNameEmpty       = errors.New("must not be empty")
	ErrNameTooLong     = errors.New("must be at most 64 characters")
	ErrNameCharacters  = errors.New("must not contain <, > or control characters")
	ErrAboutTooLong    = errors.New("must be at most 1,000 characters")
	ErrAboutCharacters = errors.New("must not contain control characters other than newline and tab")
	ErrNotUTF8         = errors.New("must be valid UTF-8 text")
)

// CheckName strips edges from a product or portal name and validates it. Blank input yields
// ErrNameEmpty; whether a name is required is left to the caller.
func CheckName(raw string) (string, error) {
	if !utf8.ValidString(raw) {
		return "", ErrNotUTF8
	}
	name := strings.TrimSpace(raw)
	switch {
	case name == "":
		return "", ErrNameEmpty
	case utf8.RuneCountInString(name) > MaxNameRunes:
		return "", ErrNameTooLong
	case strings.ContainsFunc(name, func(r rune) bool { return r == '<' || r == '>' || unicode.IsControl(r) }):
		return "", ErrNameCharacters
	}
	return name, nil
}

// CheckAboutText collapses CRLF to LF (typical for browser form posts), drops trailing whitespace
// and validates content. Treat input as literal text—no layer interprets it as markup. The
// dashboard operator applies the same rule (checkBrandingAboutText); keep the two identical.
func CheckAboutText(raw string) (string, error) {
	if !utf8.ValidString(raw) {
		return "", ErrNotUTF8
	}
	text := strings.TrimRightFunc(strings.ReplaceAll(raw, "\r\n", "\n"), unicode.IsSpace)
	if utf8.RuneCountInString(text) > MaxAboutTextRunes {
		return "", ErrAboutTooLong
	}
	if strings.ContainsFunc(text, func(r rune) bool { return r != '\n' && r != '\t' && unicode.IsControl(r) }) {
		return "", ErrAboutCharacters
	}
	return text, nil
}
