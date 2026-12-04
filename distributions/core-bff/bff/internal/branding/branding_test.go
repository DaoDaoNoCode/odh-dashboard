package branding

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const goodSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect width="10" height="10"/></svg>`

func writeBrand(t *testing.T, contract string, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if contract != "" {
		require.NoError(t, os.WriteFile(filepath.Join(dir, ContractFileName), []byte(contract), 0o600))
	}
	for name, body := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600))
	}
	return dir
}

func TestLoadNoBrand(t *testing.T) {
	b, err := Load("")
	require.NoError(t, err)
	assert.Nil(t, b)

	b, err = Load(writeBrand(t, "", nil))
	require.NoError(t, err)
	assert.Nil(t, b, "a directory without branding.json is no brand")
}

func TestLoadSampleBrands(t *testing.T) {
	for dir, name := range map[string]string{
		"testdata/acme/dashboard": "Acme AI Cloud",
		"testdata/acme/portal":    "Acme Model Portal",
	} {
		t.Run(dir, func(t *testing.T) {
			b, err := Load(dir)
			require.NoError(t, err)
			require.NotNil(t, b)
			assert.Equal(t, name, b.Name)
			require.NotNil(t, b.LogoLight)
			require.NotNil(t, b.LogoDark)
			require.NotNil(t, b.Favicon)
			assert.Equal(t, "image/svg+xml", b.Favicon.ContentType)
			assert.Len(t, b.Assets(), 3)
			assert.Len(t, b.LogoLight.Hash, 16)
			assert.Same(t, b.Favicon, b.Find(b.Favicon.Hash, "favicon.svg"))
			assert.Nil(t, b.Find("0000000000000000", "favicon.svg"))
		})
	}

	dashboard, err := Load("testdata/acme/dashboard")
	require.NoError(t, err)
	portal, err := Load("testdata/acme/portal")
	require.NoError(t, err)
	assert.NotEqual(t, dashboard.LogoLight.Hash, portal.LogoLight.Hash, "the sample portal has its own logos")
	assert.NotEqual(t, dashboard.Favicon.Hash, portal.Favicon.Hash, "the sample portal has its own favicon")
}

func TestLoadNameOnly(t *testing.T) {
	b, err := Load(writeBrand(t, `{"name":"Acme AI Cloud"}`, nil))
	require.NoError(t, err)
	assert.Equal(t, "Acme AI Cloud", b.Name)
	assert.Empty(t, b.Assets())
}

func TestLoadAboutText(t *testing.T) {
	b, err := Load(writeBrand(t, `{"name":"Acme","aboutText":"About Acme.\nSecond line.\twith a tab"}`, nil))
	require.NoError(t, err)
	assert.Equal(t, "About Acme.\nSecond line.\twith a tab", b.AboutText)

	b, err = Load(writeBrand(t, `{"name":"Acme"}`, nil))
	require.NoError(t, err)
	assert.Empty(t, b.AboutText, "aboutText is optional")
}

func TestLoadIgnoresUnknownFields(t *testing.T) {
	b, err := Load(writeBrand(t, `{"name":"Acme","colors":{"brand":"#000"}}`, nil))
	require.NoError(t, err)
	assert.Equal(t, "Acme", b.Name)
}

func TestLoadUsesTheLightLogoOnDarkThemes(t *testing.T) {
	b, err := Load(writeBrand(t, `{"name":"Acme","logos":{"light":"l.svg"}}`, map[string]string{"l.svg": goodSVG}))
	require.NoError(t, err)
	assert.Same(t, b.LogoLight, b.LogoDark)
	assert.Len(t, b.Assets(), 1)
}

func TestLoadTakesTheTypeFromTheExtension(t *testing.T) {
	b, err := Load(writeBrand(t, `{"name":"Acme","logos":{"light":"l.PNG"},"favicon":"f.ico"}`,
		map[string]string{"l.PNG": "png bytes", "f.ico": "ico bytes"}))
	require.NoError(t, err)
	assert.Equal(t, "image/png", b.LogoLight.ContentType)
	assert.Equal(t, "image/x-icon", b.Favicon.ContentType)
}

// When any branding input is invalid, the full load fails and the client keeps the default page.
func TestLoadIsAllOrNothing(t *testing.T) {
	files := map[string]string{"l.svg": goodSVG}
	cases := map[string]string{
		"not json":            `{`,
		"no name":             `{"logos":{"light":"l.svg"}}`,
		"blank name":          `{"name":"   "}`,
		"two-UI layout":       `{"productName":"A","portalName":"P"}`,
		"missing file":        `{"name":"A","logos":{"light":"l.svg","dark":"d.svg"}}`,
		"unknown extension":   `{"name":"A","favicon":"f.gif"}`,
		"path outside":        `{"name":"A","favicon":"../favicon.svg"}`,
		"not a plain name":    `{"name":"A","logos":{"light":".hidden.svg"}}`,
		"missing favicon":     `{"name":"A","logos":{"light":"l.svg"},"favicon":"f.svg"}`,
		"dark without a file": `{"name":"A","logos":{"dark":"nope.svg"}}`,
		"aboutText not text":  `{"name":"A","aboutText":7}`,
		"aboutText control":   `{"name":"A","aboutText":"bell\u0007"}`,
	}
	for name, contract := range cases {
		t.Run(name, func(t *testing.T) {
			b, err := Load(writeBrand(t, contract, files))
			assert.Error(t, err)
			assert.Nil(t, b)
		})
	}
}
