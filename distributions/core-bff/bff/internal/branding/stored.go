package branding

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
)

// Text fields in the ConfigMap use the constants below; file entries are keyed by each slot's filename (Slot.Key).
const (
	KeyProductName = "productName"
	KeyPortalName  = "portalName"
	KeyAboutText   = "aboutText"
)

// StoredFile is a single binary asset that belongs to a validated brand record.
type StoredFile struct {
	// Key is the ConfigMap entry name—usually the slot filename including its extension.
	Key  string
	Data []byte
}

// Stored is the parsed brand after ParseStored succeeds. It aggregates shared data; For narrows that to one UI.
type Stored struct {
	ProductName string
	// An empty PortalName means the portal should display ProductName instead.
	PortalName string
	AboutText  string
	// Files indexes assets by slot form name (logoLight, portalFavicon, and similar).
	Files map[string]StoredFile
}

// LoadError records the reason ParseStored rejected a brand. Wording mentions keys and slots only, never
// stored content, so callers can render the message on a page without leaking values.
type LoadError string

func (e LoadError) Error() string { return string(e) }

func refuse(format string, args ...any) error { return LoadError(fmt.Sprintf(format, args...)) }

// ParseStored validates a brand ConfigMap's data and binaryData with the same rules as persistence:
// only recognized keys, at most one file per slot, name and About checks, per-file rules, aggregate size,
// and logo pairing. Wholly empty maps mean no brand—return (nil, nil). The first violation rejects the
// entire brand as a LoadError.
func ParseStored(data map[string]string, binary map[string][]byte) (*Stored, error) {
	if len(data) == 0 && len(binary) == 0 {
		return nil, nil
	}
	keys := make([]string, 0, len(data)+len(binary))
	for k := range data {
		keys = append(keys, k)
	}
	for k := range binary {
		if _, dup := data[k]; !dup {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)

	out := &Stored{Files: map[string]StoredFile{}}
	unknown := 0
	for _, key := range keys {
		switch key {
		case KeyProductName, KeyPortalName, KeyAboutText:
			if _, inBinary := binary[key]; inBinary {
				return nil, refuse("%s must be under data, not binaryData", key)
			}
			continue
		}
		slot, ok := SlotForKey(key)
		if !ok {
			unknown++
			continue
		}
		if prev, taken := out.Files[slot.FormName]; taken {
			return nil, refuse("%s: there are two files, %q and %q; keep one", slot.FormName, prev.Key, key)
		}
		body, ok := binary[key]
		if !ok {
			body = []byte(data[key])
		}
		out.Files[slot.FormName] = StoredFile{Key: key, Data: body}
	}
	if unknown > 0 {
		return nil, refuse("the ConfigMap has %d key(s) that are not brand settings", unknown)
	}

	product, ok := data[KeyProductName]
	if !ok {
		return nil, refuse("%s is missing", KeyProductName)
	}
	var err error
	if out.ProductName, err = CheckName(product); err != nil {
		return nil, refuse("%s: %v", KeyProductName, err)
	}
	if raw := data[KeyPortalName]; strings.TrimSpace(raw) != "" {
		if out.PortalName, err = CheckName(raw); err != nil {
			return nil, refuse("%s: %v", KeyPortalName, err)
		}
	}
	if out.AboutText, err = CheckAboutText(data[KeyAboutText]); err != nil {
		return nil, refuse("%s: %v", KeyAboutText, err)
	}

	total := 0
	for _, slot := range Slots {
		f, ok := out.Files[slot.FormName]
		if !ok {
			continue
		}
		if problem := StoredFileProblem(f.Key, f.Data, slot.Favicon); problem != "" {
			return nil, refuse("%s: the stored file %q is not accepted: %s", slot.FormName, f.Key, problem)
		}
		total += len(f.Data)
	}
	if total > MaxTotalBytes {
		return nil, refuse("the files together are larger than %d bytes (800 KiB)", MaxTotalBytes)
	}
	for _, pair := range LogoPairs {
		_, hasLight := out.Files[pair[0]]
		if _, hasDark := out.Files[pair[1]]; hasDark && !hasLight {
			return nil, refuse("%s: a light logo is required while a dark logo is set", pair[0])
		}
	}
	return out, nil
}

// LogoPairs pairs light-theme and dark-theme logo slots. UIs may show the light asset on dark themes when
// dark is absent, but not vice versa—supplying a dark logo therefore requires the matching light logo.
var LogoPairs = [][2]string{{"logoLight", "logoDark"}, {"portalLogoLight", "portalLogoDark"}}

// StoredFileProblem reports whether key/data/favicon may join a brand, or returns "" when allowed. User-facing
// copy is curated here: raw CheckFile errors are suppressed because SVG failures might echo markup, except
// SVGRefusal, which cites only the violated rule.
func StoredFileProblem(key string, data []byte, favicon bool) string {
	if len(data) == 0 || len(data) > MaxFileBytes {
		return fmt.Sprintf("it must be 1 to %d bytes (128 KiB)", MaxFileBytes)
	}
	err := CheckFile(key, data, favicon)
	if err == nil {
		return ""
	}
	var refusal SVGRefusal
	if errors.As(err, &refusal) {
		return "it is not an accepted SVG: " + string(refusal)
	}
	switch strings.ToLower(path.Ext(key)) {
	case ".png":
		return "it is not a PNG image"
	case ".ico":
		return "it is not an ICO icon"
	default:
		return "it is not an accepted SVG (logos may not contain scripts, event handlers, external references or style blocks)"
	}
}

// For builds the Brand view that ui consumes under key. Dashboard: product name, About, dashboard logos, tab
// icon. Portal: portal name or product name, no About, portal logos when any portal logo exists (otherwise
// dashboard logos), portal favicon when present (otherwise dashboard). Missing dark logos fall back to light on
// dark themes. nil Stored or UINone yields no brand.
func (s *Stored) For(ui UI, key string) *Brand {
	if s == nil || ui == UINone {
		return nil
	}
	b := &Brand{Key: key}
	light, dark, favicon := "logoLight", "logoDark", "favicon"
	switch ui {
	case UIDashboard:
		b.Name, b.AboutText = s.ProductName, s.AboutText
	case UIPortal:
		b.Name = s.PortalName
		if b.Name == "" {
			b.Name = s.ProductName
		}
		if s.has("portalLogoLight") || s.has("portalLogoDark") {
			light, dark = "portalLogoLight", "portalLogoDark"
		}
		if s.has("portalFavicon") {
			favicon = "portalFavicon"
		}
	}
	b.LogoLight = s.asset("logo-light", light)
	b.LogoDark = s.asset("logo-dark", dark)
	b.Favicon = s.asset("favicon", favicon)
	if b.LogoDark == nil {
		b.LogoDark = b.LogoLight
	}
	return b
}

func (s *Stored) has(slot string) bool {
	_, ok := s.Files[slot]
	return ok
}

func (s *Stored) asset(base, slot string) *Asset {
	f, ok := s.Files[slot]
	if !ok {
		return nil
	}
	return newAsset(base, strings.ToLower(path.Ext(f.Key)), f.Data)
}
