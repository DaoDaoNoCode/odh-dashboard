package api

// RHAISTRAT-3163 POC: HTTP handlers for admin branding (Settings > Branding).
// registerBrandingRoutes wires the paths; BrandingSettingsStore reads and writes the brand ConfigMap.
//
// BFF errors use stable copy that identifies fields only. User-supplied names, filenames, and
// SVG bodies are omitted from responses per the error contract.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"

	"github.com/julienschmidt/httprouter"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/branding"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/constants"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/httpcontract"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/models"
	"github.com/opendatahub-io/odh-dashboard/distributions/core-bff/bff/internal/repositories"
)

const (
	// maxBrandingRequestBytes limits save payload size to six 128 KiB files plus text fields.
	maxBrandingRequestBytes = 1 << 20
	// maxBrandingTextBytes bounds each text field; comfortably holds 1,000 UTF-8 characters.
	maxBrandingTextBytes = 8 << 10

	brandingActionSave  = "branding.save"
	brandingActionReset = "branding.reset"

	brandingFieldProductName = "productName"
	brandingFieldPortalName  = "portalName"
	brandingFieldAboutText   = "aboutText"
	brandingFieldRemove      = "remove"
)

// brandingRequestError carries HTTP status and a predetermined client-facing message for rejected input.
type brandingRequestError struct {
	status  int
	message string
}

func (e *brandingRequestError) Error() string { return e.message }

func brandingBadRequest(format string, args ...any) error {
	return &brandingRequestError{status: http.StatusBadRequest, message: fmt.Sprintf(format, args...)}
}

var errBrandingTooLarge = &brandingRequestError{
	status: http.StatusRequestEntityTooLarge, message: "the request is larger than 1 MiB",
}

// brandParam returns the {brand} path value, or answers 404 when no such brand exists.
func (app *App) brandParam(w http.ResponseWriter, r *http.Request, ps httprouter.Params) (string, bool) {
	brand := ps.ByName("brand")
	if !branding.Known(brand) {
		app.notFoundResponse(w, r)
		return "", false
	}
	return brand, true
}

// brandingStatus says whether this core-bff serves stored. When its loader has not read that
// version yet, it reads it now (bounded, and logged by the loader), so the page shows the result of
// the load right away. A core-bff without a loader serves no UI and reports only whether stored
// is valid.
func (app *App) brandingStatus(r *http.Request, brand string, stored *repositories.StoredBranding) models.BrandingStatus {
	l := app.brandLoaderFor(brand)
	if l == nil {
		return storedBrandingStatus(stored)
	}
	version := ""
	if stored != nil {
		version = stored.ResourceVersion
	}
	if cur := l.current(); !cur.loaded || cur.seen != version {
		_ = l.refresh(r.Context())
	}
	return l.status(version, stored.Empty())
}

// storedBrandingStatus checks stored with the rules a load uses, for a core-bff that serves no UI.
func storedBrandingStatus(stored *repositories.StoredBranding) models.BrandingStatus {
	if stored.Empty() {
		return models.BrandingStatus{State: models.BrandingStateNone}
	}
	if _, err := branding.ParseStored(stored.Data, stored.BinaryData); err != nil {
		return models.BrandingStatus{State: models.BrandingStateInvalid, Message: err.Error()}
	}
	return models.BrandingStatus{State: models.BrandingStateStored}
}

// GetBrandingSettingsHandler responds with the stored brand and whether this core-bff serves it.
func (app *App) GetBrandingSettingsHandler(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	brand, ok := app.brandParam(w, r, ps)
	if !ok {
		return
	}
	stored, err := app.repositories.BrandingSettings.Get(r.Context(), brand)
	if err != nil {
		app.brandingFailure(w, r, err)
		return
	}
	app.writeBrandingSettings(w, r, stored, app.brandingStatus(r, brand, stored))
}

// GetBrandingSettingsFileHandler streams one slot's bytes using public brand asset headers
// without cache directives.
func (app *App) GetBrandingSettingsFileHandler(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	brand, ok := app.brandParam(w, r, ps)
	if !ok {
		return
	}
	slot, ok := branding.SlotByFormName(ps.ByName("slot"))
	if !ok {
		app.notFoundResponse(w, r)
		return
	}
	stored, err := app.repositories.BrandingSettings.Get(r.Context(), brand)
	if err != nil {
		app.brandingFailure(w, r, err)
		return
	}
	if stored == nil {
		app.notFoundResponse(w, r)
		return
	}
	key, data, ok := slotFile(stored.Files, slot)
	contentType, typeOK := branding.ContentTypeFor(key)
	if !ok || !typeOK {
		app.notFoundResponse(w, r)
		return
	}
	w.Header().Set(constants.HeaderContentType, contentType)
	w.Header().Set("X-Content-Type-Options", constants.XContentTypeOptionsNoSniff)
	w.Header().Set("Content-Security-Policy", brandAssetCSP)
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set(constants.HeaderCacheControl, constants.CacheControlNoStore)
	w.Header().Set(constants.HeaderContentLength, strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data) //nolint:gosec // G705: content type derived from key is allow-listed; nosniff and sandbox CSP apply.
}

// SaveBrandingSettingsHandler checks multipart input and saves the brand with one ConfigMap
// update made with the caller's token. This core-bff serves the saved brand at once; the others
// pick it up on their next poll.
func (app *App) SaveBrandingSettingsHandler(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	brand, ok := app.brandParam(w, r, ps)
	if !ok {
		return
	}
	if r.ContentLength > maxBrandingRequestBytes {
		app.brandingFailure(w, r, errBrandingTooLarge)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBrandingRequestBytes)
	form, err := parseBrandingForm(r)
	if err != nil {
		app.brandingFailure(w, r, err)
		return
	}

	store := app.repositories.BrandingSettings
	current, err := store.Get(r.Context(), brand)
	if err != nil {
		app.brandingFailure(w, r, err)
		return
	}
	if current == nil {
		app.brandingFailure(w, r, repositories.ErrBrandingNotSetUp)
		return
	}
	content := repositories.BrandingContent{
		ProductName: form.productName,
		PortalName:  form.portalName,
		AboutText:   form.aboutText,
		Files:       mergeBrandingFiles(current.Files, form),
	}
	// The merged brand is checked in the order core-bff's load uses (each file, the total, the
	// logo pairs), so a save that the load would refuse is refused here with the same first problem.
	if err := checkStoredBrandingFiles(current.Files, form); err != nil {
		app.brandingFailure(w, r, err)
		return
	}
	if err := checkBrandingTotal(content.Files); err != nil {
		app.brandingFailure(w, r, err)
		return
	}
	if err := checkBrandingLogoPairs(content.Files); err != nil {
		app.brandingFailure(w, r, err)
		return
	}

	username, err := app.brandingUsername(r)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}
	l := app.brandLoaderFor(brand)
	var gen uint64
	if l != nil {
		gen = l.current().gen
	}
	saved, err := store.Save(r.Context(), brand, content, username, brandingIfMatch(r))
	if err != nil {
		app.brandingFailure(w, r, err)
		return
	}
	app.logBrandingChange(r, username, saved.WriteIdentity, brandingActionSave, &content)
	if l != nil {
		l.applySaved(r.Context(), gen, saved)
	}
	app.writeBrandingSettings(w, r, saved, app.brandingStatus(r, brand, saved))
}

// ResetBrandingSettingsHandler writes the brand ConfigMap back to empty with the caller's token;
// the UIs return to their default look. The ConfigMap is not deleted.
func (app *App) ResetBrandingSettingsHandler(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	brand, ok := app.brandParam(w, r, ps)
	if !ok {
		return
	}
	username, err := app.brandingUsername(r)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}
	ifMatch := brandingIfMatch(r)
	l := app.brandLoaderFor(brand)
	var gen uint64
	if l != nil {
		gen = l.current().gen
	}
	reset, err := app.repositories.BrandingSettings.Reset(r.Context(), brand, username, ifMatch)
	if err != nil {
		app.brandingFailure(w, r, err)
		return
	}
	if reset.ResourceVersion != ifMatch {
		app.logBrandingChange(r, username, reset.WriteIdentity, brandingActionReset, nil)
	}
	if l != nil {
		l.applySaved(r.Context(), gen, reset)
	}
	w.WriteHeader(http.StatusNoContent)
}

// brandingFailure maps errors to HTTP responses. Cluster errors surface with statuses defined
// by the shared error contract.
func (app *App) brandingFailure(w http.ResponseWriter, r *http.Request, err error) {
	var reqErr *brandingRequestError
	switch {
	case errors.As(err, &reqErr):
		app.brandingError(w, r, reqErr.status, reqErr.message)
	case errors.Is(err, repositories.ErrBrandingManagedExternally):
		app.brandingError(w, r, http.StatusConflict,
			"the branding settings are managed outside the dashboard (annotation "+
				repositories.BrandingManagedExternallyAnnotation+"); change them where they are managed")
	case errors.Is(err, repositories.ErrBrandingIfMatchRequired):
		app.brandingError(w, r, http.StatusConflict,
			"send If-Match with the resourceVersion you loaded; reload the branding settings and try again")
	case errors.Is(err, repositories.ErrBrandingNotSetUp):
		app.brandingError(w, r, http.StatusConflict, repositories.ErrBrandingNotSetUp.Error())
	case errors.Is(err, repositories.ErrBrandingWriteForbidden):
		app.brandingError(w, r, http.StatusForbidden, repositories.ErrBrandingWriteForbidden.Error())
	case errors.Is(err, repositories.ErrBrandingStale):
		app.brandingError(w, r, http.StatusConflict,
			"the branding settings were changed since they were loaded; reload them and try again")
	default:
		app.serverErrorResponse(w, r, err)
	}
}

// brandingError emits the standard BFF error JSON including catalog code and stable field text.
func (app *App) brandingError(w http.ResponseWriter, r *http.Request, status int, message string) {
	app.logRejection(r, errors.New(message), status)
	e := httpcontract.Local(status)
	e.Error.Message = message
	e.Error.RequestID = httpcontract.EnsureID(w, r)
	if err := app.WriteJSON(w, status, e, nil); err != nil {
		app.LogError(r, err)
	}
}

// brandingUsername obtains the authenticated username for annotations and audit logging.
func (app *App) brandingUsername(r *http.Request) (string, error) {
	client, err := app.kubernetesClientFactory.GetClient(r.Context())
	if err != nil {
		return "", fmt.Errorf("failed to get Kubernetes client: %w", err)
	}
	username, err := client.GetUser(r.Context(), nil)
	if err != nil {
		return "", err
	}
	return username, nil
}

// logBrandingChange records actor, action, and a content hash. Plaintext fields and file bytes
// stay out of logs. writeIdentity is who the API server says made the write: a SelfSubjectReview
// on the same client that sent the update (empty on xKS or when the review fails). user is the
// caller as the admin gate resolved it.
func (app *App) logBrandingChange(r *http.Request, username, writeIdentity, action string, content *repositories.BrandingContent) {
	httpcontract.Log(app.logger, r).Info("branding settings changed",
		"user", username, "writeIdentity", writeIdentity, "action", action, "contentSHA256", content.ContentSHA256())
}

// brandingIfMatch parses If-Match into resourceVersion, also supporting quoted and weak ETags.
func brandingIfMatch(r *http.Request) string {
	v := strings.TrimSpace(r.Header.Get("If-Match"))
	v = strings.TrimPrefix(v, "W/")
	if len(v) >= 2 && strings.HasPrefix(v, `"`) && strings.HasSuffix(v, `"`) {
		v = v[1 : len(v)-1]
	}
	return v
}

// brandingForm holds parsed and validated multipart save fields.
type brandingForm struct {
	productName string
	portalName  string
	aboutText   string
	uploads     map[string]brandingUpload // keyed by slot form field name
	removes     map[string]bool           // keyed by slot form field name
}

type brandingUpload struct {
	key  string
	data []byte
}

// parseBrandingForm decodes and validates multipart data. Checks independent of cluster state run
// here prior to any repository access.
func parseBrandingForm(r *http.Request) (*brandingForm, error) {
	mr, err := r.MultipartReader()
	if errors.Is(err, http.ErrNotMultipart) {
		return nil, &brandingRequestError{status: http.StatusUnsupportedMediaType, message: "the request must be multipart/form-data"}
	}
	if err != nil {
		return nil, brandingBadRequest("the request is not valid multipart/form-data")
	}
	form := &brandingForm{uploads: map[string]brandingUpload{}, removes: map[string]bool{}}
	texts := map[string]string{}
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, readFailure(err)
		}
		err = form.addPart(part, texts)
		_ = part.Close()
		if err != nil {
			return nil, err
		}
	}

	var ok bool
	if form.productName, ok = texts[brandingFieldProductName]; !ok {
		return nil, brandingBadRequest("productName: is required")
	}
	if form.productName, err = branding.CheckName(form.productName); err != nil {
		return nil, brandingBadRequest("productName: %v", err)
	}
	if raw := texts[brandingFieldPortalName]; strings.TrimSpace(raw) != "" {
		if form.portalName, err = branding.CheckName(raw); err != nil {
			return nil, brandingBadRequest("portalName: %v", err)
		}
	}
	if form.aboutText, err = branding.CheckAboutText(texts[brandingFieldAboutText]); err != nil {
		return nil, brandingBadRequest("aboutText: %v", err)
	}
	for name := range form.removes {
		if _, both := form.uploads[name]; both {
			return nil, brandingBadRequest("%s: send a file or remove the slot, not both", name)
		}
	}
	return form, nil
}

func (f *brandingForm) addPart(part *multipart.Part, texts map[string]string) error {
	name := part.FormName()
	slot, isSlot := branding.SlotByFormName(name)
	if part.FileName() != "" {
		if !isSlot {
			return brandingBadRequest("a file part has a form name that is not a branding slot")
		}
		return f.addUpload(part, slot)
	}
	switch name {
	case brandingFieldProductName, brandingFieldPortalName, brandingFieldAboutText:
		if _, dup := texts[name]; dup {
			return brandingBadRequest("%s: send the field once", name)
		}
		value, err := readText(part, name)
		if err != nil {
			return err
		}
		texts[name] = value
	case brandingFieldRemove:
		value, err := readText(part, name)
		if err != nil {
			return err
		}
		removed, ok := branding.SlotByFormName(strings.TrimSpace(value))
		if !ok {
			return brandingBadRequest("remove: names a slot that does not exist")
		}
		f.removes[removed.FormName] = true
	default:
		if isSlot {
			return brandingBadRequest("%s: a file part needs a file name with its extension", slot.FormName)
		}
		return brandingBadRequest("the form has a field that is not part of the branding settings")
	}
	return nil
}

func (f *brandingForm) addUpload(part *multipart.Part, slot branding.Slot) error {
	if _, dup := f.uploads[slot.FormName]; dup {
		return brandingBadRequest("%s: send one file per slot", slot.FormName)
	}
	ext, ok := slot.ExtensionFor(part.FileName())
	if !ok {
		return brandingBadRequest("%s: the file type is not allowed; use %s", slot.FormName, strings.Join(slot.Extensions, ", "))
	}
	data, err := io.ReadAll(io.LimitReader(part, branding.MaxFileBytes+1))
	if err != nil {
		return readFailure(err)
	}
	key := slot.Key(ext)
	if len(data) == 0 || len(data) > branding.MaxFileBytes {
		return brandingBadRequest("%s: the file must be 1 to %d bytes (128 KiB)", slot.FormName, branding.MaxFileBytes)
	}
	if err := branding.CheckFile(key, data, slot.Favicon); err != nil {
		return brandingBadRequest("%s: %s", slot.FormName, fileCheckMessage(ext, err))
	}
	f.uploads[slot.FormName] = brandingUpload{key: key, data: data}
	return nil
}

// fileCheckMessage supplies stable rejection text for uploads. CheckFile diagnostics are
// suppressed because SVG validation would repeat user markup; a branding.SVGRefusal names no part of
// the file, so its text is passed on.
func fileCheckMessage(ext string, err error) string {
	if refusal, ok := errors.AsType[branding.SVGRefusal](err); ok {
		return "the SVG is not accepted: " + string(refusal)
	}
	switch ext {
	case ".png":
		return "the file is not a PNG image"
	case ".ico":
		return "the file is not an ICO icon"
	default:
		return "the SVG is not accepted; logos may not contain scripts, event handlers, external references or style blocks"
	}
}

func readText(part *multipart.Part, name string) (string, error) {
	data, err := io.ReadAll(io.LimitReader(part, maxBrandingTextBytes+1))
	if err != nil {
		return "", readFailure(err)
	}
	if len(data) > maxBrandingTextBytes {
		if name == brandingFieldAboutText {
			return "", brandingBadRequest("aboutText: %v", branding.ErrAboutTooLong)
		}
		return "", brandingBadRequest("%s: is too long", name)
	}
	return string(data), nil
}

// readFailure translates read errors: payload too large becomes 413; other failures mean invalid multipart.
func readFailure(err error) error {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return errBrandingTooLarge
	}
	return brandingBadRequest("the request is not valid multipart/form-data")
}

// mergeBrandingFiles assembles the post-save file map. Uploads replace their slot (dropping
// alternate extension keys); removals empty slots; unchanged slots retain stored bytes. Orphan
// keys are discarded.
func mergeBrandingFiles(current map[string][]byte, form *brandingForm) map[string][]byte {
	out := map[string][]byte{}
	for _, slot := range branding.Slots {
		if up, ok := form.uploads[slot.FormName]; ok {
			out[up.key] = up.data
			continue
		}
		if form.removes[slot.FormName] {
			continue
		}
		if key, data, ok := slotFile(current, slot); ok {
			out[key] = data
		}
	}
	return out
}

// checkStoredBrandingFiles runs the load checks over the stored files a save carries over
// unchanged; uploads were checked while parsing and removed slots drop out. A stored file can be
// bad when the brand ConfigMap was edited outside the dashboard.
func checkStoredBrandingFiles(current map[string][]byte, form *brandingForm) error {
	for _, slot := range branding.Slots {
		if _, uploaded := form.uploads[slot.FormName]; uploaded || form.removes[slot.FormName] {
			continue
		}
		key, data, ok := slotFile(current, slot)
		if !ok {
			continue
		}
		if problem := branding.StoredFileProblem(key, data, slot.Favicon); problem != "" {
			return brandingBadRequest("%s: the stored file %q is not accepted: %s; upload a new one or remove it",
				slot.FormName, key, problem)
		}
	}
	return nil
}

// checkBrandingLogoPairs refuses a merged brand with a dark logo but no light logo. The message
// names the light slot, because that is where the admin adds the missing file.
func checkBrandingLogoPairs(files map[string][]byte) error {
	for _, pair := range branding.LogoPairs {
		light, _ := branding.SlotByFormName(pair[0])
		dark, _ := branding.SlotByFormName(pair[1])
		_, _, hasLight := slotFile(files, light)
		if _, _, hasDark := slotFile(files, dark); hasDark && !hasLight {
			return brandingBadRequest("%s: a light logo is required while a dark logo is set; add a light logo or remove the dark logo",
				light.FormName)
		}
	}
	return nil
}

func checkBrandingTotal(files map[string][]byte) error {
	total := 0
	for _, data := range files {
		total += len(data)
	}
	if total > branding.MaxTotalBytes {
		return brandingBadRequest("files: all files together must be at most %d bytes (800 KiB)", branding.MaxTotalBytes)
	}
	return nil
}

// slotFile locates persisted bytes for a slot, trying configured extensions in sequence.
func slotFile(files map[string][]byte, slot branding.Slot) (string, []byte, bool) {
	for _, ext := range slot.Extensions {
		key := slot.Key(ext)
		if data, ok := files[key]; ok {
			return key, data, true
		}
	}
	return "", nil, false
}

func (app *App) writeBrandingSettings(w http.ResponseWriter, r *http.Request, stored *repositories.StoredBranding, status models.BrandingStatus) {
	if err := app.WriteJSON(w, http.StatusOK, brandingSettingsResponse(stored, status), nil); err != nil {
		app.serverErrorResponse(w, r, err)
	}
}

func brandingSettingsResponse(s *repositories.StoredBranding, status models.BrandingStatus) models.BrandingSettings {
	out := models.BrandingSettings{Files: map[string]models.BrandingFile{}, Status: status}
	if s == nil {
		return out
	}
	out.ProductName = s.ProductName
	out.PortalName = s.PortalName
	out.AboutText = s.AboutText
	out.ResourceVersion = s.ResourceVersion
	out.ChangedBy = s.ChangedBy
	out.ChangedAt = s.ChangedAt
	out.ManagedExternally = s.ManagedExternally
	for _, slot := range branding.Slots {
		key, data, ok := slotFile(s.Files, slot)
		if !ok {
			continue
		}
		contentType, _ := branding.ContentTypeFor(key)
		sum := sha256.Sum256(data)
		out.Files[slot.FormName] = models.BrandingFile{
			Key: key, ContentType: contentType, Size: len(data), SHA256: hex.EncodeToString(sum[:]),
		}
	}
	return out
}
