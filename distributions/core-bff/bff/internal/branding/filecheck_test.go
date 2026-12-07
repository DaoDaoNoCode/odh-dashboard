package branding

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Fixture paths point at the operator's testdata; this package and the controller must stay aligned on the same SVG set.
const svgCorpusDir = "../../../../../dashboard-operator/internal/controller/testdata/branding-svg"

func TestCheckSVGCorpus(t *testing.T) {
	for _, dir := range []string{"good", "bad"} {
		files, err := filepath.Glob(filepath.Join(svgCorpusDir, dir, "*.svg"))
		require.NoError(t, err)
		require.NotEmpty(t, files, "corpus not found at %s", svgCorpusDir)
		for _, f := range files {
			t.Run(dir+"/"+filepath.Base(f), func(t *testing.T) {
				body, err := os.ReadFile(f)
				require.NoError(t, err)
				if dir == "good" {
					assert.NoError(t, CheckSVG(body))
				} else {
					assert.Error(t, CheckSVG(body))
				}
			})
		}
	}
}

func TestCheckFile(t *testing.T) {
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><rect/></svg>`)
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0}
	ico := []byte{0, 0, 1, 0, 1}
	assert.NoError(t, CheckFile("logo.svg", svg, false))
	assert.NoError(t, CheckFile("logo.PNG", png, false))
	assert.NoError(t, CheckFile("favicon.ico", ico, true))

	for name, c := range map[string]struct {
		file    string
		body    []byte
		favicon bool
	}{
		"empty":         {"logo.svg", nil, false},
		"too large":     {"logo.png", append(append([]byte{}, png...), make([]byte, MaxFileBytes)...), false},
		"png signature": {"logo.png", svg, false},
		"ico as logo":   {"logo.ico", ico, false},
		"not an icon":   {"favicon.ico", png, true},
		"unknown type":  {"logo.gif", svg, false},
		"not utf-8":     {"logo.svg", []byte("<svg>\xff</svg>"), false},
		"scripted svg":  {"logo.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script/></svg>`), false},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Error(t, CheckFile(c.file, c.body, c.favicon))
		})
	}
}

// Each of these fixtures must be refused for the reason it was written for, not by accident.
func TestCheckSVGRefusalReasons(t *testing.T) {
	for file, want := range map[string]string{
		"metadata-script.svg":                "element <script> is not allowed",
		"metadata-foreign-object.svg":        "element <foreignObject> is not allowed",
		"editor-element-script.svg":          "element <script> is not allowed",
		"editor-element-image.svg":           "element <image> is not allowed",
		"root-editor-namespace.svg":          "the root element must be <svg>",
		"attribute-escape-fill.svg":          `attribute "fill" may not contain a backslash`,
		"style-image-set.svg":                "CSS function image-set()",
		"use-over-limit.svg":                 "it has more than 32 <use> elements",
		"use-target-contains-use.svg":        "a <use> element refers to content that holds another <use>",
		"use-target-is-use.svg":              "a <use> element refers to content that holds another <use>",
		"use-self-reference.svg":             "a <use> element refers to content that holds another <use>",
		"use-target-namespaced-id.svg":       "a <use> element refers to content that holds another <use>",
		"use-target-only-namespaced-id.svg":  "a <use> element refers to an id that is not in the file",
		"use-chain-namespaced-ids.svg":       "a <use> element refers to content that holds another <use>",
		"use-missing-target.svg":             "a <use> element refers to an id that is not in the file",
		"duplicate-id.svg":                   "two elements have the same id; each id must be unique",
		"pattern-references-pattern.svg":     "a clip path, mask or pattern refers to another clip path, mask or pattern",
		"pattern-inherits-pattern.svg":       "a clip path, mask or pattern refers to another clip path, mask or pattern",
		"pattern-template-pattern.svg":       "a clip path, mask or pattern refers to another clip path, mask or pattern",
		"mask-references-mask.svg":           "a clip path, mask or pattern refers to another clip path, mask or pattern",
		"mask-references-pattern.svg":        "a clip path, mask or pattern refers to another clip path, mask or pattern",
		"clip-path-references-clip-path.svg": "a clip path, mask or pattern refers to another clip path, mask or pattern",
		"pattern-contains-use.svg":           "a clip path, mask or pattern holds a <use> element",
	} {
		t.Run(file, func(t *testing.T) {
			body, err := os.ReadFile(filepath.Join(svgCorpusDir, "bad", file))
			require.NoError(t, err)
			err = CheckSVG(body)
			require.Error(t, err)
			assert.Contains(t, err.Error(), want)
		})
	}
}

func TestCheckSVGFunctionsAndBackslashes(t *testing.T) {
	svg := func(attrs string) []byte {
		return []byte(`<svg xmlns="http://www.w3.org/2000/svg"><rect ` + attrs + `/></svg>`)
	}
	for _, ok := range []string{
		`transform="matrix(1 0 0 1 2 3) translateX(1px) ROTATE(4)"`,
		`style="fill:oklch(70% 0.1 200);opacity:calc(1 - 0.2);filter:drop-shadow(1px 1px 1px rgb(0 0 0)) hue-rotate(9deg)"`,
		`style="fill:var(--brand, hsl(0 100% 40%));stroke:url(#g)"`,
		`aria-label="Acme(TM) logo" id="logo(1)" class="a(b)" data-name="Layer(1)"`,
	} {
		assert.NoError(t, CheckSVG(svg(ok)), ok)
	}
	for _, bad := range []string{
		`style="fill:-webkit-image-set('https://example.invalid/x' 1x)"`,
		`style="fill:image(https://example.invalid/x)"`,
		`style="fill:cross-fade(a, b)"`,
		`style="fill:attr(data-x)"`,
		`style="fill:element(#x)"`,
		`style="fill:paint(x)"`,
		`style="fill:src('https://example.invalid/x')"`,
		`mask="image-set('https://example.invalid/x' 1x)"`,
		`id="a\b"`,
		`data-name="a\b"`,
	} {
		assert.Error(t, CheckSVG(svg(bad)), bad)
	}
	editor := `<svg xmlns="http://www.w3.org/2000/svg" xmlns:inkscape="http://www.inkscape.org/namespaces/inkscape"` +
		` inkscape:export-filename="C:\exports\logo.png"><rect/></svg>`
	assert.NoError(t, CheckSVG([]byte(editor)), "editor-namespace attributes are not checked")
}

func TestCheckSVGUseLimitAndMissingTarget(t *testing.T) {
	uses := strings.Repeat(`<use href="#p"/>`, svgMaxUseElements)
	atCap := `<svg xmlns="http://www.w3.org/2000/svg"><path id="p" d="M0 0h1v1z"/>` + uses + `</svg>`
	assert.NoError(t, CheckSVG([]byte(atCap)), "the cap itself is allowed")
	missing := `<svg xmlns="http://www.w3.org/2000/svg"><use href="#nowhere"/></svg>`
	assert.EqualError(t, CheckSVG([]byte(missing)), "a <use> element refers to an id that is not in the file")
	paintMissing := `<svg xmlns="http://www.w3.org/2000/svg"><rect fill="url(#nowhere)" width="1" height="1"/></svg>`
	assert.NoError(t, CheckSVG([]byte(paintMissing)), "a fill that points at a missing id is not refused")
}

// Refusals about how a file is built are SVGRefusal values, whose text the Branding page shows as it
// is. Other refusals can quote the file and are not.
func TestCheckSVGRefusalsShownAsIs(t *testing.T) {
	for file, shown := range map[string]bool{
		"use-over-limit.svg":                 true,
		"use-target-contains-use.svg":        true,
		"use-missing-target.svg":             true,
		"duplicate-id.svg":                   true,
		"pattern-contains-use.svg":           true,
		"clip-path-references-clip-path.svg": true,
		"metadata-script.svg":                false,
		"url-http-attribute.svg":             false,
	} {
		body, err := os.ReadFile(filepath.Join(svgCorpusDir, "bad", file))
		require.NoError(t, err)
		_, isRefusal := errors.AsType[SVGRefusal](CheckSVG(body))
		assert.Equal(t, shown, isRefusal, file)
	}
}
