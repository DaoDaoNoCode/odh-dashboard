package branding

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckName(t *testing.T) {
	name, err := CheckName("  Acme AI Cloud \t")
	require.NoError(t, err)
	assert.Equal(t, "Acme AI Cloud", name, "trimmed")

	name, err = CheckName(strings.Repeat("é", MaxNameRunes))
	require.NoError(t, err, "the limit counts characters, not bytes")
	assert.Equal(t, MaxNameRunes, len([]rune(name)))

	for _, tc := range []struct {
		in   string
		want error
	}{
		{"", ErrNameEmpty},
		{"   ", ErrNameEmpty},
		{strings.Repeat("a", MaxNameRunes+1), ErrNameTooLong},
		{"Acme <b>", ErrNameCharacters},
		{"Acme > Corp", ErrNameCharacters},
		{"Acme\nCorp", ErrNameCharacters},
		{"Acme\u0085Corp", ErrNameCharacters},
		{"Acme\x00", ErrNameCharacters},
		{"Acme\xff", ErrNotUTF8},
	} {
		_, err := CheckName(tc.in)
		assert.ErrorIs(t, err, tc.want, "%q", tc.in)
	}
}

func TestCheckAboutText(t *testing.T) {
	text, err := CheckAboutText("Line one\r\nLine two\twith a tab")
	require.NoError(t, err)
	assert.Equal(t, "Line one\nLine two\twith a tab", text, "CRLF is stored as LF")

	_, err = CheckAboutText(strings.Repeat("a", MaxAboutTextRunes))
	require.NoError(t, err)
	_, err = CheckAboutText(strings.Repeat("\r\n", MaxAboutTextRunes))
	require.NoError(t, err, "a CRLF pair counts as one character")

	_, err = CheckAboutText(strings.Repeat("a", MaxAboutTextRunes+1))
	assert.ErrorIs(t, err, ErrAboutTooLong)
	for _, in := range []string{"bell\a", "lone\rCR", "esc\x1b[31m"} {
		_, err = CheckAboutText(in)
		assert.ErrorIs(t, err, ErrAboutCharacters, "%q", in)
	}
	text, err = CheckAboutText("  Indented.\n\nSecond paragraph.  \r\n\t")
	require.NoError(t, err)
	assert.Equal(t, "  Indented.\n\nSecond paragraph.", text, "only trailing whitespace is dropped")
	_, err = CheckAboutText(strings.Repeat("a", MaxAboutTextRunes) + "   ")
	require.NoError(t, err, "trailing whitespace does not count")
	_, err = CheckAboutText(strings.Repeat("é", MaxAboutTextRunes))
	require.NoError(t, err, "the limit counts code points, not bytes")

	text, err = CheckAboutText("<script>alert(1)</script>")
	require.NoError(t, err, "markup is plain text here; it is never interpreted")
	assert.Equal(t, "<script>alert(1)</script>", text)
}

func TestSlots(t *testing.T) {
	s, ok := SlotByFormName("portalFavicon")
	require.True(t, ok)
	assert.Equal(t, "portal-favicon.ico", s.Key(".ico"))

	ext, ok := s.ExtensionFor("My Icon.ICO")
	assert.True(t, ok)
	assert.Equal(t, ".ico", ext)

	logo, _ := SlotByFormName("logoLight")
	_, ok = logo.ExtensionFor("logo.ico")
	assert.False(t, ok, "logos are SVG or PNG only")
	_, ok = logo.ExtensionFor("logo.svg.exe")
	assert.False(t, ok)

	got, ok := SlotForKey("logo-dark.png")
	require.True(t, ok)
	assert.Equal(t, "logoDark", got.FormName)
	_, ok = SlotForKey("logo-dark.ico")
	assert.False(t, ok)
	_, ok = SlotForKey("branding.json")
	assert.False(t, ok)
	_, ok = SlotByFormName("logo-light")
	assert.False(t, ok, "form names, not keys")

	ct, ok := ContentTypeFor("favicon.ico")
	assert.True(t, ok)
	assert.Equal(t, "image/x-icon", ct)
}
