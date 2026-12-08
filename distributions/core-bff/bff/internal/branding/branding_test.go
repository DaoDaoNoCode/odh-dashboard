package branding

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const goodSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect width="10" height="10"/></svg>`

var (
	pngFile = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0}
	icoFile = []byte{0, 0, 1, 0, 1}
)

// sampleConfigMap builds the data and binaryData maps for the Acme fixture under testdata/acme.
func sampleConfigMap(t *testing.T) (map[string]string, map[string][]byte) {
	t.Helper()
	data := map[string]string{
		KeyProductName: "Acme AI Cloud",
		KeyPortalName:  "Acme Model Portal",
		KeyAboutText:   "Acme AI Cloud is the AI platform for Acme.",
	}
	files, err := filepath.Glob("testdata/acme/*.svg")
	require.NoError(t, err)
	require.Len(t, files, 6)
	binary := map[string][]byte{}
	for _, f := range files {
		body, err := os.ReadFile(f)
		require.NoError(t, err)
		binary[filepath.Base(f)] = body
	}
	return data, binary
}

func sampleStored(t *testing.T) *Stored {
	t.Helper()
	s, err := ParseStored(sampleConfigMap(t))
	require.NoError(t, err)
	require.NotNil(t, s)
	return s
}

// loadSample materializes the Acme fixture into a Brand for whichever UI you pass in.
func loadSample(t *testing.T, ui UI) *Brand {
	t.Helper()
	b := sampleStored(t).For(ui, DefaultBrand)
	require.NotNil(t, b)
	return b
}

func TestConfigMapNameAndKnown(t *testing.T) {
	assert.Equal(t, "dashboard-brand-default", ConfigMapName(DefaultBrand))
	assert.True(t, Known("default"))
	for _, name := range []string{"", "Default", "acme", "default/x"} {
		assert.False(t, Known(name), name)
	}
}

func TestParseUI(t *testing.T) {
	for _, v := range []string{"", "dashboard", "portal"} {
		ui, err := ParseUI(v)
		require.NoError(t, err)
		assert.Equal(t, UI(v), ui)
	}
	_, err := ParseUI("Dashboard")
	assert.Error(t, err)
}

func TestParseStoredEmptyIsNoBrand(t *testing.T) {
	s, err := ParseStored(nil, nil)
	require.NoError(t, err)
	assert.Nil(t, s)
	s, err = ParseStored(map[string]string{}, map[string][]byte{})
	require.NoError(t, err)
	assert.Nil(t, s)
	assert.Nil(t, s.For(UIDashboard, DefaultBrand))
}

func TestParseStoredSample(t *testing.T) {
	s := sampleStored(t)
	assert.Equal(t, "Acme AI Cloud", s.ProductName)
	assert.Equal(t, "Acme Model Portal", s.PortalName)
	assert.Equal(t, "Acme AI Cloud is the AI platform for Acme.", s.AboutText)
	assert.Len(t, s.Files, 6)
	assert.Equal(t, "portal-favicon.svg", s.Files["portalFavicon"].Key)
}

func TestForDashboard(t *testing.T) {
	b := loadSample(t, UIDashboard)
	assert.Equal(t, DefaultBrand, b.Key)
	assert.Equal(t, "Acme AI Cloud", b.Name)
	assert.Equal(t, "Acme AI Cloud is the AI platform for Acme.", b.AboutText)
	require.NotNil(t, b.LogoLight)
	require.NotNil(t, b.LogoDark)
	require.NotNil(t, b.Favicon)
	assert.Equal(t, "logo-light.svg", b.LogoLight.Name)
	assert.Equal(t, "logo-dark.svg", b.LogoDark.Name)
	assert.Equal(t, "favicon.svg", b.Favicon.Name)
	assert.Equal(t, "image/svg+xml", b.Favicon.ContentType)
	assert.Len(t, b.LogoLight.Hash, 16)
	assert.Len(t, b.Assets(), 3)
	assert.Same(t, b.Favicon, b.FindByName("favicon.svg"))
	assert.Nil(t, b.FindByName("favicon.png"))
	assert.Nil(t, b.FindByName("portal-favicon.svg"), "served names do not carry the slot prefix")
}

func TestForPortal(t *testing.T) {
	dashboard := loadSample(t, UIDashboard)
	portal := loadSample(t, UIPortal)
	assert.Equal(t, "Acme Model Portal", portal.Name)
	assert.Empty(t, portal.AboutText, "only the dashboard has an About dialog")
	assert.Equal(t, "logo-light.svg", portal.LogoLight.Name, "the portal serves its logo under the same name")
	assert.NotEqual(t, dashboard.LogoLight.Hash, portal.LogoLight.Hash, "the sample portal has its own logos")
	assert.NotEqual(t, dashboard.Favicon.Hash, portal.Favicon.Hash, "the sample portal has its own favicon")
}

func TestForPortalFallsBackToDashboardValues(t *testing.T) {
	s, err := ParseStored(
		map[string]string{KeyProductName: "Acme"},
		map[string][]byte{"logo-light.svg": []byte(goodSVG), "favicon.ico": icoFile},
	)
	require.NoError(t, err)
	dashboard, portal := s.For(UIDashboard, DefaultBrand), s.For(UIPortal, DefaultBrand)
	assert.Equal(t, "Acme", portal.Name, "no portalName means the product name")
	assert.Equal(t, dashboard.LogoLight.Hash, portal.LogoLight.Hash)
	assert.Equal(t, "favicon.ico", portal.Favicon.Name)
	assert.Equal(t, "image/x-icon", portal.Favicon.ContentType)
}

func TestForPortalLogoPairWinsAsAWhole(t *testing.T) {
	s, err := ParseStored(
		map[string]string{KeyProductName: "Acme"},
		map[string][]byte{
			"logo-light.svg":        []byte(goodSVG),
			"logo-dark.svg":         []byte(strings.Replace(goodSVG, `width="10" height="10"/`, `width="9" height="9"/`, 1)),
			"portal-logo-light.png": pngFile,
		},
	)
	require.NoError(t, err)
	portal := s.For(UIPortal, DefaultBrand)
	assert.Equal(t, "logo-light.png", portal.LogoLight.Name)
	assert.Same(t, portal.LogoLight, portal.LogoDark, "a portal light logo alone is used on dark themes too, not the dashboard's dark logo")
	assert.Nil(t, portal.Favicon)
}

func TestForUsesTheLightLogoOnDarkThemes(t *testing.T) {
	s, err := ParseStored(map[string]string{KeyProductName: "Acme"}, map[string][]byte{"logo-light.svg": []byte(goodSVG)})
	require.NoError(t, err)
	b := s.For(UIDashboard, DefaultBrand)
	assert.Same(t, b.LogoLight, b.LogoDark)
	assert.Len(t, b.Assets(), 1)
}

func TestForNameOnly(t *testing.T) {
	s, err := ParseStored(map[string]string{KeyProductName: "Acme"}, nil)
	require.NoError(t, err)
	b := s.For(UIDashboard, DefaultBrand)
	assert.Equal(t, "Acme", b.Name)
	assert.Empty(t, b.Assets())
}

func TestForWithoutAUI(t *testing.T) {
	assert.Nil(t, sampleStored(t).For(UINone, DefaultBrand))
}

func TestParseStoredAcceptsTextFilesUnderData(t *testing.T) {
	s, err := ParseStored(map[string]string{KeyProductName: "Acme", "logo-light.svg": goodSVG}, nil)
	require.NoError(t, err)
	assert.Equal(t, []byte(goodSVG), s.Files["logoLight"].Data)
}

// A single invalid entry rejects the entire brand; errors cite keys and slots but never echo file bytes.
func TestParseStoredRefuses(t *testing.T) {
	svg := []byte(goodSVG)
	cases := map[string]struct {
		data   map[string]string
		binary map[string][]byte
		reason string
	}{
		"no product name":    {map[string]string{KeyPortalName: "P"}, nil, "productName is missing"},
		"blank product name": {map[string]string{KeyProductName: "  "}, nil, "productName:"},
		"bad portal name":    {map[string]string{KeyProductName: "A", KeyPortalName: "<b>"}, nil, "portalName:"},
		"about control char": {map[string]string{KeyProductName: "A", KeyAboutText: "bell\u0007"}, nil, "aboutText:"},
		"unknown key":        {map[string]string{KeyProductName: "A", "colors": "x"}, nil, "1 key(s) that are not brand settings"},
		"text in binaryData": {map[string]string{KeyProductName: "A"}, map[string][]byte{KeyAboutText: []byte("x")}, "aboutText must be under data"},
		"two files one slot": {map[string]string{KeyProductName: "A"}, map[string][]byte{"favicon.svg": svg, "favicon.ico": icoFile}, `favicon: there are two files, "favicon.ico" and "favicon.svg"`},
		"wrong extension":    {map[string]string{KeyProductName: "A"}, map[string][]byte{"logo-light.ico": icoFile}, "not brand settings"},
		"not a png":          {map[string]string{KeyProductName: "A"}, map[string][]byte{"logo-light.png": svg}, "it is not a PNG image"},
		"scripted svg":       {map[string]string{KeyProductName: "A"}, map[string][]byte{"logo-light.svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>secret()</script></svg>`)}, "logoLight: the stored file \"logo-light.svg\" is not accepted: it is not an accepted SVG"},
		"empty file":         {map[string]string{KeyProductName: "A"}, map[string][]byte{"favicon.svg": {}}, "it must be 1 to"},
		"dark without light": {map[string]string{KeyProductName: "A"}, map[string][]byte{"portal-logo-dark.svg": svg}, "portalLogoLight: a light logo is required"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s, err := ParseStored(c.data, c.binary)
			require.Error(t, err)
			assert.Nil(t, s)
			var loadErr LoadError
			require.ErrorAs(t, err, &loadErr)
			assert.Contains(t, err.Error(), c.reason)
			assert.NotContains(t, err.Error(), "secret", "stored content is never quoted")
		})
	}
}
