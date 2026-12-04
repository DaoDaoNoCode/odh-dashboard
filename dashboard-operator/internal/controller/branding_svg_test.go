package controller

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Fixture SVGs under testdata/branding-svg are the same set core-bff exercises in its checkSVG tests.
func TestCheckSVGCorpus(t *testing.T) {
	for _, dir := range []string{"good", "bad"} {
		files, err := filepath.Glob(filepath.Join("testdata", "branding-svg", dir, "*.svg"))
		require.NoError(t, err)
		require.NotEmpty(t, files)
		for _, f := range files {
			t.Run(dir+"/"+filepath.Base(f), func(t *testing.T) {
				body, err := os.ReadFile(f)
				require.NoError(t, err)
				if dir == "good" {
					assert.NoError(t, checkSVG(body))
				} else {
					assert.Error(t, checkSVG(body))
				}
			})
		}
	}
}

// Each of these fixtures must be refused for the reason it was written for, not by accident.
func TestCheckSVGRefusalReasons(t *testing.T) {
	for file, want := range map[string]string{
		"metadata-script.svg":         "element <script> is not allowed",
		"metadata-foreign-object.svg": "element <foreignObject> is not allowed",
		"editor-element-script.svg":   "element <script> is not allowed",
		"editor-element-image.svg":    "element <image> is not allowed",
		"root-editor-namespace.svg":   "the root element must be <svg>",
		"attribute-escape-fill.svg":   `attribute "fill" may not contain a backslash`,
		"style-image-set.svg":         "CSS function image-set()",
	} {
		t.Run(file, func(t *testing.T) {
			body, err := os.ReadFile(filepath.Join("testdata", "branding-svg", "bad", file))
			require.NoError(t, err)
			err = checkSVG(body)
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
		assert.NoError(t, checkSVG(svg(ok)), ok)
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
		assert.Error(t, checkSVG(svg(bad)), bad)
	}
	editor := `<svg xmlns="http://www.w3.org/2000/svg" xmlns:inkscape="http://www.inkscape.org/namespaces/inkscape"` +
		` inkscape:export-filename="C:\exports\logo.png"><rect/></svg>`
	assert.NoError(t, checkSVG([]byte(editor)), "editor-namespace attributes are not checked")
}
