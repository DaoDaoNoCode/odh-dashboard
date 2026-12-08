package models

// RHAISTRAT-3163 POC: JSON served by the branding endpoints (/api/v1/branding/{brand} and
// /api/v1/branding/{brand}/settings).

// Brand states, from this core-bff's own load of the brand ConfigMap.
const (
	// BrandingStateNone: the ConfigMap is empty or absent; the UI shows its default look.
	BrandingStateNone = "None"
	// BrandingStateLive: this core-bff serves the stored resourceVersion.
	BrandingStateLive = "Live"
	// BrandingStateLoading: this core-bff has not read the stored resourceVersion yet.
	BrandingStateLoading = "Loading"
	// BrandingStateInvalid: this core-bff refused the stored resourceVersion; Message says why.
	BrandingStateInvalid = "Invalid"
	// BrandingStateStored: the stored brand is valid, but this core-bff serves no UI
	// (--branding-ui is not set), so it cannot say whether a UI shows it.
	BrandingStateStored = "Stored"
)

// BrandingFile is metadata for one on-disk branding asset; payload bytes are not included.
type BrandingFile struct {
	Key         string `json:"key"`
	ContentType string `json:"contentType"`
	Size        int    `json:"size"`
	SHA256      string `json:"sha256"`
}

// BrandingStatus says whether this core-bff serves the stored brand.
type BrandingStatus struct {
	State   string `json:"state"`
	Message string `json:"message"`
}

// BrandingSettings mirrors persisted branding as returned to the Branding settings page.
type BrandingSettings struct {
	ProductName       string                  `json:"productName"`
	PortalName        string                  `json:"portalName"`
	AboutText         string                  `json:"aboutText"`
	Files             map[string]BrandingFile `json:"files"`
	ResourceVersion   string                  `json:"resourceVersion"`
	ChangedBy         string                  `json:"changedBy"`
	ChangedAt         string                  `json:"changedAt"`
	ManagedExternally bool                    `json:"managedExternally"`
	Status            BrandingStatus          `json:"status"`
}

// BrandPage is what core-bff stamps into its UI's index.html.
type BrandPage struct {
	AppName   string `json:"appName"`
	AboutText string `json:"aboutText,omitempty"`
	LogoLight string `json:"logoLight,omitempty"`
	LogoDark  string `json:"logoDark,omitempty"`
	Favicon   string `json:"favicon,omitempty"`
}

// Brand is the brand one core-bff serves now (GET /api/v1/branding/{brand}).
type Brand struct {
	Brand   string `json:"brand"`
	Version string `json:"version"`
	// Revision counts the saves and resets made through the settings API (0 when none was), so a
	// page can tell a newer brand from an older one. Replicas serving the same stored brand agree.
	Revision int64          `json:"revision"`
	Status   BrandingStatus `json:"status"`
	Page     *BrandPage     `json:"page,omitempty"`
}
