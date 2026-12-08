package branding

import (
	"encoding/json"
	"html"
	"regexp"
	"strings"
)

// The UI pulls branding from a script tag typed as application/json; PageElementID is the DOM id on that tag.
const PageElementID = "branding-json"

// PageBranding matches what front ends parse out of the document. Asset URLs start with the path under which the
// UI's users reach this core-bff (see PublicPathFor).
type PageBranding struct {
	// AppName is the human-readable product name in chrome and headers.
	AppName string `json:"appName"`
	// AboutText is plain text for the About dialog; front ends render it as text, never as markup.
	AboutText string `json:"aboutText,omitempty"`
	LogoLight string `json:"logoLight,omitempty"`
	LogoDark  string `json:"logoDark,omitempty"`
	Favicon   string `json:"favicon,omitempty"`
	// ETag and Revision name the read API answer the page was rendered from (see Live). Only
	// RenderIndex sets them; the read API's own page object never carries them.
	ETag     string `json:"etag,omitempty"`
	Revision int64  `json:"revision,omitempty"`
}

// Live names the read API answer a page is rendered from: the ETag that answer carries and the
// save count of the stored brand. A page starts its live checks from them, so its first check
// sends If-None-Match and a page rendered from an older brand is not taken for a newer one.
type Live struct {
	ETag     string
	Revision int64
}

var (
	titlePattern   = regexp.MustCompile(`(?is)<title>.*?</title>`)
	faviconPattern = regexp.MustCompile(`(?i)<link\b[^>]*\brel=["']?(?:shortcut )?icon["']?[^>]*>`)
	hrefPattern    = regexp.MustCompile(`(?i)\bhref=("[^"]*"|'[^']*'|[^\s>]+)`)
)

// DefaultIconAttr names the attribute on the brand's favicon link that keeps the href of the link
// it replaced, so an open page can put the build's own favicon back when the brand loses its
// favicon without a reload.
const DefaultIconAttr = "data-default-href"

// iconHref is the href of a favicon link tag, unescaped; "" when it has none.
func iconHref(tag string) string {
	m := hrefPattern.FindStringSubmatch(tag)
	if m == nil {
		return ""
	}
	return html.UnescapeString(strings.Trim(m[1], `"'`))
}

// PortalPublicPath is where the MaaS portal is mounted: its build's publicPath, and the prefix its
// HTTPRoute strips before requests reach the portal's core-bff.
const PortalPublicPath = "/maas-portal/"

// PublicPathFor is the path prefix under which a UI's users reach this core-bff, so brand file URLs
// are PublicPathFor(ui) + "branding/<brand>/<file>". The dashboard is served at the root; the
// portal under PortalPublicPath. It depends on the UI only, never on a page: the dashboard pod's
// core-bff holds its own index.html (favicon under /images/), while users get the Node backend's
// page, so a path read from a page can differ from the one users can reach.
func PublicPathFor(ui UI) string {
	if ui == UIPortal {
		return PortalPublicPath
	}
	return "/"
}

// AssetURL returns the client-facing URL of a brand file: the brand and the file name in the path,
// the file's hash as ?v= so a changed file gets a new URL. Either replica can serve it.
func AssetURL(publicPath, brand string, a *Asset) string {
	if a == nil {
		return ""
	}
	return publicPath + URLPathSegment + "/" + brand + "/" + a.Name + "?v=" + a.Hash
}

// PageData projects Brand into the JSON blob written for publicPath.
func (b *Brand) PageData(publicPath string) PageBranding {
	return PageBranding{
		AppName:   b.Name,
		AboutText: b.AboutText,
		LogoLight: AssetURL(publicPath, b.Key, b.LogoLight),
		LogoDark:  AssetURL(publicPath, b.Key, b.LogoDark),
		Favicon:   AssetURL(publicPath, b.Key, b.Favicon),
	}
}

// escapeJSONForScript avoids breaking out of the script via </script> by encoding risky runes as \u00XX; same idea as the Node backend.
func escapeJSONForScript(s string) string {
	const u = `\` + "u00"
	return strings.NewReplacer("<", u+"3c", ">", u+"3e", "&", u+"26").Replace(s)
}

// RenderIndex merges branding into index HTML: swap or add <title> and favicon <link>, then splice the
// branding-json script right after <title> so the head exposes it before bundles run.
// A nil b returns the page unchanged. ui picks the URL prefix of the brand files (PublicPathFor).
// live is stamped into the branding JSON; a zero Live stamps nothing.
func RenderIndex(page []byte, b *Brand, ui UI, live Live) ([]byte, error) {
	if b == nil {
		return page, nil
	}
	publicPath := PublicPathFor(ui)
	stamped := b.PageData(publicPath)
	stamped.ETag, stamped.Revision = live.ETag, live.Revision
	data, err := json.Marshal(stamped)
	if err != nil {
		return nil, err
	}
	out := string(page)

	titleTag := "<title>" + html.EscapeString(b.Name) + "</title>"
	if titlePattern.MatchString(out) {
		out = titlePattern.ReplaceAllLiteralString(out, titleTag)
	} else {
		out = strings.Replace(out, "</head>", titleTag+"</head>", 1)
	}

	if b.Favicon != nil {
		iconTag := `<link rel="icon" href="` + html.EscapeString(AssetURL(publicPath, b.Key, b.Favicon)) + `">`
		if old := faviconPattern.FindString(out); old != "" {
			if href := iconHref(old); href != "" {
				iconTag = `<link rel="icon" href="` + html.EscapeString(AssetURL(publicPath, b.Key, b.Favicon)) +
					`" ` + DefaultIconAttr + `="` + html.EscapeString(href) + `">`
			}
			out = faviconPattern.ReplaceAllLiteralString(out, iconTag)
		} else {
			out = strings.Replace(out, titleTag, titleTag+iconTag, 1)
		}
	}

	script := `<script id="` + PageElementID + `" type="application/json">` +
		escapeJSONForScript(string(data)) + `</script>`
	out = strings.Replace(out, titleTag, titleTag+script, 1)
	return []byte(out), nil
}
