# Branding (proof of concept)

> RHAISTRAT-3163 proof of concept. Where branding data is stored and which roles may edit it
> could still shift; this pull request compares approaches.

Dashboard admins can define one brand used by both the dashboard and the MaaS portal:
product name, About copy, light and dark logos along with the tab icon, and, where needed, a separate
name, logos and tab icon for the MaaS portal only. When nothing is configured, each UI keeps its
default look.

A change goes live without restarting anything: core-bff in each UI reads the brand while it runs.

## Where the brand lives

Each brand is one ConfigMap named `dashboard-brand-<brand>` with the label
`dashboard.opendatahub.io/brand: <brand>`. Today there is one brand, `default`, so the ConfigMap
is `dashboard-brand-default`. The Dashboard CRD defines no branding field.

The ConfigMap lives in the applications namespace (`opendatahub` or `redhat-ods-applications`).
core-bff has a `--branding-namespace` setting (or `BRANDING_NAMESPACE`), but the dashboard operator's
side is a constant in its code today: it creates the ConfigMap and grants the MaaS portal read access
in the applications namespace only. Leave `--branding-namespace` at its default until the operator
reads the same setting; otherwise core-bff looks for a ConfigMap that nothing creates and the portal
cannot read.

The dashboard operator creates the ConfigMap empty when it is missing, and again right away when it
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
or multiple files competing for the same slot. SVGs with XMP or other embedded
metadata are not accepted; re-export the logo as plain SVG.

core-bff checks every stored brand with these rules when it reads it, whichever way it was written.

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
  | oc label --local -f - dashboard.opendatahub.io/brand=default -o yaml \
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

For a read-only Branding page, typical when GitOps owns the ConfigMap, set the annotation
`dashboard.opendatahub.io/branding-managed-externally: "true"` in the manifest that owns it.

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
- saving issues a single core-bff call (`PUT /core-bff/api/v1/branding/default/settings`) bound to
  the revision fetched when the page opened, so an admin whose page is out of date sees a conflict
  rather than a quiet overwrite;
- reverting to defaults requires confirming the action; it writes an empty ConfigMap (it never
  deletes it), and the page says this dashboard is back to the default brand, other dashboard pods
  and the MaaS portal, where installed, switch within about 5 seconds, and pages already open
  update by themselves within about 30 seconds;
- "Last saved on this page by" names the admin of the last save from this page; changes made with
  `oc` do not update it;
- the status is what the core-bff that answered knows about itself: **This dashboard serves the
  stored brand.** (other dashboard pods and the MaaS portal, where installed, load it within about
  5 seconds), **This dashboard has not loaded the stored brand yet.** while it catches up, or **The
  stored brand is not valid.** with the reason. With nothing stored, no status is shown. While the
  status stays "not loaded yet" or the page cannot reach core-bff, the page checks every few
  seconds; after 10 tries it stops, says it could not check, and offers **Check again**;
- when the stored data holds only keys core-bff does not know, the fields are empty, the status
  shows the reason, and **Reset to default branding** stays available to clear it.

core-bff checks the dashboard admin gate, then writes the ConfigMap with the signed-in admin's own
token; it has no service-account fallback for writes. When Kubernetes refuses the write, the page
says "your account is not allowed to change the brand settings". The settings routes exist only on
OpenShift and only when core-bff is launched with `--enable-branding-admin-api`, which is set on the
dashboard Deployment, not on the MaaS portal. A core-bff with that flag but without `--branding-ui`
serves no UI and keeps no loader: its settings API reports only whether the stored brand is valid,
and the brand read route answers 404.

## What happens after a change

1. core-bff in every dashboard and MaaS portal pod checks the brand ConfigMap with its service
   account about every 5 seconds. Each check reads only the object's metadata; the full ConfigMap
   is read only when its `resourceVersion` has changed. `--branding-ui=dashboard` or
   `--branding-ui=portal` (or `BRANDING_UI`) chooses which fields a core-bff serves.
1. core-bff validates what it read with the rules above. An invalid brand never replaces the one
   being served: core-bff keeps the last good brand, logs the reason, and the Branding page shows
   the reason. A failed read also keeps the current brand; it is logged when reads start failing
   and again when they work again, not on every check. Each read is cut off after 10 seconds.
1. A valid brand replaces the served brand and the index.html rendered from it in one step: document
   title, favicon, and a JSON payload the SPA reads for names, logos, and About text. The payload
   also carries `etag` and `revision`: the ETag and revision of the read API answer (below) the page
   was rendered from, so the page's first check can ask whether that answer is still current. Files are
   served at `/branding/<brand>/<file>?v=<content hash>`; a URL whose hash matches is cached as
   immutable, other requests are not cached. File responses carry `nosniff` and a sandboxed
   Content-Security-Policy.
1. The dashboard pod that handled a save serves the new brand at once. Other dashboard pods and the
   MaaS portal pick it up at their next check, within about 5 seconds.
1. Pages already open update by themselves, without a reload: the masthead logo, the tab title and
   icon, and the About dialog's name and text. While a tab is visible it asks
   `GET /core-bff/api/v1/branding/default` (the portal: `/maas-portal/core-bff/api/v1/branding/default`)
   about 6 seconds after the page loads, then about every 30 seconds, and at once when the tab
   becomes visible or gets focus (at most every 2 seconds); hidden tabs do not ask. The first check
   comes early so a page rendered by a pod that had not loaded the latest brand yet (pods check
   every 5 seconds) is corrected within seconds. The tab on the Branding page that saved or reset
   asks at once. A check that takes longer than 10 seconds is given up.
1. A new brand is applied only after its new files have loaded and the page has checked their
   bytes: `?v=` is the first 16 hex characters of the file's SHA-256, and the page hashes what it
   got, so headers a proxy changed or dropped do not matter. Browsers hash only in secure contexts
   (https or localhost); elsewhere a file counts as checked only when its ETag names the version of
   its URL, and the brand waits for the next check otherwise.
1. Pods load a new brand a few seconds apart. A pod asked for a `?v=` it does not serve, or for the
   read API with an `If-None-Match` that is not its answer, reads the brand once before it answers:
   one read at a time per pod, shared by every request that comes while it runs, at most 1 second
   (below the dashboard Node proxy's 2-second limit for brand files), and the next one no sooner than
   1 second after it ended. A branded page sends the stamped ETag on its first check, so a pod that
   has not loaded the brand the page was rendered with catches up before it answers. The answer also
   carries `revision`, a counter of the saves and resets made through the settings API (annotation
   `dashboard.opendatahub.io/branding-revision`). For 60 seconds after a change, and after load from
   the stamped revision, a tab does not take a brand with a lower revision, so it does not go back to
   the old brand when a check reaches a pod that has not loaded the new one yet. After that it takes
   what the pod says.
1. Only saves and resets through the settings API raise the revision. A hand edit with `oc edit` or a
   client-side `oc apply` keeps the annotation and its value, so the edited brand has the same
   revision as the one before it, and tabs are not kept from going back to the previous brand for
   such an edit: a check that reaches a pod that has not loaded the edit yet shows the previous brand
   again until a later check. `oc replace` without the annotation, or a ConfigMap that was deleted and
   created again, puts the count back to 0: tabs that changed or were loaded in the last 60 seconds
   refuse it until their 60 seconds are over and follow at their next check, within about 90
   seconds; other tabs follow at their next check.
1. A failed check, or an answer from a pod that has not loaded the brand, keeps what the tab shows.
   The page changes the tab title only while it shows a brand name the page set (alone, or as the
   prefix or suffix of the title); a title a page set itself is kept, and an old brand name a page
   puts back is corrected at the next check. The rule can also change a title a page set itself when
   that title starts or ends with a brand name the tab showed before, followed or preceded by ` - ` or
   ` | ` (after a change from Acme, a page title "Acme - Models" becomes "Beta - Models"). Other text
   that names the product (help texts) changes after a reload.
1. What a visible tab costs: two requests a minute to core-bff, plus one per focus change at most
   every 2 seconds; an unchanged brand is a 304 without a body. The brand comes from the pod's
   memory, so a check reads no ConfigMap. The read API needs a signed-in user; core-bff reuses the
   user name it got for the same token for up to 60 seconds (it keeps a hash of the token, never the
   token, and never caches a rejected one), so the API server sees at most one SelfSubjectReview a
   minute per token, however many tabs use it. Each request still writes an audit line in the
   core-bff log. A check adds a ConfigMap read only when it reaches a pod that serves another answer
   or another file version than the page names (the catch-up reads above). That happens after a
   change, but also for as long as pods disagree, for example while one pod cannot read the ConfigMap
   or after one started while the stored brand was not valid: then every such check costs one catch-up
   read on that pod, bounded as above (one at a time, at most 1 second, 1 second apart).

Signed-in users can read the served brand at `GET /core-bff/api/v1/branding/default`. Any brand other
than `default` answers 404.

The MaaS portal's service account has a Role with `get` on `dashboard-brand-default` by name and
nothing else; no core-bff lists or watches ConfigMaps.

## Demo outline

1. As a dashboard admin, open Settings → Branding. Enter product name and About text, then choose
   files for light logo, dark logo, and tab icon.
1. Check each thumbnail on its light or dark backing and provoke the wide-logo warning.
1. Save. The page reports the brand as live within a few seconds and the masthead, tab, and About
   dialog show the new brand at once; an open MaaS portal tab changes within about 30 seconds. No
   pod restart and no reload.
1. Attempt to save a logo embedding a script: core-bff returns an error and writes no change.
1. Write an invalid brand with `oc`: the page shows the reason it is not valid and the UIs keep
   the previous brand.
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
- xKS: the settings routes are not registered, so a brand cannot be set from the page there.
- When the dashboard is Removed and only the MaaS portal runs, no settings UI exists; configure branding
  from the command line instead.
- Brands other than `default`, and choosing a brand per request or per organization.

## Known limits

- The SVG checks bound a file's structure and size, not the time a browser needs to draw it. Brand
  files can only be uploaded by dashboard admins. A product version needs another answer, for example
  turning SVGs into images on upload.
- The Branding page shows the dashboard's own load of the brand. Whether the MaaS portal loaded it is
  visible only in the portal's logs.
- When the dashboard's core-bff cannot read the ConfigMap, the page says it has not loaded the stored
  brand yet and stops checking after 10 tries; the read error is visible only in the core-bff logs.
- Saves from the page need the admin's account to be allowed to update the brand ConfigMap; without
  that grant every save is refused with the message above.
- A pod that starts while the stored brand is not valid serves the default look, while pods that
  were already running keep the last good brand, so replicas can differ until the brand is fixed.
- The ConfigMap has no owner reference, so it stays behind when the dashboard is uninstalled.
- Brands stored in the ConfigMaps of earlier builds of this proof of concept are not moved over.
- A page loaded without a brand carries no stamp: its first check sends no `If-None-Match`, and it
  has no revision until an answer gives one. Right after a reset to the default brand, such a page
  can take the old brand from a pod that has not loaded the reset yet and show it until its next
  check, about 30 seconds later.
