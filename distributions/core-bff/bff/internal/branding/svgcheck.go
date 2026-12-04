package branding

// RHAISTRAT-3163 POC: allow-list logic for brand files duplicated from the operator
// (dashboard-operator/internal/controller/branding_svg.go). On admin save, core-bff inspects uploads
// for fast feedback; the operator checks again and wins on conflict. Fixtures live under
// dashboard-operator/internal/controller/testdata/branding-svg for both code paths. Keep both implementations aligned.

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

const (
	svgNamespace   = "http://www.w3.org/2000/svg"
	xlinkNamespace = "http://www.w3.org/1999/xlink"
	xmlNamespace   = "http://www.w3.org/XML/1998/namespace"
)

// svgAllowedElements is the set of tag names allowed in logo and icon SVG. Tags omitted here tend to
// fetch external content or execute logic (script, foreignObject, image, style, a, external use, animation).
var svgAllowedElements = map[string]bool{
	"svg": true, "g": true, "defs": true, "title": true, "desc": true, "metadata": true, "symbol": true, "use": true,
	"path": true, "rect": true, "circle": true, "ellipse": true, "line": true, "polyline": true, "polygon": true,
	"text": true, "tspan": true, "textPath": true,
	"linearGradient": true, "radialGradient": true, "stop": true, "pattern": true, "clipPath": true, "mask": true,
	"filter": true, "feGaussianBlur": true, "feOffset": true, "feBlend": true, "feColorMatrix": true, "feFlood": true,
	"feComposite": true, "feMerge": true, "feMergeNode": true, "feDropShadow": true, "feMorphology": true,
}

// svgAllowedAttributes limits names to geometry and presentation. Handlers prefixed with on* and
// attributes that carry URLs—href excluded—are not on the list.
var svgAllowedAttributes = map[string]bool{
	"id": true, "class": true, "version": true, "baseProfile": true, "width": true, "height": true,
	"x": true, "y": true, "x1": true, "y1": true, "x2": true, "y2": true, "cx": true, "cy": true, "r": true,
	"rx": true, "ry": true, "fx": true, "fy": true, "fr": true, "d": true, "points": true, "pathLength": true,
	"viewBox": true, "preserveAspectRatio": true, "transform": true, "style": true, "href": true,
	"fill": true, "fill-opacity": true, "fill-rule": true, "stroke": true, "stroke-width": true,
	"stroke-linecap": true, "stroke-linejoin": true, "stroke-miterlimit": true, "stroke-dasharray": true,
	"stroke-dashoffset": true, "stroke-opacity": true, "opacity": true, "color": true, "display": true,
	"visibility": true, "overflow": true, "clip-path": true, "clip-rule": true, "mask": true, "filter": true,
	"font-family": true, "font-size": true, "font-weight": true, "font-style": true, "font-variant": true,
	"font-stretch": true, "text-anchor": true, "dominant-baseline": true, "alignment-baseline": true,
	"baseline-shift": true, "letter-spacing": true, "word-spacing": true, "text-decoration": true,
	"writing-mode": true, "direction": true, "dx": true, "dy": true, "rotate": true, "textLength": true,
	"lengthAdjust": true, "startOffset": true, "offset": true, "stop-color": true, "stop-opacity": true,
	"gradientUnits": true, "gradientTransform": true, "spreadMethod": true, "clipPathUnits": true,
	"maskUnits": true, "maskContentUnits": true, "patternUnits": true, "patternContentUnits": true,
	"patternTransform": true, "filterUnits": true, "primitiveUnits": true, "in": true, "in2": true,
	"result": true, "stdDeviation": true, "mode": true, "type": true, "values": true, "operator": true,
	"k1": true, "k2": true, "k3": true, "k4": true, "radius": true, "flood-color": true, "flood-opacity": true,
	"color-interpolation-filters": true, "shape-rendering": true, "text-rendering": true, "vector-effect": true,
	"paint-order": true, "isolation": true, "mix-blend-mode": true, "enable-background": true,
	"role": true, "aria-label": true, "aria-hidden": true, "focusable": true, "lang": true,
}

// svgEditorNamespaces holds metadata namespaces of drawing tools and of <metadata> content (Inkscape,
// Sodipodi, Illustrator, RDF, Dublin Core, Creative Commons). User agents do not render elements in
// these namespaces, so such elements and attributes in these namespaces are tolerated unchecked. Their
// children are still checked: an element in the SVG namespace or no namespace must be on the
// allow-list wherever it appears, and any other namespace is refused.
var svgEditorNamespaces = map[string]bool{
	"http://www.inkscape.org/namespaces/inkscape":            true,
	"http://sodipodi.sourceforge.net/DTD/sodipodi-0.dtd":     true,
	"http://ns.adobe.com/AdobeIllustrator/10.0/":             true,
	"http://www.w3.org/1999/02/22-rdf-syntax-ns#":            true,
	"http://purl.org/dc/elements/1.1/":                       true,
	"http://creativecommons.org/ns#":                         true,
	"http://ns.adobe.com/Extensibility/1.0/":                 true,
	"http://ns.adobe.com/Graphs/1.0/":                        true,
	"http://ns.adobe.com/SaveForWeb/1.0/":                    true,
	"http://ns.adobe.com/Variables/1.0/":                     true,
	"http://ns.adobe.com/AdobeSVGViewerExtensions/3.0/":      true,
	"http://ns.adobe.com/ImageReplacement/1.0/":              true,
	"http://ns.adobe.com/xap/1.0/":                           true,
	"http://web.resource.org/cc/":                            true,
	"http://www.bohemiancoding.com/sketch/ns":                true,
	"http://www.serif.com/":                                  true,
	"https://boxy-svg.com":                                   true,
	"http://www.w3.org/2000/xmlns/":                          true,
	"http://schemas.microsoft.com/visio/2003/SVGExtensions/": true,
}

var (
	// svgURLRef finds url( in attribute text; acceptable matches are limited to url(#id).
	svgURLRef     = regexp.MustCompile(`(?i)url\s*\(`)
	svgLocalURL   = regexp.MustCompile(`(?i)url\s*\(\s*['"]?#[A-Za-z0-9_.:-]+['"]?\s*\)`)
	svgLocalHref  = regexp.MustCompile(`^#[A-Za-z0-9_.:-]+$`)
	svgStyleBlock = regexp.MustCompile(`(?i)@import|expression\s*\(|javascript:|behavior\s*:|-moz-binding`)
	// svgCSSFunction finds CSS function tokens: a name directly followed by "(".
	svgCSSFunction = regexp.MustCompile(`[A-Za-z_-][A-Za-z0-9_-]*\(`)
)

// svgCSSFunctions lists the CSS functions allowed in attribute values, in lower case: colors, math,
// transforms and filter functions. Nothing that can fetch (image-set, image, cross-fade, element,
// paint, src) or read the document (attr, env), and no vendor-prefixed names. url() is allowed here
// and limited to url(#id) by svgLocalURL.
var svgCSSFunctions = map[string]bool{
	"url": true,
	"rgb": true, "rgba": true, "hsl": true, "hsla": true, "hwb": true, "lab": true, "lch": true,
	"oklab": true, "oklch": true, "color": true,
	"calc": true, "min": true, "max": true, "clamp": true, "var": true,
	"matrix": true, "matrix3d": true, "translate": true, "translatex": true, "translatey": true,
	"scale": true, "scalex": true, "scaley": true, "rotate": true, "skew": true, "skewx": true, "skewy": true,
	"blur": true, "brightness": true, "contrast": true, "drop-shadow": true, "grayscale": true,
	"hue-rotate": true, "invert": true, "opacity": true, "saturate": true, "sepia": true,
}

// svgLabelAttributes hold names and labels, not CSS values, so the CSS function check skips them.
var svgLabelAttributes = map[string]bool{"id": true, "class": true, "role": true, "aria-label": true, "lang": true}

// CheckSVG yields nil when the markup meets branding policy, otherwise an error explaining the violation.
func CheckSVG(body []byte) error {
	d := xml.NewDecoder(bytes.NewReader(body))
	d.Strict = true
	d.Entity = nil
	depth := 0
	sawRoot := false
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("not well-formed XML: %w", err)
		}
		switch t := tok.(type) {
		case xml.Directive:
			return errors.New("DOCTYPE and ENTITY declarations are not allowed")
		case xml.ProcInst:
			if t.Target != "xml" {
				return fmt.Errorf("processing instruction %q is not allowed", t.Target)
			}
		case xml.StartElement:
			depth++
			if err := checkSVGElement(t, depth, sawRoot); err != nil {
				return err
			}
			sawRoot = true
		case xml.EndElement:
			depth--
		}
	}
	if !sawRoot {
		return errors.New("no <svg> element")
	}
	return nil
}

// checkSVGElement checks one element. Every element is checked wherever it appears, including inside
// <metadata> and inside editor-namespace elements: no subtree is skipped.
func checkSVGElement(t xml.StartElement, depth int, sawRoot bool) error {
	inSVG := t.Name.Space == svgNamespace || t.Name.Space == ""
	switch {
	case !sawRoot && (t.Name.Local != "svg" || !inSVG):
		return errors.New("the root element must be <svg>")
	case sawRoot && depth == 1:
		return errors.New("only one root element is allowed")
	case svgEditorNamespaces[t.Name.Space]:
		// Editor and RDF metadata is not rendered: the element and its attributes are tolerated.
		return nil
	case !inSVG:
		return fmt.Errorf("element %q from namespace %q is not allowed", t.Name.Local, t.Name.Space)
	case !svgAllowedElements[t.Name.Local]:
		return fmt.Errorf("element <%s> is not allowed", t.Name.Local)
	}
	for _, a := range t.Attr {
		if err := checkSVGAttribute(a); err != nil {
			return err
		}
	}
	return nil
}

func checkSVGAttribute(a xml.Attr) error {
	if svgEditorNamespaces[a.Name.Space] {
		return nil
	}
	// A CSS escape such as u\72l( hides url( or a function name from the checks below.
	if strings.Contains(a.Value, `\`) {
		return fmt.Errorf("attribute %q may not contain a backslash", a.Name.Local)
	}
	label := false
	switch {
	case a.Name.Space == "xmlns" || (a.Name.Space == "" && a.Name.Local == "xmlns"):
		return nil
	case a.Name.Space == xmlNamespace:
		if a.Name.Local != "space" && a.Name.Local != "lang" {
			return fmt.Errorf("attribute xml:%s is not allowed", a.Name.Local)
		}
		label = true
	case a.Name.Space == xlinkNamespace:
		if a.Name.Local != "href" && a.Name.Local != "title" {
			return fmt.Errorf("attribute xlink:%s is not allowed", a.Name.Local)
		}
		label = a.Name.Local == "title"
	case a.Name.Space != "" && a.Name.Space != svgNamespace:
		return fmt.Errorf("attribute %q from namespace %q is not allowed", a.Name.Local, a.Name.Space)
	case strings.HasPrefix(a.Name.Local, "data-"):
		label = true
	case !svgAllowedAttributes[a.Name.Local]:
		return fmt.Errorf("attribute %q is not allowed", a.Name.Local)
	default:
		label = svgLabelAttributes[a.Name.Local]
	}
	if a.Name.Local == "href" && !svgLocalHref.MatchString(strings.TrimSpace(a.Value)) {
		return errors.New("href may only point inside the file (#id)")
	}
	if a.Name.Local == "style" && svgStyleBlock.MatchString(a.Value) {
		return errors.New("style contains a construct that is not allowed")
	}
	if n := len(svgURLRef.FindAllStringIndex(a.Value, -1)); n > 0 && n != len(svgLocalURL.FindAllStringIndex(a.Value, -1)) {
		return fmt.Errorf("attribute %q may only use url(#id)", a.Name.Local)
	}
	if !label {
		for _, fn := range svgCSSFunction.FindAllString(a.Value, -1) {
			name := strings.ToLower(strings.TrimSuffix(fn, "("))
			if !svgCSSFunctions[name] {
				return fmt.Errorf("attribute %q uses the CSS function %s(), which is not allowed", a.Name.Local, name)
			}
		}
	}
	return nil
}
