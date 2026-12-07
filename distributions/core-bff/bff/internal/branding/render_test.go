package branding

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const portalPage = `<!DOCTYPE html><html lang="en-US"><head><meta charset="utf-8" />` +
	`<title>MaaS Portal</title><script>/* theme */</script>` +
	`<link rel="icon" href="/maas-portal/red-hat-ai-favicon.svg">` +
	`<script defer src="/maas-portal/main.js"></script></head><body><div id="root"></div></body></html>`

const dashboardPage = `<!DOCTYPE html><html><head><title>Red Hat OpenShift AI</title>` +
	`<script id="mf-remotes-json" type="application/json"><?- mfRemotesJson ?></script>` +
	`<link rel="icon" href="/rhoai-favicon.svg"><script defer src="/app.bundle.js"></script></head><body></body></html>`

var pageJSON = regexp.MustCompile(`<script id="branding-json" type="application/json">(.*?)</script>`)

func pageData(t *testing.T, page string) map[string]any {
	t.Helper()
	m := pageJSON.FindStringSubmatch(page)
	require.Len(t, m, 2)
	var data map[string]any
	require.NoError(t, json.Unmarshal([]byte(m[1]), &data))
	return data
}

func TestRenderIndexUnbrandedIsUnchanged(t *testing.T) {
	for _, page := range []string{portalPage, dashboardPage} {
		out, err := RenderIndex([]byte(page), nil)
		require.NoError(t, err)
		assert.Equal(t, page, string(out))
	}
}

func TestPublicPath(t *testing.T) {
	assert.Equal(t, "/maas-portal/", PublicPath([]byte(portalPage)))
	assert.Equal(t, "/", PublicPath([]byte(dashboardPage)))
	assert.Equal(t, "/", PublicPath([]byte(`<html><head></head></html>`)))
}

func TestRenderIndexPortal(t *testing.T) {
	b := loadSample(t, UIPortal)
	out, err := RenderIndex([]byte(portalPage), b)
	require.NoError(t, err)
	page := string(out)

	assert.Contains(t, page, "<title>Acme Model Portal</title>")
	assert.NotContains(t, page, "red-hat-ai-favicon.svg")
	assert.Contains(t, page, `<link rel="icon" href="/maas-portal/branding/default/favicon.svg?v=`+b.Favicon.Hash+`">`)
	assert.Contains(t, page, `<script defer src="/maas-portal/main.js"></script>`, "the bundle tags are kept")
	assert.Less(t, strings.Index(page, "branding-json"), strings.Index(page, "main.js"), "the JSON comes before the bundle")

	assert.Equal(t, map[string]any{
		"appName":   "Acme Model Portal",
		"logoLight": "/maas-portal/branding/default/logo-light.svg?v=" + b.LogoLight.Hash,
		"logoDark":  "/maas-portal/branding/default/logo-dark.svg?v=" + b.LogoDark.Hash,
		"favicon":   "/maas-portal/branding/default/favicon.svg?v=" + b.Favicon.Hash,
	}, pageData(t, page), "the page JSON carries only this UI's name and files; no About text on the portal")
}

func TestRenderIndexDashboardKeepsRemotesPlaceholder(t *testing.T) {
	b := loadSample(t, UIDashboard)
	out, err := RenderIndex([]byte(dashboardPage), b)
	require.NoError(t, err)
	page := string(out)
	assert.Contains(t, page, "<title>Acme AI Cloud</title>")
	assert.Contains(t, page, `<?- mfRemotesJson ?>`)
	assert.Contains(t, page, `href="/branding/default/favicon.svg?v=`+b.Favicon.Hash+`"`)
	assert.Equal(t, map[string]any{
		"appName":   "Acme AI Cloud",
		"aboutText": "Acme AI Cloud is the AI platform for Acme.",
		"logoLight": "/branding/default/logo-light.svg?v=" + b.LogoLight.Hash,
		"logoDark":  "/branding/default/logo-dark.svg?v=" + b.LogoDark.Hash,
		"favicon":   "/branding/default/favicon.svg?v=" + b.Favicon.Hash,
	}, pageData(t, page))
}

// Per UI, exercise PublicPath and favicon substitution on the checked-in built index.html.
func TestRenderIndexBuiltPages(t *testing.T) {
	for _, tc := range []struct {
		file         string
		ui           UI
		publicPath   string
		stockFavicon string
	}{
		{"testdata/pages/portal-index.html", UIPortal, "/maas-portal/", "red-hat-ai-favicon.svg"},
		{"testdata/pages/dashboard-index.html", UIDashboard, "/", "rhoai-favicon.svg"},
	} {
		t.Run(string(tc.ui), func(t *testing.T) {
			built, err := os.ReadFile(tc.file)
			require.NoError(t, err)
			assert.Equal(t, tc.publicPath, PublicPath(built))
			b := loadSample(t, tc.ui)
			out, err := RenderIndex(built, b)
			require.NoError(t, err)
			page := string(out)
			assert.NotContains(t, page, tc.stockFavicon)
			assert.Equal(t, 1, strings.Count(page, `rel="icon"`), "one favicon link")
			assert.Contains(t, page, `<link rel="icon" href="`+tc.publicPath+`branding/default/favicon.svg?v=`+b.Favicon.Hash+`">`)
			assert.Equal(t, tc.publicPath+"branding/default/logo-light.svg?v="+b.LogoLight.Hash, pageData(t, page)["logoLight"])
			assert.Equal(t, 1, strings.Count(page, "<title>"), "one title")
		})
	}
}

func TestRenderIndexEscapesNames(t *testing.T) {
	// Loading blocks angle brackets; names with ampersands or quotes must escape those characters in the output HTML.
	b := &Brand{Name: `Acme & "Sons"`}
	out, err := RenderIndex([]byte(portalPage), b)
	require.NoError(t, err)
	page := string(out)
	assert.Contains(t, page, "<title>Acme &amp; &#34;Sons&#34;</title>")
	m := pageJSON.FindStringSubmatch(page)
	require.Len(t, m, 2)
	assert.NotContains(t, m[1], "&", "an ampersand in the JSON is escaped")
	assert.Equal(t, map[string]any{"appName": `Acme & "Sons"`}, pageData(t, page))
	assert.Contains(t, page, `href="/maas-portal/red-hat-ai-favicon.svg"`, "no brand favicon keeps the default link")
}

func TestRenderIndexAboutTextStaysInert(t *testing.T) {
	about := "About Acme.\n</script><img src=x onerror=alert(1)> & <!-- more"
	b := &Brand{Name: "Acme", AboutText: about}
	out, err := RenderIndex([]byte(dashboardPage), b)
	require.NoError(t, err)
	page := string(out)

	m := pageJSON.FindStringSubmatch(page)
	require.Len(t, m, 2)
	assert.NotContains(t, m[1], "<", "no raw < can close the script element or open a tag")
	assert.NotContains(t, m[1], ">")
	assert.NotContains(t, m[1], "&")
	assert.Equal(t, strings.Count(dashboardPage, "</script>")+1, strings.Count(page, "</script>"),
		"the only added closing tag is the branding script's own")
	assert.NotContains(t, page, "<img")
	assert.Equal(t, map[string]any{"appName": "Acme", "aboutText": about}, pageData(t, page), "the text round-trips unchanged")
}

func TestRenderIndexOmitsEmptyAboutText(t *testing.T) {
	out, err := RenderIndex([]byte(dashboardPage), &Brand{Name: "Acme"})
	require.NoError(t, err)
	assert.NotContains(t, pageData(t, string(out)), "aboutText")
}

func TestRenderIndexWithoutFaviconLinkOrTitle(t *testing.T) {
	b := loadSample(t, UIDashboard)
	out, err := RenderIndex([]byte(`<html><head></head><body></body></html>`), b)
	require.NoError(t, err)
	page := string(out)
	assert.Contains(t, page, "<title>Acme AI Cloud</title>")
	assert.Contains(t, page, `<link rel="icon" href="/branding/default/favicon.svg?v=`)
	assert.Contains(t, page, `id="branding-json"`)
}

func TestRenderIndexHrefBeforeRel(t *testing.T) {
	// Shipped portal and dashboard pages list href before rel on link tags, as HtmlRspackPlugin emits them.
	b := loadSample(t, UIPortal)
	page := `<html><head><title>MaaS Portal</title><link href="/maas-portal/red-hat-ai-favicon.svg" rel="icon"></head></html>`
	assert.Equal(t, "/maas-portal/", PublicPath([]byte(page)))
	out, err := RenderIndex([]byte(page), b)
	require.NoError(t, err)
	assert.NotContains(t, string(out), "red-hat-ai-favicon.svg")
	assert.Contains(t, string(out), `href="/maas-portal/branding/default/favicon.svg?v=`+b.Favicon.Hash+`"`)
}

func TestRenderIndexNameOnly(t *testing.T) {
	s, err := ParseStored(map[string]string{KeyProductName: "Acme"}, nil)
	require.NoError(t, err)
	b := s.For(UIDashboard, DefaultBrand)
	out, err := RenderIndex([]byte(dashboardPage), b)
	require.NoError(t, err)
	page := string(out)
	assert.Contains(t, page, "<title>Acme</title>")
	assert.Contains(t, page, `href="/rhoai-favicon.svg"`, "no brand favicon keeps the built one")
	assert.Equal(t, map[string]any{"appName": "Acme"}, pageData(t, page), "no logo or favicon URLs without files")
}
