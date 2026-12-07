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

// svgMaxUseElements is the largest number of <use> elements allowed in one file.
const svgMaxUseElements = 32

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
	svgLocalURL   = regexp.MustCompile(`(?i)url\s*\(\s*['"]?#([A-Za-z0-9_.:-]+)['"]?\s*\)`)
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
	var refs svgRefs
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
			if err := refs.start(t); err != nil {
				return err
			}
		case xml.EndElement:
			depth--
			refs.end()
		}
	}
	if !sawRoot {
		return errors.New("no <svg> element")
	}
	return refs.check()
}

// svgRefs records the element tree while the file is read, so that references between elements can
// be checked once the whole file is known.
type svgRefs struct {
	parent []int      // index of each element's parent, -1 for the root
	local  []string   // the element's name when it is in the SVG namespace or no namespace
	id     []string   // the element's id; only the id attribute without a namespace is an id
	refs   [][]string // ids the element points at through href, or url(#id) in other attributes
	paint  [][]string // ids its fill, stroke or style point at through url(#id); descendants inherit these
	uses   []svgUse   // the target of each <use> href
	count  int        // number of <use> elements
	stack  []int
}

type svgUse struct {
	element int
	target  string
}

// svgPaintContainers are the elements whose content is drawn again for each element that references
// them.
var svgPaintContainers = map[string]bool{"pattern": true, "mask": true, "clipPath": true}

func (r *svgRefs) start(t xml.StartElement) error {
	i := len(r.parent)
	p := -1
	if len(r.stack) > 0 {
		p = r.stack[len(r.stack)-1]
	}
	r.stack = append(r.stack, i)
	local := ""
	if t.Name.Space == svgNamespace || t.Name.Space == "" {
		local = t.Name.Local
	}
	id := ""
	var refs, paint []string
	for _, a := range t.Attr {
		if a.Name.Space == "" && a.Name.Local == "id" {
			id = a.Value
		}
		if a.Name.Space != "" && a.Name.Space != svgNamespace && a.Name.Space != xlinkNamespace {
			continue
		}
		if a.Name.Local == "href" {
			target := strings.TrimPrefix(strings.TrimSpace(a.Value), "#")
			refs = append(refs, target)
			if local == "use" {
				r.uses = append(r.uses, svgUse{element: i, target: target})
			}
		}
		for _, m := range svgLocalURL.FindAllStringSubmatch(a.Value, -1) {
			if a.Name.Local == "fill" || a.Name.Local == "stroke" || a.Name.Local == "style" {
				paint = append(paint, m[1])
			} else {
				refs = append(refs, m[1])
			}
		}
	}
	r.parent = append(r.parent, p)
	r.local = append(r.local, local)
	r.id = append(r.id, id)
	r.refs = append(r.refs, refs)
	r.paint = append(r.paint, paint)
	if local == "use" {
		r.count++
		if r.count > svgMaxUseElements {
			return svgTooManyUses
		}
	}
	return nil
}

func (r *svgRefs) end() {
	if len(r.stack) > 0 {
		r.stack = r.stack[:len(r.stack)-1]
	}
}

// SVGRefusal is a refusal about how the file is built. Its text names no part of the file, so it can
// be shown to the admin as it is.
type SVGRefusal string

func (e SVGRefusal) Error() string { return string(e) }

// Refusal texts for the structure checks, shown to the admin on the field of the file.
const (
	svgTooManyUses      = SVGRefusal("it has more than 32 <use> elements; export it again with symbols and clones expanded")
	svgUseChain         = SVGRefusal("a <use> element refers to content that holds another <use>; export it again with symbols and clones expanded")
	svgUseMissingTarget = SVGRefusal("a <use> element refers to an id that is not in the file")
	svgDuplicateID      = SVGRefusal("two elements have the same id; each id must be unique")
	svgUseInContainer   = SVGRefusal("a clip path, mask or pattern holds a <use> element; export it again with clip paths expanded")
	svgNestedContainers = SVGRefusal("a clip path, mask or pattern refers to another clip path, mask or pattern; export it again with clip paths and masks expanded")
)

// check refuses, once the whole file is read:
//   - an id used by more than one element;
//   - a <use> whose target is not in the file, or whose target is a <use> or contains one;
//   - a <pattern>, <mask> or <clipPath> that contains a <use>, or whose content references another
//     <pattern>, <mask> or <clipPath>. The content's fill and stroke may be inherited from the
//     element's ancestors, so their fill, stroke and style references count as well.
//
// Elements are recorded in document order, so every parent comes before its children: one forward
// pass carries a property down the tree and one backward pass carries it up.
func (r *svgRefs) check() error {
	byID := make(map[string]int)
	for i, id := range r.id {
		if id == "" {
			continue
		}
		if _, dup := byID[id]; dup {
			return svgDuplicateID
		}
		byID[id] = i
	}
	hasUse := make([]bool, len(r.parent))
	for i := len(r.parent) - 1; i >= 0; i-- {
		hasUse[i] = hasUse[i] || r.local[i] == "use"
		if hasUse[i] && r.parent[i] >= 0 {
			hasUse[r.parent[i]] = true
		}
	}
	for _, u := range r.uses {
		target, ok := byID[u.target]
		if !ok {
			return svgUseMissingTarget
		}
		if hasUse[target] {
			return svgUseChain
		}
	}
	pointsAtContainer := func(refs []string) bool {
		for _, ref := range refs {
			if target, ok := byID[ref]; ok && svgPaintContainers[r.local[target]] {
				return true
			}
		}
		return false
	}
	inContainer := make([]bool, len(r.parent))
	inherits := make([]bool, len(r.parent))
	for i, p := range r.parent {
		inContainer[i] = svgPaintContainers[r.local[i]] || (p >= 0 && inContainer[p])
		if svgPaintContainers[r.local[i]] && p >= 0 && inherits[p] {
			return svgNestedContainers
		}
		inherits[i] = (p >= 0 && inherits[p]) || pointsAtContainer(r.paint[i])
		if !inContainer[i] {
			continue
		}
		if r.local[i] == "use" {
			return svgUseInContainer
		}
		if pointsAtContainer(r.refs[i]) || pointsAtContainer(r.paint[i]) {
			return svgNestedContainers
		}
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
