package controller

// RHAISTRAT-3163 POC: The operator materializes a per-UI ConfigMap from dashboard-branding-settings;
// when mounted content diverges from what the cluster holds, dependent workloads restart.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/opendatahub-io/odh-platform-utilities/api/common"
	"github.com/opendatahub-io/odh-platform-utilities/pkg/controller/conditions"
	"github.com/opendatahub-io/odh-platform-utilities/pkg/deploy"
	"github.com/opendatahub-io/odh-platform-utilities/pkg/metadata/labels"

	v1alpha1 "github.com/opendatahub-io/odh-dashboard/dashboard-operator/api/v1alpha1"
)

const (
	dashboardBrandingConfigMapName  = "dashboard-branding"
	maasPortalBrandingConfigMapName = "maas-portal-branding"
	// brandingSettingsConfigMapName holds admin-defined brand data in the applications namespace.
	// Its literal name is hard-coded; reconciliation never derives it from user input.
	brandingSettingsConfigMapName = "dashboard-branding-settings"
	brandingHashAnnotation        = "dashboard.opendatahub.io/branding-hash"
	// Reflects the most recent settings revision; the operator stamps this only on the dashboard-generated ConfigMap.
	// core-bff consults that annotation since its service account lacks permission to get the Dashboard CR.
	brandingSourceVersionAnnotation = "dashboard.opendatahub.io/branding-source-version"
	brandingStatusAnnotation        = "dashboard.opendatahub.io/branding-status"
	brandingStatusVersionAnnotation = "dashboard.opendatahub.io/branding-status-version"
	brandingStatusMessageAnnotation = "dashboard.opendatahub.io/branding-status-message"
	brandingStatusMessageMaxLength  = 1000
	brandingStatusApplied           = "Applied"
	brandingStatusInvalid           = "Invalid"
	conditionBrandingApplied        = "BrandingApplied"
	brandingContractKey             = "branding.json"
	brandingMaxNameLength           = 64
	// brandingMaxAboutTextLength counts Unicode code points, as core-bff's branding.MaxAboutTextRunes does.
	brandingMaxAboutTextLength = 1000
	// Per-file and combined limits: six 128 KiB buckets stay under the overall budget, keeping the
	// administrator settings ConfigMap—keys, filenames, and payload—under Kubernetes' 1 MiB ConfigMap limit.
	brandingMaxAssetBytes = 128 * 1024
	brandingMaxTotalBytes = 800 * 1024

	reasonBrandingApplied         = "Applied"
	reasonBrandingInvalidName     = "InvalidName"
	reasonBrandingInvalidAbout    = "InvalidAboutText"
	reasonBrandingUnknownKey      = "UnknownKey"
	reasonBrandingConflictingKeys = "ConflictingKeys"
	reasonBrandingAssetMissing    = "AssetKeyMissing"
	reasonBrandingAssetInvalid    = "AssetInvalid"

	// Settings ConfigMap key names are fixed; core-bff and published docs both depend on them.
	brandingProductNameKey = "productName"
	brandingPortalNameKey  = "portalName"
	// brandingAboutTextKey holds the optional About dialog paragraph; only the dashboard brand carries it.
	brandingAboutTextKey = "aboutText"
)

// brandingSlot describes a single branded asset entry in the settings ConfigMap. Keys combine base with a suffix
// from exts; the suffix picks the format. field labels the slot inside renderBranding.
type brandingSlot struct {
	field   string
	base    string
	exts    []string
	favicon bool
}

var (
	brandingImageExts   = []string{".svg", ".png"}
	brandingFaviconExts = []string{".svg", ".png", ".ico"}
	brandingSlots       = []brandingSlot{
		{field: "logoLight", base: "logo-light", exts: brandingImageExts},
		{field: "logoDark", base: "logo-dark", exts: brandingImageExts},
		{field: "favicon", base: "favicon", exts: brandingFaviconExts, favicon: true},
		{field: "portalLogoLight", base: "portal-logo-light", exts: brandingImageExts},
		{field: "portalLogoDark", base: "portal-logo-dark", exts: brandingImageExts},
		{field: "portalFavicon", base: "portal-favicon", exts: brandingFaviconExts, favicon: true},
	}
	brandingSlotByKey = func() map[string]brandingSlot {
		out := map[string]brandingSlot{}
		for _, s := range brandingSlots {
			for _, ext := range s.exts {
				out[s.base+ext] = s
			}
		}
		return out
	}()
)

// brandingSource captures admin-authored branding: display names and no more than one binary per slot, indexed by field.
type brandingSource struct {
	productName string
	portalName  string
	aboutText   string
	files       map[string]brandingSourceFile
}

type brandingSourceFile struct {
	key  string
	body []byte
}

// brandingSettings is the choke point for locating brand configuration: currently ConfigMap
// dashboard-branding-settings in the applications namespace. A future typed settings API would
// require updates here only.
//
// When branding is unset, settings is nil and version is empty. version tracks the fetched
// revision (ConfigMap resourceVersion) and is still returned on parse rejection so status can cite it.
func (r *DashboardReconciler) brandingSettings(ctx context.Context) (settings *brandingSource, version string, err error) {
	cm := &corev1.ConfigMap{}
	key := client.ObjectKey{Name: brandingSettingsConfigMapName, Namespace: r.ApplicationsNamespace}
	if err := r.apiReader().Get(ctx, key, cm); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, "", nil
		}
		return nil, "", fmt.Errorf("getting %s: %w", brandingSettingsConfigMapName, err)
	}
	settings, err = parseBrandingSettings(cm)
	return settings, cm.ResourceVersion, err
}

// parseBrandingSettings converts the settings ConfigMap into brandingSource. Payloads may live under data or
// binaryData. Unrecognized keys fail fast so partial typos cannot hide missing artwork.
func parseBrandingSettings(cm *corev1.ConfigMap) (*brandingSource, error) {
	keySet := map[string]bool{}
	for k := range cm.Data {
		keySet[k] = true
	}
	for k := range cm.BinaryData {
		keySet[k] = true
	}
	keys := make([]string, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := &brandingSource{files: map[string]brandingSourceFile{}}
	var unknown, conflicts []string
	for _, key := range keys {
		switch key {
		case brandingProductNameKey, brandingPortalNameKey, brandingAboutTextKey:
			continue
		}
		slot, ok := brandingSlotByKey[key]
		if !ok {
			unknown = append(unknown, fmt.Sprintf("%q", key))
			continue
		}
		if prev, taken := out.files[slot.field]; taken {
			conflicts = append(conflicts, fmt.Sprintf("%q and %q", prev.key, key))
			continue
		}
		body, ok := cm.BinaryData[key]
		if !ok {
			body = []byte(cm.Data[key])
		}
		out.files[slot.field] = brandingSourceFile{key: key, body: body}
	}
	if len(unknown) > 0 {
		return nil, newBrandingError(reasonBrandingUnknownKey, "ConfigMap %s has unknown key(s) %s",
			brandingSettingsConfigMapName, strings.Join(unknown, ", "))
	}
	if len(conflicts) > 0 {
		return nil, newBrandingError(reasonBrandingConflictingKeys, "ConfigMap %s has two files for one slot: %s; keep one of each",
			brandingSettingsConfigMapName, strings.Join(conflicts, ", "))
	}

	for _, k := range []string{brandingProductNameKey, brandingPortalNameKey, brandingAboutTextKey} {
		if _, ok := cm.BinaryData[k]; ok {
			return nil, newBrandingError(reasonBrandingInvalidName, "ConfigMap %s: %s must be in data, not binaryData", brandingSettingsConfigMapName, k)
		}
	}
	productName, ok := cm.Data[brandingProductNameKey]
	if !ok {
		return nil, newBrandingError(reasonBrandingInvalidName, "ConfigMap %s has no %s", brandingSettingsConfigMapName, brandingProductNameKey)
	}
	out.productName = productName
	out.portalName = cm.Data[brandingPortalNameKey]
	out.aboutText = cm.Data[brandingAboutTextKey]
	return out, nil
}

// brandingError pairs a condition reason with explanatory text for a branding validation or apply failure.
type brandingError struct {
	reason string
	msg    string
}

func (e *brandingError) Error() string { return e.msg }

func newBrandingError(reason, format string, args ...any) error {
	return &brandingError{reason: reason, msg: fmt.Sprintf(format, args...)}
}

// brandingOperand identifies a single UI surface that consumes operator-provisioned branding ConfigMaps.
type brandingOperand struct {
	configMapName  string
	partOf         string
	deploymentName string
	managed        bool
	portal         bool
	// uiName is woven into BrandingApplied condition messages to clarify which interface received the brand.
	uiName string
}

// brandingOperands lists dashboard and portal reconciliation targets. Separate part-of labels per ConfigMap
// scope deletion: tearing down one UI must leave branding objects the sibling still references.
func (r *DashboardReconciler) brandingOperands(dashboard *v1alpha1.Dashboard) []brandingOperand {
	return []brandingOperand{
		{
			configMapName:  dashboardBrandingConfigMapName,
			partOf:         strings.ToLower(v1alpha1.DashboardKind),
			deploymentName: mainDashboardDeploymentName(r.Platform),
			managed:        dashboard.Spec.ManagementState != "Removed",
			uiName:         "the dashboard",
		},
		{
			configMapName:  maasPortalBrandingConfigMapName,
			partOf:         maasPortalPartOf,
			deploymentName: maasPortalDeploymentName,
			managed:        r.maasPortalManaged(dashboard),
			portal:         true,
			uiName:         "the MaaS portal",
		},
	}
}

// brandingContract models the branding.json payload expected by core-bff.
// For each UI the operator emits one ConfigMap limited to display name, light/dark logos, and favicon.
type brandingContract struct {
	Name      string            `json:"name"`
	AboutText string            `json:"aboutText,omitempty"`
	Logos     *brandingLogoPair `json:"logos,omitempty"`
	Favicon   string            `json:"favicon,omitempty"`
}

type brandingLogoPair struct {
	Light string `json:"light,omitempty"`
	Dark  string `json:"dark,omitempty"`
}

// renderedBranding holds string entries, binary assets, and a digest for a single branding operand.
type renderedBranding struct {
	data       map[string]string
	binaryData map[string][]byte
	hash       string
}

// reconcileBranding executes under Managed and Removed management state so portal Deployments still react to branding changes.
// When rendering fails, each UI keeps whatever brand was last applied—bad settings never replace existing ConfigMaps,
// and surfaces without prior branding continue using platform defaults.
func (r *DashboardReconciler) reconcileBranding(ctx context.Context, dashboard *v1alpha1.Dashboard) error {
	// An unmanaged UI always loses its operator ConfigMap, even when the current settings would pass validation.
	var errs error
	var managed []brandingOperand
	for _, op := range r.brandingOperands(dashboard) {
		if op.managed {
			managed = append(managed, op)
			continue
		}
		errs = errors.Join(errs, r.deleteBrandingConfigMap(ctx, op.configMapName))
	}

	settings, version, err := r.brandingSettings(ctx)
	var rendered *brandingPerUI
	if err == nil && settings != nil {
		rendered, err = renderBranding(settings)
	}
	var be *brandingError
	refused := errors.As(err, &be)
	if err != nil && !refused {
		return errors.Join(errs, fmt.Errorf("reconciling branding: %w", err))
	}

	noBrand := settings == nil && !refused
	if noBrand || len(managed) == 0 {
		conditions.RemoveStatusCondition(dashboard, conditionBrandingApplied)
		if noBrand {
			for _, op := range managed {
				errs = errors.Join(errs, r.deleteBrandingConfigMap(ctx, op.configMapName))
				errs = errors.Join(errs, r.patchBrandingHash(ctx, op.deploymentName, ""))
			}
		}
		return errs
	}

	if refused {
		log.FromContext(ctx).Info("Branding not applied; keeping the last applied brand", "reason", be.reason, "message", be.msg)
		setBrandingCondition(dashboard, metav1.ConditionFalse, be.reason,
			"Branding not applied: "+be.msg+". Each UI keeps the last brand applied to it; a UI with no earlier brand stays unbranded.")
		return errors.Join(errs, r.recordBrandingRefusal(ctx, dashboard, managed, version, be.msg))
	}

	var uiNames []string
	for _, op := range managed {
		ui := rendered.dashboard
		var status map[string]string
		if op.portal {
			ui = rendered.portal
		} else {
			status = map[string]string{
				brandingSourceVersionAnnotation: version,
				brandingStatusAnnotation:        brandingStatusApplied,
				brandingStatusVersionAnnotation: version,
				brandingStatusMessageAnnotation: "",
			}
		}
		if err := r.applyBrandingConfigMap(ctx, dashboard, op, ui, status); err != nil {
			errs = errors.Join(errs, err)
			continue
		}
		errs = errors.Join(errs, r.patchBrandingHash(ctx, op.deploymentName, ui.hash))
		uiNames = append(uiNames, op.uiName)
	}
	if errs != nil {
		setBrandingCondition(dashboard, metav1.ConditionFalse, "ApplyFailed", errs.Error())
		return errs
	}
	setBrandingCondition(dashboard, metav1.ConditionTrue, reasonBrandingApplied,
		"Brand applied to "+strings.Join(uiNames, " and "))
	return nil
}

func setBrandingCondition(dashboard *v1alpha1.Dashboard, status metav1.ConditionStatus, reason, message string) {
	conditions.SetStatusCondition(dashboard, common.Condition{
		Type:     conditionBrandingApplied,
		Status:   status,
		Severity: common.ConditionSeverityInfo,
		Reason:   reason,
		Message:  message,
	})
}

// recordBrandingRefusal marks the dashboard's generated ConfigMap Invalid for the refused settings version
// and leaves its brand data as it is. When no generated ConfigMap exists yet (the first brand was refused),
// none is created just to carry the status: core-bff then shows the save as pending. core-bff refuses
// invalid saves itself, so this case only arises for edits made outside it, for example from the command line.
func (r *DashboardReconciler) recordBrandingRefusal(ctx context.Context, dashboard *v1alpha1.Dashboard, managed []brandingOperand, version, msg string) error {
	for _, op := range managed {
		if op.portal {
			continue
		}
		live := &corev1.ConfigMap{}
		if err := r.apiReader().Get(ctx, client.ObjectKey{Name: op.configMapName, Namespace: r.ApplicationsNamespace}, live); err != nil {
			if apierrors.IsNotFound(err) {
				return nil
			}
			return fmt.Errorf("reading %s: %w", op.configMapName, err)
		}
		status := map[string]string{
			brandingStatusAnnotation:        brandingStatusInvalid,
			brandingStatusVersionAnnotation: version,
			brandingStatusMessageAnnotation: truncateRunes(msg, brandingStatusMessageMaxLength),
		}
		// The apply owns every field it sends and drops the ones it stops sending, so it sends the
		// last applied source version again.
		if v, ok := live.Annotations[brandingSourceVersionAnnotation]; ok {
			status[brandingSourceVersionAnnotation] = v
		}
		// Re-applying the live data through the same apply keeps the brand and its hash unchanged.
		kept := &renderedBranding{data: live.Data, binaryData: live.BinaryData}
		return r.applyBrandingConfigMap(ctx, dashboard, op, kept, status)
	}
	return nil
}

func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// renderBranding checks names and asset references, applies byte limits, and assembles ConfigMap content per UI.
func renderBranding(settings *brandingSource) (*brandingPerUI, error) {
	productName, err := checkBrandingName(brandingProductNameKey, settings.productName)
	if err != nil {
		return nil, err
	}
	if productName == "" {
		return nil, newBrandingError(reasonBrandingInvalidName, "productName must not be blank")
	}
	portalName, err := checkBrandingName(brandingPortalNameKey, settings.portalName)
	if err != nil {
		return nil, err
	}
	if portalName == "" {
		portalName = productName
	}
	aboutText, err := checkBrandingAboutText(settings.aboutText)
	if err != nil {
		return nil, err
	}

	// Validation covers every file up front; a single bad file rejects the whole update.
	// Six full-size slots (768 KiB) stay under the total cap, so the total check guards against added slots.
	files := map[string]*brandingFile{}
	total := 0
	for _, slot := range brandingSlots {
		f, ok := settings.files[slot.field]
		if !ok {
			continue
		}
		if err := checkBrandingAsset(brandingSettingsConfigMapName, f.key, f.body, slot.favicon); err != nil {
			return nil, err
		}
		total += len(f.body)
		if total > brandingMaxTotalBytes {
			return nil, newBrandingError(reasonBrandingAssetInvalid, "the brand files together exceed %d bytes", brandingMaxTotalBytes)
		}
		files[slot.field] = &brandingFile{ext: path.Ext(f.key), body: f.body}
	}
	// A dark logo needs its light logo: the UIs show the light logo on dark themes when no dark one
	// is set, but have no fallback the other way.
	for _, pair := range [][2]string{{"logoLight", "logoDark"}, {"portalLogoLight", "portalLogoDark"}} {
		if files[pair[1]] != nil && files[pair[0]] == nil {
			return nil, newBrandingError(reasonBrandingAssetMissing, "ConfigMap %s has %q but no light logo for it",
				brandingSettingsConfigMapName, settings.files[pair[1]].key)
		}
	}

	// When portal logo or favicon keys exist they take precedence; missing portal entries fall back to product assets.
	portalLight, portalDark := files["logoLight"], files["logoDark"]
	if files["portalLogoLight"] != nil || files["portalLogoDark"] != nil {
		portalLight, portalDark = files["portalLogoLight"], files["portalLogoDark"]
	}
	portalFavicon := files["favicon"]
	if files["portalFavicon"] != nil {
		portalFavicon = files["portalFavicon"]
	}

	out := &brandingPerUI{}
	// Only the dashboard has an About dialog, so the portal brand never carries the About text.
	if out.dashboard, err = renderBrandingForUI(productName, aboutText, files["logoLight"], files["logoDark"], files["favicon"]); err != nil {
		return nil, err
	}
	if out.portal, err = renderBrandingForUI(portalName, "", portalLight, portalDark, portalFavicon); err != nil {
		return nil, err
	}
	return out, nil
}

// brandingFile is one approved blob loaded from the admin-supplied settings ConfigMap.
type brandingFile struct {
	ext  string
	body []byte
}

// brandingPerUI holds independently rendered branding payloads for the primary dashboard and the portal.
type brandingPerUI struct {
	dashboard *renderedBranding
	portal    *renderedBranding
}

// renderBrandingForUI produces branding.json plus binary companions for one UI. Stored filenames stay
// logo-light, logo-dark, and favicon regardless of which settings keys supplied the source bytes.
func renderBrandingForUI(name, aboutText string, light, dark, favicon *brandingFile) (*renderedBranding, error) {
	out := &renderedBranding{data: map[string]string{}, binaryData: map[string][]byte{}}
	add := func(base string, f *brandingFile) string {
		if f == nil {
			return ""
		}
		fileName := base + f.ext
		out.binaryData[fileName] = f.body
		return fileName
	}
	contract := brandingContract{Name: name, AboutText: aboutText, Favicon: add("favicon", favicon)}
	if pair := (brandingLogoPair{Light: add("logo-light", light), Dark: add("logo-dark", dark)}); pair != (brandingLogoPair{}) {
		contract.Logos = &pair
	}

	raw, err := json.Marshal(contract)
	if err != nil {
		return nil, fmt.Errorf("marshalling branding contract: %w", err)
	}
	out.data[brandingContractKey] = string(raw)
	out.hash = hashBranding(out)
	return out, nil
}

func checkBrandingName(field, value string) (string, error) {
	value = strings.TrimSpace(value)
	if utf8.RuneCountInString(value) > brandingMaxNameLength {
		return "", newBrandingError(reasonBrandingInvalidName, "%s is longer than %d characters", field, brandingMaxNameLength)
	}
	for _, c := range value {
		if unicode.IsControl(c) || c == '<' || c == '>' {
			return "", newBrandingError(reasonBrandingInvalidName, "%s contains a character that is not allowed", field)
		}
	}
	return value, nil
}

// checkBrandingAboutText applies the same rule as core-bff's branding.CheckAboutText: CRLF becomes LF,
// trailing whitespace is dropped, at most brandingMaxAboutTextLength code points remain, and newline
// and tab are the only control characters allowed. The text is plain text; no UI interprets it as markup.
func checkBrandingAboutText(value string) (string, error) {
	if !utf8.ValidString(value) {
		return "", newBrandingError(reasonBrandingInvalidAbout, "%s is not valid UTF-8 text", brandingAboutTextKey)
	}
	value = strings.TrimRightFunc(strings.ReplaceAll(value, "\r\n", "\n"), unicode.IsSpace)
	if utf8.RuneCountInString(value) > brandingMaxAboutTextLength {
		return "", newBrandingError(reasonBrandingInvalidAbout, "%s is longer than %d characters", brandingAboutTextKey, brandingMaxAboutTextLength)
	}
	if strings.ContainsFunc(value, func(c rune) bool { return c != '\n' && c != '\t' && unicode.IsControl(c) }) {
		return "", newBrandingError(reasonBrandingInvalidAbout, "%s contains a control character other than newline and tab", brandingAboutTextKey)
	}
	return value, nil
}

var (
	pngMagic          = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	icoMagic          = []byte{0, 0, 1, 0}
	brandingFileTypes = map[string]string{".svg": "svg", ".png": "png", ".ico": "ico"}
)

// checkBrandingAsset is the only place brand files are scrutinized; core-bff assumes anything passing here is safe.
func checkBrandingAsset(field, key string, body []byte, favicon bool) error {
	if len(body) == 0 || len(body) > brandingMaxAssetBytes {
		return newBrandingError(reasonBrandingAssetInvalid, "%s: %q must be 1 to %d bytes", field, key, brandingMaxAssetBytes)
	}
	switch brandingFileTypes[strings.ToLower(path.Ext(key))] {
	case "png":
		if !bytes.HasPrefix(body, pngMagic) {
			return newBrandingError(reasonBrandingAssetInvalid, "%s: %q is not a PNG file", field, key)
		}
	case "ico":
		if !favicon || !bytes.HasPrefix(body, icoMagic) {
			return newBrandingError(reasonBrandingAssetInvalid, "%s: %q is not an ICO favicon", field, key)
		}
	case "svg":
		if !utf8.Valid(body) {
			return newBrandingError(reasonBrandingAssetInvalid, "%s: %q is not valid UTF-8 text", field, key)
		}
		if err := checkSVG(body); err != nil {
			return newBrandingError(reasonBrandingAssetInvalid, "%s: %q is not an accepted SVG: %v", field, key, err)
		}
	default:
		return newBrandingError(reasonBrandingAssetInvalid, "%s: %q has an unsupported file type", field, key)
	}
	return nil
}

func hashBranding(rb *renderedBranding) string {
	h := sha256.New()
	keys := make([]string, 0, len(rb.data)+len(rb.binaryData))
	for k := range rb.data {
		keys = append(keys, "d/"+k)
	}
	for k := range rb.binaryData {
		keys = append(keys, "b/"+k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		h.Write([]byte(k))
		h.Write([]byte{0})
		if strings.HasPrefix(k, "d/") {
			h.Write([]byte(rb.data[k[2:]]))
		} else {
			h.Write(rb.binaryData[k[2:]])
		}
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// applyBrandingConfigMap applies one generated ConfigMap. statusAnnotations are not part of the content
// hash, so changing them never restarts a UI.
func (r *DashboardReconciler) applyBrandingConfigMap(ctx context.Context, dashboard *v1alpha1.Dashboard, op brandingOperand, rb *renderedBranding, statusAnnotations map[string]string) error {
	cm := &corev1.ConfigMap{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "ConfigMap"},
		ObjectMeta: metav1.ObjectMeta{
			Name:        op.configMapName,
			Namespace:   r.ApplicationsNamespace,
			Labels:      map[string]string{labels.PlatformPartOf: op.partOf, "app.kubernetes.io/part-of": op.partOf},
			Annotations: statusAnnotations,
		},
		Data:       rb.data,
		BinaryData: rb.binaryData,
	}
	resource, err := configMapToUnstructured(cm)
	if err != nil {
		return fmt.Errorf("converting %s: %w", op.configMapName, err)
	}
	deployer := deploy.NewDeployer(deploy.WithFieldOwner("dashboard-operator"),
		deploy.WithLabel(labels.PlatformPartOf, op.partOf),
		deploy.WithLabel("app.kubernetes.io/part-of", op.partOf))
	if err := deployer.Deploy(ctx, deploy.DeployInput{Client: r.Client, Owner: dashboard,
		Release: deploy.ReleaseInfo{Type: string(r.Platform)}, Resources: []unstructured.Unstructured{resource}}); err != nil {
		return fmt.Errorf("applying %s: %w", op.configMapName, err)
	}
	return r.dropExtraBrandingKeys(ctx, op.configMapName, rb)
}

// dropExtraBrandingKeys removes keys users added atop operator-managed branding ConfigMaps. Server-side apply
// refreshes owned fields but leaves keys owned by another field manager untouched.
func (r *DashboardReconciler) dropExtraBrandingKeys(ctx context.Context, name string, rb *renderedBranding) error {
	live := &corev1.ConfigMap{}
	if err := r.apiReader().Get(ctx, client.ObjectKey{Name: name, Namespace: r.ApplicationsNamespace}, live); err != nil {
		return fmt.Errorf("reading %s: %w", name, err)
	}
	patch := client.MergeFrom(live.DeepCopy())
	changed := false
	for k := range live.Data {
		if _, ok := rb.data[k]; !ok {
			delete(live.Data, k)
			changed = true
		}
	}
	for k := range live.BinaryData {
		if _, ok := rb.binaryData[k]; !ok {
			delete(live.BinaryData, k)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	if err := r.Patch(ctx, live, patch); err != nil {
		return fmt.Errorf("removing added keys from %s: %w", name, err)
	}
	return nil
}

func (r *DashboardReconciler) deleteBrandingConfigMap(ctx context.Context, name string) error {
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: r.ApplicationsNamespace}}
	if err := r.Delete(ctx, cm); client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("deleting %s: %w", name, err)
	}
	return nil
}

// patchBrandingHash sets or clears the pod-template branding-hash annotation when branding content shifts. Clearing it
// triggers rollout so pods remount fresh data; missing Deployments are normal until the corresponding UI is installed.
func (r *DashboardReconciler) patchBrandingHash(ctx context.Context, deploymentName, hash string) error {
	var deployment appsv1.Deployment
	key := client.ObjectKey{Name: deploymentName, Namespace: r.ApplicationsNamespace}
	if err := r.apiReader().Get(ctx, key, &deployment); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("getting deployment %s: %w", deploymentName, err)
	}
	current, has := deployment.Spec.Template.Annotations[brandingHashAnnotation]
	if (hash == "" && !has) || (hash != "" && current == hash) {
		return nil
	}
	patch := client.MergeFrom(deployment.DeepCopy())
	if hash == "" {
		delete(deployment.Spec.Template.Annotations, brandingHashAnnotation)
	} else {
		if deployment.Spec.Template.Annotations == nil {
			deployment.Spec.Template.Annotations = map[string]string{}
		}
		deployment.Spec.Template.Annotations[brandingHashAnnotation] = hash
	}
	if err := r.Patch(ctx, &deployment, patch); err != nil {
		return fmt.Errorf("patching deployment %s with branding hash: %w", deploymentName, err)
	}
	log.FromContext(ctx).Info("Patched branding hash on deployment", "deployment", deploymentName)
	return nil
}
