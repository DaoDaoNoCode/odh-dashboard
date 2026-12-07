package controller

// RHAISTRAT-3163 POC: From dashboard-branding-settings the operator builds one ConfigMap per UI;
// when mounted bytes differ from cluster state, dependent workloads roll.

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
	// brandingSettingsConfigMapName stores administrator brand configuration in the applications namespace.
	// The name is fixed in code; reconcile logic does not compute it from user-supplied values.
	brandingSettingsConfigMapName = "dashboard-branding-settings"
	brandingHashAnnotation        = "dashboard.opendatahub.io/branding-hash"
	// Records the latest settings revision; only the operator-authored dashboard ConfigMap receives this annotation.
	// core-bff reads it because its service account cannot get the Dashboard CR.
	brandingSourceVersionAnnotation = "dashboard.opendatahub.io/branding-source-version"
	brandingStatusAnnotation        = "dashboard.opendatahub.io/branding-status"
	brandingStatusVersionAnnotation = "dashboard.opendatahub.io/branding-status-version"
	brandingStatusMessageAnnotation = "dashboard.opendatahub.io/branding-status-message"
	brandingStatusMessageMaxLength  = 1000
	brandingAppliedHashAnnotation   = "dashboard.opendatahub.io/branding-applied-hash"
	brandingStatusApplied           = "Applied"
	brandingStatusInvalid           = "Invalid"
	brandingStatusRestarting        = "Restarting"
	conditionBrandingApplied        = "BrandingApplied"
	brandingContractKey             = "branding.json"
	brandingMaxNameLength           = 64
	// brandingMaxAboutTextLength limits length by Unicode code point, matching core-bff's branding.MaxAboutTextRunes.
	brandingMaxAboutTextLength = 1000
	// Per-asset and aggregate caps: six 128 KiB slots fit the budget so keys, filenames, and payload in the
	// admin settings ConfigMap stay below Kubernetes' 1 MiB ConfigMap ceiling.
	brandingMaxAssetBytes = 128 * 1024
	brandingMaxTotalBytes = 800 * 1024

	reasonBrandingApplied         = "Applied"
	reasonBrandingRestarting      = "Restarting"
	reasonBrandingApplyFailed     = "ApplyFailed"
	reasonBrandingInvalidName     = "InvalidName"
	reasonBrandingInvalidAbout    = "InvalidAboutText"
	reasonBrandingUnknownKey      = "UnknownKey"
	reasonBrandingConflictingKeys = "ConflictingKeys"
	reasonBrandingAssetMissing    = "AssetKeyMissing"
	reasonBrandingAssetInvalid    = "AssetInvalid"

	// Key names in the settings ConfigMap are stable contracts; core-bff and documentation rely on them.
	brandingProductNameKey = "productName"
	brandingPortalNameKey  = "portalName"
	// brandingAboutTextKey is the optional About dialog copy; the portal brand omits it.
	brandingAboutTextKey = "aboutText"
)

// brandingSlot is one image slot in the settings ConfigMap. Settings keys are base plus an extension from exts;
// the extension selects file format. field names the slot when renderBranding runs.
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

// brandingSource aggregates administrator branding: textual names plus at most one file per slot, keyed by field.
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

// brandingSettings is where the operator loads brand configuration today: ConfigMap
// dashboard-branding-settings in the applications namespace. A later typed settings surface would
// change only this path.
//
// With no branding configured, settings is nil and version is "". version is the ConfigMap resourceVersion
// from the fetch; parse failures still return it so status can reference that revision.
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

// parseBrandingSettings maps the settings ConfigMap to brandingSource. Bytes may appear in data or
// binaryData. Unknown keys error immediately so typos cannot mask absent assets.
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
			"Branding not applied: "+truncateRunes(be.msg, brandingStatusMessageMaxLength)+". Each UI keeps the last brand applied to it; a UI with no earlier brand stays unbranded.")
		return errors.Join(errs, r.recordBrandingStatus(ctx, dashboard, managed, map[string]string{
			brandingStatusAnnotation:        brandingStatusInvalid,
			brandingStatusVersionAnnotation: version,
			brandingStatusMessageAnnotation: truncateRunes(be.msg, brandingStatusMessageMaxLength),
		}))
	}

	uiFor := func(op brandingOperand) *renderedBranding {
		if op.portal {
			return rendered.portal
		}
		return rendered.dashboard
	}

	// The brand counts as applied only once every UI serves it: each Deployment's pod template carries
	// the brand's hash and its rollout has finished. The state is read before this reconcile patches any
	// hash, so a hash patched now always reads as Restarting first. Each UI's generated ConfigMap records
	// the hash that UI last finished rolling out with; while the template still carries that hash, the
	// UI keeps counting as done when it restarts for other reasons, such as scaling or an image change.
	// The record is cleared, in the apply that precedes the patch, when another hash goes onto the
	// template: a later return to the recorded hash then waits for its own rollout.
	uiDone := map[string]bool{}
	appliedHash := map[string]string{}
	applied := true
	for _, op := range managed {
		hash := uiFor(op).hash
		live, done, err := r.brandingRollout(ctx, op.deploymentName, hash)
		if err != nil {
			return r.brandingApplyFailed(ctx, dashboard, managed, version, errors.Join(errs, err))
		}
		recorded, err := r.brandingAppliedHash(ctx, op.configMapName)
		if err != nil {
			return r.brandingApplyFailed(ctx, dashboard, managed, version, errors.Join(errs, err))
		}
		uiDone[op.uiName] = done || (live && recorded == hash)
		switch {
		case uiDone[op.uiName]:
			appliedHash[op.uiName] = hash
		case live:
			appliedHash[op.uiName] = recorded
		}
		applied = applied && uiDone[op.uiName]
	}

	// The dashboard's ConfigMap carries the status the Branding page reads, so it is written last, once
	// the outcome of every other apply is known: a failed portal apply never leaves it marked Applied.
	ordered := make([]brandingOperand, 0, len(managed))
	for _, op := range managed {
		if op.portal {
			ordered = append(ordered, op)
		}
	}
	for _, op := range managed {
		if !op.portal {
			ordered = append(ordered, op)
		}
	}
	written := map[string]bool{}
	keptMessage := false
	for _, op := range ordered {
		ui := uiFor(op)
		status := map[string]string{}
		if !op.portal {
			var err error
			if status, err = r.brandingStatusAnnotations(ctx, op, version, applied && errs == nil); err != nil {
				errs = errors.Join(errs, err)
				continue
			}
			keptMessage = status[brandingStatusMessageAnnotation] != ""
		}
		if h := appliedHash[op.uiName]; h != "" {
			status[brandingAppliedHashAnnotation] = h
		}
		if err := r.applyBrandingConfigMap(ctx, dashboard, op, ui, status); err != nil {
			errs = errors.Join(errs, err)
			continue
		}
		if err := r.patchBrandingHash(ctx, op.deploymentName, ui.hash); err != nil {
			errs = errors.Join(errs, err)
			continue
		}
		written[op.uiName] = true
	}
	var uiNames, waiting []string
	for _, op := range managed {
		if written[op.uiName] {
			uiNames = append(uiNames, op.uiName)
			if !uiDone[op.uiName] {
				waiting = append(waiting, op.uiName)
			}
		}
	}
	if errs != nil {
		return r.brandingApplyFailed(ctx, dashboard, managed, version, errs)
	}
	if keptMessage {
		// Every step went through this time, so the failure message kept from an earlier attempt goes.
		if err := r.recordBrandingStatus(ctx, dashboard, managed, map[string]string{
			brandingStatusAnnotation:        brandingStatusRestarting,
			brandingStatusVersionAnnotation: version,
			brandingStatusMessageAnnotation: "",
		}); err != nil {
			return r.brandingApplyFailed(ctx, dashboard, managed, version, err)
		}
	}
	if !applied {
		setBrandingCondition(dashboard, metav1.ConditionFalse, reasonBrandingRestarting,
			"Brand saved; waiting for "+strings.Join(waiting, " and ")+" to restart with it")
		return nil
	}
	setBrandingCondition(dashboard, metav1.ConditionTrue, reasonBrandingApplied,
		"Brand applied to "+strings.Join(uiNames, " and "))
	return nil
}

// brandingApplyFailed reports a failed apply step, whichever it was, on the condition and on the
// dashboard's generated ConfigMap, where the Branding page reads it: Restarting with the failure as
// the message. The status is written in a step of its own, so it does not depend on the step that
// failed. The operator retries the apply on its own. The message names the failed steps only, never
// the error text, so a retry that fails the same way writes the same content: the ConfigMap keeps
// its resourceVersion and the write does not queue another reconcile.
func (r *DashboardReconciler) brandingApplyFailed(ctx context.Context, dashboard *v1alpha1.Dashboard, managed []brandingOperand, version string, errs error) error {
	message := brandingApplyFailedMessage(errs)
	setBrandingCondition(dashboard, metav1.ConditionFalse, reasonBrandingApplyFailed, message)
	return errors.Join(errs, r.recordBrandingStatus(ctx, dashboard, managed, map[string]string{
		brandingStatusAnnotation:        brandingStatusRestarting,
		brandingStatusVersionAnnotation: version,
		brandingStatusMessageAnnotation: message,
	}))
}

// brandingStepError is a failed apply step. Error gives the step and the cause for the log; the
// Branding page only gets the step, through brandingApplyFailedMessage.
type brandingStepError struct {
	step string
	err  error
}

func (e *brandingStepError) Error() string { return e.step + ": " + e.err.Error() }

func (e *brandingStepError) Unwrap() error { return e.err }

func brandingStepFailed(err error, format string, args ...any) error {
	return &brandingStepError{step: fmt.Sprintf(format, args...), err: err}
}

// brandingApplyFailedMessage lists the failed steps in errs, each once, in the order they failed.
func brandingApplyFailedMessage(errs error) string {
	var steps []string
	seen := map[string]bool{}
	var walk func(error)
	walk = func(err error) {
		var step string
		switch e := err.(type) {
		case nil:
			return
		case *brandingStepError:
			step = e.step
		case interface{ Unwrap() []error }:
			for _, inner := range e.Unwrap() {
				walk(inner)
			}
			return
		case interface{ Unwrap() error }:
			walk(e.Unwrap())
			return
		default:
			step = "an apply step"
		}
		if !seen[step] {
			seen[step] = true
			steps = append(steps, step)
		}
	}
	walk(errs)
	return truncateRunes("Applying the brand failed; the dashboard operator retries: "+strings.Join(steps, "; "), brandingStatusMessageMaxLength)
}

// brandingAppliedHash returns the hash recorded on a generated ConfigMap as the one its UI last finished
// rolling out with, or "" when there is none.
func (r *DashboardReconciler) brandingAppliedHash(ctx context.Context, configMapName string) (string, error) {
	live := &corev1.ConfigMap{}
	if err := r.apiReader().Get(ctx, client.ObjectKey{Name: configMapName, Namespace: r.ApplicationsNamespace}, live); err != nil {
		if apierrors.IsNotFound(err) {
			return "", nil
		}
		return "", brandingStepFailed(err, "reading %s", configMapName)
	}
	return live.Annotations[brandingAppliedHashAnnotation], nil
}

// brandingStatusAnnotations returns the status the dashboard's generated ConfigMap gets for settings
// version. Applied records version as the source of the live brand. Restarting means the brand's
// ConfigMaps are written but a UI still runs pods from before the change; it keeps the source version
// already recorded, because the apply owns every field it sends and drops the ones it stops sending.
// It also keeps the failure message recorded for this version: a retry that fails the same way then
// leaves the ConfigMap as it is, and reconcileBranding clears the message once no step fails.
// A failed apply is recorded afterwards by brandingApplyFailed.
func (r *DashboardReconciler) brandingStatusAnnotations(ctx context.Context, op brandingOperand, version string, applied bool) (map[string]string, error) {
	if applied {
		return map[string]string{
			brandingSourceVersionAnnotation: version,
			brandingStatusAnnotation:        brandingStatusApplied,
			brandingStatusVersionAnnotation: version,
			brandingStatusMessageAnnotation: "",
		}, nil
	}
	status := map[string]string{
		brandingStatusAnnotation:        brandingStatusRestarting,
		brandingStatusVersionAnnotation: version,
		brandingStatusMessageAnnotation: "",
	}
	live := &corev1.ConfigMap{}
	if err := r.apiReader().Get(ctx, client.ObjectKey{Name: op.configMapName, Namespace: r.ApplicationsNamespace}, live); err != nil {
		if apierrors.IsNotFound(err) {
			return status, nil
		}
		return nil, brandingStepFailed(err, "reading %s", op.configMapName)
	}
	if v, ok := live.Annotations[brandingSourceVersionAnnotation]; ok {
		status[brandingSourceVersionAnnotation] = v
	}
	if live.Annotations[brandingStatusAnnotation] == brandingStatusRestarting && live.Annotations[brandingStatusVersionAnnotation] == version {
		status[brandingStatusMessageAnnotation] = live.Annotations[brandingStatusMessageAnnotation]
	}
	return status, nil
}

// brandingRollout reports whether the Deployment's pod template already carries hash (live) and whether
// its pods all run that template (done). A missing Deployment has nothing to restart and counts as done.
func (r *DashboardReconciler) brandingRollout(ctx context.Context, deploymentName, hash string) (live, done bool, err error) {
	var deployment appsv1.Deployment
	key := client.ObjectKey{Name: deploymentName, Namespace: r.ApplicationsNamespace}
	if err := r.apiReader().Get(ctx, key, &deployment); err != nil {
		if apierrors.IsNotFound(err) {
			return true, true, nil
		}
		return false, false, brandingStepFailed(err, "getting deployment %s", deploymentName)
	}
	live = deployment.Spec.Template.Annotations[brandingHashAnnotation] == hash
	return live, live && deploymentRolledOut(&deployment), nil
}

// deploymentRolledOut is true when the Deployment controller has seen the latest spec and every replica
// runs the current template and is available, with no pod of an older template left.
func deploymentRolledOut(deployment *appsv1.Deployment) bool {
	desired := int32(1)
	if deployment.Spec.Replicas != nil {
		desired = *deployment.Spec.Replicas
	}
	status := deployment.Status
	return status.ObservedGeneration >= deployment.Generation &&
		status.Replicas == desired &&
		status.UpdatedReplicas == desired &&
		status.AvailableReplicas == desired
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

// recordBrandingStatus writes status onto the dashboard's generated ConfigMap and leaves its brand data
// as it is. It records a refused settings version (Invalid) and a failed apply (Restarting with the
// failure). When no generated ConfigMap exists yet (the first brand was refused or failed), none is
// created just to carry the status: core-bff then shows the save as pending. core-bff refuses invalid
// saves itself, so a refusal only arises for edits made outside it, for example from the command line.
func (r *DashboardReconciler) recordBrandingStatus(ctx context.Context, dashboard *v1alpha1.Dashboard, managed []brandingOperand, status map[string]string) error {
	for _, op := range managed {
		if op.portal {
			continue
		}
		live := &corev1.ConfigMap{}
		if err := r.apiReader().Get(ctx, client.ObjectKey{Name: op.configMapName, Namespace: r.ApplicationsNamespace}, live); err != nil {
			if apierrors.IsNotFound(err) {
				return nil
			}
			return brandingStepFailed(err, "reading %s", op.configMapName)
		}
		// The apply owns every field it sends and drops the ones it stops sending, so it sends the
		// last applied source version and applied hash again.
		for _, key := range []string{brandingSourceVersionAnnotation, brandingAppliedHashAnnotation} {
			if v, ok := live.Annotations[key]; ok {
				status[key] = v
			}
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
		return brandingStepFailed(err, "converting %s", op.configMapName)
	}
	deployer := deploy.NewDeployer(deploy.WithFieldOwner("dashboard-operator"),
		deploy.WithLabel(labels.PlatformPartOf, op.partOf),
		deploy.WithLabel("app.kubernetes.io/part-of", op.partOf))
	if err := deployer.Deploy(ctx, deploy.DeployInput{Client: r.Client, Owner: dashboard,
		Release: deploy.ReleaseInfo{Type: string(r.Platform)}, Resources: []unstructured.Unstructured{resource}}); err != nil {
		return brandingStepFailed(err, "applying %s", op.configMapName)
	}
	return r.dropExtraBrandingKeys(ctx, op.configMapName, rb)
}

// dropExtraBrandingKeys removes keys users added atop operator-managed branding ConfigMaps. Server-side apply
// refreshes owned fields but leaves keys owned by another field manager untouched.
func (r *DashboardReconciler) dropExtraBrandingKeys(ctx context.Context, name string, rb *renderedBranding) error {
	live := &corev1.ConfigMap{}
	if err := r.apiReader().Get(ctx, client.ObjectKey{Name: name, Namespace: r.ApplicationsNamespace}, live); err != nil {
		return brandingStepFailed(err, "reading %s", name)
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
		return brandingStepFailed(err, "removing added keys from %s", name)
	}
	return nil
}

func (r *DashboardReconciler) deleteBrandingConfigMap(ctx context.Context, name string) error {
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: r.ApplicationsNamespace}}
	if err := r.Delete(ctx, cm); client.IgnoreNotFound(err) != nil {
		return brandingStepFailed(err, "deleting %s", name)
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
		return brandingStepFailed(err, "getting deployment %s", deploymentName)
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
		return brandingStepFailed(err, "patching deployment %s with branding hash", deploymentName)
	}
	log.FromContext(ctx).Info("Patched branding hash on deployment", "deployment", deploymentName)
	return nil
}
