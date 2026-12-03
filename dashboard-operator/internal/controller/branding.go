package controller

// RHAISTRAT-3163 POC: Dashboard.spec.branding materializes as one ConfigMap per UI;
// workloads restart when the persisted payload no longer matches what they mount.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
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
	brandingHashAnnotation          = "dashboard.opendatahub.io/branding-hash"
	brandingAssetsLabel             = "dashboard.opendatahub.io/branding-assets"
	conditionBrandingApplied        = "BrandingApplied"
	brandingContractKey             = "branding.json"
	brandingMaxNameLength           = 64
	// With this limit, each emitted ConfigMap holds at most three asset files and remains comfortably below the 1 MiB ceiling.
	brandingMaxAssetBytes = 256 * 1024

	reasonBrandingApplied          = "Applied"
	reasonBrandingInvalidName      = "InvalidName"
	reasonBrandingAssetsNotFound   = "AssetsConfigMapNotFound"
	reasonBrandingAssetsNotLabeled = "AssetsConfigMapNotLabeled"
	reasonBrandingAssetMissing     = "AssetKeyMissing"
	reasonBrandingAssetInvalid     = "AssetInvalid"
)

// brandingSettings centralizes how the operator obtains branding from the Dashboard CR.
// For now that is Dashboard.spec.branding; once DashboardSettings (ADR 0005 draft) lands,
// retargeting here should suffice.
func brandingSettings(dashboard *v1alpha1.Dashboard) *v1alpha1.BrandingSpec {
	return dashboard.Spec.Branding
}

// brandingError pairs a condition reason with a readable message for branding failures.
type brandingError struct {
	reason string
	msg    string
}

func (e *brandingError) Error() string { return e.msg }

func newBrandingError(reason, format string, args ...any) error {
	return &brandingError{reason: reason, msg: fmt.Sprintf(format, args...)}
}

// brandingOperand identifies one UI that reads branding ConfigMaps the operator produces.
type brandingOperand struct {
	configMapName  string
	partOf         string
	deploymentName string
	managed        bool
	portal         bool
	// uiName is woven into BrandingApplied condition messages to label which UI was touched.
	uiName string
}

// brandingOperands lists dashboard and portal targets. Separate part-of labels
// on each ConfigMap keep teardown scoped so removing one UI cannot wipe the other's branding.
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

// brandingContract reflects the branding.json shape core-bff consumes.
// The operator emits one ConfigMap per UI with display name, light and dark logos, and favicon only.
type brandingContract struct {
	Name    string            `json:"name"`
	Logos   *brandingLogoPair `json:"logos,omitempty"`
	Favicon string            `json:"favicon,omitempty"`
}

type brandingLogoPair struct {
	Light string `json:"light,omitempty"`
	Dark  string `json:"dark,omitempty"`
}

// renderedBranding holds string entries, binary blobs, and a digest for one branding operand.
type renderedBranding struct {
	data       map[string]string
	binaryData map[string][]byte
	hash       string
}

// reconcileBranding executes under Managed and Removed so portal workloads still pick up branding changes.
// When steps fail, each UI keeps the last good brand—bad specs never clobber live ConfigMaps,
// and surfaces without a prior brand remain at defaults.
func (r *DashboardReconciler) reconcileBranding(ctx context.Context, dashboard *v1alpha1.Dashboard) error {
	spec := brandingSettings(dashboard)

	// Turning off a UI removes its generated ConfigMap regardless of whether the present brand spec would validate.
	var errs error
	var managed []brandingOperand
	for _, op := range r.brandingOperands(dashboard) {
		if op.managed {
			managed = append(managed, op)
			continue
		}
		errs = errors.Join(errs, r.deleteBrandingConfigMap(ctx, op.configMapName))
	}

	if spec == nil || len(managed) == 0 {
		conditions.RemoveStatusCondition(dashboard, conditionBrandingApplied)
		if spec == nil {
			for _, op := range managed {
				errs = errors.Join(errs, r.deleteBrandingConfigMap(ctx, op.configMapName))
				errs = errors.Join(errs, r.patchBrandingHash(ctx, op.deploymentName, ""))
			}
		}
		return errs
	}

	rendered, err := r.renderBranding(ctx, spec)
	if err != nil {
		var be *brandingError
		if !errors.As(err, &be) {
			return errors.Join(errs, fmt.Errorf("rendering branding: %w", err))
		}
		log.FromContext(ctx).Info("Branding not applied; keeping the last applied brand", "reason", be.reason, "message", be.msg)
		setBrandingCondition(dashboard, metav1.ConditionFalse, be.reason,
			"Branding not applied: "+be.msg+". Each UI keeps the last brand applied to it; a UI with no earlier brand stays unbranded.")
		return errs
	}

	var uiNames []string
	for _, op := range managed {
		ui := rendered.dashboard
		if op.portal {
			ui = rendered.portal
		}
		if err := r.applyBrandingConfigMap(ctx, dashboard, op, ui); err != nil {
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

// renderBranding checks names and asset keys, applies size limits, and constructs ConfigMap payloads per UI.
func (r *DashboardReconciler) renderBranding(ctx context.Context, spec *v1alpha1.BrandingSpec) (*brandingPerUI, error) {
	productName, err := checkBrandingName("productName", spec.ProductName)
	if err != nil {
		return nil, err
	}
	if productName == "" {
		return nil, newBrandingError(reasonBrandingInvalidName, "productName must not be blank")
	}
	portalName, err := checkBrandingName("portalName", spec.PortalName)
	if err != nil {
		return nil, err
	}
	if portalName == "" {
		portalName = productName
	}

	// All referenced assets are checked before apply; one invalid file blocks the entire brand update.
	files := map[string]*brandingFile{}
	if a := spec.Assets; a != nil {
		source := &corev1.ConfigMap{}
		key := client.ObjectKey{Name: a.ConfigMapName, Namespace: r.ApplicationsNamespace}
		if err := r.apiReader().Get(ctx, key, source); err != nil {
			if apierrors.IsNotFound(err) {
				return nil, newBrandingError(reasonBrandingAssetsNotFound, "ConfigMap %q not found in %s", a.ConfigMapName, r.ApplicationsNamespace)
			}
			return nil, fmt.Errorf("getting branding assets ConfigMap: %w", err)
		}
		if source.Labels[brandingAssetsLabel] != "true" {
			return nil, newBrandingError(reasonBrandingAssetsNotLabeled, "ConfigMap %q must carry the label %s=true", a.ConfigMapName, brandingAssetsLabel)
		}
		for _, s := range []struct {
			field, key string
			favicon    bool
		}{
			{"logoLight", a.LogoLight, false},
			{"logoDark", a.LogoDark, false},
			{"portalLogoLight", a.PortalLogoLight, false},
			{"portalLogoDark", a.PortalLogoDark, false},
			{"favicon", a.Favicon, true},
			{"portalFavicon", a.PortalFavicon, true},
		} {
			if s.key == "" {
				continue
			}
			body, ok := brandingSourceFile(source, s.key)
			if !ok {
				return nil, newBrandingError(reasonBrandingAssetMissing, "%s: key %q not found in ConfigMap %q", s.field, s.key, a.ConfigMapName)
			}
			if err := checkBrandingAsset(s.field, s.key, body, s.favicon); err != nil {
				return nil, err
			}
			files[s.field] = &brandingFile{ext: strings.ToLower(path.Ext(s.key)), body: body}
		}
	}

	// Portal logo and favicon keys override product assets when set; if unset, portal branding falls back to product files.
	portalLight, portalDark := files["logoLight"], files["logoDark"]
	if files["portalLogoLight"] != nil || files["portalLogoDark"] != nil {
		portalLight, portalDark = files["portalLogoLight"], files["portalLogoDark"]
	}
	portalFavicon := files["favicon"]
	if files["portalFavicon"] != nil {
		portalFavicon = files["portalFavicon"]
	}

	out := &brandingPerUI{}
	if out.dashboard, err = renderBrandingForUI(productName, files["logoLight"], files["logoDark"], files["favicon"]); err != nil {
		return nil, err
	}
	if out.portal, err = renderBrandingForUI(portalName, portalLight, portalDark, portalFavicon); err != nil {
		return nil, err
	}
	return out, nil
}

// brandingFile represents a single vetted payload pulled from the administrator's assets ConfigMap.
type brandingFile struct {
	ext  string
	body []byte
}

// brandingPerUI keeps distinct rendered branding payloads for the dashboard and the portal.
type brandingPerUI struct {
	dashboard *renderedBranding
	portal    *renderedBranding
}

// renderBrandingForUI assembles branding.json plus binary assets for a single UI. Written filenames stay
// logo-light, logo-dark, and favicon regardless of which spec fields supplied the bytes.
func renderBrandingForUI(name string, light, dark, favicon *brandingFile) (*renderedBranding, error) {
	out := &renderedBranding{data: map[string]string{}, binaryData: map[string][]byte{}}
	add := func(base string, f *brandingFile) string {
		if f == nil {
			return ""
		}
		fileName := base + f.ext
		out.binaryData[fileName] = f.body
		return fileName
	}
	contract := brandingContract{Name: name, Favicon: add("favicon", favicon)}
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

func brandingSourceFile(source *corev1.ConfigMap, key string) ([]byte, bool) {
	if b, ok := source.BinaryData[key]; ok {
		return b, true
	}
	if s, ok := source.Data[key]; ok {
		return []byte(s), true
	}
	return nil, false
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

var (
	pngMagic          = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	icoMagic          = []byte{0, 0, 1, 0}
	svgForbidden      = regexp.MustCompile(`(?i)<script|<foreignobject|\son[a-z]+\s*=|javascript:`)
	svgExternalHref   = regexp.MustCompile(`(?i)\b(?:xlink:)?href\s*=\s*["']\s*(?:[a-z][a-z0-9+.-]*:|//)`)
	brandingFileTypes = map[string]string{".svg": "svg", ".png": "png", ".ico": "ico"}
)

// checkBrandingAsset is the sole validation gate for brand files; core-bff trusts payloads that clear this check.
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
		s := string(body)
		if !strings.Contains(strings.ToLower(s), "<svg") {
			return newBrandingError(reasonBrandingAssetInvalid, "%s: %q is not an SVG file", field, key)
		}
		if svgForbidden.MatchString(s) || svgExternalHref.MatchString(s) {
			return newBrandingError(reasonBrandingAssetInvalid, "%s: %q contains scripts, event handlers or external references", field, key)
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

func (r *DashboardReconciler) applyBrandingConfigMap(ctx context.Context, dashboard *v1alpha1.Dashboard, op brandingOperand, rb *renderedBranding) error {
	cm := &corev1.ConfigMap{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "ConfigMap"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      op.configMapName,
			Namespace: r.ApplicationsNamespace,
			Labels:    map[string]string{labels.PlatformPartOf: op.partOf, "app.kubernetes.io/part-of": op.partOf},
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

// dropExtraBrandingKeys removes keys users added to operator-owned branding ConfigMaps. Server-side
// apply refreshes our fields while leaving keys owned by another field manager intact.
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

// patchBrandingHash sets the pod-template branding-hash annotation when branding content shifts. Clearing the
// hash triggers rollout to shed old branding; missing Deployments are normal before a UI is installed.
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
