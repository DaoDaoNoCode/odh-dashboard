package controller

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1alpha1 "github.com/opendatahub-io/odh-dashboard/dashboard-operator/api/v1alpha1"
)

func brandingReason(t *testing.T, err error) string {
	t.Helper()
	var be *brandingError
	require.True(t, errors.As(err, &be), "want a brandingError, got %v", err)
	return be.reason
}

func TestCheckBrandingName(t *testing.T) {
	got, err := checkBrandingName("productName", "  Acme AI Cloud  ")
	require.NoError(t, err)
	assert.Equal(t, "Acme AI Cloud", got)

	for _, bad := range []string{"Acme\u0007", "<b>", strings.Repeat("a", brandingMaxNameLength+1)} {
		_, err := checkBrandingName("productName", bad)
		assert.Equal(t, reasonBrandingInvalidName, brandingReason(t, err), bad)
	}
}

func TestCheckBrandingAsset(t *testing.T) {
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><rect/></svg>`)
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0}
	ico := []byte{0, 0, 1, 0, 1}
	assert.NoError(t, checkBrandingAsset("logoLight", "a.svg", svg, false))
	assert.NoError(t, checkBrandingAsset("logoLight", "a.PNG", png, false))
	assert.NoError(t, checkBrandingAsset("favicon", "f.ico", ico, true))

	bad := map[string]struct {
		key     string
		body    []byte
		favicon bool
	}{
		"script":          {"a.svg", []byte(`<svg><script>x</script></svg>`), false},
		"event handler":   {"a.svg", []byte(`<svg onload="x"></svg>`), false},
		"foreign object":  {"a.svg", []byte(`<svg><foreignObject/></svg>`), false},
		"external href":   {"a.svg", []byte(`<svg><image href="https://example.com/a.png"/></svg>`), false},
		"data href":       {"a.svg", []byte(`<svg><image xlink:href="data:image/png;base64,AA"/></svg>`), false},
		"not svg":         {"a.svg", []byte(`hello`), false},
		"not utf-8":       {"a.svg", []byte("<svg>\xff\xfe</svg>"), false},
		"not png":         {"a.png", svg, false},
		"ico as logo":     {"a.ico", ico, false},
		"unknown type":    {"a.gif", svg, false},
		"empty":           {"a.svg", nil, false},
		"too large":       {"a.svg", append([]byte("<svg>"), make([]byte, brandingMaxAssetBytes)...), false},
		"ico not an icon": {"f.ico", png, true},
	}
	for name, c := range bad {
		t.Run(name, func(t *testing.T) {
			err := checkBrandingAsset("logoLight", c.key, c.body, c.favicon)
			assert.Equal(t, reasonBrandingAssetInvalid, brandingReason(t, err))
		})
	}
}

func TestHashBrandingIsStableAndContentSensitive(t *testing.T) {
	a := &renderedBranding{data: map[string]string{"branding.json": `{"name":"A"}`}, binaryData: map[string][]byte{"logo-light.svg": []byte("x"), "favicon.svg": []byte("y")}}
	b := &renderedBranding{data: map[string]string{"branding.json": `{"name":"A"}`}, binaryData: map[string][]byte{"favicon.svg": []byte("y"), "logo-light.svg": []byte("x")}}
	assert.Equal(t, hashBranding(a), hashBranding(b), "map order does not change the hash")
	b.binaryData["favicon.svg"] = []byte("z")
	assert.NotEqual(t, hashBranding(a), hashBranding(b))
}

func TestBrandingSettingsReadsSpec(t *testing.T) {
	d := &v1alpha1.Dashboard{}
	assert.Nil(t, brandingSettings(d))
	d.Spec.Branding = &v1alpha1.BrandingSpec{ProductName: "Acme"}
	assert.Same(t, d.Spec.Branding, brandingSettings(d))
}
