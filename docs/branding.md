# Branding (proof of concept)

> RHAISTRAT-3163 proof of concept. Where branding data is stored and which roles may edit it
> could still shift; this pull request compares approaches.

Dashboard admins can define one brand used by both the dashboard and the MaaS portal:
product name, About copy, light and dark logos along with the tab icon, and—where needed—separate
name, logos, and tab icon limited to the MaaS portal. When nothing is configured, each UI keeps its
default look.

## Where the brand lives

A single ConfigMap owned by the dashboard holds branding—`dashboard-branding-settings`—in
the applications namespace (`opendatahub` or `redhat-ods-applications`). The Dashboard CRD defines no
branding field. That object can be maintained in one of two ways:

- In the UI, dashboard admins use **Settings → Branding**.
- Where clusters are driven from code, cluster administrators can apply the same object through CLI or GitOps.

### Keys

| Key | Where | Rule |
|---|---|---|
| `productName` | `data` | Required. 1 to 64 characters, no `<`, `>` or control characters. |
| `portalName` | `data` | Optional, same rules. The portal uses `productName` when it is not set. |
| `aboutText` | `data` | Optional plain text, at most 1,000 characters. Newlines and tabs are kept; other control characters are refused. Shown in the dashboard's About dialog only. |
| `logo-light.svg` or `.png` | `binaryData` or `data` | Dashboard logo for the light theme. |
| `logo-dark.svg` or `.png` | `binaryData` or `data` | Optional dark-theme logo. Needs a light logo. The light logo is used when it is missing. |
| `favicon.svg`, `.png` or `.ico` | `binaryData` or `data` | Tab icon. |
| `portal-logo-light.*`, `portal-logo-dark.*`, `portal-favicon.*` | `binaryData` or `data` | The same for the MaaS portal. The portal uses the dashboard's files when they are not set. |

With `oc create configmap --from-file`, SVG and similar text land in `data` while PNG and other binaries land in `binaryData`; both are accepted. A save from the Branding page keeps files that were not replaced and writes every file, kept or new, to `binaryData`.

Each file may be at most 128 KiB; total upload size is capped at 800 KiB. SVG uploads must
meet an allow-list of drawing elements and attributes only—scripts, event handlers, external
references, style blocks, and entity declarations are turned away. Validation also fails on unknown keys
or multiple files competing for the same slot. SVGs with XMP or other embedded
metadata are not accepted; re-export the logo as plain SVG.

## Setting the brand from the command line

```bash
NS=opendatahub   # the applications namespace
oc create configmap dashboard-branding-settings -n "$NS" \
  --from-literal=productName='Acme AI Cloud' \
  --from-literal=aboutText='Acme AI Cloud is the AI platform for Acme teams.' \
  --from-file=logo-light.svg=./acme-light.svg \
  --from-file=logo-dark.svg=./acme-dark.svg \
  --from-file=favicon.svg=./acme-icon.svg \
  --dry-run=client -o yaml | oc apply -f -
```

Deleting the ConfigMap brings back the default brand. For a read-only Branding UI—typical when
GitOps owns the ConfigMap—set the annotation
`dashboard.opendatahub.io/branding-managed-externally: "true"`.

## The Branding page

`/settings/branding` appears under Settings for users who may patch `auths` (the dashboard
admin gate). On that page:

- saved values and staged uploads appear on the page; names, copy, and files must pass the
  same validation rules as other paths before save succeeds;
- masthead previews for light and dark themes use the actual logo placement, plus a mock tab
  and About dialog, and surface a warning if a logo is wider than about a 5:1 ratio;
- saving issues a single core-bff call (`PUT /core-bff/api/v1/branding`) bound to the revision
  fetched when the page opened, so an admin whose page is out of date sees a conflict rather than a quiet overwrite;
- reverting to defaults requires confirming the action;
- **Pending** remains until a dashboard pod restart loads the new brand, then becomes
  **Applied**, or **Invalid** including the operator's message.

core-bff checks dashboard-admin permission, then writes updates using the dashboard service account.
The route is exposed in OpenShift only when core-bff is launched with
`--enable-branding-admin-api`—on the dashboard Deployment, not on the MaaS portal.

## What happens after a change

1. dashboard-operator observes the settings ConfigMap by name and validates again. Invalid settings
   never swap out the live brand: the operator keeps the previous valid snapshot and marks the
   Dashboard condition `BrandingApplied` as `False` with a reason (`InvalidName`,
   `InvalidAboutText`, `UnknownKey`, `ConflictingKeys`, `AssetKeyMissing` or `AssetInvalid`).
1. After validation succeeds, the operator produces one derived ConfigMap per surface—`dashboard-branding`
   and `maas-portal-branding`—and stamps its content hash on that UI's Deployment. When the hash
   changes, that UI's pods restart, so new branding usually shows up within roughly a minute.
1. Per settings revision, the operator adds metadata in `dashboard-branding` annotations
   (`branding-source-version`, `branding-status`, `branding-status-version`,
   `branding-status-message`). The Branding page reads them for status display.
1. At startup, core-bff in each UI pod loads branding and merges it into the HTML: document
   title, favicon, and a JSON payload the SPA reads for names, logos, and About text. Asset URLs
   return images only, with `nosniff` and a sandboxed Content-Security-Policy.

## Demo outline

1. As a dashboard admin, open Settings → Branding. Enter product name and About text, then choose
   files for light logo, dark logo, and tab icon.
1. Step through light and dark previews and provoke the wide-logo warning.
1. Save. While restart runs, status stays Pending, then Applied; masthead, tab, and About
   dialog show the new brand. The MaaS portal refreshes on the same timeline.
1. Attempt to save a logo embedding a script: core-bff returns an error and writes no change.
1. Push the same brand through the CLI, then enable external management: the page is view-only.
1. Run reset to return to default branding.

## Not covered

- Help URLs and Support menu items continue to reference the built-in product identity.
- xKS clusters never register the admin API; only CLI flows can set branding there.
- When the dashboard is Removed and only the MaaS portal runs, no settings UI exists—configure branding
  from the command line instead.
