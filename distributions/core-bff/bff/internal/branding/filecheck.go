package branding

// RHAISTRAT-3163 POC: per-file checks for brand files. core-bff runs them on save and again
// on every load of the brand ConfigMap (ParseStored), so a file written past the API is refused too.

import (
	"bytes"
	"fmt"
	"path"
	"strings"
	"unicode/utf8"
)

const (
	// MaxFileBytes upper bound on one branding file.
	MaxFileBytes = 128 * 1024
	// MaxTotalBytes upper bound on summed size of every file in a single brand. An internal
	// guard: uploads and stored files are checked against MaxFileBytes first, and six files of
	// that size come to 768 KiB, so no save or stored brand reaches it.
	MaxTotalBytes = 800 * 1024
)

var (
	pngMagic = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	icoMagic = []byte{0, 0, 1, 0}
)

// CheckFile yields a validation error for a brand file, or nil when valid. Logo slots allow SVG or PNG;
// favicon slots also permit ICO.
func CheckFile(name string, body []byte, favicon bool) error {
	if len(body) == 0 || len(body) > MaxFileBytes {
		return fmt.Errorf("%q must be 1 to %d bytes", name, MaxFileBytes)
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".png":
		if !bytes.HasPrefix(body, pngMagic) {
			return fmt.Errorf("%q is not a PNG file", name)
		}
	case ".ico":
		if !favicon || !bytes.HasPrefix(body, icoMagic) {
			return fmt.Errorf("%q is not an ICO tab icon", name)
		}
	case ".svg":
		if !utf8.Valid(body) {
			return fmt.Errorf("%q is not valid UTF-8 text", name)
		}
		if err := CheckSVG(body); err != nil {
			return fmt.Errorf("%q is not an accepted SVG: %w", name, err)
		}
	default:
		return fmt.Errorf("%q has an unsupported file type", name)
	}
	return nil
}
