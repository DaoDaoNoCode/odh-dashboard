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
references, style blocks, and entity declarations are turned away. Ids must be unique, and every `<use>`
must point at an element in the file that holds no other `<use>`. A `<pattern>`, `<mask>` or `<clipPath>`
may not contain a `<use>` or reference another `<pattern>`, `<mask>` or `<clipPath>`, also through a fill
or stroke it inherits. A refusal under one of these rules says which rule on the file's field. Files
with a `<use>` inside a `<clipPath>`, as some Illustrator exports have, need to be exported again with
clip paths expanded. Validation also fails on unknown keys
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
  --dry-run=client -o yaml | oc apply --server-side -f -
```

Use `--server-side` (or `oc create`/`oc replace`): a client-side `oc apply` copies the whole
object into the `last-applied-configuration` annotation, which is limited to 256 KiB, so it fails
once the files together pass about 190 KiB.

Deleting the ConfigMap brings back the default brand. For a read-only Branding UI—typical when
GitOps owns the ConfigMap—set the annotation
`dashboard.opendatahub.io/branding-managed-externally: "true"`.

## The Branding page

`/settings/branding` appears under Settings for users who may patch `auths` (the dashboard
admin gate). On that page:

- saved values and staged uploads appear on the page; names, copy, and files must pass the
  same validation rules as other paths before save succeeds;
- each file shows as a thumbnail on the backing it gets in the product (dark logos on a dark
  masthead backing), and a logo wider than about 8:1 gets a warning (the masthead shows it
  under about 24 px high);
- while a dark logo slot is empty, its field shows the light logo on the dark backing with a note,
  because dark theme then uses the light logo;
- saving issues a single core-bff call (`PUT /core-bff/api/v1/branding`) bound to the revision
  fetched when the page opened, so an admin whose page is out of date sees a conflict rather than a quiet overwrite;
- reverting to defaults requires confirming the action; afterwards the page says the default brand
  returns once the dashboard restarts, about a minute;
- "Last saved on this page by" names the admin of the last save from this page; changes made with
  `oc` do not update it;
- status reads **Pending** until the operator picks up the saved revision, **Restarting** while
  the dashboard and portal Deployments roll out with it, then **Applied** once every managed UI
  runs the new brand, or **Invalid** including the operator's message.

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
   `branding-status-message`). `branding-status` reads `Restarting` until each managed UI's
   Deployment carries the new hash and has finished rolling out, and only then `Applied`. Each
   generated ConfigMap records in `branding-applied-hash` the hash its UI last finished rolling out
   with, so a later restart for another reason (scaling, a new image) does not take `Applied` back.
   The record is cleared when another hash goes onto the UI's Deployment, so a return to the earlier
   brand waits for its own rollout. A failed apply step (a ConfigMap write, a hash patch or a read)
   keeps the dashboard's status at `Restarting` with the failure in `branding-status-message`; the
   operator retries, and the page shows the message.
   The Branding page reads these annotations for status display.
1. At startup, core-bff in each UI pod loads branding and merges it into the HTML: document
   title, favicon, and a JSON payload the SPA reads for names, logos, and About text. Asset URLs
   return images only, with `nosniff` and a sandboxed Content-Security-Policy.

## Demo outline

1. As a dashboard admin, open Settings → Branding. Enter product name and About text, then choose
   files for light logo, dark logo, and tab icon.
1. Check each thumbnail on its light or dark backing and provoke the wide-logo warning.
1. Save. Status moves from Pending to Restarting while the dashboard and the MaaS portal roll out,
   then to Applied; masthead, tab, and About dialog show the new brand.
1. Attempt to save a logo embedding a script: core-bff returns an error and writes no change.
1. Push the same brand through the CLI, then enable external management: the page is view-only.
1. Run reset to return to default branding.

## With no brand set

With no settings ConfigMap, the dashboard and the portal show the stock name, logos and About
paragraph. Some text still differs from the release this branch is based on, because visible copy
no longer names the product where the context is clear:

- About dialog: the version row is labeled "Product version" (was "OpenShift AI version" or
  "Open Data Hub version") and its value includes the release name ("OpenShift AI 3.x" instead of
  "3.x"); "Installed components" reads "Components"; the "RHOAI component" or "ODH component"
  column reads "Component".
- Pipelines 1.0 import error: "Pipelines 1.0 are no longer supported." (was "... no longer
  supported by OpenShift AI.").
- Storage classes empty state: "At least one storage class is required." (was "At least one
  OpenShift storage class is required to use OpenShift AI.").
- LAB-tuning help (taxonomy, teacher and judge models): "in OpenShift AI" and "for OpenShift AI"
  are left out; "Red Hat OpenShift AI" comes from the build's product name, which is the same text
  on Red Hat OpenShift AI and "Open Data Hub" on Open Data Hub.
- Home page user groups text: the product name comes from the build's product name (same rule).
- LAB-tuning registry alert: "Model registry is a technology preview." (was "<product>'s model
  registry is a technology preview.").
- MaaS revoke API key dialogs (three): "will still be listed" (was "will remain visible from within
  OpenShift AI").
- Model deployment form, endpoint visibility helper: "Select which users can discover this
  endpoint." (was "... within OpenShift AI.").
- Evaluation hub S3 secret helper: "S3 connection secrets qualify" (was "ODH S3 connection secrets
  qualify").

The What's new dialog, the masthead logo, application cards and the support badges are unchanged
without a brand.

## Not covered

- Help URLs and Support menu items continue to reference the built-in product identity.
- xKS: the admin API is not registered, the operator does not apply branding there and the UIs do
  not read it, so a brand cannot be set on xKS, neither from the page nor from the command line.
- When the dashboard is Removed and only the MaaS portal runs, no settings UI exists—configure branding
  from the command line instead.

## Known limits

- The SVG checks bound a file's structure and size, not the time a browser needs to draw it. Brand
  files can only be uploaded by dashboard admins. A product version needs another answer, for example
  turning SVGs into images on upload.
- If writing the status itself fails, the Branding page shows Pending without a message.
- A failed read of the settings ConfigMap is not reported on the Branding page.
