package controller

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/opendatahub-io/odh-platform-utilities/pkg/controller/conditions"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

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

const testBrandingSVG = `<svg xmlns="http://www.w3.org/2000/svg"><rect/></svg>`

func settingsConfigMap(data map[string]string, binaryData map[string][]byte) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: brandingSettingsConfigMapName, Namespace: "apps"},
		Data:       data,
		BinaryData: binaryData,
	}
}

// testPNG builds a byte slice of length size that still satisfies PNG validation.
func testPNG(size int) []byte {
	return append(bytes.Clone(pngMagic), make([]byte, size-len(pngMagic))...)
}

func TestParseBrandingSettingsMapsEverySlot(t *testing.T) {
	png := testPNG(16)
	ico := []byte{0, 0, 1, 0, 1}
	cm := settingsConfigMap(map[string]string{
		"productName":           "Acme AI Cloud",
		"portalName":            "Acme Model Portal",
		"aboutText":             "About Acme.",
		"logo-dark.svg":         "dark",
		"favicon.svg":           "favicon",
		"portal-logo-light.svg": "portal light",
		"portal-logo-dark.svg":  "portal dark",
	}, map[string][]byte{
		"logo-light.png":     png,
		"portal-favicon.ico": ico,
	})

	got, err := parseBrandingSettings(cm)
	require.NoError(t, err)
	assert.Equal(t, "Acme AI Cloud", got.productName)
	assert.Equal(t, "Acme Model Portal", got.portalName)
	assert.Equal(t, "About Acme.", got.aboutText)
	assert.Equal(t, map[string]brandingSourceFile{
		"logoLight":       {key: "logo-light.png", body: png},
		"logoDark":        {key: "logo-dark.svg", body: []byte("dark")},
		"favicon":         {key: "favicon.svg", body: []byte("favicon")},
		"portalLogoLight": {key: "portal-logo-light.svg", body: []byte("portal light")},
		"portalLogoDark":  {key: "portal-logo-dark.svg", body: []byte("portal dark")},
		"portalFavicon":   {key: "portal-favicon.ico", body: ico},
	}, got.files)
}

func TestParseBrandingSettingsNamesOnly(t *testing.T) {
	got, err := parseBrandingSettings(settingsConfigMap(map[string]string{"productName": "Acme", "aboutText": "x"}, nil))
	require.NoError(t, err)
	assert.Equal(t, "Acme", got.productName)
	assert.Empty(t, got.portalName, "portalName is optional")
	assert.Equal(t, "x", got.aboutText)
	assert.Empty(t, got.files)

	got, err = parseBrandingSettings(settingsConfigMap(map[string]string{"productName": "Acme"}, nil))
	require.NoError(t, err)
	assert.Empty(t, got.aboutText, "aboutText is optional")
}

func TestParseBrandingSettingsRefuses(t *testing.T) {
	cases := map[string]struct {
		data        map[string]string
		binaryData  map[string][]byte
		reason      string
		msgContains string
	}{
		"unknown keys, all named in order": {
			data:        map[string]string{"productName": "Acme", "logo.svg": "x", "Logo-Light.svg": "x"},
			binaryData:  map[string][]byte{"banner.png": {1}},
			reason:      reasonBrandingUnknownKey,
			msgContains: `unknown key(s) "Logo-Light.svg", "banner.png", "logo.svg"`,
		},
		"unsupported extension": {
			data:        map[string]string{"productName": "Acme", "logo-light.gif": "x"},
			reason:      reasonBrandingUnknownKey,
			msgContains: `"logo-light.gif"`,
		},
		"ico for a logo": {
			data:        map[string]string{"productName": "Acme", "portal-logo-dark.ico": "x"},
			reason:      reasonBrandingUnknownKey,
			msgContains: `"portal-logo-dark.ico"`,
		},
		"two files for one slot": {
			data:        map[string]string{"productName": "Acme", "logo-light.svg": "x"},
			binaryData:  map[string][]byte{"logo-light.png": {1}},
			reason:      reasonBrandingConflictingKeys,
			msgContains: `"logo-light.png" and "logo-light.svg"`,
		},
		"three favicons": {
			data:        map[string]string{"productName": "Acme", "favicon.svg": "x", "favicon.png": "x", "favicon.ico": "x"},
			reason:      reasonBrandingConflictingKeys,
			msgContains: `"favicon.ico" and "favicon.png", "favicon.ico" and "favicon.svg"`,
		},
		"missing productName": {
			data:        map[string]string{"portalName": "Acme Portal"},
			reason:      reasonBrandingInvalidName,
			msgContains: "has no productName",
		},
		"empty ConfigMap": {
			reason:      reasonBrandingInvalidName,
			msgContains: "has no productName",
		},
		"productName in binaryData": {
			binaryData:  map[string][]byte{"productName": []byte("Acme")},
			reason:      reasonBrandingInvalidName,
			msgContains: "productName must be in data",
		},
		"aboutText in binaryData": {
			data:        map[string]string{"productName": "Acme"},
			binaryData:  map[string][]byte{"aboutText": []byte("About Acme")},
			reason:      reasonBrandingInvalidName,
			msgContains: "aboutText must be in data",
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := parseBrandingSettings(settingsConfigMap(c.data, c.binaryData))
			assert.Nil(t, got)
			assert.Equal(t, c.reason, brandingReason(t, err))
			assert.Contains(t, err.Error(), c.msgContains)
		})
	}
}

func TestCheckBrandingAboutText(t *testing.T) {
	accepted := map[string]struct{ in, want string }{
		"absent":                        {"", ""},
		"whitespace only":               {" \n\t ", ""},
		"CRLF becomes LF, tab kept":     {"Line one\r\nLine two\twith a tab", "Line one\nLine two\twith a tab"},
		"only trailing space trimmed":   {"  Indented.\n\nSecond paragraph.  \r\n", "  Indented.\n\nSecond paragraph."},
		"markup stays plain text":       {"</script><img src=x onerror=alert(1)>", "</script><img src=x onerror=alert(1)>"},
		"limit counts code points":      {strings.Repeat("é", brandingMaxAboutTextLength), strings.Repeat("é", brandingMaxAboutTextLength)},
		"trailing space past the limit": {strings.Repeat("a", brandingMaxAboutTextLength) + "   ", strings.Repeat("a", brandingMaxAboutTextLength)},
	}
	for name, c := range accepted {
		t.Run(name, func(t *testing.T) {
			got, err := checkBrandingAboutText(c.in)
			require.NoError(t, err)
			assert.Equal(t, c.want, got)
		})
	}

	refused := map[string]struct{ in, msg string }{
		"too long":      {strings.Repeat("a", brandingMaxAboutTextLength+1), "aboutText is longer than 1000 characters"},
		"bell":          {"bell\a here", "aboutText contains a control character other than newline and tab"},
		"lone CR":       {"lone\rCR", "aboutText contains a control character"},
		"escape":        {"esc\x1b[31m red", "aboutText contains a control character"},
		"C1 control":    {"next\u0085line", "aboutText contains a control character"},
		"invalid UTF-8": {"bad \xff byte", "aboutText is not valid UTF-8 text"},
	}
	for name, c := range refused {
		t.Run(name, func(t *testing.T) {
			got, err := checkBrandingAboutText(c.in)
			assert.Empty(t, got)
			assert.Equal(t, reasonBrandingInvalidAbout, brandingReason(t, err))
			assert.Contains(t, err.Error(), c.msg)
		})
	}
}

func TestRenderBrandingAboutTextIsDashboardOnly(t *testing.T) {
	got, err := renderBranding(&brandingSource{productName: "Acme", aboutText: "About Acme.\r\nSecond line.  "})
	require.NoError(t, err)
	assert.JSONEq(t, `{"name":"Acme","aboutText":"About Acme.\nSecond line."}`, got.dashboard.data[brandingContractKey])
	assert.JSONEq(t, `{"name":"Acme"}`, got.portal.data[brandingContractKey], "the portal has no About dialog")

	without, err := renderBranding(&brandingSource{productName: "Acme"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"name":"Acme"}`, without.dashboard.data[brandingContractKey], "no aboutText key when it is absent")
	assert.NotEqual(t, without.dashboard.hash, got.dashboard.hash, "a changed About text restarts the dashboard")
	assert.Equal(t, without.portal.hash, got.portal.hash, "a changed About text does not restart the portal")
}

func TestRenderBrandingPortalFallback(t *testing.T) {
	light := brandingSourceFile{key: "logo-light.svg", body: []byte(testBrandingSVG)}
	dark := brandingSourceFile{key: "logo-dark.png", body: testPNG(32)}
	favicon := brandingSourceFile{key: "favicon.svg", body: []byte(testBrandingSVG)}

	t.Run("no portal entries: the portal shows the product brand", func(t *testing.T) {
		got, err := renderBranding(&brandingSource{productName: "Acme", portalName: "  ", files: map[string]brandingSourceFile{
			"logoLight": light, "logoDark": dark, "favicon": favicon,
		}})
		require.NoError(t, err)
		assert.Equal(t, got.dashboard.data, got.portal.data)
		assert.Equal(t, got.dashboard.binaryData, got.portal.binaryData)
		assert.JSONEq(t, `{"name":"Acme","logos":{"light":"logo-light.svg","dark":"logo-dark.png"},"favicon":"favicon.svg"}`,
			got.portal.data[brandingContractKey])
	})

	t.Run("a portal logo replaces the whole product pair", func(t *testing.T) {
		portalLight := brandingSourceFile{key: "portal-logo-light.png", body: testPNG(64)}
		got, err := renderBranding(&brandingSource{productName: "Acme", portalName: "Acme Portal", files: map[string]brandingSourceFile{
			"logoLight": light, "logoDark": dark, "favicon": favicon, "portalLogoLight": portalLight,
		}})
		require.NoError(t, err)
		assert.JSONEq(t, `{"name":"Acme Portal","logos":{"light":"logo-light.png"},"favicon":"favicon.svg"}`,
			got.portal.data[brandingContractKey])
		assert.Equal(t, portalLight.body, got.portal.binaryData["logo-light.png"])
		assert.NotEqual(t, got.dashboard.hash, got.portal.hash)
	})
}

func TestRenderBrandingRefuses(t *testing.T) {
	svg := []byte(testBrandingSVG)
	cases := map[string]struct {
		settings *brandingSource
		reason   string
	}{
		"blank productName": {
			settings: &brandingSource{productName: "   "},
			reason:   reasonBrandingInvalidName,
		},
		"aboutText too long": {
			settings: &brandingSource{productName: "Acme", aboutText: strings.Repeat("a", brandingMaxAboutTextLength+1)},
			reason:   reasonBrandingInvalidAbout,
		},
		"control character in aboutText": {
			settings: &brandingSource{productName: "Acme", aboutText: "About\x00Acme"},
			reason:   reasonBrandingInvalidAbout,
		},
		"markup in portalName": {
			settings: &brandingSource{productName: "Acme", portalName: "<b>Portal</b>"},
			reason:   reasonBrandingInvalidName,
		},
		"dark logo without light logo": {
			settings: &brandingSource{productName: "Acme", files: map[string]brandingSourceFile{"logoDark": {key: "logo-dark.svg", body: svg}}},
			reason:   reasonBrandingAssetMissing,
		},
		"portal dark logo without portal light logo": {
			settings: &brandingSource{productName: "Acme", files: map[string]brandingSourceFile{
				"logoLight":      {key: "logo-light.svg", body: svg},
				"portalLogoDark": {key: "portal-logo-dark.svg", body: svg},
			}},
			reason: reasonBrandingAssetMissing,
		},
		"file one byte over the per-file limit": {
			settings: &brandingSource{productName: "Acme", files: map[string]brandingSourceFile{
				"logoLight": {key: "logo-light.png", body: testPNG(brandingMaxAssetBytes + 1)},
			}},
			reason: reasonBrandingAssetInvalid,
		},
		"empty file": {
			settings: &brandingSource{productName: "Acme", files: map[string]brandingSourceFile{"favicon": {key: "favicon.svg"}}},
			reason:   reasonBrandingAssetInvalid,
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := renderBranding(c.settings)
			assert.Nil(t, got)
			assert.Equal(t, c.reason, brandingReason(t, err))
		})
	}
}

// Filling each of the six slots to its file-size maximum yields 768 KiB total, which stays under
// the 800 KiB bundle limit; the tighter constraint is therefore per-file, not aggregate.
func TestRenderBrandingAcceptsEverySlotAtTheFileLimit(t *testing.T) {
	files := map[string]brandingSourceFile{}
	for _, slot := range brandingSlots {
		files[slot.field] = brandingSourceFile{key: slot.base + ".png", body: testPNG(brandingMaxAssetBytes)}
	}
	require.Less(t, len(brandingSlots)*brandingMaxAssetBytes, brandingMaxTotalBytes)
	got, err := renderBranding(&brandingSource{productName: "Acme", files: files})
	require.NoError(t, err)
	assert.Len(t, got.dashboard.binaryData, 3)
	assert.Len(t, got.portal.binaryData, 3)
}

func TestTruncateRunes(t *testing.T) {
	assert.Equal(t, "short", truncateRunes("short", 10))
	assert.Equal(t, "Acmé", truncateRunes("Acmé AI", 4), "counts characters, not bytes")
	assert.Len(t, []rune(truncateRunes(strings.Repeat("x", 2000), brandingStatusMessageMaxLength)), brandingStatusMessageMaxLength)
}

// A settings ConfigMap with thousands of unknown keys must not bloat the Dashboard status: the
// BrandingApplied condition carries the refusal message cut to brandingStatusMessageMaxLength runes,
// as the generated ConfigMap's status annotation does.
func TestReconcileBrandingTruncatesTheConditionMessage(t *testing.T) {
	s := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(s))
	require.NoError(t, v1alpha1.AddToScheme(s))
	settings := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: brandingSettingsConfigMapName, Namespace: "apps"},
		Data:       map[string]string{brandingProductNameKey: "Acme"},
	}
	for i := range 5000 {
		settings.Data[fmt.Sprintf("unknown-key-%04d", i)] = "x"
	}
	cli := fake.NewClientBuilder().WithScheme(s).WithObjects(settings).Build()
	r := &DashboardReconciler{Client: cli, ApplicationsNamespace: "apps"}
	dashboard := &v1alpha1.Dashboard{}

	require.NoError(t, r.reconcileBranding(context.Background(), dashboard))

	cond := conditions.FindStatusCondition(dashboard, conditionBrandingApplied)
	require.NotNil(t, cond)
	assert.Equal(t, metav1.ConditionFalse, cond.Status)
	assert.Equal(t, reasonBrandingUnknownKey, cond.Reason)
	assert.True(t, strings.HasPrefix(cond.Message, "Branding not applied: ConfigMap "), cond.Message[:80])
	assert.True(t, strings.HasSuffix(cond.Message, ". Each UI keeps the last brand applied to it; a UI with no earlier brand stays unbranded."),
		"the explanation after the cut message is kept")
	assert.NotContains(t, cond.Message, "unknown-key-4999", "the key list is cut")
	assert.Less(t, utf8.RuneCountInString(cond.Message), brandingStatusMessageMaxLength+200)
}

func TestDeploymentRolledOut(t *testing.T) {
	two := int32(2)
	zero := int32(0)
	done := appsv1.DeploymentStatus{ObservedGeneration: 3, Replicas: 2, UpdatedReplicas: 2, AvailableReplicas: 2}
	tests := []struct {
		name     string
		replicas *int32
		status   func(s *appsv1.DeploymentStatus)
		want     bool
	}{
		{name: "every replica updated and available", replicas: &two, want: true},
		{name: "the controller has not seen the latest spec", replicas: &two, status: func(s *appsv1.DeploymentStatus) { s.ObservedGeneration = 2 }},
		{name: "a pod of the old template is left", replicas: &two, status: func(s *appsv1.DeploymentStatus) { s.Replicas = 3 }},
		{name: "not every replica is updated", replicas: &two, status: func(s *appsv1.DeploymentStatus) { s.UpdatedReplicas = 1 }},
		{name: "an updated replica is not available", replicas: &two, status: func(s *appsv1.DeploymentStatus) { s.AvailableReplicas = 1 }},
		{name: "one replica by default", status: func(s *appsv1.DeploymentStatus) {
			s.Replicas, s.UpdatedReplicas, s.AvailableReplicas = 1, 1, 1
		}, want: true},
		{name: "scaled to zero", replicas: &zero, status: func(s *appsv1.DeploymentStatus) {
			s.Replicas, s.UpdatedReplicas, s.AvailableReplicas = 0, 0, 0
		}, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Generation: 3}, Spec: appsv1.DeploymentSpec{Replicas: tt.replicas}, Status: done}
			if tt.status != nil {
				tt.status(&d.Status)
			}
			assert.Equal(t, tt.want, deploymentRolledOut(d))
		})
	}
}

// The page message names the failed steps without their error text, so two attempts that fail the
// same way produce the same message.
func TestBrandingApplyFailedMessage(t *testing.T) {
	attempt := func(cause string) error {
		return errors.Join(
			brandingStepFailed(errors.New(cause), "applying %s", "maas-portal-branding"),
			fmt.Errorf("wrapped: %w", brandingStepFailed(errors.New(cause), "patching deployment %s with branding hash", "rhods-dashboard")),
			brandingStepFailed(errors.New(cause+" again"), "applying %s", "maas-portal-branding"),
			errors.New(cause),
		)
	}
	first, second := brandingApplyFailedMessage(attempt("conflict at 101")), brandingApplyFailedMessage(attempt("conflict at 102"))
	assert.Equal(t, "Applying the brand failed; the dashboard operator retries: applying maas-portal-branding; "+
		"patching deployment rhods-dashboard with branding hash; an apply step", first)
	assert.Equal(t, first, second)
	assert.Contains(t, attempt("conflict at 101").Error(), "conflict at 101", "the log keeps the cause")
}
