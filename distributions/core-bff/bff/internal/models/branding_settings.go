package models

// RHAISTRAT-3163 POC: JSON shape served by the admin branding settings endpoint (/api/v1/branding).

// String constants for apply lifecycle, inferred from operator annotations on the generated ConfigMap.
const (
	BrandingStateNone       = "None"
	BrandingStatePending    = "Pending"
	BrandingStateRestarting = "Restarting"
	BrandingStateApplied    = "Applied"
	BrandingStateInvalid    = "Invalid"
)

// BrandingFile is metadata for one on-disk branding asset; payload bytes are not included.
type BrandingFile struct {
	Key         string `json:"key"`
	ContentType string `json:"contentType"`
	Size        int    `json:"size"`
	SHA256      string `json:"sha256"`
}

// BrandingStatus captures whether the operator has successfully applied stored branding.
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
