# AGENTS.md — NKP Catalog docs site

Guidance for agents working in **`docs/`**. Docusaurus 3 site for the NKP
Catalog (partner + Nutanix product + AI application catalogs).

Live: https://nutanix-cloud-native.github.io/nkp-partner-catalog/
(`baseUrl` `/nkp-partner-catalog/`; override with `BASE_URL` / `SITE_URL`)

---

## First principles

1. Run all `just` recipes from **`docs/`** (not the repo root).
2. Generated trees are produced by recipes — edit generators/`config.yaml`/authored
   sources, then regenerate.
3. Prefer `just` over raw `npm run` in `site/`. Production publish is CI → Pages
   artifact.
4. **Node 20** (devbox). Broken **routes** fail the build (`onBrokenLinks: 'throw'`);
   broken **markdown** links warn (`onBrokenMarkdownLinks: 'warn'`).
5. Scope edits to `docs/` unless the user asks otherwise.
6. Devbox packages for generate/fetch: `oras`, `kubernetes-helm`, `kubectl`
   (see `devbox.json`). Chart-value merges need `helm`/`kubectl` on PATH.

## Layout

| Path | Role |
| --- | --- |
| `source/` | Authored MD/MDX + `config.yaml` (Docusaurus `docs.path`) |
| `source/templates/` | Authored templates synced at prepare (e.g. airgapped bundle steps) |
| `source/cli/index.mdx`, `source/cli/_category_.json` | Authored CLI landing |
| `source/cli/<minor>/` | Generated (gitignored) |
| `source/applications/`, `source/catalog-data.json` | Generated (gitignored) |
| `site/` | Docusaurus app |
| `site/src/data/` | Generated from `config.yaml` at prepare (gitignored; keep `.gitkeep`) |
| `site/src/search/` | Local-search ordering plugin + factory wrapper |
| `site/src/components/` | Catalog / CLI / schema-validator React UI |
| `site/src/pages/` | Non-doc routes (`index` → `/docs`, `schema-validator`) |
| `site/static/cli/` | Generated `commands.json` per minor (gitignored) |
| `site/static/catalog-data.json` | Prepare-time copy of `source/catalog-data.json` (gitignored) |
| `source/schemas/v1/` | Authored JSON Schemas (canonical) |
| `site/static/schemas/v1/` | Prepare-time copy of schemas (gitignored) |
| `site/static/catalog-icons/` | Generated (gitignored) |
| `site/static/offline/` | PDF/HTML export output (gitignored) |
| `scripts/` | `resolve-nkp-releases`, `fetch-catalog-sources`, `generate-cli-docs`, `sync-docs-data`, `docs-config`, `build-exports` |
| `site/scripts/generate-catalog.js` | Catalog crawler |
| `site/scripts/merge-app-values.js` | Helm chart ⊕ ConfigMap values merge (when `configDefaults`) |
| `.cache/` | Local caches (nkp CLI, releases, helm charts, …) — gitignored |
| `.preview/` | UX HTML mockups — gitignored |

## Recipes (from `docs/`)

| Recipe | Purpose |
| --- | --- |
| `just clean` | Delete generated/build artifacts (not full `.cache/`; drops `nkp-releases.json` + `nkp-cli/`) |
| `just resolve-nkp-releases` | Probe downloads.d2iq.com from lower of CLI/app floors → `.cache/nkp-releases.json` (`highestGa` / `maxGa`) |
| `just fetch-catalog-sources` | Platform git refs + OCI full artifacts (needs `oras`) |
| `just generate-catalog` | Sibling / fetched sources → applications + catalog-data + icons; with `configDefaults`, merges chart values via `helm`/`kubectl` |
| `just generate-cli-docs` | Resolved tags → `source/cli/<minor>/` + static commands.json |
| `just update-docs-config` | Alias of `resolve-nkp-releases` |
| `just docs-preview` | Generate + prepare + build/serve (skips Chrome/PDF) |
| `just docs-local` | Same + PDF/HTML export (needs Chrome) |
| `just docs-build` | CI-style production build with export |

Siblings: clone repos listed in `source/config.yaml` → `catalogs[].id` next to
this repo; Platform sources are fetched into additional sibling dirs.

```
<org>/
  nkp-partner-catalog/
  nkp-ai-applications-catalog/
  nkp-nutanix-product-catalog/
  kommander-applications-2.16/   # fetched (minors ≥ applications.nkpVersionFloor)
  kommander-applications-2.17/
  kommander-applications-2.18/
  kommander-applications-full-2.19/  # oras pull when ≥ ociFromMinor
```

`justfile` `sibling_root` defaults to the org root (`docs/../../`).

## Config

Human-edited: [`source/config.yaml`](source/config.yaml) — NKP floors, optional
GA ceiling override, CLI download URL, site identity, portal URLs, catalog list
(including Platform `platformHybrid`). Patch tags are **not** committed.

- `site` — Docusaurus title/org/repo/portal URLs
- `catalogs` — crawled repos / Platform hybrid source; optional per-catalog flags
  (default `false`):
  - `configDefaults: true` — crawl merged Helm values → Default configuration UI
  - `airgappedBundle: true` — Install callout + airgapped bundle modal on app detail
  - exactly one catalog must set `nkpVersionsSource: true` (partner today; used
    when resolving filter versions / `.release/stable.yaml` fallback)
- `maxGaNkpVersion` — optional **top-level** override; omit to auto-detect highest
  probed GA (CLI tag without `-dev` / pre suffix). Env: `MAX_GA_NKP_VERSION`.
  Do **not** put this under `applications` (loader errors).
- `applications` — `nkpVersionFloor` (Applications filter floor + Platform crawl
  start + default when metadata omits `nkpVersionSupport`)
- `cliDocs` — `downloadUrl`, `nkpVersionFloor`; optional `defaultMinor` (else
  effective max GA if that minor is a public pill, else highest listed public
  minor); optional `minors[]` overlays only

No committed `knownNkpVersions` / patch pins. Tags come from
`.cache/nkp-releases.json` (`just resolve-nkp-releases`); Platform expansion
skips minors below `applications.nkpVersionFloor`. Cache fields: `highestGa`
(auto), `maxGa` (override or highestGa), `minors[]`.

### Prepare / synced JSON

`just _docs-prepare` → `scripts/sync-docs-data.mjs` writes (gitignored):

`site/src/data/{nkp-version-config,catalogs,site-config,cli-versions,portal-version,catalog-airgapped-bundle}.json`

from `config.yaml` (+ `source/templates/catalog-airgapped-bundle.yaml`) via
`scripts/docs-config.cjs`. `nkp-version-config.json` includes effective
`maxGaNkpVersion` (+ `highestGaNkpVersion` when known). Commit `config.yaml` and
templates only; browser code reads synced JSON; Node generators may use
`docs-config.cjs` directly.

Also: rsync schemas → `site/static/schemas/v1/`; copy `catalog-data.json` →
`site/static/` when present; `npm ci` in `site/`.

### Dev-only pages

Hide authored pages from the sidebar until a query flag is set:

```yaml
dev: true
sidebar_custom_props:
  dev: true
```

Open any docs URL with `?dev=true` or `?unlisted=true` (sticky for the tab via
`sessionStorage`). `?dev=false` clears it. Direct URLs always work
(`site/src/utils/devMode.js`, `clientModules/devMode.js`, sidebar filter in
`theme/DocSidebarItems`).

## Generated artifacts

Regenerate rather than editing: `source/applications/**`, `catalog-data.json`,
`source/cli/<minor>/**`, `site/static/cli/`, `site/static/catalog-icons/`,
`site/static/catalog-data.json`, `site/static/schemas/v1/`, `site/src/data/*.json`,
`site/static/offline/`.

Do not commit `.cache/` (includes pulled Helm charts used for value merges).

---

## Catalog browser

### Generator

`just resolve-nkp-releases` → `just fetch-catalog-sources` →
`just generate-catalog [root]` → `site/scripts/generate-catalog.js`

- Catalog list: `source/config.yaml` → `catalogs[]`.
- Legacy entries: sibling `<id>/applications/<name>/<semver>/metadata.yaml`.
- Platform (`kind: platformHybrid`): one source per resolved NKP minor —
  git `kommander-applications` @ `v{latest}` when minor `< ociFromMinor` (default 2.19);
  OCI `ghcr.io/mesosphere/kommander-applications-full:v{latest}` at/above that minor.
- Merges apps by name within a logical catalog; injects `nkpVersionSupport` from
  the source minor when metadata omits it.
- Writes (gitignored): `source/catalog-data.json`, `source/applications/*`,
  `site/static/catalog-icons/*` (prepare copies catalog-data into `site/static/`).
- NKP filter versions: `loadNkpVersions` → `gaNkpVersions` clamps to
  `[applications.nkpVersionFloor, effective maxGaNkpVersion]`.
  `.release/stable.yaml` on the `nkpVersionsSource` sibling is only a secondary
  fallback when the releases cache is missing.

Duplicate app **names** across **logical** catalogs fail the run (flat detail URLs).

### Default configuration merge (`configDefaults`)

`site/scripts/merge-app-values.js` (from `generate-catalog.js`):

1. Resolve `helmrelease/` (or version-root) kustomization; follow Flux
   `Kustomization` → `kubectl kustomize` when needed.
2. Select HelmRelease(s); primary = `metadata.name` equals app name.
3. `helm pull` OCI chart (cached under `docs/.cache/helm-charts/`) → chart
   `values.yaml`.
4. Overlay ConfigMap `data.values.yaml` from `valuesFrom` (comment-preserving
   deep merge via `yaml` package).

**Empty ConfigMap `values.yaml`:** panel appears only if chart pull succeeds.
Private registries without credentials still fail (WARN in generate logs).

UI (`AppDetailPage` + `YamlCodePanel`):

- VS Code–style tab bar for multi-HelmRelease panels.
- Override-ConfigMap hint only when **multiple** HRs **and** the active tab is
  non-primary **and** that panel lists override ConfigMaps.
- Listing JSON strips `defaultValuesPanels` / `defaultValuesYaml`; detail
  payloads keep them.

### Airgapped bundle (`airgappedBundle`)

- Authored steps: `source/templates/catalog-airgapped-bundle.yaml`
  (`{{name}}`-style vars).
- Prepare → `site/src/data/catalog-airgapped-bundle.json`.
- Detail: Install row in the meta card → **Build airgapped bundle** opens
  `AirgappedBundleModal` (commands filled for selected version).

### UI (`site/src/components/`)

- Listing: `AppCatalog` fetches `/catalog-data.json` (static copy).
  - Hides unpublished apps: `type: internal` or displayName matching
    `/deprecated/i` (`isPublishedCatalogApp`).
  - Facets: category, support status (`cert`), text search; NKP via
    `NkpVersionSwitch` (URL `?nkp=`).
  - Card footer: NKP range (`nkpCardRange`) + **scope** chips (`scopeLabel` →
    Workspace / Cluster / Project); preferred-partner / core-platform / cert
    chips in the meta row.
  - Detail still shows Scope in the meta grid (same labels).
- Detail: `AppDetailPage`; GitHub link uses per-version `catalogRepo` + `ref`
  (+ `applicationsPath`); omitted for OCI-backed Platform versions (no
  top-level `catalogRepo` fallback).
- Overview / Getting started markdown: external `http(s)` / `mailto` links open
  in a new tab (`marked` renderer + DOMPurify `ADD_ATTR: ['target']`).
- Card NKP label = `nkpCardRange`; selected-minor filter matches any
  `versionNkp` range; **All** requires a match against some public GA minor in
  the switcher (not “any historical range”).

### Search

`site/src/search/versionedSearchOrderPlugin.js` (wired in `docusaurus.config.js`)
swaps `docusaurus-plugin-search-local`’s `SearchSourceFactory` for
`SearchSourceFactory.mjs` → `preferNewerVersionedSearchResults.mjs`, so newer
`major.minor` path versions (CLI, ai-conformance, …) rank above older copies.

### Other site surfaces

- Navbar: Applications / Docs / export menu (`ExportNavbarItem` → offline PDF/HTML
  under `/offline/` when built).
- Schema validator: embedded in API MDX + standalone `/schema-validator`; loads
  schemas from `static/schemas/v1/`.
- Mermaid: theme + `clientModules/mermaidPanZoom.js`.

---

## CLI reference

### Authored vs generated

| Authored (commit) | Generated (gitignored / regenerate) |
| --- | --- |
| `source/cli/index.mdx` | `source/cli/<minor>/**` (MD pages) |
| `source/cli/_category_.json` | `site/static/cli/<minor>/commands.json` |
| `source/config.yaml` → `cliDocs` | `site/src/data/cli-versions.json` (prepare / sync) |

### Generator

`just resolve-nkp-releases` then `just generate-cli-docs`

- Resolves minors/patches from `cliDocs.nkpVersionFloor` (falls back to
  `applications.nkpVersionFloor`) upward via shared `.cache/nkp-releases.json`
  (Platform/catalog still start at `applications.nkpVersionFloor`).
- Downloads each resolved `latest` via `cliDocs.downloadUrl`.
- Minors above effective `maxGaNkpVersion` or with `-dev` tags are `unlisted` by
  default (label `{minor} (dev)`). Optional `cliDocs.minors[]` overlays for
  exceptions.
- Writes versioned pages under `source/cli/<minor>/` and `commands.json`
  (gitignored).

`just update-docs-config` is an alias of `resolve-nkp-releases` (does **not**
rewrite `config.yaml`).

### UX

- Shared left nav (`config/sidebars.js`): single **CLI** doc link; generated
  pages set `displayed_sidebar: tutorialSidebar` and stay out of the tree.
- Landing: `CliLanding` + command tree; version pills via `CliVersionSelect` →
  `NkpVersionSwitch`. Generated command pages use `CliDocChrome` (same switcher).
- Public pills ≈ non-dev minors ≤ effective max GA; Older menu / URL for
  unlisted.
- Local search prefers newer `cli/<minor>/…` hits (see Search above).

### Support window

Edit `cliDocs.nkpVersionFloor` and `applications.nkpVersionFloor` in
`source/config.yaml`; optionally set top-level `maxGaNkpVersion` to override
auto GA. CLI landing defaults to effective max GA unless `cliDocs.defaultMinor`
overrides. Do not commit per-minor `latest` tags.

---

## CI and local tooling

### Devbox

| Package | Used for |
| --- | --- |
| `nodejs` (20) | site + generators |
| `just` | recipes |
| `oras` | Platform OCI fetch |
| `kubernetes-helm` | `helm pull` for `configDefaults` merges |
| `kubectl` | `kubectl kustomize` in merge path |
| `chromium` | PDF/HTML export (Linux CI / `docs-local`) |

Missing `helm` in CI shows as `helm exit null` / empty Default configuration for
apps with empty ConfigMap values (e.g. cloudcasa-agent).

### CI workflow

`.github/workflows/deploy-docs.yaml`:

1. Check out partner + AI + Nutanix siblings
2. Install Nix + `devbox` for `docs/`
3. `devbox run -- just docs-build` (resolve → fetch Platform → generate →
   prepare → export → build)
4. `upload-pages-artifact` → `deploy-pages`

Needs network for downloads.d2iq.com, ghcr.io, and other public chart registries.

### Caches (gitignored)

Under `docs/.cache/` (entire tree ignored via `.cache`):

- `nkp-releases.json`, `nkp-cli/`, `bin/` — release probe / CLI binaries
- `helm-charts/` — OCI charts pulled during `generate-catalog` value merges

### Export

`scripts/build-exports.mjs` → `site/static/offline/` (Chrome). Skips generated
application shells and per-version CLI dumps. Navbar export item links those
artifacts when present.
