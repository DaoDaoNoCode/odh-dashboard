# Branding

Dashboard admins can define one brand used by both the dashboard and the MaaS portal:
product name, About copy, light and dark logos along with the tab icon, and, where needed, a separate
name, logos and tab icon for the MaaS portal only. When nothing is configured, each UI keeps its
default look.

A change goes live without restarting anything: core-bff in each UI reads the brand while it runs,
and a page shows the new brand when it is loaded or reloaded.

## Where the brand lives

The brand is one ConfigMap, `dashboard-brand-default`. The Dashboard CRD defines no branding
field.

No API path and no file URL names a brand. core-bff decides which brand a request gets; today
every request gets the one brand, so a later version can choose per caller without a change in the pages.

The ConfigMap lives in the applications namespace (`opendatahub` or `redhat-ods-applications`).

On OpenShift, the dashboard operator creates the ConfigMap empty when it is missing, and again right away when it
is deleted; it never changes the ConfigMap's data. An empty ConfigMap means the default look. The
ConfigMap can be maintained in one of two ways:

- In the UI, dashboard admins use **Settings → Branding**.
- Where clusters are driven from code, cluster administrators can write the same ConfigMap through
  the CLI or GitOps.

### Keys

| Key | Where | Rule |
|---|---|---|
| `productName` | `data` | Required when anything else is set. 1 to 64 characters, no `<`, `>` or control characters. |
| `portalName` | `data` | Optional, same rules. The portal uses `productName` when it is not set. |
| `aboutText` | `data` | Optional plain text, at most 1,000 characters. Newlines and tabs are kept; other control characters are refused. Shown in the dashboard's About dialog only. |
| `logo-light.svg` or `.png` | `binaryData` or `data` | Dashboard logo for the light theme. |
| `logo-dark.svg` or `.png` | `binaryData` or `data` | Optional dark-theme logo. Needs a light logo. The light logo is used when it is missing. |
| `favicon.svg`, `.png` or `.ico` | `binaryData` or `data` | Tab icon. |
| `portal-logo-light.*`, `portal-logo-dark.*`, `portal-favicon.*` | `binaryData` or `data` | The same for the MaaS portal. The portal uses the dashboard's files when they are not set. |

With `oc create configmap --from-file`, SVG and similar text land in `data` while PNG and other binaries land in `binaryData`; both are accepted. A save from the Branding page keeps files that were not replaced and writes every file, kept or new, to `binaryData`.

A brand holds up to six files, each at most 128 KiB. SVG files must
meet an allow-list of drawing elements and attributes only: scripts, event handlers, external
references, style blocks, and entity declarations are turned away. Ids must be unique, and every `<use>`
must point at an element in the file that holds no other `<use>`. A `<pattern>`, `<mask>` or `<clipPath>`
may not contain a `<use>` or reference another `<pattern>`, `<mask>` or `<clipPath>`, also through a fill
or stroke it inherits. A refusal under one of these rules says which rule on the file's field. Files
with a `<use>` inside a `<clipPath>`, as some Illustrator exports have, need to be exported again with
clip paths expanded. Validation also fails on unknown keys
or multiple files competing for the same slot. Editor metadata (`<metadata>` with RDF, Inkscape,
Sodipodi, Illustrator and similar namespaces) is accepted, but an XMP packet (`<?xpacket?>`) is not; re-export such a logo as plain SVG.

core-bff checks every stored brand with these rules when it reads it, whichever way it was written,
and checks a save from the Branding page with the same code, after merging the new files with the
kept ones, so a save is refused with the message a load would give.

## Setting the brand from the command line

```bash
NS=opendatahub   # the namespace that holds the brand ConfigMap
oc create configmap dashboard-brand-default -n "$NS" \
  --from-literal=productName='Acme AI Cloud' \
  --from-literal=aboutText='Acme AI Cloud is the AI platform for Acme teams.' \
  --from-file=logo-light.svg=./acme-light.svg \
  --from-file=logo-dark.svg=./acme-dark.svg \
  --from-file=favicon.svg=./acme-icon.svg \
  --dry-run=client -o yaml \
  | oc replace -f -
```

`oc replace` writes the whole ConfigMap, so keys left out of the command are removed and the brand
is exactly what the command names. A client-side `oc apply` is not a good fit: it copies the whole
object into the `last-applied-configuration` annotation, which is limited to 256 KiB, and it does
not remove keys that the Branding page wrote.

To go back to the default brand, use **Reset** on the Branding page or replace the ConfigMap with an
empty one (the same command without the `--from-` options). Do not delete the ConfigMap: the
dashboard operator creates it again, empty, within moments, but in between a save from the Branding
page answers that the brand ConfigMap is missing and is being re-created.

If a GitOps tool owns the ConfigMap, it can revert a save made on the Branding page.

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
- saving issues a single core-bff call (`PUT /core-bff/api/v1/branding/settings`) with
  `If-Match` set to the ConfigMap's `resourceVersion` the page loaded, so an admin whose page is out
  of date sees a conflict rather than a quiet overwrite;
- reverting to defaults requires confirming the action; it writes an empty ConfigMap (it never
  deletes it), and the page says this dashboard is back to the default brand, other dashboard pods
  and the MaaS portal, where installed, switch within about 5 seconds, and every page shows it after
  a reload, including pages already open; the message offers **Reload page**;
- "Last saved on this page on" gives the time of the last save or reset from this page; changes
  made with `oc` do not update it, and an `oc replace` like the one above removes it;
- the status is what the core-bff that answered knows about itself: **This dashboard serves the
  stored brand.** (other dashboard pods and the MaaS portal, where installed, load it within about
  5 seconds), **This dashboard has not loaded the stored brand yet.** while it catches up, or **The
  stored brand is not valid.** with the reason. With nothing stored, no status is shown. The page
  reads the status when it opens and after a save; while it says "not loaded yet", or a later
  read of the status failed, **Check again** reads it once more. After a save, the status says that
  every page shows the new brand after a reload, including pages already open, and offers **Reload
  page**; nothing reloads by itself;
- when the stored data holds only keys core-bff does not know, the fields are empty, the status
  shows the reason, and **Reset to default branding** stays available to clear it.

core-bff checks the dashboard admin gate, then writes the ConfigMap with the signed-in admin's own
token; it has no service-account fallback for writes. When Kubernetes refuses the write, the page
says "your account is not allowed to change the brand settings". The settings routes exist only on
OpenShift and only on the core-bff that serves the dashboard's brand (`--branding-ui=dashboard`, set
on the dashboard Deployment), not on the MaaS portal (`--branding-ui=portal`).

## What happens after a change

1. core-bff in every dashboard and MaaS portal pod checks the brand ConfigMap's metadata with its
   service account about every 5 seconds and reads the whole ConfigMap only when its
   `resourceVersion` changed. `--branding-ui=dashboard` or `--branding-ui=portal` chooses the fields
   it serves.
1. It validates what it read. An invalid brand or a failed read keeps the last good brand. Why a
   brand is not valid is logged and shown on the Branding page; a failed read is only logged.
1. A valid brand replaces the served brand in one step. Each index.html request is rendered with
   the brand served at that moment: title, favicon, and a JSON payload with the UI's name, logos and
   About text. Files are served at
   `/branding/<file>?v=<content hash>`, cached as immutable only when the hash matches
   (otherwise `no-store`), with `nosniff` and a sandboxed Content-Security-Policy.
1. The pod that handled a save serves the new brand at once, or within one poll (about 5 seconds)
   when another admin saved at the same time, its read after the save failed, or a poll that read
   before the save finished after it; other pods within about 5 seconds.
1. A page shows the brand rendered into it: masthead logo, tab title and icon, About name and text.
   Pages that are already open, in the dashboard and the MaaS portal, keep that brand until a
   reload; nothing polls for a new one.
1. A pod asked for a brand file version (`?v=`) it does not serve reads the brand once before it
   answers: one read at a time, at most 1 second, the next no sooner than 1 second later. So a page
   rendered by a pod that has the new brand gets the new files from a pod that has not polled yet.
   When that read fails or is skipped, the pod sends the file it serves under that name with
   `no-store`, or answers 404, also `no-store`, when it has no file under that name (for example
   after the logo changed from PNG to SVG). So the old bytes are never cached under the new URL.

Signed-in users can read the brand a core-bff serves them at `GET /core-bff/api/v1/branding/config`:
names, About text, file URLs with `?v=`, and the state of its last load. The request takes no
parameter. No page calls it: the pages use the brand rendered
into index.html, so the logo does not change after the page has loaded.

The MaaS portal's service account has a Role with `get` on `dashboard-brand-default` by name and
nothing else; the brand code in core-bff neither lists nor watches ConfigMaps.

## Demo outline

1. As a dashboard admin, open Settings → Branding. Enter product name and About text, then choose
   files for light logo, dark logo, and tab icon.
1. Check each thumbnail on its light or dark backing and provoke the wide-logo warning.
1. Save. The page reports the brand as live and offers **Reload page**. After a reload the
   masthead, tab, and About dialog show the new brand; an open MaaS portal tab shows it after a
   reload too. No pod restart.
1. Attempt to save a logo embedding a script: core-bff returns an error and writes no change.
1. Write an invalid brand with `oc`: the page shows the reason it is not valid and the UIs keep
   the previous brand.
1. Set a brand from the command line: the Branding page and the UIs show it after a reload.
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
  are left out, and "the OpenShift AI model catalog" reads "the model catalog"; "Red Hat OpenShift AI" comes from the build's product name, which is the same text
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
- xKS: the settings routes are not registered, so a brand cannot be set from the page there.
- When the dashboard is Removed and only the MaaS portal runs, no settings UI exists; configure branding
  from the command line instead.
- Choosing a brand per request or per organization.

## Known limits

- The SVG checks bound a file's structure and size, not the time a browser needs to draw it. Brand
  files can only be written by accounts allowed to update the brand ConfigMap. A product version needs another answer, for example
  turning SVGs into images on upload.
- The Branding page shows the dashboard's own load of the brand. Whether the MaaS portal loaded it is
  visible only in the portal's logs.
- When the dashboard's core-bff cannot read the ConfigMap, the page says it cannot load the
  branding settings, or that this dashboard has not loaded the stored brand yet; the read error is
  visible only in the core-bff logs.
- Saves from the page need the admin's account to be allowed to update the brand ConfigMap; without
  that grant every save is refused with the message above.
- A pod that starts while the stored brand is not valid serves the default look, while pods that
  were already running keep the last good brand, so replicas can differ until the brand is fixed.
- The ConfigMap has no owner reference, so it stays behind when the dashboard is uninstalled.
- Open tabs, in the dashboard and the MaaS portal, keep the brand they loaded with until a reload.
- With more than one replica, a reload in the first seconds after a save or reset can land on a
  pod that has not loaded it yet and show the old brand; a reload about 5 seconds after the save
  shows the new one on every pod.
