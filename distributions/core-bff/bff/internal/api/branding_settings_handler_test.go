package api

// RHAISTRAT-3163 POC: coverage of the branding settings endpoint exposed to cluster admins.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/branding"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/config"
	k8s "github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/integrations/kubernetes"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/models"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/repositories"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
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
}

func (c *brandingAdminClient) GetUser(context.Context, *k8s.RequestIdentity) (string, error) {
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

func withoutBrandingFlag(a *App) { a.config.EnableBrandingAdminAPI = false }
func asNonAdmin(a *App) {
	a.kubernetesClientFactory = &staticClientFactory{client: &brandingAdminClient{admin: false}}
}
func onXKS(a *App) { a.config.PlatformType = config.PlatformXKS }

// newBrandingFixture wires an OpenShift App with branding admin enabled; persistence uses a fake clientset
// that bumps resourceVersion on ConfigMap create/update the way a real apiserver would.
func newBrandingFixture(t *testing.T, opts ...brandingOption) *brandingFixture {
	t.Helper()
	f := &brandingFixture{cs: fake.NewSimpleClientset(), logs: &bytes.Buffer{}}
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
		a.config.EnableBrandingAdminAPI = true
		a.config.Namespace = brandingNS
		a.kubernetesClientFactory = &staticClientFactory{client: &brandingAdminClient{admin: true}}
		a.repositories = repositories.NewRepositories(repositories.RepositoriesConfig{
			Platform:          config.PlatformOpenShift,
			PlatformConfirmed: true,
			SAClientset:       f.cs,
			Namespace:         brandingNS,
		})
	})
	for _, o := range opts {
		o(f.app)
	}
	return f
}

func (f *brandingFixture) do(t *testing.T, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	rr := httptest.NewRecorder()
	f.app.Routes().ServeHTTP(rr, req)
	return rr
}

func (f *brandingFixture) get(t *testing.T) (*httptest.ResponseRecorder, models.BrandingSettings) {
	t.Helper()
	rr := f.do(t, httptest.NewRequest(http.MethodGet, BrandingSettingsPath, nil))
	var body models.BrandingSettings
	if rr.Code == http.StatusOK {
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	}
	return rr, body
}

func (f *brandingFixture) seed(t *testing.T, cm *corev1.ConfigMap) {
	t.Helper()
	require.NoError(t, f.cs.Tracker().Add(cm))
}

func (f *brandingFixture) settings(t *testing.T) *corev1.ConfigMap {
	t.Helper()
	cm, err := f.cs.CoreV1().ConfigMaps(brandingNS).Get(context.Background(), repositories.BrandingSettingsConfigMapName, metav1.GetOptions{})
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
	req := httptest.NewRequest(http.MethodPut, BrandingSettingsPath, &body)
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

func settingsCM(rv string, annotations map[string]string, files map[string][]byte) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name: repositories.BrandingSettingsConfigMapName, Namespace: brandingNS,
			ResourceVersion: rv, Annotations: annotations,
		},
		Data:       map[string]string{repositories.BrandingKeyProductName: "Acme"},
		BinaryData: files,
	}
}

func generatedCM(annotations map[string]string) *corev1.ConfigMap {
	return &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
		Name: repositories.BrandingGeneratedConfigMapName, Namespace: brandingNS, Annotations: annotations,
	}}
}

func allBrandingRequests(t *testing.T) []*http.Request {
	return []*http.Request{
		httptest.NewRequest(http.MethodGet, BrandingSettingsPath, nil),
		saveRequest(t, "", [][2]string{{"productName", "Acme"}}),
		httptest.NewRequest(http.MethodDelete, BrandingSettingsPath, nil),
		httptest.NewRequest(http.MethodGet, BrandingSettingsPath+"/files/logoLight", nil),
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

func TestBrandingAPI_FlagOffRoutesAbsent(t *testing.T) {
	f := newBrandingFixture(t, withoutBrandingFlag)
	for _, req := range allBrandingRequests(t) {
		rr := f.do(t, req)
		assert.Contains(t, []int{http.StatusNotFound, http.StatusMethodNotAllowed}, rr.Code, "%s %s", req.Method, req.URL.Path)
	}
	assert.Empty(t, f.cs.Actions())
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
		Files:  map[string]models.BrandingFile{},
		Status: models.BrandingStatus{State: models.BrandingStateNone},
	}, body)
	assert.Contains(t, rr.Body.String(), `"files":{}`, "an empty object, not null")
}

func TestBrandingAPI_SaveCreatesWithOneWrite(t *testing.T) {
	f := newBrandingFixture(t)
	rr := f.do(t, saveRequest(t, "", [][2]string{
		{"productName", "  Acme AI Cloud "},
		{"portalName", "Acme Portal"},
		{"aboutText", "Line one\r\nLine two"},
	}, formFile{"logoLight", "my logo.SVG", []byte(testLogoSVG)}, formFile{"favicon", "icon.png", testPNG}))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())

	require.Len(t, f.writes(), 1, "a save is exactly one ConfigMap write")
	assert.Equal(t, "create", f.writes()[0].GetVerb())

	var body models.BrandingSettings
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	assert.Equal(t, "Acme AI Cloud", body.ProductName)
	assert.Equal(t, "Acme Portal", body.PortalName)
	assert.Equal(t, "Line one\nLine two", body.AboutText)
	assert.Equal(t, brandingUser, body.ChangedBy)
	assert.NotEmpty(t, body.ChangedAt)
	assert.NotEmpty(t, body.ResourceVersion)
	assert.Equal(t, models.BrandingStatePending, body.Status.State)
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
	assert.Equal(t, brandingUser, cm.Annotations[repositories.BrandingChangedByAnnotation])

	logs := f.changeLogs(t)
	require.Len(t, logs, 1, "one log line per change")
	assert.Equal(t, "branding.save", logs[0]["action"])
	assert.Equal(t, brandingUser, logs[0]["user"])
	assert.Len(t, logs[0]["contentSHA256"], 64)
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

	rr := f.do(t, saveRequest(t, `"7"`, [][2]string{{"productName", "Acme"}, {"remove", "favicon"}},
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
			"logoLight: the SVG is not accepted"},
		{"SVG with a <use> in a clip path", [][2]string{{"productName", "Acme"}}, []formFile{{"logoLight", "logo.svg", []byte(clipUseLogo)}},
			"logoLight: the SVG is not accepted: a clip path, mask or pattern holds a <use> element; export it again with clip paths expanded"},
		{"SVG with a repeated id", [][2]string{{"productName", "Acme"}}, []formFile{{"logoLight", "logo.svg",
			[]byte(`<svg xmlns="http://www.w3.org/2000/svg"><rect id="a"/><rect id="a"/></svg>`)}},
			"logoLight: the SVG is not accepted: two elements have the same id; each id must be unique"},
		{"name with <", [][2]string{{"productName", "Acme <b>"}}, nil, "productName: must not contain <, > or control characters"},
		{"portal name too long", [][2]string{{"productName", "Acme"}, {"portalName", strings.Repeat("p", 65)}}, nil, "portalName: must be at most 64 characters"},
		{"about text too long", [][2]string{{"productName", "Acme"}, {"aboutText", strings.Repeat("a", 1001)}}, nil, "aboutText: must be at most 1,000 characters"},
		{"about text with a control character", [][2]string{{"productName", "Acme"}, {"aboutText", "bell\a"}}, nil, "aboutText: must not contain control characters"},
		{"missing product name", nil, nil, "productName: is required"},
		{"blank product name", [][2]string{{"productName", "   "}}, nil, "productName: must not be empty"},
		{"PNG that is not one", [][2]string{{"productName", "Acme"}}, []formFile{{"logoDark", "logo.png", []byte("GIF89a")}}, "logoDark: the file is not a PNG image"},
		{"ICO in a logo slot", [][2]string{{"productName", "Acme"}}, []formFile{{"logoDark", "logo.ico", []byte{0, 0, 1, 0}}}, "logoDark: the file type is not allowed; use .svg, .png"},
		{"file too large", [][2]string{{"productName", "Acme"}}, []formFile{{"favicon", "f.svg", bytes.Repeat([]byte("a"), branding.MaxFileBytes+1)}}, "favicon: the file must be 1 to 131072 bytes"},
		{"empty file", [][2]string{{"productName", "Acme"}}, []formFile{{"favicon", "f.svg", nil}}, "favicon: the file must be 1 to 131072 bytes"},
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

// The operator blocks a dark logo without a light counterpart; after merging uploads, removals, and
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

// Files kept from storage are validated like new uploads, so invalid blobs written into the settings
// ConfigMap outside the dashboard fail here rather than relying on the operator alone.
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
			message: `logoLight: the stored file "logo-light.svg" is not accepted: it is not an accepted SVG (logos may not contain scripts, event handlers, external references or style blocks); upload a new one or remove it`,
		},
		{
			name:    "a stored SVG with a <use> whose target is missing",
			stored:  map[string][]byte{"logo-light.svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg"><use href="#gone"/></svg>`)},
			fields:  [][2]string{{"productName", "Acme"}},
			message: `logoLight: the stored file "logo-light.svg" is not accepted: it is not an accepted SVG: a <use> element refers to an id that is not in the file; upload a new one or remove it`,
		},
		{
			name:    "a zero-byte stored favicon",
			stored:  map[string][]byte{"logo-light.svg": svg, "favicon.png": {}},
			fields:  [][2]string{{"productName", "Acme"}},
			message: `favicon: the stored file "favicon.png" is not accepted: it must be 1 to 131072 bytes (128 KiB); upload a new one or remove it`,
		},
		{
			name:    "an oversize stored portal logo",
			stored:  map[string][]byte{"portal-logo-light.svg": bytes.Repeat([]byte("a"), branding.MaxFileBytes+1)},
			fields:  [][2]string{{"productName", "Acme"}},
			message: `portalLogoLight: the stored file "portal-logo-light.svg" is not accepted: it must be 1 to 131072 bytes (128 KiB); upload a new one or remove it`,
		},
		{
			name:    "a stored PNG that is not one",
			stored:  map[string][]byte{"logo-light.svg": svg, "logo-dark.png": []byte("GIF89a")},
			fields:  [][2]string{{"productName", "Acme"}, {"aboutText", "About Acme"}},
			message: `logoDark: the stored file "logo-dark.png" is not accepted: it is not a PNG image; upload a new one or remove it`,
		},
		{
			name:    "a stored ICO favicon that is not one",
			stored:  map[string][]byte{"portal-favicon.ico": []byte("not an icon")},
			fields:  [][2]string{{"productName", "Acme"}},
			files:   []formFile{{"logoLight", "l.svg", svg}},
			message: `portalFavicon: the stored file "portal-favicon.ico" is not accepted: it is not an ICO icon; upload a new one or remove it`,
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

func TestBrandingAPI_TotalSizeLimit(t *testing.T) {
	files := map[string][]byte{}
	for i := range 7 {
		files[strconv.Itoa(i)] = make([]byte, branding.MaxFileBytes)
	}
	err := checkBrandingTotal(files)
	var reqErr *brandingRequestError
	require.ErrorAs(t, err, &reqErr)
	assert.Equal(t, http.StatusBadRequest, reqErr.status)
	assert.Contains(t, reqErr.message, "files: all files together must be at most 819200 bytes")
	delete(files, "6")
	assert.NoError(t, checkBrandingTotal(files), "six full slots (768 KiB) fit")
}

func TestBrandingAPI_BodyTooLarge(t *testing.T) {
	f := newBrandingFixture(t)
	big := bytes.Repeat([]byte("a"), maxBrandingRequestBytes+1)
	rr := f.do(t, saveRequest(t, "", [][2]string{{"productName", "Acme"}}, formFile{"logoLight", "l.svg", big}))
	require.Equal(t, http.StatusRequestEntityTooLarge, rr.Code, rr.Body.String())
	code, _ := errorMessage(t, rr)
	assert.Equal(t, "REQUEST_ENTITY_TOO_LARGE", code)

	// Chunked requests without Content-Length are still bounded by the read limit.
	req := httptest.NewRequest(http.MethodPut, BrandingSettingsPath,
		io.MultiReader(bytes.NewReader(bytes.Repeat([]byte("preamble line\r\n"), maxBrandingRequestBytes/10)), strings.NewReader("--b\r\n")))
	req.ContentLength = -1
	req.Header.Set("Content-Type", "multipart/form-data; boundary=b")
	rr = f.do(t, req)
	assert.Equal(t, http.StatusRequestEntityTooLarge, rr.Code, rr.Body.String())
	assert.Empty(t, f.writes())
}

func TestBrandingAPI_NotMultipart(t *testing.T) {
	f := newBrandingFixture(t)
	req := httptest.NewRequest(http.MethodPut, BrandingSettingsPath, strings.NewReader(`{"productName":"Acme"}`))
	req.Header.Set("Content-Type", "application/json")
	rr := f.do(t, req)
	assert.Equal(t, http.StatusUnsupportedMediaType, rr.Code)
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

func TestBrandingAPI_IfMatchWithoutSettings(t *testing.T) {
	f := newBrandingFixture(t)
	rr := f.do(t, saveRequest(t, "7", [][2]string{{"productName", "Acme"}}))
	assert.Equal(t, http.StatusConflict, rr.Code, "the settings the client loaded are gone")
	assert.Empty(t, f.writes())
}

func TestBrandingAPI_ManagedExternally(t *testing.T) {
	f := newBrandingFixture(t)
	f.seed(t, settingsCM("7", map[string]string{repositories.BrandingManagedExternallyAnnotation: "true"}, nil))

	_, body := f.get(t)
	assert.True(t, body.ManagedExternally)

	rr := f.do(t, saveRequest(t, "7", [][2]string{{"productName", "Acme"}}))
	require.Equal(t, http.StatusConflict, rr.Code)
	_, msg := errorMessage(t, rr)
	assert.Contains(t, msg, "managed outside the dashboard")

	req := httptest.NewRequest(http.MethodDelete, BrandingSettingsPath, nil)
	req.Header.Set("If-Match", "7")
	assert.Equal(t, http.StatusConflict, f.do(t, req).Code)
	assert.Empty(t, f.writes())
}

func TestBrandingAPI_DeleteResets(t *testing.T) {
	f := newBrandingFixture(t)
	f.seed(t, settingsCM("7", nil, map[string][]byte{"logo-light.svg": []byte(testLogoSVG)}))

	req := httptest.NewRequest(http.MethodDelete, BrandingSettingsPath, nil)
	req.Header.Set("If-Match", "6")
	assert.Equal(t, http.StatusConflict, f.do(t, req).Code, "stale")

	req = httptest.NewRequest(http.MethodDelete, BrandingSettingsPath, nil)
	req.Header.Set("If-Match", "7")
	rr := f.do(t, req)
	require.Equal(t, http.StatusNoContent, rr.Code, rr.Body.String())
	assert.Nil(t, f.settings(t))
	require.Len(t, f.writes(), 1)
	del := f.writes()[0].(k8stesting.DeleteActionImpl)
	require.NotNil(t, del.DeleteOptions.Preconditions)
	assert.Equal(t, "7", *del.DeleteOptions.Preconditions.ResourceVersion)

	_, body := f.get(t)
	assert.Equal(t, models.BrandingStateNone, body.Status.State)

	logs := f.changeLogs(t)
	require.Len(t, logs, 1)
	assert.Equal(t, "branding.reset", logs[0]["action"])
	assert.Equal(t, brandingUser, logs[0]["user"])

	rr = f.do(t, httptest.NewRequest(http.MethodDelete, BrandingSettingsPath, nil))
	assert.Equal(t, http.StatusNoContent, rr.Code, "resetting when nothing is stored is a no-op")
	assert.Len(t, f.changeLogs(t), 1, "no change, no change log")
}

func TestBrandingAPI_FileHeaders(t *testing.T) {
	f := newBrandingFixture(t)
	f.seed(t, settingsCM("7", nil, map[string][]byte{"logo-light.svg": []byte(testLogoSVG), "favicon.ico": {0, 0, 1, 0, 9}}))

	for _, tc := range []struct{ slot, contentType, body string }{
		{"logoLight", "image/svg+xml", testLogoSVG},
		{"favicon", "image/x-icon", string([]byte{0, 0, 1, 0, 9})},
	} {
		rr := f.do(t, httptest.NewRequest(http.MethodGet, BrandingSettingsPath+"/files/"+tc.slot, nil))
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
		rr := f.do(t, httptest.NewRequest(http.MethodGet, BrandingSettingsPath+"/files/"+slot, nil))
		assert.Equal(t, http.StatusNotFound, rr.Code, slot)
	}
}

func TestBrandingAPI_FileWithoutSettingsIsNotFound(t *testing.T) {
	f := newBrandingFixture(t)
	rr := f.do(t, httptest.NewRequest(http.MethodGet, BrandingSettingsPath+"/files/logoLight", nil))
	assert.Equal(t, http.StatusNotFound, rr.Code)
}

func TestBrandingAPI_StatusFromGeneratedConfigMap(t *testing.T) {
	ann := func(source, status, statusVersion, msg string) map[string]string {
		return map[string]string{
			repositories.BrandingSourceVersionAnnotation: source,
			repositories.BrandingStatusAnnotation:        status,
			repositories.BrandingStatusVersionAnnotation: statusVersion,
			repositories.BrandingStatusMessageAnnotation: msg,
		}
	}
	for _, tc := range []struct {
		name      string
		settings  bool
		generated map[string]string
		want      models.BrandingStatus
	}{
		{"none", false, ann("7", "Applied", "7", ""), models.BrandingStatus{State: "None"}},
		{"pending without generated", true, nil, models.BrandingStatus{State: "Pending"}},
		{"pending older applied", true, ann("5", "Applied", "5", ""), models.BrandingStatus{State: "Pending"}},
		{"applied", true, ann("7", "Applied", "7", ""), models.BrandingStatus{State: "Applied"}},
		{"invalid", true, ann("5", "Invalid", "7", "favicon.svg is not an accepted SVG"),
			models.BrandingStatus{State: "Invalid", Message: "favicon.svg is not an accepted SVG"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBrandingFixture(t)
			if tc.settings {
				f.seed(t, settingsCM("7", nil, nil))
			}
			if tc.generated != nil {
				f.seed(t, generatedCM(tc.generated))
			}
			rr, body := f.get(t)
			require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
			assert.Equal(t, tc.want, body.Status)
		})
	}
}

// When the cluster client returns Forbidden, the handler maps it to HTTP 403 per the shared error shape.
func TestBrandingAPI_KubernetesForbiddenIs403(t *testing.T) {
	f := newBrandingFixture(t)
	f.cs.PrependReactor("get", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, k8serrors.NewForbidden(corev1.Resource("configmaps"), repositories.BrandingSettingsConfigMapName, errors.New("denied"))
	})
	rr, _ := f.get(t)
	assert.Equal(t, http.StatusForbidden, rr.Code)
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

	rr = f.do(t, httptest.NewRequest(http.MethodGet, BrandingSettingsPath+"/files/logoLight", nil))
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

			rr := f.do(t, saveRequest(t, `"7"`, tc.fields, tc.files...))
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
