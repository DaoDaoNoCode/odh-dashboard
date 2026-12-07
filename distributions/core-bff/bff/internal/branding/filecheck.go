package branding

// RHAISTRAT-3163 POC: mirrors per-file checks from the operator (checkBrandingAsset in
// dashboard-operator/internal/controller/branding.go), so bad uploads fail here instead of
// reaching the cluster.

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
	// MaxTotalBytes upper bound on summed size of every file in a single brand.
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
