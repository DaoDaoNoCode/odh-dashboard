package api

// RHAISTRAT-3163 POC: coverage of the branding settings endpoint exposed to cluster admins.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/branding"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/config"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/httpcontract"
	k8s "github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/integrations/kubernetes"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/models"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/repositories"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

const (
	brandingNS  = "dash-ns"
	testLogoSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><rect width="10" height="10" fill="#c00"/></svg>`
	scriptLogo  = `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(document.cookie)</script></svg>`
	clipUseLogo = `<svg xmlns="http://www.w3.org/2000/svg"><defs><rect id="r" width="5" height="5"/></defs>` +
		`<clipPath id="c"><use href="#r"/></clipPath><rect width="9" height="9" clip-path="url(#c)"/></svg>`
	brandingUser = "admin-user"
)

var testPNG = append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, []byte("png-body")...)

// brandingAdminClient stubs IsUserAdmin and GetUser for handler tests.
type brandingAdminClient struct {
	stubDynClient
	admin bool
	// userLookups counts GetUser calls; once it passes failUserAfter (when set), GetUser fails, or
	// with hangUser waits until its context ends.
	userLookups   atomic.Int32
	failUserAfter int32
	hangUser      bool
}

func (c *brandingAdminClient) GetUser(ctx context.Context, _ *k8s.RequestIdentity) (string, error) {
	if n := c.userLookups.Add(1); c.failUserAfter > 0 && n > c.failUserAfter {
		if c.hangUser {
			<-ctx.Done()
			return "", ctx.Err()
		}
		return "", errors.New("user lookup failed")
	}
	return brandingUser, nil
}

func (c *brandingAdminClient) IsUserAdmin(context.Context, *k8s.RequestIdentity) (bool, error) {
	return c.admin, nil
}

type brandingFixture struct {
	app  *App
	cs   *fake.Clientset
	logs *bytes.Buffer
}

type brandingOption func(*App)

func withoutBrandLoader(a *App) { a.brands = nil }
func asPortal(a *App) {
	a.brands = newBrandLoader(branding.UIPortal, a.repositories.BrandingSettings, a.logger)
}
func asNonAdmin(a *App) {
	a.kubernetesClientFactory = &staticClientFactory{client: &brandingAdminClient{admin: false}}
}
func onXKS(a *App) { a.config.PlatformType = config.PlatformXKS }

// testSettingsURL is the settings path of the default brand.
const testSettingsURL = APIPathPrefix + APIVersion + "/branding/settings"

// fullGetVersion stands in for the metadata-only version read, which fake clientsets cannot
// serve (they have no REST client). The real request is covered by the envtest test.
type fullGetVersion struct {
	repositories.BrandingSettingsStore
}

func (s fullGetVersion) Version(ctx context.Context) (string, error) {
	stored, err := s.Get(ctx)
	if err != nil || stored == nil {
		return "", err
	}
	return stored.ResourceVersion, nil
}

// newBrandingFixture wires an OpenShift App with branding admin enabled and the empty brand
// ConfigMap the dashboard operator creates (resourceVersion 1). The fake clientset bumps
// resourceVersion on ConfigMap create/update the way a real apiserver would. The same fake
// serves the service account's reads and the caller's writes.
func newBrandingFixture(t *testing.T, opts ...brandingOption) *brandingFixture {
	t.Helper()
	f := &brandingFixture{cs: fake.NewSimpleClientset(emptyBrandCM("1")), logs: &bytes.Buffer{}}
	var rv atomic.Int64
	rv.Store(100)
	bump := func(a k8stesting.Action) (bool, runtime.Object, error) {
		if obj, ok := a.(interface{ GetObject() runtime.Object }); ok {
			if cm, ok := obj.GetObject().(*corev1.ConfigMap); ok {
				cm.ResourceVersion = strconv.FormatInt(rv.Add(1), 10)
			}
		}
		return false, nil, nil
	}
	f.cs.PrependReactor("create", "configmaps", bump)
	f.cs.PrependReactor("update", "configmaps", bump)
	f.app = newTestApp(func(a *App) {
		a.logger = slog.New(slog.NewJSONHandler(f.logs, nil))
		a.config.PlatformType = config.PlatformOpenShift
		a.config.Namespace = brandingNS
		a.kubernetesClientFactory = &staticClientFactory{client: &brandingAdminClient{admin: true}}
		repos := repositories.NewRepositories(repositories.RepositoriesConfig{
			Platform:          config.PlatformOpenShift,
			PlatformConfirmed: true,
			SAClientset:       f.cs,
			CallerClients: func(context.Context) (kubernetes.Interface, dynamic.Interface, error) {
				return f.cs, nil, nil
			},
			Namespace: brandingNS,
		})
		repos.BrandingSettings = fullGetVersion{repos.BrandingSettings}
		a.repositories = repos
		a.brands = newBrandLoader(branding.UIDashboard, repos.BrandingSettings, a.logger)
	})
	for _, o := range opts {
		o(f.app)
	}
	return f
}

// withoutBrandConfigMap removes the ConfigMap the operator creates.
func withoutBrandConfigMap(f *brandingFixture, t *testing.T) {
	t.Helper()
	require.NoError(t, f.cs.Tracker().Delete(corev1.SchemeGroupVersion.WithResource("configmaps"), brandingNS, brandCMName))
}

func (f *brandingFixture) do(t *testing.T, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	rr := httptest.NewRecorder()
	f.app.Routes().ServeHTTP(rr, req)
	return rr
}

func (f *brandingFixture) get(t *testing.T) (*httptest.ResponseRecorder, models.BrandingSettings) {
	t.Helper()
	rr := f.do(t, httptest.NewRequest(http.MethodGet, testSettingsURL, nil))
	var body models.BrandingSettings
	if rr.Code == http.StatusOK {
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	}
	return rr, body
}

// seed replaces the brand ConfigMap (or adds another object) without recording an action.
func (f *brandingFixture) seed(t *testing.T, cm *corev1.ConfigMap) {
	t.Helper()
	gvr := corev1.SchemeGroupVersion.WithResource("configmaps")
	if err := f.cs.Tracker().Delete(gvr, cm.Namespace, cm.Name); err != nil && !k8serrors.IsNotFound(err) {
		require.NoError(t, err)
	}
	require.NoError(t, f.cs.Tracker().Add(cm))
}

func (f *brandingFixture) settings(t *testing.T) *corev1.ConfigMap {
	t.Helper()
	cm, err := f.cs.CoreV1().ConfigMaps(brandingNS).Get(context.Background(), brandCMName, metav1.GetOptions{})
	if k8serrors.IsNotFound(err) {
		return nil
	}
	require.NoError(t, err)
	return cm
}

func (f *brandingFixture) writes() []k8stesting.Action {
	var out []k8stesting.Action
	for _, a := range f.cs.Actions() {
		switch a.GetVerb() {
		case "create", "update", "patch", "delete":
			if a.GetResource().Resource == "configmaps" {
				out = append(out, a)
			}
		}
	}
	return out
}

func (f *brandingFixture) changeLogs(t *testing.T) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(f.logs.String()), "\n") {
		if line == "" {
			continue
		}
		var entry map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &entry))
		if entry["msg"] == "branding settings changed" {
			out = append(out, entry)
		}
	}
	return out
}

type formFile struct {
	field, filename string
	data            []byte
}

// saveRequest assembles a multipart PUT body. fields carries ordered name/value pairs, including duplicate keys for remove.
func saveRequest(t *testing.T, ifMatch string, fields [][2]string, files ...formFile) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for _, kv := range fields {
		require.NoError(t, mw.WriteField(kv[0], kv[1]))
	}
	for _, f := range files {
		w, err := mw.CreateFormFile(f.field, f.filename)
		require.NoError(t, err)
		_, err = w.Write(f.data)
		require.NoError(t, err)
	}
	require.NoError(t, mw.Close())
	req := httptest.NewRequest(http.MethodPut, testSettingsURL, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if ifMatch != "" {
		req.Header.Set("If-Match", ifMatch)
	}
	return req
}

func errorMessage(t *testing.T, rr *httptest.ResponseRecorder) (string, string) {
	t.Helper()
	var e HTTPError
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &e), rr.Body.String())
	assert.NotEmpty(t, e.Error.RequestID)
	return e.Error.Code, e.Error.Message
}

var brandCMName = branding.ConfigMapName

func settingsCM(rv string, annotations map[string]string, files map[string][]byte) *corev1.ConfigMap {
	cm := emptyBrandCM(rv)
	cm.Annotations = annotations
	cm.Data = map[string]string{branding.KeyProductName: "Acme"}
	cm.BinaryData = files
	return cm
}

// emptyBrandCM is the brand ConfigMap as the dashboard operator creates it.
func emptyBrandCM(rv string) *corev1.ConfigMap {
	return &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
		Name: brandCMName, Namespace: brandingNS, ResourceVersion: rv,
		Labels: map[string]string{"example.com/team": "kept"},
	}}
}

func allBrandingRequests(t *testing.T) []*http.Request {
	return []*http.Request{
		httptest.NewRequest(http.MethodGet, testSettingsURL, nil),
		saveRequest(t, "", [][2]string{{"productName", "Acme"}}),
		httptest.NewRequest(http.MethodDelete, testSettingsURL, nil),
		httptest.NewRequest(http.MethodGet, testSettingsURL+"/files/logoLight", nil),
	}
}

func TestBrandingAPI_NonAdminIsForbidden(t *testing.T) {
	f := newBrandingFixture(t, asNonAdmin)
	for _, req := range allBrandingRequests(t) {
		rr := f.do(t, req)
		assert.Equal(t, http.StatusForbidden, rr.Code, "%s %s", req.Method, req.URL.Path)
	}
	assert.Empty(t, f.cs.Actions(), "nothing is read or written for a non-admin")
}

// The settings routes exist only on a core-bff that serves the dashboard's brand.
func TestBrandingAPI_RoutesAbsentWithoutTheDashboardBrand(t *testing.T) {
	for name, opt := range map[string]brandingOption{"no --branding-ui": withoutBrandLoader, "portal": asPortal} {
		t.Run(name, func(t *testing.T) {
			f := newBrandingFixture(t, opt)
			for _, req := range allBrandingRequests(t) {
				rr := f.do(t, req)
				assert.Contains(t, []int{http.StatusNotFound, http.StatusMethodNotAllowed}, rr.Code, "%s %s", req.Method, req.URL.Path)
			}
			assert.Empty(t, f.cs.Actions())
		})
	}
}

func TestBrandingAPI_XKSRoutesAbsent(t *testing.T) {
	f := newBrandingFixture(t, onXKS)
	for _, req := range allBrandingRequests(t) {
		rr := f.do(t, req)
		assert.Contains(t, []int{http.StatusNotFound, http.StatusMethodNotAllowed}, rr.Code, "%s %s", req.Method, req.URL.Path)
	}
	assert.Empty(t, f.cs.Actions())
}

func TestBrandingAPI_GetNone(t *testing.T) {
	f := newBrandingFixture(t)
	rr, body := f.get(t)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	assert.Equal(t, models.BrandingSettings{
		Files:           map[string]models.BrandingFile{},
		ResourceVersion: "1",
		Status:          models.BrandingStatus{State: models.BrandingStateNone},
	}, body, "the operator's empty ConfigMap is no brand")
	assert.Contains(t, rr.Body.String(), `"files":{}`, "an empty object, not null")
}

func TestBrandingAPI_GetWithoutConfigMap(t *testing.T) {
	f := newBrandingFixture(t)
	withoutBrandConfigMap(f, t)
	rr, body := f.get(t)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	assert.Empty(t, body.ResourceVersion)
	assert.Equal(t, models.BrandingStateNone, body.Status.State)
}

func TestBrandingAPI_NoPathNamesABrand(t *testing.T) {
	f := newBrandingFixture(t)
	for _, brand := range []string{"default", "acme"} {
		base := APIPathPrefix + APIVersion + "/branding/" + brand
		for _, req := range []*http.Request{
			httptest.NewRequest(http.MethodGet, base, nil),
			httptest.NewRequest(http.MethodGet, base+"/settings", nil),
			httptest.NewRequest(http.MethodDelete, base+"/settings", nil),
			httptest.NewRequest(http.MethodGet, base+"/settings/files/logoLight", nil),
		} {
			assert.Equal(t, http.StatusNotFound, f.do(t, req).Code, "%s %s", req.Method, req.URL.Path)
		}
	}
	assert.Empty(t, f.cs.Actions())
}

func TestBrandingAPI_SaveIsOneWriteAndLiveAtOnce(t *testing.T) {
	f := newBrandingFixture(t)
	rr := f.do(t, saveRequest(t, "1", [][2]string{
		{"productName", "  Acme AI Cloud "},
		{"portalName", "Acme Portal"},
		{"aboutText", "Line one\r\nLine two"},
	}, formFile{"logoLight", "my logo.SVG", []byte(testLogoSVG)}, formFile{"favicon", "icon.png", testPNG}))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())

	require.Len(t, f.writes(), 1, "a save is exactly one ConfigMap write")
	assert.Equal(t, "update", f.writes()[0].GetVerb(), "the operator created the ConfigMap; core-bff only updates it")

	var body models.BrandingSettings
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	assert.Equal(t, "Acme AI Cloud", body.ProductName)
	assert.Equal(t, "Acme Portal", body.PortalName)
	assert.Equal(t, "Line one\nLine two", body.AboutText)
	assert.NotEmpty(t, body.ChangedAt)
	assert.NotEmpty(t, body.ResourceVersion)
	assert.Equal(t, models.BrandingStateLive, body.Status.State, "the replica that saved serves the brand at once")
	assert.Equal(t, body.ResourceVersion, f.app.brands.current().version)
	assert.Equal(t, "Acme AI Cloud", f.app.brands.current().brand.Name)
	sum := sha256.Sum256([]byte(testLogoSVG))
	assert.Equal(t, models.BrandingFile{
		Key: "logo-light.svg", ContentType: "image/svg+xml", Size: len(testLogoSVG), SHA256: hex.EncodeToString(sum[:]),
	}, body.Files["logoLight"], "the extension of the submitted name decides the key, lower-cased")
	assert.Equal(t, "favicon.png", body.Files["favicon"].Key)
	assert.Len(t, body.Files, 2)

	_, got := f.get(t)
	assert.Equal(t, body, got, "PUT answers with the same body as GET")

	cm := f.settings(t)
	require.NotNil(t, cm)
	assert.NotContains(t, cm.Annotations, "dashboard.opendatahub.io/branding-changed-by", "who saved is only logged")
	assert.Equal(t, "kept", cm.Labels["example.com/team"], "the operator's label stays")

	logs := f.changeLogs(t)
	require.Len(t, logs, 1, "one log line per change")
	assert.Equal(t, "branding.save", logs[0]["action"])
	assert.Equal(t, brandingUser, logs[0]["user"])
	assert.NotContains(t, f.logs.String(), "Acme", "text values are never logged")
	assert.NotContains(t, f.logs.String(), "<svg", "file contents are never logged")
}

func TestBrandingAPI_UpdateChangesSlotsAndKeepsOthers(t *testing.T) {
	f := newBrandingFixture(t)
	f.seed(t, settingsCM("7", nil, map[string][]byte{
		"logo-light.svg": []byte(testLogoSVG),
		"logo-dark.svg":  []byte(testLogoSVG),
		"favicon.svg":    []byte(testLogoSVG),
	}))

	rr := f.do(t, saveRequest(t, "7", [][2]string{{"productName", "Acme"}, {"remove", "favicon"}},
		formFile{"logoLight", "logo.png", testPNG}))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())

	cm := f.settings(t)
	assert.Equal(t, map[string][]byte{"logo-light.png": testPNG, "logo-dark.svg": []byte(testLogoSVG)}, cm.BinaryData,
		"logo-light.svg is replaced by logo-light.png, favicon is removed, logo-dark is kept")
	require.Len(t, f.writes(), 1)
	assert.Equal(t, "update", f.writes()[0].GetVerb())
}

func TestBrandingAPI_ValidationErrors(t *testing.T) {
	for _, tc := range []struct {
		name    string
		fields  [][2]string
		files   []formFile
		message string
	}{
		{"SVG with a script", [][2]string{{"productName", "Acme"}}, []formFile{{"logoLight", "logo.svg", []byte(scriptLogo)}},
			`logoLight: the file is not an accepted SVG`},
		{"SVG with a <use> in a clip path", [][2]string{{"productName", "Acme"}}, []formFile{{"logoLight", "logo.svg", []byte(clipUseLogo)}},
			`logoLight: the file is not an accepted SVG: a clip path, mask or pattern holds a <use> element; export it again with clip paths expanded`},
		{"SVG with a repeated id", [][2]string{{"productName", "Acme"}}, []formFile{{"logoLight", "logo.svg",
			[]byte(`<svg xmlns="http://www.w3.org/2000/svg"><rect id="a"/><rect id="a"/></svg>`)}},
			`logoLight: the file is not an accepted SVG: two elements have the same id; each id must be unique`},
		{"name with <", [][2]string{{"productName", "Acme <b>"}}, nil, "productName: must not contain <, > or control characters"},
		{"portal name too long", [][2]string{{"productName", "Acme"}, {"portalName", strings.Repeat("p", 65)}}, nil, "portalName: must be at most 64 characters"},
		{"about text too long", [][2]string{{"productName", "Acme"}, {"aboutText", strings.Repeat("a", 1001)}}, nil, "aboutText: must be at most 1,000 characters"},
		{"about text with a control character", [][2]string{{"productName", "Acme"}, {"aboutText", "bell\a"}}, nil, "aboutText: must not contain control characters"},
		{"missing product name", nil, nil, "productName: must not be empty"},
		{"blank product name", [][2]string{{"productName", "   "}}, nil, "productName: must not be empty"},
		{"PNG that is not one", [][2]string{{"productName", "Acme"}}, []formFile{{"logoDark", "logo.png", []byte("GIF89a")}}, `logoDark: the file is not a PNG image`},
		{"ICO in a logo slot", [][2]string{{"productName", "Acme"}}, []formFile{{"logoDark", "logo.ico", []byte{0, 0, 1, 0}}}, "logoDark: the file type is not allowed; use .svg, .png"},
		{"file too large", [][2]string{{"productName", "Acme"}}, []formFile{{"favicon", "f.svg", bytes.Repeat([]byte("a"), branding.MaxFileBytes+1)}}, `favicon: the file must be 1 to 131072 bytes`},
		{"empty file", [][2]string{{"productName", "Acme"}}, []formFile{{"favicon", "f.svg", nil}}, `favicon: the file must be 1 to 131072 bytes`},
		{"unknown slot", [][2]string{{"productName", "Acme"}}, []formFile{{"background", "bg.svg", []byte(testLogoSVG)}}, "a file part has a form name that is not a branding slot"},
		{"unknown field", [][2]string{{"productName", "Acme"}, {"color", "red"}}, nil, "the form has a field that is not part of the branding settings"},
		{"remove unknown slot", [][2]string{{"productName", "Acme"}, {"remove", "background"}}, nil, "remove: names a slot that does not exist"},
		{"upload and remove", [][2]string{{"productName", "Acme"}, {"remove", "logoLight"}}, []formFile{{"logoLight", "l.svg", []byte(testLogoSVG)}}, "logoLight: send a file or remove the slot, not both"},
		{"two files for one slot", [][2]string{{"productName", "Acme"}}, []formFile{{"logoLight", "l.svg", []byte(testLogoSVG)}, {"logoLight", "l.png", testPNG}}, "logoLight: send one file per slot"},
		{"repeated name", [][2]string{{"productName", "Acme"}, {"productName", "Other"}}, nil, "productName: send the field once"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBrandingFixture(t)
			rr := f.do(t, saveRequest(t, "", tc.fields, tc.files...))
			require.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
			code, msg := errorMessage(t, rr)
			assert.Equal(t, "BAD_REQUEST", code)
			assert.Contains(t, msg, tc.message)
			assert.NotContains(t, msg, "alert", "submitted content is never echoed")
			assert.Empty(t, f.writes())
		})
	}
}

// core-bff's load refuses a dark logo without a light counterpart; after merging uploads, removals, and
// stored files, this layer rejects any save that would still leave an unpaired dark logo.
func TestBrandingAPI_DarkLogoNeedsLightLogo(t *testing.T) {
	svg := []byte(testLogoSVG)
	for _, tc := range []struct {
		name    string
		stored  map[string][]byte
		fields  [][2]string
		files   []formFile
		message string
	}{
		{
			name:    "dark logo upload without a light logo",
			fields:  [][2]string{{"productName", "Acme"}},
			files:   []formFile{{"logoDark", "dark.svg", svg}},
			message: "logoLight: a light logo is required while a dark logo is set; add a light logo or remove the dark logo",
		},
		{
			name:    "removing the light logo while a stored dark logo stays",
			stored:  map[string][]byte{"logo-light.svg": svg, "logo-dark.svg": svg},
			fields:  [][2]string{{"productName", "Acme"}, {"remove", "logoLight"}},
			message: "logoLight: a light logo is required while a dark logo is set; add a light logo or remove the dark logo",
		},
		{
			name:    "portal dark logo upload without a portal light logo",
			stored:  map[string][]byte{"logo-light.svg": svg},
			fields:  [][2]string{{"productName", "Acme"}},
			files:   []formFile{{"portalLogoDark", "dark.png", testPNG}},
			message: "portalLogoLight: a light logo is required while a dark logo is set; add a light logo or remove the dark logo",
		},
		{
			name:    "removing the portal light logo while a stored portal dark logo stays",
			stored:  map[string][]byte{"portal-logo-light.svg": svg, "portal-logo-dark.png": testPNG},
			fields:  [][2]string{{"productName", "Acme"}, {"remove", "portalLogoLight"}},
			message: "portalLogoLight: a light logo is required while a dark logo is set; add a light logo or remove the dark logo",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBrandingFixture(t)
			ifMatch := ""
			if tc.stored != nil {
				f.seed(t, settingsCM("7", nil, tc.stored))
				ifMatch = "7"
			}
			rr := f.do(t, saveRequest(t, ifMatch, tc.fields, tc.files...))
			require.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
			code, msg := errorMessage(t, rr)
			assert.Equal(t, "BAD_REQUEST", code)
			assert.Equal(t, tc.message, msg)
			assert.Empty(t, f.writes())
		})
	}
}

func TestBrandingAPI_LogoPairsThatSave(t *testing.T) {
	svg := []byte(testLogoSVG)
	for _, tc := range []struct {
		name   string
		stored map[string][]byte
		fields [][2]string
		files  []formFile
		want   map[string][]byte
	}{
		{
			name:   "a stored pair with a name-only save",
			stored: map[string][]byte{"logo-light.svg": svg, "logo-dark.png": testPNG, "portal-logo-light.svg": svg, "portal-logo-dark.svg": svg},
			fields: [][2]string{{"productName", "Acme"}},
			want:   map[string][]byte{"logo-light.svg": svg, "logo-dark.png": testPNG, "portal-logo-light.svg": svg, "portal-logo-dark.svg": svg},
		},
		{
			name:   "a dark logo uploaded next to a stored light logo",
			stored: map[string][]byte{"logo-light.svg": svg},
			fields: [][2]string{{"productName", "Acme"}},
			files:  []formFile{{"logoDark", "dark.svg", svg}},
			want:   map[string][]byte{"logo-light.svg": svg, "logo-dark.svg": svg},
		},
		{
			name:   "removing both logos of a pair",
			stored: map[string][]byte{"logo-light.svg": svg, "logo-dark.svg": svg},
			fields: [][2]string{{"productName", "Acme"}, {"remove", "logoLight"}, {"remove", "logoDark"}},
			want:   map[string][]byte{},
		},
		{
			name:   "a light logo without a dark logo",
			stored: map[string][]byte{"portal-logo-light.svg": svg},
			fields: [][2]string{{"productName", "Acme"}},
			want:   map[string][]byte{"portal-logo-light.svg": svg},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBrandingFixture(t)
			f.seed(t, settingsCM("7", nil, tc.stored))
			rr := f.do(t, saveRequest(t, "7", tc.fields, tc.files...))
			require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
			got := f.settings(t).BinaryData
			if len(tc.want) == 0 {
				assert.Empty(t, got)
				return
			}
			assert.Equal(t, tc.want, got)
		})
	}
}

// Files kept from storage are validated like new uploads, so invalid blobs written into the brand
// ConfigMap outside the dashboard fail here, not only when core-bff loads the brand.
func TestBrandingAPI_StoredFilesAreChecked(t *testing.T) {
	svg := []byte(testLogoSVG)
	for _, tc := range []struct {
		name    string
		stored  map[string][]byte
		fields  [][2]string
		files   []formFile
		message string
	}{
		{
			name:    "a stored SVG with a script",
			stored:  map[string][]byte{"logo-light.svg": []byte(scriptLogo)},
			fields:  [][2]string{{"productName", "Acme"}},
			message: `logoLight: the file is not an accepted SVG (logos may not contain scripts, event handlers, external references or style blocks); upload another file or remove it`,
		},
		{
			name:    "a stored SVG with a <use> whose target is missing",
			stored:  map[string][]byte{"logo-light.svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg"><use href="#gone"/></svg>`)},
			fields:  [][2]string{{"productName", "Acme"}},
			message: `logoLight: the file is not an accepted SVG: a <use> element refers to an id that is not in the file; upload another file or remove it`,
		},
		{
			name:    "a zero-byte stored favicon",
			stored:  map[string][]byte{"logo-light.svg": svg, "favicon.png": {}},
			fields:  [][2]string{{"productName", "Acme"}},
			message: `favicon: the file must be 1 to 131072 bytes (128 KiB); upload another file or remove it`,
		},
		{
			name:    "an oversize stored portal logo",
			stored:  map[string][]byte{"portal-logo-light.svg": bytes.Repeat([]byte("a"), branding.MaxFileBytes+1)},
			fields:  [][2]string{{"productName", "Acme"}},
			message: `portalLogoLight: the file must be 1 to 131072 bytes (128 KiB); upload another file or remove it`,
		},
		{
			name:    "a stored PNG that is not one",
			stored:  map[string][]byte{"logo-light.svg": svg, "logo-dark.png": []byte("GIF89a")},
			fields:  [][2]string{{"productName", "Acme"}, {"aboutText", "About Acme"}},
			message: `logoDark: the file is not a PNG image; upload another file or remove it`,
		},
		{
			name:    "a stored ICO favicon that is not one",
			stored:  map[string][]byte{"portal-favicon.ico": []byte("not an icon")},
			fields:  [][2]string{{"productName", "Acme"}},
			files:   []formFile{{"logoLight", "l.svg", svg}},
			message: `portalFavicon: the file is not an ICO icon; upload another file or remove it`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBrandingFixture(t)
			f.seed(t, settingsCM("7", nil, tc.stored))
			rr := f.do(t, saveRequest(t, "7", tc.fields, tc.files...))
			require.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
			code, msg := errorMessage(t, rr)
			assert.Equal(t, "BAD_REQUEST", code)
			assert.Equal(t, tc.message, msg)
			assert.NotContains(t, msg, "alert", "stored content is never echoed")
			assert.Empty(t, f.writes())
		})
	}
}

func TestBrandingAPI_BadStoredFileCanBeReplacedOrRemoved(t *testing.T) {
	svg := []byte(testLogoSVG)
	stored := map[string][]byte{"logo-light.svg": svg, "logo-dark.svg": []byte(scriptLogo)}
	for _, tc := range []struct {
		name   string
		fields [][2]string
		files  []formFile
		want   map[string][]byte
	}{
		{"replaced", [][2]string{{"productName", "Acme"}}, []formFile{{"logoDark", "dark.png", testPNG}},
			map[string][]byte{"logo-light.svg": svg, "logo-dark.png": testPNG}},
		{"removed", [][2]string{{"productName", "Acme"}, {"remove", "logoDark"}}, nil,
			map[string][]byte{"logo-light.svg": svg}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBrandingFixture(t)
			f.seed(t, settingsCM("7", nil, stored))
			rr := f.do(t, saveRequest(t, "7", tc.fields, tc.files...))
			require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
			assert.Equal(t, tc.want, f.settings(t).BinaryData)
		})
	}
}

func TestBrandingAPI_BodyTooLarge(t *testing.T) {
	f := newBrandingFixture(t)
	big := bytes.Repeat([]byte("a"), maxBrandingRequestBytes+1)
	rr := f.do(t, saveRequest(t, "", [][2]string{{"productName", "Acme"}}, formFile{"logoLight", "l.svg", big}))
	require.Equal(t, http.StatusRequestEntityTooLarge, rr.Code, rr.Body.String())
	code, _ := errorMessage(t, rr)
	assert.Equal(t, "REQUEST_ENTITY_TOO_LARGE", code)

	// Chunked requests without Content-Length are still bounded by the read limit.
	req := httptest.NewRequest(http.MethodPut, testSettingsURL,
		io.MultiReader(bytes.NewReader(bytes.Repeat([]byte("preamble line\r\n"), maxBrandingRequestBytes/10)), strings.NewReader("--b\r\n")))
	req.ContentLength = -1
	req.Header.Set("Content-Type", "multipart/form-data; boundary=b")
	rr = f.do(t, req)
	assert.Equal(t, http.StatusRequestEntityTooLarge, rr.Code, rr.Body.String())
	assert.Empty(t, f.writes())
}

func TestBrandingAPI_NotMultipart(t *testing.T) {
	f := newBrandingFixture(t)
	req := httptest.NewRequest(http.MethodPut, testSettingsURL, strings.NewReader(`{"productName":"Acme"}`))
	req.Header.Set("Content-Type", "application/json")
	rr := f.do(t, req)
	assert.Equal(t, http.StatusBadRequest, rr.Code)
}

func TestBrandingAPI_IfMatch(t *testing.T) {
	f := newBrandingFixture(t)
	f.seed(t, settingsCM("7", nil, nil))

	rr := f.do(t, saveRequest(t, "6", [][2]string{{"productName", "Acme"}}))
	require.Equal(t, http.StatusConflict, rr.Code, rr.Body.String())
	code, msg := errorMessage(t, rr)
	assert.Equal(t, "CONFLICT", code)
	assert.Contains(t, msg, "changed since they were loaded")

	rr = f.do(t, saveRequest(t, "", [][2]string{{"productName", "Acme"}}))
	require.Equal(t, http.StatusConflict, rr.Code, "a missing If-Match is refused when settings exist")
	_, msg = errorMessage(t, rr)
	assert.Contains(t, msg, "send If-Match")
	assert.Empty(t, f.writes())

	rr = f.do(t, saveRequest(t, "7", [][2]string{{"productName", "Acme"}}))
	assert.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
}

func TestBrandingAPI_WithoutTheOperatorsConfigMap(t *testing.T) {
	f := newBrandingFixture(t)
	withoutBrandConfigMap(f, t)
	rr := f.do(t, saveRequest(t, "7", [][2]string{{"productName", "Acme"}}))
	require.Equal(t, http.StatusConflict, rr.Code, rr.Body.String())
	code, msg := errorMessage(t, rr)
	assert.Equal(t, "CONFLICT", code)
	assert.Equal(t, "the brand ConfigMap is missing; the dashboard operator is re-creating it, so try again in a few seconds", msg)

	req := httptest.NewRequest(http.MethodDelete, testSettingsURL, nil)
	req.Header.Set("If-Match", "7")
	assert.Equal(t, http.StatusConflict, f.do(t, req).Code)
	assert.Empty(t, f.writes(), "core-bff never creates the brand ConfigMap")
}

func TestBrandingAPI_DeleteResetsToEmpty(t *testing.T) {
	f := newBrandingFixture(t)
	f.seed(t, settingsCM("7", nil, map[string][]byte{"logo-light.svg": []byte(testLogoSVG)}))
	_, body := f.get(t)
	require.Equal(t, models.BrandingStateLive, body.Status.State)
	require.NotNil(t, f.app.brands.current().brand)

	req := httptest.NewRequest(http.MethodDelete, testSettingsURL, nil)
	req.Header.Set("If-Match", "6")
	assert.Equal(t, http.StatusConflict, f.do(t, req).Code, "stale")

	req = httptest.NewRequest(http.MethodDelete, testSettingsURL, nil)
	req.Header.Set("If-Match", "7")
	rr := f.do(t, req)
	require.Equal(t, http.StatusNoContent, rr.Code, rr.Body.String())
	cm := f.settings(t)
	require.NotNil(t, cm, "reset never deletes the ConfigMap")
	assert.Empty(t, cm.Data)
	assert.Empty(t, cm.BinaryData)
	assert.Equal(t, "kept", cm.Labels["example.com/team"])
	require.Len(t, f.writes(), 1)
	assert.Equal(t, "update", f.writes()[0].GetVerb())
	assert.Nil(t, f.app.brands.current().brand, "the replica that reset serves the default page at once")

	_, body = f.get(t)
	assert.Equal(t, models.BrandingStateNone, body.Status.State)

	logs := f.changeLogs(t)
	require.Len(t, logs, 1)
	assert.Equal(t, "branding.reset", logs[0]["action"])
	assert.Equal(t, brandingUser, logs[0]["user"])

	req = httptest.NewRequest(http.MethodDelete, testSettingsURL, nil)
	req.Header.Set("If-Match", body.ResourceVersion)
	rr = f.do(t, req)
	assert.Equal(t, http.StatusNoContent, rr.Code, "resetting an empty brand is a no-op")
	assert.Len(t, f.writes(), 1, "nothing written")
	assert.Len(t, f.changeLogs(t), 1, "no change, no change log")
}

func TestBrandingAPI_FileHeaders(t *testing.T) {
	f := newBrandingFixture(t)
	f.seed(t, settingsCM("7", nil, map[string][]byte{"logo-light.svg": []byte(testLogoSVG), "favicon.ico": {0, 0, 1, 0, 9}}))

	for _, tc := range []struct{ slot, contentType, body string }{
		{"logoLight", "image/svg+xml", testLogoSVG},
		{"favicon", "image/x-icon", string([]byte{0, 0, 1, 0, 9})},
	} {
		rr := f.do(t, httptest.NewRequest(http.MethodGet, testSettingsURL+"/files/"+tc.slot, nil))
		require.Equal(t, http.StatusOK, rr.Code, tc.slot)
		assert.Equal(t, tc.body, rr.Body.String())
		h := rr.Header()
		assert.Equal(t, tc.contentType, h.Get("Content-Type"))
		assert.Equal(t, "nosniff", h.Get("X-Content-Type-Options"))
		assert.Equal(t, "default-src 'none'; style-src 'unsafe-inline'; sandbox", h.Get("Content-Security-Policy"))
		assert.Equal(t, "same-origin", h.Get("Cross-Origin-Resource-Policy"))
		assert.Contains(t, h.Get("Cache-Control"), "no-store")
	}
	for _, slot := range []string{"logoDark", "background", "logo-light.svg", "..%2Fsecret"} {
		rr := f.do(t, httptest.NewRequest(http.MethodGet, testSettingsURL+"/files/"+slot, nil))
		assert.Equal(t, http.StatusNotFound, rr.Code, slot)
	}
}

func TestBrandingAPI_FileWithoutSettingsIsNotFound(t *testing.T) {
	f := newBrandingFixture(t)
	rr := f.do(t, httptest.NewRequest(http.MethodGet, testSettingsURL+"/files/logoLight", nil))
	assert.Equal(t, http.StatusNotFound, rr.Code)
}

// The status is this core-bff's own load of the stored brand.
func TestBrandingAPI_StatusFromThisCoreBffsLoad(t *testing.T) {
	f := newBrandingFixture(t)
	_, body := f.get(t)
	assert.Equal(t, models.BrandingStatus{State: models.BrandingStateNone}, body.Status)

	f.seed(t, settingsCM("7", nil, map[string][]byte{"logo-light.svg": []byte(testLogoSVG)}))
	_, body = f.get(t)
	assert.Equal(t, models.BrandingStatus{State: models.BrandingStateLive}, body.Status, "GET reads a version the loader has not seen")

	// Written past the API: a script in the light logo.
	f.seed(t, settingsCM("8", nil, map[string][]byte{"logo-light.svg": []byte(scriptLogo)}))
	_, body = f.get(t)
	assert.Equal(t, models.BrandingStateInvalid, body.Status.State)
	assert.Equal(t, `logoLight: the file is not an accepted SVG `+
		`(logos may not contain scripts, event handlers, external references or style blocks); upload another file or remove it`, body.Status.Message)
	assert.NotContains(t, body.Status.Message, "alert", "stored content is never echoed")
	v := f.app.brands.current()
	assert.Equal(t, "7", v.version, "the last good brand stays served")
	require.NotNil(t, v.brand)
	assert.Equal(t, "Acme", v.brand.Name)
}

// When the read fails, the page says the brand is loading rather than guessing.
func TestBrandingAPI_StatusWhenTheLoaderCannotRead(t *testing.T) {
	f := newBrandingFixture(t)
	f.seed(t, settingsCM("7", nil, nil))
	f.app.brands.store = failingVersion{f.app.repositories.BrandingSettings}
	_, body := f.get(t)
	assert.Equal(t, models.BrandingStatus{State: models.BrandingStateLoading}, body.Status)
}

type failingVersion struct {
	repositories.BrandingSettingsStore
}

func (failingVersion) Version(context.Context) (string, error) {
	return "", errors.New("API down")
}

// When the cluster client returns Forbidden, the handler maps it to HTTP 403 per the shared error shape.
func TestBrandingAPI_KubernetesForbiddenIs403(t *testing.T) {
	f := newBrandingFixture(t)
	f.cs.PrependReactor("get", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, k8serrors.NewForbidden(corev1.Resource("configmaps"), brandCMName, errors.New("denied"))
	})
	rr, _ := f.get(t)
	assert.Equal(t, http.StatusForbidden, rr.Code)
}

// A save or reset runs with the caller's own token; when Kubernetes refuses it, the page gets a
// message it can show as it is.
func TestBrandingAPI_CallerNotAllowedToWrite(t *testing.T) {
	f := newBrandingFixture(t)
	f.cs.PrependReactor("update", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, k8serrors.NewForbidden(corev1.Resource("configmaps"), brandCMName, errors.New("RBAC: secret detail"))
	})
	rr := f.do(t, saveRequest(t, "1", [][2]string{{"productName", "Acme"}}))
	require.Equal(t, http.StatusForbidden, rr.Code, rr.Body.String())
	code, msg := errorMessage(t, rr)
	assert.Equal(t, "FORBIDDEN", code)
	assert.Equal(t, "your account is not allowed to change the brand settings", msg)

	f.seed(t, settingsCM("7", nil, nil))
	req := httptest.NewRequest(http.MethodDelete, testSettingsURL, nil)
	req.Header.Set("If-Match", "7")
	rr = f.do(t, req)
	require.Equal(t, http.StatusForbidden, rr.Code)
	_, msg = errorMessage(t, rr)
	assert.Equal(t, "your account is not allowed to change the brand settings", msg)
	assert.Empty(t, f.changeLogs(t))
}

// No caller credential means no write; there is no service-account fallback.
func TestBrandingAPI_WriteWithoutCallerIdentity(t *testing.T) {
	f := newBrandingFixture(t)
	repos := repositories.NewRepositories(repositories.RepositoriesConfig{
		Platform: config.PlatformOpenShift, PlatformConfirmed: true, SAClientset: f.cs, Namespace: brandingNS,
		CallerClients: func(context.Context) (kubernetes.Interface, dynamic.Interface, error) {
			return nil, nil, fmt.Errorf("no caller identity on the request: %w", httpcontract.ErrIdentityUnresolved)
		},
	})
	f.app.repositories = repos
	rr := f.do(t, saveRequest(t, "1", [][2]string{{"productName", "Acme"}}))
	assert.Equal(t, http.StatusUnauthorized, rr.Code, rr.Body.String())
	assert.Empty(t, f.writes())
}

// fromFileCM mirrors `oc create configmap --from-file` as documented in docs/branding.md: the SVG
// logo is valid UTF-8 and lands under data, the PNG favicon under binaryData.
func fromFileCM(rv string) *corev1.ConfigMap {
	cm := settingsCM(rv, nil, map[string][]byte{"favicon.png": testPNG})
	cm.Data["logo-light.svg"] = testLogoSVG
	return cm
}

func TestBrandingAPI_FilesUnderDataAreListedAndServed(t *testing.T) {
	f := newBrandingFixture(t)
	f.seed(t, fromFileCM("7"))

	rr, body := f.get(t)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Contains(t, body.Files, "logoLight")
	assert.Equal(t, "logo-light.svg", body.Files["logoLight"].Key)
	assert.Equal(t, len(testLogoSVG), body.Files["logoLight"].Size)
	require.Contains(t, body.Files, "favicon")
	assert.Equal(t, "favicon.png", body.Files["favicon"].Key)

	rr = f.do(t, httptest.NewRequest(http.MethodGet, testSettingsURL+"/files/logoLight", nil))
	require.Equal(t, http.StatusOK, rr.Code)
	assert.Equal(t, testLogoSVG, rr.Body.String())
}

func TestBrandingAPI_SaveWithFilesUnderData(t *testing.T) {
	for _, tc := range []struct {
		name   string
		fields [][2]string
		files  []formFile
		want   map[string][]byte
	}{
		{
			name:   "a text-only save keeps both files, the SVG moves to binaryData",
			fields: [][2]string{{"productName", "Acme"}, {"aboutText", "About Acme"}},
			want:   map[string][]byte{"logo-light.svg": []byte(testLogoSVG), "favicon.png": testPNG},
		},
		{
			name:   "removing the slot stored under data removes it",
			fields: [][2]string{{"productName", "Acme"}, {"remove", "logoLight"}},
			want:   map[string][]byte{"favicon.png": testPNG},
		},
		{
			name:   "replacing it with another extension drops the old data key",
			fields: [][2]string{{"productName", "Acme"}},
			files:  []formFile{{"logoLight", "logo.png", testPNG}},
			want:   map[string][]byte{"logo-light.png": testPNG, "favicon.png": testPNG},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBrandingFixture(t)
			f.seed(t, fromFileCM("7"))

			rr := f.do(t, saveRequest(t, "7", tc.fields, tc.files...))
			require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())

			cm := f.settings(t)
			for key := range cm.Data {
				_, isSlot := branding.SlotForKey(key)
				assert.False(t, isSlot, "no file stays under data: %q", key)
			}
			assert.Equal(t, tc.want, cm.BinaryData)
		})
	}
}

// The user name in the change log is best effort: a lookup that fails after the write gives
// "unknown", never a failed save or reset.
func TestBrandingAPI_FailedUserLookupKeepsTheChange(t *testing.T) {
	f := newBrandingFixture(t)
	f.app.kubernetesClientFactory = &staticClientFactory{client: &brandingAdminClient{admin: true, failUserAfter: 1}}
	rr := f.do(t, saveRequest(t, "1", [][2]string{{"productName", "Acme"}}))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	assert.Equal(t, "Acme", f.settings(t).Data[branding.KeyProductName])

	f.app.kubernetesClientFactory = &staticClientFactory{client: &brandingAdminClient{admin: true, failUserAfter: 1}}
	req := httptest.NewRequest(http.MethodDelete, testSettingsURL, nil)
	req.Header.Set("If-Match", f.settings(t).ResourceVersion)
	rr = f.do(t, req)
	require.Equal(t, http.StatusNoContent, rr.Code, rr.Body.String())

	logs := f.changeLogs(t)
	require.Len(t, logs, 2)
	for _, l := range logs {
		assert.Equal(t, "unknown", l["user"])
	}
}

// A user-name lookup that hangs is cut off at brandingUserLookupTimeout: the save answers and the
// log line says "unknown".
func TestBrandingAPI_SlowUserLookupDoesNotHoldTheSave(t *testing.T) {
	old := brandingUserLookupTimeout
	brandingUserLookupTimeout = 50 * time.Millisecond
	t.Cleanup(func() { brandingUserLookupTimeout = old })
	f := newBrandingFixture(t)
	f.app.kubernetesClientFactory = &staticClientFactory{client: &brandingAdminClient{admin: true, failUserAfter: 1, hangUser: true}}
	var rr *httptest.ResponseRecorder
	within(t, 2*time.Second, "a save whose user lookup hangs", func() {
		rr = f.do(t, saveRequest(t, "1", [][2]string{{"productName", "Acme"}}))
	})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	logs := f.changeLogs(t)
	require.Len(t, logs, 1)
	assert.Equal(t, "unknown", logs[0]["user"])
}

// The caller's client makes the write; the service account and the caller are two clients over
// one cluster here.
func TestBrandingAPI_TheCallersClientMakesTheWrite(t *testing.T) {
	f := newBrandingFixture(t)
	caller := &fake.Clientset{}
	caller.AddReactor("*", "*", k8stesting.ObjectReaction(f.cs.Tracker()))
	repos := repositories.NewRepositories(repositories.RepositoriesConfig{
		Platform: config.PlatformOpenShift, PlatformConfirmed: true, SAClientset: f.cs,
		CallerClients: func(context.Context) (kubernetes.Interface, dynamic.Interface, error) {
			return caller, nil, nil
		},
		Namespace: brandingNS,
	})
	repos.BrandingSettings = fullGetVersion{repos.BrandingSettings}
	f.app.repositories = repos
	f.app.brands.store = repos.BrandingSettings

	rr := f.do(t, saveRequest(t, "1", [][2]string{{"productName", "Acme"}}))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())

	var updates int
	for _, a := range caller.Actions() {
		if a.GetVerb() == "update" && a.GetResource().Resource == "configmaps" {
			updates++
		}
	}
	assert.Equal(t, 1, updates, "the caller's client made the write")
	assert.Empty(t, f.writes(), "the service account wrote nothing")
}

// After a write that worked, a failed read of the brand does not fail the save: the answer is 200
// with status Loading, and the next poll serves the saved brand.
func TestBrandingAPI_SaveWhoseRefreshFailsStillAnswers200(t *testing.T) {
	f := newBrandingFixture(t)
	working := f.app.brands.store
	f.app.brands.store = failingVersion{working}
	rr := f.do(t, saveRequest(t, "1", [][2]string{{"productName", "Acme"}}))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var body models.BrandingSettings
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	assert.Equal(t, models.BrandingStateLoading, body.Status.State)
	assert.Nil(t, f.app.brands.current().brand, "the pod still serves what it served before")

	f.app.brands.store = working
	f.app.brands.poll(context.Background())
	v := f.app.brands.current()
	require.NotNil(t, v.brand)
	assert.Equal(t, "Acme", v.brand.Name)
	assert.Equal(t, body.ResourceVersion, v.version)
}

// Two saves in a row, the second based on the first: the pod ends on the second.
func TestBrandingAPI_TwoSavesEndOnTheLast(t *testing.T) {
	f := newBrandingFixture(t)
	rr := f.do(t, saveRequest(t, "1", [][2]string{{"productName", "First"}}))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var first models.BrandingSettings
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &first))

	rr = f.do(t, saveRequest(t, first.ResourceVersion, [][2]string{{"productName", "Second"}}))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var second models.BrandingSettings
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &second))
	assert.Equal(t, models.BrandingStateLive, second.Status.State)
	v := f.app.brands.current()
	require.NotNil(t, v.brand)
	assert.Equal(t, "Second", v.brand.Name)
	assert.Equal(t, second.ResourceVersion, v.version)
}
