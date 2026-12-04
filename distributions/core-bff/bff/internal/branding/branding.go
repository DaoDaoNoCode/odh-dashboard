// Branding here is loaded from a mounted directory for cluster customization and woven into the
// shell index.html for the UI. RHAISTRAT-3163 proof-of-concept; not meant for production use.
//
// On disk the layout looks like this (in-cluster, typically the generated ConfigMap `dashboard-branding`):
// `branding.json` alongside asset files referenced from that JSON:
//
//	{"name": "Acme AI Cloud",
//	 "logos": {"light": "logo-light.svg", "dark": "logo-dark.svg"}, "favicon": "favicon.svg"}
//
// Each UI gets its own directory from the operator with only that UI's name, logos, and favicon,
// so core-bff never has to infer which UI it fronts.
//
// Picking the brand per UI and validating files stays with the operator; this code only handles
// presentation. Input is all-or-nothing: missing directory or branding.json makes Load return nil;
// any unusable fragment makes Load error, and the caller falls back to the default page.
package branding

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	// ContractFileName is the JSON contract filename under the branding directory.
	ContractFileName = "branding.json"
	// URLPathSegment is the URL segment for branding asset handlers.
	URLPathSegment = "branding"
)

// contract unmarshaling ignores keys that are not modeled.
type contract struct {
	Name      string `json:"name"`
	AboutText string `json:"aboutText"`
	Logos     struct {
		Light string `json:"light"`
		Dark  string `json:"dark"`
	} `json:"logos"`
	Favicon string `json:"favicon"`
}

// contentTypes limits extensions the operator may emit; mapping is by file suffix.
var contentTypes = map[string]string{
	".svg": "image/svg+xml",
	".png": "image/png",
	".ico": "image/x-icon",
}

// fileNamePattern restricts listed files to simple basenames within the branding directory.
var fileNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

// Asset is one branding file served at <prefix>branding/<Hash>/<Name>.
type Asset struct {
	Name        string
	ContentType string
	Hash        string
	Data        []byte
}

// Brand holds loaded branding; nil *Brand indicates branding was not present.
type Brand struct {
	// Name is what this UI shows as its title.
	Name string
	// AboutText is the plain-text About dialog paragraph; only the dashboard brand carries one.
	AboutText string
	LogoLight *Asset
	LogoDark  *Asset
	Favicon   *Asset
}

// Load ingests branding from dir. (nil, nil) signals absence; any failure means the bundle is
// unusable end-to-end and the caller should serve the default page.
func Load(dir string) (*Brand, error) {
	if dir == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, ContractFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", ContractFileName, err)
	}
	var c contract
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("parse %s: %w", ContractFileName, err)
	}
	if strings.TrimSpace(c.Name) == "" {
		return nil, errors.New("name is required")
	}

	aboutText, err := CheckAboutText(c.AboutText)
	if err != nil {
		return nil, fmt.Errorf("aboutText: %w", err)
	}

	b := &Brand{Name: c.Name, AboutText: aboutText}
	for _, f := range []struct {
		field, name string
		into        **Asset
	}{
		{"logos.light", c.Logos.Light, &b.LogoLight},
		{"logos.dark", c.Logos.Dark, &b.LogoDark},
		{"favicon", c.Favicon, &b.Favicon},
	} {
		if f.name == "" {
			continue
		}
		if *f.into, err = loadAsset(dir, f.name); err != nil {
			return nil, fmt.Errorf("%s: %w", f.field, err)
		}
	}
	// Sole theme fallback: when only a light logo exists, dark theme reuses it.
	if b.LogoDark == nil {
		b.LogoDark = b.LogoLight
	}
	return b, nil
}

func loadAsset(dir, name string) (*Asset, error) {
	if !fileNamePattern.MatchString(name) {
		return nil, fmt.Errorf("%q is not a plain file name", name)
	}
	ct, ok := contentTypes[strings.ToLower(filepath.Ext(name))]
	if !ok {
		return nil, fmt.Errorf("%q has an unsupported file type", name)
	}
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return nil, fmt.Errorf("read %q: %w", name, err)
	}
	sum := sha256.Sum256(data)
	return &Asset{Name: name, ContentType: ct, Hash: hex.EncodeToString(sum[:])[:16], Data: data}, nil
}

// Assets builds a unique slice of assets to wire into the static branding route.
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

// Find returns the asset for path "<hash>/<name>" when it matches.
func (b *Brand) Find(hash, name string) *Asset {
	for _, a := range b.Assets() {
		if a.Hash == hash && a.Name == name {
			return a
		}
	}
	return nil
}
