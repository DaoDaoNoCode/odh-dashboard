package branding

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// svgCases are SVGs CheckSVG must accept (ok) or refuse. A refusal with a reason must be refused
// for that reason, not by accident.
var svgCases = []struct {
	name   string
	ok     bool
	reason string
	body   string
}{
	{name: "gradient-and-local-url", ok: true, body: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><defs><linearGradient id="g"><stop offset="0" stop-color="#fff"/><stop offset="1" stop-color="#000"/></linearGradient></defs><rect width="10" height="10" fill="url(#g)" style="stroke:url('#g');stroke-width:1"/></svg>`},
	{name: "illustrator-data-name", ok: true, body: `<svg xmlns="http://www.w3.org/2000/svg" id="Layer_1" data-name="Layer 1" viewBox="0 0 10 10" xml:space="preserve"><g><polygon points="0,0 10,0 5,10" class="cls-1"/></g></svg>`},
	{name: "inkscape-export", ok: true, body: `<svg xmlns="http://www.w3.org/2000/svg" xmlns:inkscape="http://www.inkscape.org/namespaces/inkscape" xmlns:sodipodi="http://sodipodi.sourceforge.net/DTD/sodipodi-0.dtd" xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns:cc="http://creativecommons.org/ns#" xmlns:dc="http://purl.org/dc/elements/1.1/" width="10" height="10" inkscape:version="1.3" sodipodi:docname="logo.svg"><sodipodi:namedview id="nv" pagecolor="#ffffff"/><metadata><rdf:RDF><cc:Work rdf:about=""><dc:format>image/svg+xml</dc:format></cc:Work></rdf:RDF></metadata><g inkscape:label="Layer 1" inkscape:groupmode="layer"><circle cx="5" cy="5" r="4"/></g></svg>`},
	{name: "pattern-mask-clip-path", ok: true, body: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><defs><linearGradient id="g0"><stop offset="0" stop-color="#06c"/><stop offset="1" stop-color="#fff"/></linearGradient><linearGradient id="g1" href="#g0" x2="0" y2="1"/><pattern id="a" width="2" height="2" patternUnits="userSpaceOnUse"><rect width="1" height="1" fill="url(#g1)"/></pattern><mask id="m"><rect width="8" height="8" fill="url(#g0)"/></mask><clipPath id="c"><circle cx="4" cy="4" r="4"/></clipPath></defs><g clip-path="url(#c)"><rect width="8" height="8" fill="url(#a)" mask="url(#m)"/><rect width="4" height="4" stroke="url(#a)" clip-path="url(#c)"/></g></svg>`},
	{name: "simple", ok: true, body: `<svg xmlns="http://www.w3.org/2000/svg" width="120" height="36" viewBox="0 0 120 36"><rect width="120" height="36" fill="#c2410c"/></svg>`},
	{name: "use-local-and-xlink", ok: true, body: `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 10 10"><defs><path id="p" d="M0 0h5v5z"/></defs><use href="#p"/><use xlink:href="#p" x="5"/></svg>`},
	{name: "use-symbol", ok: true, body: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><defs><symbol id="s" viewBox="0 0 5 5"><path d="M0 0h5v5z"/></symbol></defs><use href="#s"/><use href="#s" x="5"/></svg>`},
	{name: "xml-declaration-and-text", ok: true, body: `<?xml version="1.0" encoding="UTF-8"?>
<!-- exported logo -->
<svg xmlns="http://www.w3.org/2000/svg" width="200" height="40"><title>Acme</title><text x="4" y="28" font-family="Helvetica, Arial, sans-serif" font-size="20"><tspan font-weight="700">Acme</tspan> Cloud</text></svg>`},
	{name: "animate-href", body: `<svg xmlns="http://www.w3.org/2000/svg"><rect width="1" height="1"><animate attributeName="fill" to="red"/></rect></svg>`},
	{name: "attribute-escape-fill", reason: `attribute "fill" may not contain a backslash`, body: `<svg xmlns="http://www.w3.org/2000/svg"><rect width="1" height="1" fill="u\72 l(https://example.invalid/x)"/></svg>`},
	{name: "clip-path-references-clip-path", reason: "a clip path, mask or pattern refers to another clip path, mask or pattern", body: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><defs><clipPath id="a"><rect width="8" height="8"/></clipPath><clipPath id="b"><rect width="8" height="8" clip-path="url(#a)"/></clipPath></defs><rect width="8" height="8" clip-path="url(#b)"/></svg>`},
	{name: "data-image", body: `<svg xmlns="http://www.w3.org/2000/svg"><image href="data:image/png;base64,AAAA" width="1" height="1"/></svg>`},
	{name: "doctype-entity", body: `<?xml version="1.0"?>
<!DOCTYPE svg [<!ENTITY x "y">]>
<svg xmlns="http://www.w3.org/2000/svg"><text>&x;</text></svg>`},
	{name: "duplicate-id", reason: "two elements have the same id; each id must be unique", body: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><path id="a" d="M0 0h4v4z"/><path id="a" d="M4 4h4v4z"/><use href="#a"/></svg>`},
	{name: "editor-element-image", reason: "element <image> is not allowed", body: `<svg xmlns="http://www.w3.org/2000/svg"><i:x xmlns:i="http://ns.adobe.com/AdobeIllustrator/10.0/"><image href="https://example.invalid/x.png"/></i:x></svg>`},
	{name: "editor-element-script", reason: "element <script> is not allowed", body: `<svg xmlns="http://www.w3.org/2000/svg" xmlns:sodipodi="http://sodipodi.sourceforge.net/DTD/sodipodi-0.dtd"><sodipodi:namedview id="nv" pagecolor="#ffffff"><script xmlns="http://www.w3.org/2000/svg">alert(1)</script></sodipodi:namedview></svg>`},
	{name: "encoded-javascript-href", body: `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><a xlink:href="&#106;avascript:alert(1)"><rect width="1" height="1"/></a></svg>`},
	{name: "encoded-javascript-use", body: `<svg xmlns="http://www.w3.org/2000/svg"><use href="&#106;avascript:alert(1)"/></svg>`},
	{name: "event-handler", body: `<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"><rect width="1" height="1"/></svg>`},
	{name: "external-use", body: `<svg xmlns="http://www.w3.org/2000/svg"><use href="https://example.com/sprite.svg#a"/></svg>`},
	{name: "foreign-object", body: `<svg xmlns="http://www.w3.org/2000/svg"><foreignObject width="10" height="10"><div xmlns="http://www.w3.org/1999/xhtml">x</div></foreignObject></svg>`},
	{name: "html-root", body: `<html xmlns="http://www.w3.org/1999/xhtml"><body><svg xmlns="http://www.w3.org/2000/svg"/></body></html>`},
	{name: "iframe-like-link", body: `<svg xmlns="http://www.w3.org/2000/svg"><a href="https://example.com"><rect width="1" height="1"/></a></svg>`},
	{name: "mask-references-mask", reason: "a clip path, mask or pattern refers to another clip path, mask or pattern", body: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><defs><mask id="a"><rect width="8" height="8" fill="#fff"/></mask><mask id="b"><rect width="8" height="8" fill="#fff" mask="url(#a)"/></mask></defs><rect width="8" height="8" mask="url(#b)"/></svg>`},
	{name: "mask-references-pattern", reason: "a clip path, mask or pattern refers to another clip path, mask or pattern", body: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><defs><pattern id="a" width="2" height="2" patternUnits="userSpaceOnUse"><rect width="1" height="1" fill="#fff"/></pattern><mask id="b"><rect width="8" height="8" fill="url(#a)"/></mask></defs><rect width="8" height="8" mask="url(#b)"/></svg>`},
	{name: "metadata-foreign-object", reason: "element <foreignObject> is not allowed", body: `<svg xmlns="http://www.w3.org/2000/svg"><metadata><foreignObject><div xmlns="http://www.w3.org/1999/xhtml">x</div></foreignObject></metadata></svg>`},
	{name: "metadata-script", reason: "element <script> is not allowed", body: `<svg xmlns="http://www.w3.org/2000/svg"><metadata><script>alert(1)</script></metadata></svg>`},
	{name: "not-xml", body: `<svg><rect width="1" height="1"></svg>`},
	{name: "pattern-contains-use", reason: "a clip path, mask or pattern holds a <use> element", body: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><defs><path id="p" d="M0 0h4v4z"/><pattern id="a" width="4" height="4" patternUnits="userSpaceOnUse"><use href="#p"/></pattern></defs><rect width="8" height="8" fill="url(#a)"/></svg>`},
	{name: "pattern-inherits-pattern", reason: "a clip path, mask or pattern refers to another clip path, mask or pattern", body: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><defs><pattern id="a" width="2" height="2" patternUnits="userSpaceOnUse"><rect width="1" height="1"/></pattern></defs><g style="fill:url(#a)"><pattern id="b" width="4" height="4" patternUnits="userSpaceOnUse"><rect width="4" height="4"/></pattern></g><rect width="8" height="8" fill="url(#b)"/></svg>`},
	{name: "pattern-references-pattern", reason: "a clip path, mask or pattern refers to another clip path, mask or pattern", body: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><defs><pattern id="a" width="2" height="2" patternUnits="userSpaceOnUse"><rect width="1" height="1"/></pattern><pattern id="b" width="4" height="4" patternUnits="userSpaceOnUse"><rect width="4" height="4" fill="url(#a)"/></pattern></defs><rect width="8" height="8" fill="url(#b)"/></svg>`},
	{name: "pattern-template-pattern", reason: "a clip path, mask or pattern refers to another clip path, mask or pattern", body: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><defs><pattern id="a" width="2" height="2" patternUnits="userSpaceOnUse"><rect width="1" height="1"/></pattern><pattern id="b" href="#a" width="4" height="4"/></defs><rect width="8" height="8" fill="url(#b)"/></svg>`},
	{name: "protocol-relative-href", body: `<svg xmlns="http://www.w3.org/2000/svg"><use href="//example.com/sprite.svg#a"/></svg>`},
	{name: "root-editor-namespace", reason: "the root element must be <svg>", body: `<x:svg xmlns:x="http://www.inkscape.org/namespaces/inkscape"><rect xmlns="http://www.w3.org/2000/svg" width="1" height="1"/></x:svg>`},
	{name: "script", body: `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`},
	{name: "style-attribute-escape", body: `<svg xmlns="http://www.w3.org/2000/svg"><rect width="1" height="1" style="fill:u\72l(https://example.com/x)"/></svg>`},
	{name: "style-attribute-import", body: `<svg xmlns="http://www.w3.org/2000/svg"><rect width="1" height="1" style="@import 'https://example.com/a.css'"/></svg>`},
	{name: "style-element-import", body: `<svg xmlns="http://www.w3.org/2000/svg"><style>@import url(https://example.com/a.css);</style><rect width="1" height="1"/></svg>`},
	{name: "style-image-set", reason: "CSS function image-set()", body: `<svg xmlns="http://www.w3.org/2000/svg"><rect width="1" height="1" style="fill:image-set('https://example.invalid/x' 1x)"/></svg>`},
	{name: "stylesheet-instruction", body: `<?xml-stylesheet href="https://example.com/a.css"?>
<svg xmlns="http://www.w3.org/2000/svg"><rect width="1" height="1"/></svg>`},
	{name: "url-http-attribute", body: `<svg xmlns="http://www.w3.org/2000/svg"><rect width="1" height="1" fill="url(http://example.com/x)"/></svg>`},
	{name: "url-https-style", body: `<svg xmlns="http://www.w3.org/2000/svg"><rect width="1" height="1" style="fill:url(https://example.com/x)"/></svg>`},
	{name: "use-chain-namespaced-ids", reason: "a <use> element refers to content that holds another <use>", body: `<svg xmlns="http://www.w3.org/2000/svg" xmlns:svg="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><path id="p" d="M0 0h4v4z"/><g id="g1" svg:id="x1"><use href="#p"/><use href="#p" x="4"/></g><g id="g2" svg:id="x2"><use href="#g1"/><use href="#g1" y="4"/></g><use href="#g2"/></svg>`},
	{name: "use-missing-target", reason: "a <use> element refers to an id that is not in the file", body: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><use href="#nowhere"/></svg>`},
	{name: "use-over-limit", reason: "it has more than 32 <use> elements", body: `<svg xmlns="http://www.w3.org/2000/svg"><defs><path id="p" d="M0 0h1v1z"/></defs><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/><use href="#p"/></svg>`},
	{name: "use-self-reference", reason: "a <use> element refers to content that holds another <use>", body: `<svg xmlns="http://www.w3.org/2000/svg"><g id="a"><path d="M0 0h5v5z"/><use href="#a"/></g></svg>`},
	{name: "use-target-contains-use", reason: "a <use> element refers to content that holds another <use>", body: `<svg xmlns="http://www.w3.org/2000/svg"><defs><path id="p" d="M0 0h5v5z"/><g id="a"><use href="#p"/></g></defs><use href="#a"/></svg>`},
	{name: "use-target-is-use", reason: "a <use> element refers to content that holds another <use>", body: `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><defs><path id="p" d="M0 0h5v5z"/><use id="u" href="#p"/></defs><use xlink:href="#u"/></svg>`},
	{name: "use-target-namespaced-id", reason: "a <use> element refers to content that holds another <use>", body: `<svg xmlns="http://www.w3.org/2000/svg" xmlns:svg="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><path id="p" d="M0 0h4v4z"/><g id="a" svg:id="b"><use href="#p"/></g><use href="#a"/></svg>`},
	{name: "use-target-only-namespaced-id", reason: "a <use> element refers to an id that is not in the file", body: `<svg xmlns="http://www.w3.org/2000/svg" xmlns:svg="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><g svg:id="b"><path id="p" d="M0 0h4v4z"/></g><use href="#b"/></svg>`},
	{name: "xhtml-element", body: `<svg xmlns="http://www.w3.org/2000/svg"><g><p xmlns="http://www.w3.org/1999/xhtml">x</p></g></svg>`},
}

// svgCaseBody returns the body of the named case in svgCases.
func svgCaseBody(t *testing.T, name string) []byte {
	t.Helper()
	for _, c := range svgCases {
		if c.name == name {
			return []byte(c.body)
		}
	}
	t.Fatalf("no SVG case %q", name)
	return nil
}

func TestCheckSVGCases(t *testing.T) {
	for _, c := range svgCases {
		t.Run(c.name, func(t *testing.T) {
			err := CheckSVG([]byte(c.body))
			if c.ok {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), c.reason)
		})
	}
}

// A full Inkscape export, kept as a file for its size.
func TestCheckSVGInkscapeExport(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("testdata", "inkscape-full-export.svg"))
	require.NoError(t, err)
	assert.NoError(t, CheckSVG(body))
}
