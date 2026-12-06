# better-ccflare as a Claude quota source

When Claude Code runs behind a better-ccflare proxy (https://github.com/tombii/better-ccflare),
one machine uses several Anthropic subscriptions through one `ANTHROPIC_BASE_URL`. No local
file holds per-account quota, and the env-based billing check classifies every proxied pane as
a gateway (pay-as-you-go). better-ccflare already polls each account's subscription usage and
serves it at `GET <url>/api/accounts`. This change reads that endpoint and shows one Claude row
per proxy account: the 5-hour window where the plan has one, the weekly window, and every
model-scoped weekly limit as a named extra window (contract: `docs/design/named-extra-windows/SPEC.md`).

## Scope

- In: config table `[ccflare]`, fetch + parse + map, a multi-account disk cache with lock and
  failure backoff, wiring the rows into the `claude` family (collection, `[ui] providers`,
  billing/quota filters), docs.
- Out (follow-ups, named in the PR text): credentials for the dashboard API (v1 sends none;
  better-ccflare serves `/api/accounts` without auth on a LAN), letting proxied panes past the
  open-panes pay-as-you-go filter, per-pane mapping of a pane to the proxy account that served it.

## Wire format (observed, better-ccflare 3.6.9)

`GET <url>/api/accounts` returns a JSON array. Per element only these fields are read:

```jsonc
{
  "id": "6f1c…-uuid",            // stable account id (36-char UUID string)
  "name": "account-a",           // display name chosen by the proxy operator
  "provider": "anthropic",       // rows are built only for "anthropic"
  "paused": false,
  "usageData": {                 // may be null (no reading yet)
    "five_hour": null,           // object or null; when present assumed same shape as seven_day
    "seven_day": { "utilization": 26, "utilization_precise": 25.6,
                   "resets_at": "2026-12-09T04:59:59.631162+00:00" },
    "limits": [
      { "kind": "weekly_all", "group": "weekly", "scope": null,
        "percent": 26, "percent_precise": 25.6, "resets_at": "…", "is_active": true },
      { "kind": "weekly_scoped", "group": "weekly",
        "scope": { "model": { "id": null, "display_name": "Fable" }, "surface": null },
        "percent": 0, "percent_precise": 0, "resets_at": "…", "is_active": false }
    ]
  }
}
```

Percentages are 0–100. `resets_at` is RFC 3339 with fractional seconds. Every other field is
ignored; unknown fields and unknown `limits[].kind` values must not fail the parse. The response
carries no credentials (only token *status* fields, which are not read).

## Mapping (one account → one `ProviderLimits`)

| Field | Value |
|---|---|
| `Family` | `"claude"` |
| `ProviderID` | `"claude-ccflare-" + sanitize(id)` — lowercase, every char outside `[a-z0-9-]` dropped |
| `Label` | `"ccflare " + name` (name empty → first 8 chars of id) |
| `GroupLabel` / `AccountLabel` | `"Claude (ccflare)"` / `name` |
| `ProfileID` / `ProfileLabel` | `ProviderID` / `name` |
| `Account` | `id` (opaque join key; never equals a local Claude account key) |
| `Source` | `"ccflare"` |
| `Configured` | `true` (the user configured the proxy explicitly) |
| `FetchedAtMs` | time of the HTTP response |
| `Primary` | `usageData.five_hour` → `{UsedPercentage, ResetsAt, WindowMinutes: 300}`; null → nil |
| `Secondary` | `usageData.seven_day` → `{…, WindowMinutes: 10080}`; null → first `limits[]` with `kind == "weekly_all"` |
| `Extra` | each `limits[]` with `kind == "weekly_scoped"`, in response order (see below) |
| `NoReadingYet` | `true` when `usageData` is null |
| `Note` | `"paused in ccflare"` when `paused` is true, else nil |

- Percent: `utilization_precise` if present, else `utilization` (limits: `percent_precise`, else
  `percent`), clamped to 0–100. A window whose percent is missing is nil, not 0.
- `ResetsAt`: parsed `resets_at` as epoch seconds; unparsable → nil (window still shown).
- Scoped extra: `ID = "weekly-scoped-" + slug(scope.model.display_name ‖ scope.model.id ‖
  scope.surface ‖ "<index>")`, `Label = <same source text> + " 7d"`, `WindowMinutes = 10080`
  when `group == "weekly"`, else nil. Duplicate IDs within one account get `-2`, `-3`, ….
  `is_active` is not a display filter (an inactive scoped limit still has a quota).
- Elements with `provider != "anthropic"` are skipped. An empty array yields no rows.

## Fetch

- `GET strings.TrimRight(url, "/") + "/api/accounts"`, `Accept: application/json`, no credentials.
- `http.Client{Timeout: 15s, CheckRedirect: ErrUseLastResponse}` (same as `devinHTTPClient`);
  body via `io.LimitReader(…, 4 MiB)`; non-2xx → error `"HTTP <code>"`.
- The URL must parse with scheme `http` or `https` and a host; otherwise no request is made and
  the failure row says `"[ccflare] url is invalid"`. Error notes never echo the URL or body.
- Tests inject the fetcher (`Fetch func(baseURL string) ([]byte, error)`); no `httptest`,
  no network.

## Cache, lock, backoff (better-ccflare is load-sensitive — at most one request per TTL per machine)

- One file, `historyBaseDir()/ccflare-accounts.json` (override `USAGEBAR_CCFLARE_CACHE_PATH`),
  written with `fsutil.WritePrivateFile`. Entry: `{fetchedAtMs, urlKey, outcome, rows
  []ProviderLimits (last good), failure string}`; `urlKey` = hex SHA-256 of the normalized URL,
  so a URL change never replays another proxy's accounts.
- Success TTL 90 s (better-ccflare's own poll interval), failure TTL 300 s.
- Fresh success → replay `rows` with `FetchedAtMs` from the entry. Fresh failure → replay the
  failure state (below). Stale → take the lock, re-read the file (another process may have
  fetched meanwhile; if now fresh, replay), else fetch, save, release.
- Lock: `fsutil.OpenPrivateLock(<cache>.lock)` + `fsutil.LockExclusive(f, true)` (blocking; the
  holder's fetch is bounded by the 15 s timeout). Lock errors degrade to fetching unlocked.
- Failure state, following `quotacache.go`'s rule that a failure replays itself, never the old
  snapshot: when the last good `rows` exist, one row per known account with identity fields
  kept, all windows nil, `Note = "ccflare unreachable: <class>"`; when none exist, a single row
  `ProviderID "claude-ccflare"`, `Family "claude"`, `Label "ccflare"`, `Configured true`, same
  note. `<class>` is `timeout`, `HTTP <code>`, `invalid response`, or `connection failed`.
- The last good `rows` are preserved across failures (only to keep identities stable).

## Config (`internal/setup/pluginconfig.go`)

```toml
# [ccflare]
# url = "http://ccflare.example.lan:8080"   # better-ccflare dashboard; one Claude row per account
```

- `pluginConfigWire.Ccflare struct{ URL *string `toml:"url"` }` → `PluginConfig.Ccflare
  CcflareConfig{URL string}`; whitespace trimmed; absent/empty = disabled. Invalid URLs are kept
  as written (the collector reports them), so the config parser stays side-effect free.
- `setup.ResolveCcflareConfig(env map[string]string) CcflareConfig` loads like
  `ResolveClaudeProfiles` (`LoadPluginConfig(ResolvePluginConfigDir(env))`).
- The seed config (`DefaultPluginConfigTOML`) gets the commented block above, matching the style
  of the existing blocks. No secret-bearing key exists.

## Wiring (internal/limits)

Every production options build goes through `defaultCollectOptions` (`internal/limits/collect.go`;
reached from the panel, notify, `collect`, watch and sidebar paths), so all wiring lives there:

1. New `internal/limits/ccflaresource.go`: `newCcflareSource(families, cfg setup.CcflareConfig,
   localClaudeIDs []string)` returning a `ccflareRowSource`.
   Disabled — and no call to `CollectCcflareAccounts` — when `cfg.URL == ""` or when `families`
   is non-nil and lacks `"claude"`. Placed after the existing early return for an empty
   `families` set. The fetch is memoized per options build (`sync.OnceValue`) behind a package
   seam (`var collectCcflareSource = CollectCcflareAccounts`) so tests count calls without network.
   Rows whose `ProviderID` equals a local Claude profile id or an earlier ccflare row are dropped.
   Exposes the row ids and one `ClaudeProfileCollector` per row whose collector returns the
   already-fetched row (`CollectAllProviderLimits` calls `spec.collectors(opts)` more than once
   and may run a collector more than once; it must never fetch).
2. Config source: `reportConfig.Ccflare` when the report path passed a config (the report
   snapshots config at build time, pinned by `TestCollectReportKeepsCodexProfileSnapshot`), else
   `setup.ResolveCcflareConfig(processEnvMap())`.
3. `opts.Claude`: ccflare collectors appended after the local Claude collectors. They do not go
   through `applyProfileGrouping` (local profiles only).
4. `billingDeps` closure in `defaultCollectOptions`: append the ccflare ids to a clone of
   `deps.ClaudeProfileIDs`, so `forEachBillingQuotaProvider` puts them into `quotaProviders`.
   `DefaultBillingDeps()` stays unchanged (its callers only resolve pane billing modes).
5. `activeProviderSet` closure: when the result contains any local Claude profile id (a Claude
   pane is open), add the ccflare ids too. Without this the default `Families == nil` open-panes
   path intersects them away (`activeProviderSetWith` knows local ids only).
6. Billing mode of a ccflare row resolves to `BillingUnknown` (no local profile matches), which
   no filter hides. In `--all` no billing filter runs at all.
7. Not wired, deliberately: toasts (the Claude toast path is bound to local profile state dirs,
   so ccflare rows get none), pane activity, watch dirs, the JS panel (it groups consecutive rows
   by family, so local and ccflare Claude rows share one "Claude" group, titled per account).

Decision (eager vs. lazy): the source is resolved at options build, as above. The per-pane
sidebar path (`internal/update/update.go`) builds options for a single provider and would pay a
cache read per pane event and at most one fetch per TTL machine-wide; it only collects for panes
not billed pay-as-you-go, and proxied panes always are, so only mixed setups pay. A lazy source
(fetch only when a ccflare id can be selected) is the follow-up if a reviewer asks for it.

- No provider-name branches in shared code; ccflare stays a `claude`-family source.

## Tests (minimum)

- Parse/map: full sample above; `five_hour` present vs. null; `seven_day` null with
  `weekly_all` fallback; `usageData` null; unknown kind ignored; scoped ID slug + duplicate
  suffix; `provider != "anthropic"` skipped; malformed JSON → `invalid response`.
- Cache: fresh success replays without fetching (fetch counter 0); stale refetches once; URL
  change ignores the old entry; failure with known accounts → per-account failure rows without
  windows; failure without history → single `claude-ccflare` row; fresh failure does not refetch.
- Lock: two sequential collectors within the TTL fetch once.
- Config: table parsed, trimmed, absent → disabled; seed contains the commented block.
- Wiring: rows appear in `CollectAllProviderLimits` output under family `claude`, after local
  Claude rows; one fetch per options build even after `CollectAllProviderLimits` and repeated
  `billingDeps()` calls; `FilterQuotaProviders` keeps them with a Claude pane open, for both
  `Families == nil` and `Families == {claude}`; `[ui] providers = ["codex"]`, `providers = []`
  and an empty URL perform no fetch; an id colliding with a local profile is dropped.
- End to end (`cmd/usagebar`, pattern of `quota_all_test.go`): `collect --all --quotas-only
  --format v1 --panes '[]'` with a seeded fresh cache file shows `family "claude"`,
  `source "ccflare"` and an `extra` window; with `providers = ["codex"]` it shows none.
- Docs: README (plugin config, a better-ccflare subsection, the network-requests list, state
  files) and `docs/collect-json-v1.md` (`source "ccflare"`, `profileId` not a
  `[[claude.profiles]]` entry for these rows).
- Existing contract tests (`provider_contract_test.go`, `registry_test.go`) stay green unchanged.
