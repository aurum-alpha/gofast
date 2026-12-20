# GoFAST architecture

Self-hosted FAST channel aggregator for Jellyfin: **FASTGen** (primary) produces M3U + XMLTV; **FASTProxy** (optional add-on) rewrites Amagi SSAI “beacon” HLS so ffmpeg/Jellyfin can play it.

Module: [`github.com/j27-aurum/gofast`](https://github.com/j27-aurum/gofast)

Agent workflow: [`AGENTS.md`](../AGENTS.md)  
Product detail / gotchas: [`docs/SPEC.md`](SPEC.md)

## Dual binary, dual image

One Go module, **two** entrypoints and Docker images:

| Binary | Image | Role |
|--------|-------|------|
| `cmd/fastgen` | `fastgen` | Primary: providers, classifier, M3U/XMLTV writers, logos, health, embedded UI |
| `cmd/fastproxy` | `fastproxy` | Add-on: Class A HLS rewrite / dialect resolve; Class B `/stable/` demux-stable encode |

Shared logic lives under `internal/` (model, config, httpx, classifier, etc.). There is **no** single binary with `--enable-gen/--enable-proxy` flags.

### Compose topologies

- **Gen-only (default):** `docker compose up` runs `fastgen` on port 8180 with `/data` for config, cache, logos.
- **Gen + proxy:** `docker compose --profile proxy up` also runs `fastproxy` on 8181. Set `proxy_base_url` in gen config to the address **reachable by Jellyfin/ffmpeg** (not merely by gen). Behind TLS, set the same public HTTPS origin on the proxy as `FASTPROXY_PUBLIC_BASE_URL` so rewritten `/s` and `/seg` URIs stay on https. The proxy container sets `FASTPROXY_GEN_URL` (e.g. `http://fastgen:8180`) for origin pull + telemetry push; gen Status (glance) and **Proxy** tab (detail) show proxy activity. Proxy stays headless (no `/data`).

## Data flow

```mermaid
flowchart LR
  subgraph gen [fastgen primary]
    Providers --> Normalize
    Normalize --> Classifier
    Classifier --> Emit
    Emit --> HTTP["M3U XMLTV UI API"]
  end
  subgraph proxy [fastproxy add-on]
    Stream["/stream"] --> Rewrite --> Seg["/seg"]
  end
  Jellyfin --> HTTP
  Jellyfin -->|"AMAGI_SSAI / SESSION when proxy_base_url set"| Stream
```

**Classifier dialects** (at refresh): `NATIVE` | `AMAGI_SSAI` | `SESSION` | `XUMO_SSAI` | `DRM`  
(Legacy wire `BEACON` canonicalizes to `AMAGI_SSAI`.) Glossary: [`docs/TERMINOLOGY.md`](TERMINOLOGY.md).

**Emission (in gen):**

- `NATIVE` / `XUMO_SSAI` → upstream URL (unless `proxy_all`)
- `DRM` → always drop
- `AMAGI_SSAI` → `{proxy_base_url}/stream/{provider}/{id}.m3u8` if configured; else drop (UI shows “needs FASTProxy”)
- `SESSION` → same proxy `/stream/...` URL when configured; else drop. FASTProxy mints (DAI POST) then 302s to `stream_manifest` — not Amagi rewrite
- `DISTRO_RESOLVE` → same proxy `/stream/...` when configured; else drop. FASTProxy refreshes Distro jsrdn then 302s or rewrites
- `STIRR_RESOLVE` → same proxy `/stream/...` when configured; else drop. FASTProxy POSTs STIRR `/playable` then 302s or rewrites
- Under `proxy_all`: all exported channels get `/stream/...`; proxy branches by `ProxyKind` (rewrite / mint / Distro or STIRR resolve / plain 302)

## UI feathering

The embedded UI ships early and grows with each milestone (no big-bang UI epic):

| Milestone | UI surface |
|-----------|------------|
| M0 | Shell, nav, empty states |
| M1 | Channel list + classification badges |
| M2 | Export status, filter reasons, provider rollups |
| M3 | Health column, probe history, Test now |
| M4 | Config editor + formal acceptance |
| M5 | Proxy-aware states / passive health views |

Tech: React (Vite) SPA under `client/`. The production build lands in `client/dist` and is **copied into the container image** at `/srv/gofast/ui`, which fastgen serves as static files (SPA fallback for client routes). Override the location with `FASTGEN_UI_DIR`. Node is a **build-time** dependency only — no Node in the runtime image. The deploy artifact is the container, so the UI is packaged rather than compiled in: `go build` never waits on a UI build, and what is being served can be inspected in a running container. Proxy has no product UI.

```mermaid
flowchart LR
  webSrc["client/ React source"] -->|pnpm run build| built["client/dist"]
  built -->|COPY into image| imgDir["/srv/gofast/ui in image"]
  imgDir -->|fastgen file server| browser["Browser /"]
```

## Build and packaging

**Production images must not recompile.** CI is the build authority; `Dockerfile.prod` only packages artifacts.

CI follows the portfolio job catalog: compile once per binary, hand the artifact off, run the gates in parallel, and roll them up into `ci-ok`, which is the single required check. Every job is a thin stub of a shared job in `aurum-alpha/workflows`, which owns the command itself, so this repo keeps no wrapper script or Make target for any of them — run the native commands directly for local work. Version stamping happens in the shared build job.

**The job list is `.github/workflows/ci.yml`, and is not repeated here.** It moves
whenever the catalog gains a gate, and a table of it in this document would be a
second copy that nothing makes disagree when it goes stale. That is how the table
this replaces came to name jobs under ids they no longer have, and shared jobs
that no longer exist. What is stable is the shape above, and these properties:

- **Nothing after the build compiles anything.** `Dockerfile.prod` copies the
  prebuilt binaries and `client/dist` into `debian:trixie-slim` + ffmpeg. The
  images do not rebuild from source.
- **Both images build `linux/amd64` and `linux/arm64`**, so a NAS or Pi pulls the
  same tag an x86 host does. The arm64 binaries are cross-compiled on amd64; the
  arm64 image layer builds natively on the fleet's arm64 runners, and the unit
  tests run there a second time (`server-go-test-unit-arm64`), which is the one
  place gofast's arm64 code runs before it ships.
- **Every job runs on the self-hosted runner fleet**, through
  `runs-on: ${{ vars.RUNNER || 'ubuntu-26.04' }}`, and the arm64 work through
  `vars.RUNNER_ARM64`. Nothing here is pinned to a GitHub-hosted label.
  Unsetting `vars.RUNNER` is the repair path when the fleet is down; unsetting
  `vars.RUNNER_ARM64` is the repair path when the arm64 runners are, which
  skips the arm64 tests and puts the arm64 image layer back on emulation.

Why this works: both binaries are **standalone** static Go (`CGO_ENABLED=0`), and
fastgen's UI travels beside it in the image. Runtime images are
**debian:trixie-slim + ffmpeg** (ffprobe for gen Health L2; ffmpeg encode for
proxy Class B `/stable/`).

| File | Role |
|------|------|
| `Dockerfile.prod` | **Ship path** — copy CI binaries into debian-slim + ffmpeg; used by CI to push GHCR |
| `Dockerfile` | **Local/dev** — multi-stage Node + Go build from source, copying `client/dist` into the image (`docker compose build`) |
| `docker-compose.yml` | Local/dev (build via `Dockerfile` or pull) |
| `docker-compose.prod.yml` | Homelab/Portainer — **pull GHCR only** (no build) |

CI uses Node from `client/.node-version` and Go from `go.mod` (same pins as the local `Dockerfile` image). The build jobs inject `internal/version` via `-ldflags` (`Build` = Actions run number, `Commit` = short SHA, `BuiltAt` = UTC timestamp). What `Version` carries is decided by `.version` and stated in `AGENTS.md` under **Version bumps**, not here. Production images are packaged only via `Dockerfile.prod` from those CI binaries, and tagged `latest`, `sha-<short>` and the branch name from the catalog defaults, plus `build-<run>` on `main` and `v<version>` on a commit that moves `.version`. Homelab never builds from source for production; it pulls `:latest` or pinned `IMAGE_TAG=build-N` after logging into GHCR. Running identity is on `GET /healthz` and Status → System.

## Config

Follow [12factor.net/config](https://12factor.net/config) (see `AGENTS.md`):

- **Deploy-varying values** → environment. Shared: **`PORT`** (listen) for both gen and proxy. Gen-only: `FASTGEN_BASE_URL`, `FASTGEN_DATA_DIR`, `FASTGEN_UI_DIR`, `FASTGEN_PROXY_BASE_URL`, `FASTGEN_PROXY_ALL`, `FASTGEN_CACHE_LOGOS`, `FASTGEN_HEALTH_CONSECUTIVE_FAILURES`. Env always wins.
- **`FASTGEN_BASE_URL` / `base_url`:** public origin for logos and absolute links as seen by Jellyfin/browsers. Include the port unless on 80/443 (`http://host:8180`); omit port behind TLS reverse proxy (`https://gofast.example.com`). No trailing slash. Required when `cache_logos` is enabled.
- **`FASTGEN_CACHE_LOGOS` / `cache_logos`:** when true, rewrite M3U/XMLTV/API logo URLs to `{base_url}/logos/...` at emit time (no proactive download). `GET /logos/{provider}/{file}` lazily fetches upstream on miss or after 24h soft revalidation (conditional GET); hard-invalidate only when the upstream logo URL changes. Default false (upstream CDN URLs unchanged). Logos live outside generations so they survive refresh commits; local compose bind-mounts a single writable `./.data:/data` (config + cache + channelattr), matching prod which mounts all of `/data`.
- **`FASTGEN_PROXY_BASE_URL` / `proxy_base_url`:** public FASTProxy origin as reached by Jellyfin/ffmpeg. It is canonicalized without a trailing slash. `FASTGEN_PROXY_ALL` / `proxy_all` defaults false and requires a proxy base URL when enabled.
- **`FASTGEN_PROXY_INTERNAL_URL` / `proxy_internal_url`:** optional gen-only origin for health probes. When set, L1/L2 rewrite `EmittedURL` from the public base to this base (e.g. public `http://localhost:4601` → internal `http://fastproxy:8181`) so Manual L2 works inside Docker. Empty = probe the public URL. Does not change M3U emit.
- **`FASTGEN_HEALTH_CONSECUTIVE_FAILURES` / `health.consecutive_failures`:** N for the health FSM (`down` after N consecutive failures; default 3). Used by health producers only — not by the attr store itself.
- **Health probes (`internal/health`):** Health L1 (default 24h) GETs the first media segment for **NATIVE / XUMO_SSAI** and for **`AMAGI_SSAI` when `EmittedURL` is set** (probe through FASTProxy rewrite — never schedule Amagi upstream beacons). Skip `SESSION` on the schedule (mint would fake a tune). Prefer ranged GET, retry without `Range` on 416; soft-retry timeout/5xx; AES-128 segments accepted. Records `http_status`, `duration_ms`, `final_url`, `bytes_read`, range flags. Concurrent L1 workers + per-host caps. Fleet timing is **last sweep + interval** (persisted in `{data_dir}/channelattr/health_schedule.json`). A separate **retry lane** (~1m wake) re-probes only `degraded`/`down` channels with per-channel `next_retry_at` / `retry_step` on `ChannelHealth` (backoff `15m→30m→1h→2h→6h`, then park until baseline). Health L2 ffprobe is **off by default**; when on, escalate degraded/down/untested always and sample healthy (`l2_healthy_sample`, default 0.1); require a video stream; pass `RequestHeaders`; skip Amagi without `EmittedURL`. Results `EmitCheck` into the channel-attr bus. `exclude_unhealthy` (default false) prunes `HealthDown` from export. Prometheus `gofast_provider_channels_health{status=…}`. `GET /api/health/schedule` exposes last/next L1/L2. The classifier labels stream dialect for export/routing and is independent from health/FSM state; former health L2/L3 names map to Health L1/L2 during the one-release alias period.
- **Passive playback health:** FASTProxy pushes telemetry to `POST /api/proxy/events` (stored in `proxyactivity` for the Status/Proxy UI). Mapped events (`playlist_ok` / `playlist_fail` / `origin_miss` / non-cancel `seg_fail`) call `Emitter.EmitCheck` with `source=playback` and patch the live feed — same FSM as probes, push intake rather than `Source.Check`.
- **ffmpeg/ffprobe:** shipped in **both** images (`debian:trixie-slim` + ffmpeg). Gen uses ffprobe for Health L2 (`health.ffprobe_path`). Proxy uses ffmpeg for Class B `/stable/` demux-stable encode pipes (`FASTPROXY_FFMPEG`, `FASTPROXY_DEMUX_STABLE_MAX`, `FASTPROXY_DEMUX_STABLE_SIZE`).
- **Optional YAML** on the data volume: `/data/config.yaml` for structured, non-secret settings. Provider *implementations* are code (packages under `internal/provider/<id>` exposing `New` + `DefaultSettings`, wired into a `map[id]provider.Reader`); the `providers` block only *overlays settings* for a known provider and cannot add one without shipping Go (unknown ids are ignored/warned). Every provider — LG, MJH providers (Pluto, Samsung, Roku, Plex), published-pair providers (Xumo, Tubi, TCL, LocalNow), and DistroTV (jsrdn feed) — runs only when its YAML block is present and may be disabled explicitly with `enabled: false`. A generated defaults-only config enables nothing. Runtime data only — ship `config.example.yaml` as a template; never commit a filled production file.
- **Config store + hot reload (`internal/config`):** config is its own persistence pattern — one immutable in-memory snapshot, persisted comment-preserving, reconciled live. `config.Store` owns the lifecycle: `Load()` runs the one true load path (`config.New`: defaults → YAML → env) and swaps an `atomic.Pointer[Config]` snapshot plus a revision (SHA-256 of the file bytes); missing file on first boot → write baked-in `config.defaults()` (env values stay in the environment, not baked in). `Save(rev, ops)` — under a mutex — rejects stale revisions, applies dotted-path ops (`config.ApplyPathOps`: `yaml.Node` surgery preserving comments/order/unknown keys; remove = reset-to-default) to a candidate, validates the candidate through `config.New` on a temp file (the exact boot path), atomically renames with a `.bak`, reloads the snapshot, then kicks the ordered **`Reloader` registry** (`Reload(ctx, cfg) error`: logging slog `LevelVar` → `health.Scheduler` timer/worker re-arm → `refresh.Service` provider reconcile). Each subsystem reconciles however it wants; per-subsystem errors are reported in the PUT response without blocking later entries. Rule: **UI edit = live; file hand-edit = restart** (no file watching). Restart-only keys (`listen`, `data_dir`) have no reloader and no UI control. `config.EnvShadow()` marks env-overridden paths so the API/UI locks them (env always wins). Read-only mounts return a typed `ErrReadOnly`.
- **Provider reconcile (`internal/providerset` + `refresh.Service.Reload`):** `providerset` is the catalog of shipped implementations (id → constructor, package defaults, and which optional settings fields the adapter reads, for the UI's `field_support`). `provider.Registry` is mutable under an RWMutex (`Upsert`/`Remove`); callers re-read `Feeds()` per operation. `refresh.Service` supervises one goroutine per enabled provider and on Reload diffs desired vs running: **disable** cancels the goroutine and drops the feed (aggregate/channel list/health sweeps forget it; `/{id}.m3u`+`/{id}.xml` 404) while cache generations and channel attrs stay on disk; **enable** restores from cached raw instantly (warm) or fetches (cold); **settings change** rebuilds the reader, reapplies from cache, and re-arms the timer on interval change. Emission policy / groups / categories / `cache_logos` / `base_url` slices are compared internally — `ReapplyAll` (emit URL rewrite only) runs when that slice changed. The logo cache is constructed at boot regardless of the flag and gated on the snapshot's `cache_logos`.
- **`GET/PUT /api/config`:** GET returns the revision, source (path / from-file / writable), a per-field map (`value`, `source: default|file|env`, `editable`, env var, `restart_required`), the provider catalog with effective settings + `field_support`, and the probe schedule; secrets never appear (artwork CA PEMs redacted). PUT takes `{revision, ops}` (same-origin checked, 1 MB cap) through `Store.Save` and returns the new revision + per-subsystem reload report; errors, as problem types (see **API errors**): `malformed-body` (400), `config-read-only` and `cross-origin-request` (403), `stale-revision` (409), and `invalid-request` (422) for an invalid candidate or a locked (env-shadowed / restart-only) path, naming the setting in `errors[].field`.
- **Per-channel emit (`providers.<id>.channel_emit`):** map of `ChannelEmit` keyed by normalized id on `ProviderSettings` — customizes emitted name/group/number/logo and export mode, plus `dedupe: true` when Dedupes apply disabled the channel. Applied in `refresh` transform/prepare (presentation → groups → pre-export soft-clear → emission policy); marshalers use `DisplayName()` / `EmittedGroup` / `OffsetNumber` / `LogoURL`. Persisted via `PUT /api/channels/{provider}/{id}/emit` as a whole-map `Store.Save` PathOp (normalized ids may contain `.`). Channel detail paints configured `emit` + `emit_defaults` for the Customize checkboxes and never invents `dedupe` (preserves an existing Dedupes marker). Force-include sets `ForceInclude` so `exclude_unhealthy` is skipped; DRM / needs-proxy / missing id|stream / unsupported classification remain hard blocks. `Channel.FilterReasons []FilterReason` accumulates every applicable exclusion; primary `FilterReason` drives badges. `EmittedURL` is minted whenever a playback path exists even if the channel stays excluded. Raw cache and synthetic-number maps are never mutated.
- **Group taxonomy (`internal/groups`, `groups` key):** compiled `Policy` (from `groups.Doc`) resolves each upstream group to an emitted group-title and a disabled flag; `groups.Apply` runs in `refresh.prepare()` after Annotate and before `applyEmissionPolicy`, setting `Channel.EmittedGroup` on survivors and marking disabled-group channels `Excluded` with reason `disabled group "X"` (upstream `Channel.Group` untouched). Emitters use `EmittedGroup` when set, else the legacy `format.FormatGroupTitle`. Per-channel emit `group` wins over taxonomy afterward. `groups` is just another managed config key: `PUT /api/groups` routes through `Store.Save`, whose reload kick has `refresh.Service` recompile the policy and re-parse each provider's cached raw through the pipeline (recomputing exclusions from scratch — not the sticky post-exclusion lineup), then `agg.Notify()`. No restart. `GET /api/groups` returns the saved taxonomy plus a discovered upstream pool (auto-merged when ≥2 providers share an exact string) and a live effective-group preview from last-good `Stats.ByGroup`.
- **Programme category taxonomy (`internal/categories`, `categories` key):** merges-only policy (no disable). `categories.Apply` runs in `refresh.prepare()` and sets `Programme.EmittedCategories` from upstream `Categories` when enabled; XMLTV marshal emits `ExportCategories()` (`EmittedCategories` when set, else `Categories`). Icons stay stripped. `GET/PUT /api/categories` mirrors Groups (discovered pool with `auto_merged` when ≥2 providers share a string, preview of effective buckets / programme counts) via `Store.Save` + Reload deep-equal on `cfg.Categories` → `ReapplyAll`. Guide UI colors blocks from the first exported category (deterministic hash palette).
- **Generated artifacts** live under `{data_dir}/cache/`, owned entirely by `internal/cache` (the only package that touches generation disk). Each provider uses immutable generations selected by an atomic `current` pointer. A generation contains `playlist.m3u`, `guide.xml`, lean `meta.json`, and exact upstream payloads under `raw/` (`schedule.json` for LG; `channels.json.gz` + `guide.xml.gz` for MJH; `playlist.m3u` + `guide.xml[.gz]` for published pairs). `meta.json` retains fetched time and historical synthetic channel-number assignments; health, classification, and presence live in the channel-attr store. Older generations may still carry a `classifications` map — boot seeds missing attr rows from it once, then stops writing the map. `status.json` remains outside the generation. The combined aggregate uses the same generation/`current` model under `aggregate/` (`playlist.m3u` + `epg.xml` as one pair). Legacy root-level aggregate files remain readable until the next rebuild. Emitters are deterministic: channels are globally sorted by positive final number with unnumbered rows last, aggregate ids are provider-namespaced, and XMLTV is re-parsed plus semantically checked before publication. `<lcn>` is an intentional non-DTD compatibility extension; Jellyfin numbering comes from M3U `tvg-chno`. On boot fastgen reparses the selected raw files, restores irreproducible metadata, regenerates outputs under the current emission config, and resumes the refresh interval without a network call. An empty aggregate rebuild (no exportable channels) leaves the prior aggregate generation untouched. Keep the cache on a persistent volume/bind mount. **Cache management:** `GET /api/cache` inventories disk sizes + channelattr row counts; soft purge (`POST …/cache/purge`) never deletes the serving generation; `DELETE /api/logos…` clears logos (next GET refills lazily); orphan sweep removes staging leftovers, gens beyond current+1, stale/out-of-lineup logos, and unconfigured provider dirs. Channelattr is never deleted by these actions.
- **Channel attributes** (`internal/channelattr`): SQLite `{data_dir}/channelattr/attr.db` holds **current + history** labels keyed by `(provider, channel_id, kind)`. Generations are the atomic emit trick for playlist/guide/raw — they are not a ledger of “what changed.” Labels that evolve over time use this one shared store.

  Three kinds answer three questions: **`health`** — does it play right now?; **`classification`** — what dialect / export path?; **`presence`** — is this normalized id still in the provider’s **catalog** (the lineup after `prepare`), regardless of Dedupes / emit-disable / DRM keeping it out of the M3U?

  **Presence recording:** after a successful `prepare` (network refresh or warm restore/reapply), refresh diffs the new catalog ID set against Current presence with `state=present` — not against the in-memory `Feed` (empty or stale across reboot). New IDs append `present` (display name + tvg-id in the value for readable digests); IDs that were present and are gone append `absent` (last known name kept). Unchanged IDs are silent. First run / upgrade with no presence rows bootstraps the whole catalog as `present` once. Writers use the same bus as health/classification (`Emit` → AttrReceiver); boot Restore may `Handle` directly before `Receive`. Source is `refresh` or `restore`. Presence is **not** logo/URL churn, export/dedupe toggles, or multi-replica exactly-once.

  **Reading history:** per-channel `History` stays for health UI; presence history is `GET /api/channels/{provider}/{id}/presence/history`. Cross-channel `EventsSince(since, kinds…)` lists `presence` + `classification` (or caller-specified kinds) since a timestamp, oldest→newest, bounded — the contract for overnight digests (daily email) and `GET /api/presence/summary` (Absent now + Dropped/Added 7d). Classification still appends only when the stored class changes. Ops-report compose issues **separate** `EventsSince` calls per kind (presence / classification / health) so high-volume health probes cannot starve other deltas; health rows in the digest are **status transitions** only.

  **UI ghosts:** channels with Current `presence=absent` are synthesized into `GET /api/channels` (and detail/emit GET) so operators can filter Status → **Absent** and open history after the id left the live feed. Ghosts carry `FilterReason` `absent from provider` and are not exportable. Full Channels Status vocabulary (In lineup, Via proxy, Duplicate, Absent, …) is documented in SPEC → Web UI.

  Producers `Emit` on a Go channel; one AttrReceiver goroutine is the sole writer (boot may `Handle` once to seed legacy meta classifications before Receive starts). Boot `LoadCurrent` is O(attrs), not O(history). Refresh/restore **Annotate** paints current health/classification onto `Channel` before `Feed.Set` (classification only when the in-memory field is empty; presence is not painted onto live channels — only ghosts set `presence=absent`). Event rows older than **90 days** are pruned (throttled on write); **current** rows are never deleted by that prune. Soft cache purge / orphan sweep still never deletes `attr.db`.
- **Ops report (`internal/opsreport`):** daily email scheduler (config Reloader like health). Persists `{data_dir}/ops_reports/state.json` (last official success, next fire, durable refresh tallies since last official) and archives full sends as `report-*.json` (structured payload + rendered subject/text/html; 90-day prune). Official fire resets tallies; preview/test do not. SMTP via stdlib `net/smtp` + STARTTLS; password from YAML or `FASTGEN_SMTP_PASSWORD` (env wins). APIs: `GET /api/ops-report/schedule`, archives list/get/resend, `POST …/test-smtp`, `POST …/send-preview` (same-origin on mutating routes).
- **Client access log (`internal/clientaccess`):** SQLite `{data_dir}/cache/client_access.db` records each successful (200/304) GET of root emit files for Jellyfin/non-UI clients — not `/api/guide/*`. Rows: file, at, ip, status; 30-day prune (throttled). `GET /api/client-access` returns per-file summary + recent events (optional `file`/`ip`/`status`/`limit`); Status shows the summary, Access UI (`/access`) is the sortable/filterable history table. Each hit is also `slog`'d. Client IP prefers `X-Forwarded-For` / `X-Real-IP`.
- **Health UI/API:** Current health is already on channel list/detail JSON (`Channel.Health`). History is `GET /api/channels/{provider}/{normalizedId}/health/history` (`channel_attr_events` where `kind=health`, newest-first; response includes `success_rate_30d` when any checks fall in the window). On-demand: `POST …/health/probe/l1` (Health L1 segment; `/probe/l2` is a compatibility alias) and `POST …/health/probe` (Health L2 ffprobe even when scheduled L2 is off); both patch that channel’s health on the in-memory `Feed`.
- **Channel programmes:** `GET /api/channels/{provider}/{normalizedId}/programmes` returns in-memory `Lineup.Programmes` for that channel (`Programme.ChannelID` = normalized id), filtered by optional RFC3339 `from`/`to` (default now−1h … now+12h). Channel detail Guide strip shows Now/Next and an expandable vertical list; it does not download provider XMLTV.
- **Host rollup:** `GET /api/channels/hosts` recomputes a reverse-DNS tree (TLD → domain → subdomain…) of live lineup `stream_url` hosts on each request (stream provenance; Hosts UI).
- **Refresh logging:** success and failure slog lines include `duration`; each provider logs next upstream refresh ETA every 5 minutes (`next_refresh_at` / `refresh_in`). Publish success also logs `guide_horizon`, `refresh_interval`, and `effective_interval`.
- **Refresh vs guide horizon:** adapters always ingest the full upstream EPG (no client-side time trim). At schedule start and after each successful refresh, `internal/refresh` clamps the configured interval to ≤ half of the empirical (`GuideEnd−FetchedAt`) or declared (`ExpectedGuideHorizon`) ahead-horizon so LKG cannot age past `guide_end` before the next tick. Clamped values are rounded to the nearest minute. Clamps are exposed on feed stats, `/healthz`, Provider Detail, and Prometheus gauges (`gofast_provider_guide_hours_ahead`, `gofast_provider_refresh_interval_seconds{kind=configured|effective}`).
- **Published-pair validation:** Xumo, Tubi, TCL, and LocalNow parse shared EXTINF/XMLTV inputs, sanitize upstream bare ampersands, normalize joins, and log playlist-to-guide ID match rates. DistroTV uses Distro’s jsrdn JSON feed (opaque catalog URLs; FASTProxy `DISTRO_RESOLVE` at tune-in). Numberless channels receive stable first-seen assignments from each provider's configured synthesis base; removed IDs remain reserved and playlist order never determines identity.
- **LG media URLs:** `mediaStaticUrl` junk query is stripped unless `ads.*` SSAI keys are present (Xumo/CloudFront); those keys are kept and `[IFA]`/`[LMT]`-style macros neutralized so classifier can label `XUMO_SSAI` and origin interpolation works.
- **Precedence:** code defaults → YAML (if present) → **env**.
- **Grow config with features:** add proxy / logo TLS / health keys only in the PRs that implement those features; extend `config.example.yaml` there. No standalone ahead-of-time config-layer issues.

Deps target: **stdlib + `gopkg.in/yaml.v3` + `modernc.org/sqlite`** (channel-attr store; pure Go, distroless-friendly) unless an issue justifies more.

## API errors

Every failure fastgen's API answers is one document, RFC 9457 `application/problem+json`:

```json
{
  "type": "https://errors.aurumalpha.com/gofast/stale-revision",
  "title": "Stale revision",
  "status": 409,
  "detail": "the config changed after the revision this request carries was read; read it again and retry",
  "instance": "/api/config",
  "request_id": "01a29444-3f98-7a38-ae00-e5ff0ce7637e"
}
```

- **`type` is the code.** A caller branches on it and on nothing else in the body. A type is the base `https://errors.aurumalpha.com/gofast`, a slash, and a slug; the base is one constant (`server.ProblemTypeBase`), the same in every deployment, and not configuration. Each type has one status and one title. A slug is never renamed and never comes to mean another failure.
- **`title` and `detail` are for a person.** `detail` says what happened to this request in the caller's terms. It is reworded freely, so nothing parses it. It never carries an internal error: `internal-error` logs the cause under the request id and answers a sentence naming that id.
- **`request_id`** is minted by the service for every request (UUIDv7, `internal/requestid`), never taken from the caller. It is echoed in `X-Request-Id` on every response, success included, and is on the access log line.
- **`errors`** is present on `invalid-request`: one `{field, rule, message}` per refused input. `rule` is one of `required`, `format`, `read_only`, `invalid`.

| Type | Status | Answered when |
| --- | --- | --- |
| `malformed-body` | 400 | the request body is not the JSON the route reads |
| `invalid-request` | 422 | the request is well formed and a value in it is refused |
| `internal-error` | 500 | the service failed; the cause is in the log under the request id |
| `resource-not-found` | 404 | a routed path names a provider, channel or report archive that does not exist |
| `config-read-only` | 403 | a save reached a config file the process cannot write |
| `cross-origin-request` | 403 | a state-changing request came from another origin |
| `stale-revision` | 409 | a save carried a revision older than the stored config |
| `channel-absent` | 409 | a channel's emit settings were saved while the provider no longer lists the channel |
| `refresh-in-progress` | 409 | a refresh was asked for while that provider is already refreshing |
| `mail-not-sent` | 502 | the ops report could not be mailed; `detail` is the mail settings' or the mail server's reason |

The first three are the types every Aurum Alpha service shares. The other seven are fastgen's own and are declared, with status and title, in `problem-type-declaration.json` at the repository root. A status that is the whole story answers `type: "about:blank"`, with the status phrase as its title. Those are 404 for a path no route serves, 405 (with `Allow`), 413 and 503. A 503 is a part this process does not run, or a guide not built yet.

**One writer.** `internal/problem` holds the document, the types and the writer; `internal/server/problems.go` holds the base and the helpers handlers call. No API handler calls `http.Error`. The same writer answers a path under `/api/` that no route serves, so the page is never served in place of an API answer. A panic under `/api/` is answered as `internal-error`. `internal/problem/slug_test.go` holds the code's types to the declaration, and `internal/server/problems_test.go` checks every document the handler tests produce.

**Where the format is not ours, a failure is plain text.** A TV client, a guide importer or an image loader reads `/playlist.m3u`, `/epg.xml`, `/{provider}.m3u`, `/{provider}.xml` and `/logos/…`. A media player reads every fastproxy route (`/stream`, `/stable`, `/s`, `/seg`). Each reads the status and never a body. The pages and assets under `/` are the UI's. `/api/guide.xml` and `/api/guide/{provider}.xml` carry XMLTV on success and are read by the UI, so their failures are problem documents.

**The client reads a failure in one place.** `client/src/lib/api.ts` is the only caller of `fetch`. A failed request is thrown as an `ApiFailure`: status, type, code, detail, request id and field errors. Pages branch on `isProblemOf` or `hasStatus`. `failureText` shows the detail, then the code and the request id. `client/src/lib/problemTypes.ts` mirrors the declaration and the base, and its test reads both.

## Milestones

| Milestone | Focus |
|-----------|--------|
| **M0** | Spec, dual cmds, Docker stubs, UI shell, core+provider config |
| **M1** | Model/normalize, providers, classifier, early channel UI |
| **M2** | Refresh/emit, logos (+ TLS config), gen HTTP, export UI, Jellyfin-ready gen image |
| **M3** | Health subsystem (+ health config) + health UI; ffprobe in fastgen image |
| **M4** | Config editor polish + &lt;10s acceptance |
| **M5** | fastproxy binary/image, compose profile, passive telemetry |

Honor milestone order. Critical path to a Jellyfin-usable feed ends at M2 gen HTTP + production compose/README.

**Vertical slice first:** prove one provider end-to-end (LG: registry → fetch → emit → `GET /{id}.m3u|.xml`) before adding more adapters (mjh / published-pair). Do not stack all adapters ahead of a callable playlist.

## Package layout (target)

```
cmd/fastgen/
cmd/fastproxy/
internal/
  config/ model/ httpx/
  provider/   # lg; shared mjh wrappers; shared published-pair wrappers
  m3u/ xmltv/ # external-format parsers and writers
  classifier/
  channelattr/ # current+history channel labels (health, classification, presence)
  health/     # EmitCheck, Health L1 segment / Health L2 ffprobe, scheduler
  opsreport/  # daily email digest (schedule, SMTP, archive)
  logocache/ refresh/
  proxy/         # FASTProxy rewrite, sessions, seg shuttle, reporter
  proxyactivity/ # gen-side SQLite glass for proxy events/snapshots (Proxy UI tab)
  problem/ requestid/ # problem+json writer and types; per-request id
  server/ ui/   # ui embeds Vite dist from client/
client/            # React + Vite source (build → client/dist, copied into the image)
testdata/
config.example.yaml
Dockerfile.prod     # production: package CI-built binaries only (no Node/Go rebuild)
Dockerfile          # optional local multi-stage build from source
docker-compose.yml
docker-compose.prod.yml
stack.env
.github/workflows/  # go-mod → build → gofmt/vet/test-unit/lint → image → ci-ok
```

Homelab pull requires `docker login ghcr.io` while the repo/packages are private.

## Operational notes

- Outbound calls: timeouts (default 60s), retry with backoff; stream probes use GET (prefer Range, never HEAD; plain GET on 416).
- Last-known-good cache under `/data/cache/`; when `cache_logos` is on, durable logos under `/data/cache/{provider}/logos/` (served at `GET /logos/{provider}/{file}`).
- Ops-report state/archives under `/data/ops_reports/` (not under `channelattr/`).
- Artwork-only TLS exceptions (extra CA / insecure skip) must never apply to stream or EPG clients.
- `proxy_all` (default off): all exported URLs go through proxy; NATIVE gets 302 upstream. Makes proxy availability-critical for all channels.
