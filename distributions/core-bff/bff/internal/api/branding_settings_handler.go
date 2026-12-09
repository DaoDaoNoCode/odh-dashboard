package api

// RHAISTRAT-3163 POC: HTTP handlers for admin branding (Settings > Branding).
// registerBrandingRoutes wires the paths; BrandingSettingsStore reads and writes the brand ConfigMap.
//
// BFF errors use stable copy that identifies fields only. User-supplied names, filenames, and
// SVG bodies are omitted from responses per the error contract.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"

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

// brandingUserLookupTimeout bounds the user-name lookup for the change log line, so a slow lookup
// cannot hold a save's or reset's answer. A variable so tests can shorten it.
var brandingUserLookupTimeout = 2 * time.Second

var errBrandingTooLarge = &brandingRequestError{
	status: http.StatusRequestEntityTooLarge, message: "the request is larger than 1 MiB",
}

// brandingStatus says whether this core-bff serves stored. When its loader has not read that
// version yet, it reads it now (bounded, and logged by the loader), so the page shows the result of
// the load right away. The settings routes exist only when this core-bff loads the dashboard's
// brand, so there is always a loader here.
func (app *App) brandingStatus(r *http.Request, stored *repositories.StoredBranding) models.BrandingStatus {
	l := app.brandForRequest(r)
	version := ""
	if stored != nil {
		version = stored.ResourceVersion
	}
	if cur := l.current(); !cur.loaded || cur.seen != version {
		_ = l.refresh(r.Context())
	}
	return l.status(version, stored.Empty())
}

// GetBrandingSettingsHandler responds with the stored brand and whether this core-bff serves it.
func (app *App) GetBrandingSettingsHandler(w http.ResponseWriter, r *http.Request, _ httprouter.Params) {
	stored, err := app.repositories.BrandingSettings.Get(r.Context())
	if err != nil {
		app.brandingFailure(w, r, err)
		return
	}
	app.writeBrandingSettings(w, r, stored, app.brandingStatus(r, stored))
}

// GetBrandingSettingsFileHandler streams one slot's bytes using public brand asset headers
// without cache directives.
func (app *App) GetBrandingSettingsFileHandler(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	slot, ok := branding.SlotByFormName(ps.ByName("slot"))
	if !ok {
		app.notFoundResponse(w, r)
		return
	}
	stored, err := app.repositories.BrandingSettings.Get(r.Context())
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
// update made with the caller's token. brandingStatus reads the brand again when this core-bff
// does not serve the saved version yet, so it serves the saved brand at once; the others pick it
// up on their next poll.
func (app *App) SaveBrandingSettingsHandler(w http.ResponseWriter, r *http.Request, _ httprouter.Params) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBrandingRequestBytes)
	form, err := parseBrandingForm(r)
	if err != nil {
		app.brandingFailure(w, r, err)
		return
	}

	store := app.repositories.BrandingSettings
	current, err := store.Get(r.Context())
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
	// The merged brand, uploads and kept files alike, goes through the check core-bff's load
	// uses, so a save the load would refuse is refused here with the same message. The names and
	// About text are saved as that check normalises them. ConfigMapData always holds productName,
	// so parsed is never nil.
	parsed, err := branding.ParseStored(content.ConfigMapData())
	if err != nil {
		app.brandingFailure(w, r, brandingBadRequest("%s", err.Error()))
		return
	}
	content.ProductName, content.PortalName, content.AboutText = parsed.ProductName, parsed.PortalName, parsed.AboutText

	saved, err := store.Save(r.Context(), content, brandingIfMatch(r))
	if err != nil {
		app.brandingFailure(w, r, err)
		return
	}
	app.logBrandingChange(r, brandingActionSave)
	app.writeBrandingSettings(w, r, saved, app.brandingStatus(r, saved))
}

// ResetBrandingSettingsHandler writes the brand ConfigMap back to empty with the caller's token;
// the UIs return to their default look. The ConfigMap is not deleted. This core-bff reads the
// brand again after the write, so it serves the default page at once.
func (app *App) ResetBrandingSettingsHandler(w http.ResponseWriter, r *http.Request, _ httprouter.Params) {
	ifMatch := brandingIfMatch(r)
	reset, err := app.repositories.BrandingSettings.Reset(r.Context(), ifMatch)
	if err != nil {
		app.brandingFailure(w, r, err)
		return
	}
	if reset.ResourceVersion != ifMatch {
		app.logBrandingChange(r, brandingActionReset)
	}
	_ = app.brandForRequest(r).refresh(r.Context())
	w.WriteHeader(http.StatusNoContent)
}

// brandingFailure maps errors to HTTP responses. Cluster errors surface with statuses defined
// by the shared error contract.
func (app *App) brandingFailure(w http.ResponseWriter, r *http.Request, err error) {
	var reqErr *brandingRequestError
	switch {
	case errors.As(err, &reqErr):
		app.brandingError(w, r, reqErr.status, reqErr.message)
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

// logBrandingChange logs a save or reset with the caller's user name; names, text and file bytes
// stay out of the log. The write has already succeeded, so the name lookup is best effort and
// bounded by brandingUserLookupTimeout: when it fails or runs out of time the line says "unknown"
// and the request still succeeds.
func (app *App) logBrandingChange(r *http.Request, action string) {
	ctx, cancel := context.WithTimeout(r.Context(), brandingUserLookupTimeout)
	defer cancel()
	username := "unknown"
	if client, err := app.kubernetesClientFactory.GetClient(ctx); err == nil {
		if name, err := client.GetUser(ctx, nil); err == nil && name != "" {
			username = name
		}
	}
	httpcontract.Log(app.logger, r).Info("branding settings changed", "user", username, "action", action)
}

// brandingIfMatch is the resourceVersion the client sends as If-Match; no ETag is ever sent, so
// the value is the raw resourceVersion from GET.
func brandingIfMatch(r *http.Request) string {
	return strings.TrimSpace(r.Header.Get("If-Match"))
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

// parseBrandingForm decodes the multipart form and refuses parts that do not belong in it. The
// values themselves are checked after the merge with the stored files (branding.ParseStored).
func parseBrandingForm(r *http.Request) (*brandingForm, error) {
	mr, err := r.MultipartReader()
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

	form.productName = texts[brandingFieldProductName]
	form.portalName = texts[brandingFieldPortalName]
	form.aboutText = texts[brandingFieldAboutText]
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
	// One byte past the limit is enough for the size check in branding.ParseStored to refuse it.
	data, err := io.ReadAll(io.LimitReader(part, branding.MaxFileBytes+1))
	if err != nil {
		return readFailure(err)
	}
	f.uploads[slot.FormName] = brandingUpload{key: slot.Key(ext), data: data}
	return nil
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
	out.ChangedAt = s.ChangedAt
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
