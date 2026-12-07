// Package branding maps persisted brand configuration onto what a single UI exposes: display name,
// About copy, logo assets and favicon, plus index.html patched to reference them. RHAISTRAT-3163
// proof of concept; not intended for production.
//
// Each brand occupies its own ConfigMap named dashboard-brand-<brand> in the dashboard
// namespace. Today only `default` is defined. String keys live in data (productName, portalName,
// aboutText); binary payloads use binaryData keyed by each slot's filename (logo-light.svg,
// portal-favicon.ico, ...). Missing or empty ConfigMap data implies no brand—the UIs render
// built-in defaults. core-bff loads the ConfigMap directly, validates via ParseStored, and
// selects fields for its UI through Stored.For.
package branding

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

const (
	// URLPathSegment is the leading segment on the public route for brand files:
	// <publicPath>branding/<brand>/<file>.
	URLPathSegment = "branding"
	// DefaultBrand is the sole brand supported now; future versions might introduce one per org.
	DefaultBrand = "default"
	// ConfigMapPrefix is the fixed prefix for brand ConfigMap names; the suffix is the brand id.
	ConfigMapPrefix = "dashboard-brand-"
	// BrandLabel labels ConfigMaps that hold brand data; the label value equals the brand name.
	BrandLabel = "dashboard.opendatahub.io/brand"
)

// ConfigMapName builds the ConfigMap resource name for the given brand.
func ConfigMapName(brand string) string { return ConfigMapPrefix + brand }

// Known returns true when brand identifies a defined brand; presently only DefaultBrand qualifies.
func Known(brand string) bool { return brand == DefaultBrand }

// UI identifies which front-end core-bff targets; stored brand material is filtered accordingly.
type UI string

const (
	// UINone disables custom branding.
	UINone UI = ""
	// UIDashboard applies to the main dashboard—product title, About blurb, logos, favicon.
	UIDashboard UI = "dashboard"
	// UIPortal covers the MaaS portal—portal title and assets, with dashboard values as fallback.
	UIPortal UI = "portal"
)

// ParseUI validates the --branding-ui flag value.
func ParseUI(value string) (UI, error) {
	switch ui := UI(value); ui {
	case UINone, UIDashboard, UIPortal:
		return ui, nil
	}
	return UINone, fmt.Errorf("must be %q, %q or empty", UIDashboard, UIPortal)
}

// contentTypes pairs allowed brand file suffixes with HTTP Content-Type values for responses.
var contentTypes = map[string]string{
	".svg": "image/svg+xml",
	".png": "image/png",
	".ico": "image/x-icon",
}

// Asset represents a single brand binary exposed at <publicPath>branding/<brand>/<Name>?v=<Hash>.
type Asset struct {
	// Name is the public filename—logo-light, logo-dark, or favicon plus the on-disk extension.
	Name        string
	ContentType string
	// Hash holds the leading 16 hexadecimal characters of SHA-256(Data).
	Hash string
	Data []byte
}

func newAsset(base, ext string, data []byte) *Asset {
	sum := sha256.Sum256(data)
	return &Asset{Name: base + ext, ContentType: contentTypes[ext], Hash: hex.EncodeToString(sum[:])[:16], Data: data}
}

// Brand aggregates what one UI presents for one brand key. nil means stick with stock appearance.
type Brand struct {
	// Key holds the brand identifier (e.g. DefaultBrand) and appears in asset URL paths.
	Key string
	// Name is the human-readable title string for this UI.
	Name string
	// AboutText is plain text for the About modal; populated only when branding the dashboard UI.
	AboutText string
	LogoLight *Asset
	LogoDark  *Asset
	Favicon   *Asset
}

// Assets lists distinct file pointers for this brand (dark logo may alias light).
func (b *Brand) Assets() []*Asset {
	if b == nil {
		return nil
	}
	seen := map[*Asset]bool{}
	var out []*Asset
	for _, a := range []*Asset{b.LogoLight, b.LogoDark, b.Favicon} {
		if a != nil && !seen[a] {
			seen[a] = true
			out = append(out, a)
		}
	}
	return out
}

// FindByName locates the asset whose Name matches, or returns nil.
func (b *Brand) FindByName(name string) *Asset {
	for _, a := range b.Assets() {
		if a.Name == name {
			return a
		}
	}
	return nil
}
