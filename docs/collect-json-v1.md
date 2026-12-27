# `usagebar collect --format v1`

A versioned JSON snapshot of the Agent Usage panel, for hosts that draw the
panel themselves (the herdr-app mod under `app/`). The text pane and the
sidebar do not use it.

```sh
usagebar collect --format v1 [--all] [--quotas-only] [--panes JSON|-]
```

- Without `--all` only providers with an open agent pane are kept (the pane's
  default). `--panes` supplies those panes as a JSON array instead of asking
  herdr: `[{"paneId":"p1","agent":"claude","label":"api","cwd":"/repo"}]`
  (`agent` is the herdr agent id; entries without one are ignored; `-` reads
  the array from stdin). An empty array means no agent panes are open.
- `[ui] providers` limits subscription quotas to the listed families, including
  all configured profiles in each allowed family. It does not filter
  pay-as-you-go usage. Omit the key to allow all quota families; an empty or
  invalid list yields no quota providers. `--all` skips only open-pane
  subscription filtering; it still respects this allowlist and `inUse`.
- `--quotas-only` skips pane shares, pay-as-you-go blocks and cache warnings.
  The quota-family allowlist does not filter pay-as-you-go.
- Without `--format` the command prints the older, unversioned debug shape.
- `--format` and `--panes` require non-empty values. Missing values and
  `--panes null` (including stdin `null`) exit 2 with no JSON output; use `[]`
  for an empty pane list. Pane validation also runs when notifications are off.

Adding fields is compatible and does not bump `version`. Renaming or removing
one does. `displayGroups`, including `[]`, is the authoritative collected
ordered and folded subscription list. It omits raw `inUse: false` rows. Hosts
draw that list in the given order and use each member `index` into `providers`;
they do not regroup or use `providers` as display rows. Raw `providers` stays
in the contract. Older v1 may omit `displayGroups`; Desktop then uses its
legacy grouping. `label` is the family display name even when the group has
one profile. `alsoIn` remains compatibility profile labels and may omit blank
labels. Optional `alsoInIndices` lists ordered zero-based indexes into the
original `providers` for folded aliases, and is omitted when there are no
aliases. With those indexes, resolve the raw rows and use `profileLabel`,
`accountLabel`, or `label` as available. Keep the primary member's pane share
unchanged and show each folded profile's own share separately, with its
original denominator; do not sum or rebase. Reports without the indexes stay
as before. `paneActivity.panes[].shareText` (subscription
and API) is the share as a number string without `%`, for example `33.3`.
`apiUsage[].windows[]` adds `tokensText` (lowercase `k`, for example `332k`)
and `costText` (includes `$`, or `""` when `hasCost` is false).
`apiUsage[].models[]` adds `tokensText`. Raw counts and costs stay. Older v1
binaries omit the new fields.

Each account has one `windows` list in provider order: primary, secondary,
tertiary, then any number of extras. Absent windows are omitted. `slot` is a
compatibility position, not a duration or identifier. Optional `id` identifies
one meter within the account. `scope`, when present, names a resource pool;
its `id` can be empty when the source supplies only a display label.

`tag` is ready to print (for example `Fable 7d`). Compact views and older
clients can keep using it. In a full view, group windows with the same
nonempty `scope.id` **within one account**, in first-seen order. For a group
of two or more, show `scope.label` once and each `durationTag` beneath it in
provider order. A missing duration under a heading is `—`. Otherwise show
`tag` inline, including for older v1 reports without scope data. Do not infer
identity or period from a label. `windowMinutes` can be null; a scoped window
without a known duration uses just its scope name as `tag`.

```jsonc
{
  "version": 1,
  "generatedAtMs": 1793722431615,
  "filter": "open-panes",            // or "all"
  "limitPercent": "remaining",       // [ui] limit_percent: "remaining" | "used"
  "emptyMessage": "(no agent panes open)",
  "providers": [{
    "providerId": "claude-work",
    "family": "claude",              // the provider family, shared by all its accounts
    "label": "work",                 // the text pane's heading for a lone entry
    "groupLabel": "Claude",          // set when 2+ accounts of a family share a heading
    "accountLabel": "me@example.com",
    "profileId": "claude-work",      // the [[claude.profiles]] entry behind it
    "profileLabel": "work",
    "identity": "me@example.com",    // login email, else the account's config/home dir
    "account": "opaque-account-key", // proven account join key, else ""; not display text
    "home": "/home/me/.claude-work", // the account's config/home dir, where its agent writes readings
    "configured": true,              // from an explicit [[<family>.profiles]] entry
    "inUse": true,                   // false: nothing on this machine (no install, no profile,
                                     // no data); hosts hide these. True for explicitly allowed quota families.
    "sameAccountAs": "",             // providerId of an earlier entry with the same account:
                                     // show the account once; its windows are shared (freshest wins)
    "planType": "Max",
    "source": "claude statusLine cache",
    "fetchedAtMs": 1793722431615,
    "note": null,                    // the text pane's note line, unchanged
    "status": "ok",                  // ok | stale | needs-login | no-data | unavailable
                                     // no-data: nothing recorded yet; fills in once the agent runs
    "staleMinutes": null,            // set with status "stale"
    "action": "",                    // e.g. "grok login" with status "needs-login"
    "windows": [{
      "slot": "primary",             // primary | secondary | tertiary | extra
      "id": "pool-a:session",         // optional, stable within the account
      "scope": { "id": "pool-a", "label": "Pool A" }, // optional
      "durationTag": "5h",           // optional, duration alone for grouped rows
      "tag": "Pool A 5h",            // complete display text
      "windowMinutes": 300,
      "usedPercentage": 38,
      "remainingPercent": 62,
      "displayPercent": 62,          // the number to print under limitPercent
      "barFill": 0.62,               // 0-1, moves with displayPercent
      "band": "high",                // high >=50% left, mid >=20%, low; follows remaining
      "resetsAt": 1793730000,        // unix seconds, or null
      "resetIn": "2h 14m",           // "" when unknown
      "runOut": { "minutesToEmpty": 38, "emptyBeforeReset": true, "text": "empty in ~38m" }
    }],
    "paneActivity": {                // null with --quotas-only or no activity
      "windowMinutes": 300, "tag": "5h", "totalTokens": 1234,
      "panes": [{ "paneId": "p1", "label": "api", "tokens": 876, "sharePercent": 71, "shareText": "71" }]
    }
  }],
  "displayGroups": [{            // supplied order; index into providers
    "family": "claude",
    "label": "Claude",           // family display name, including a lone profile
    "members": [{ "index": 0 }]
    // When aliases exist, add "alsoIn" (non-blank labels) and
    // "alsoInIndices" (ordered indexes into this providers array). Omit both otherwise.
  }],
  "apiUsage": [{
    "backendId": "deepseek", "label": "DeepSeek", "hasCost": true,
    "windows": [{
      "windowMinutes": 1440, "tag": "24h", "tokens": 332000, "tokensText": "332k",
      "costUsd": 0.02, "costText": "$0.02"
    }],
    "models": [{ "modelId": "deepseek-chat", "tokens": 332000, "tokensText": "332k", "costUsd": 0.02 }],
    "paneActivity": null
  }],
  "lowCachePanes": [{ "label": "Task A", "hitPercent": 35 }],
  // Exact input files; watch their parent folders and compare file contents.
  "watchFiles": ["/home/me/.claude/herdr-usagebar/claude-limits-latest.json"],
  // Input-only trees; folders may not exist yet.
  "watchDirs": ["/home/me/.codex/sessions"]
}
```

Rows with `source` `"better-ccflare"` describe Claude accounts behind a
configured `[ccflare]` proxy, one row per account. `account` is the proxy's
account id and `label` is `ccflare <name>`. `profileId`, `profileLabel`, `groupLabel` and
`accountLabel` are empty, because no local profile stands behind the row, and
`paneActivity` is null. `configured` is nevertheless true although no profile
entry exists, and `home` is empty. `identity` is set, to the label, only when
the proxy has a single account; otherwise it is empty.

`account` is an opaque, provider-scoped identity, not an email to display.
For Antigravity, `identity` includes the login email from the selected
statusLine snapshot when present. It is included without extra configuration
and is never used as the account join key.

Claude sharing requires email and organization UUID recorded alongside the
statusLine observation and matching the current login. Untagged caches,
native utilization and borrowed readings without organization provenance stay
local; email alone never joins organizations. With an open-pane/profile
filter, collection first reads the selected profiles. It reads their siblings
only when a selected row has a non-empty account key, then shares in
configuration order before filtering the output. Without a proven account,
unselected siblings are not fetched. `sameAccountAs` always refers to a row
retained in the same report.

For Codex, `[codex] show_email = true` adds the optional `currentLoginEmail`
field when the local login has an email. This is the current profile login,
not the owner of its saved quota reading. The `identity` remains the profile's
`CODEX_HOME`, and `account` and `sameAccountAs` are not derived from the email.

`watchFiles` excludes usage-history and notification-state files. A folder event
alone is not evidence that an input file changed: compare that exact file's
contents before collecting. `watchDirs` contains input-only rollout trees, not
the plugin's writable cache folders. Hidden panels defer watch-driven work to
their normal hidden cadence.

## `usagebar notify --json [--panes JSON|-]`

Prints the rate-limit toasts that are due now instead of sending them through
herdr, and records them as shown, so a host can post them itself. It covers
every provider's shortest window and both Claude windows (5h and 7d, per
profile, sharing the statusLine bridge's state, so a crossing fires once):

```json
{ "version": 1, "toasts": [{
  "providerId": "codex", "profileLabel": "personal", "window": "primary",
  "bucket": 20, "resetsAt": 1793730000, "level": "warning",
  "title": "Codex limit · personal",
  "body": "20% remaining · resets in 1h 12m" }] }
```

`level` is `warning` above the 10% bucket and `error` at 10% and below (with
the default thresholds: 50/20 warn, 10/5 error). It honours `[notify] enabled`
and `remaining_thresholds`. To keep herdr from also sending them, set:

```toml
[notify]
delivery = "external"   # default "herdr"
```

With `external`, `usagebar notify` (the herdr hook) and the statusLine bridge
send nothing and leave the crossing for `notify --json`.

## `usagebar pane-context --panes JSON|-`

Reads local context usage for the Desktop Agents list without fetching quotas
or updating sidebar metadata. The request is an array of local panes:

```json
[{ "paneId": "t1", "agent": "omp", "pid": 12345 }]
```

`pid` is the foreground program's process ID, not the shell that owns the
terminal. Pass `-` to read the array from stdin. The reply includes only
panes whose current session could be attributed to that process:

```json
{ "version": 1, "panes": [{ "paneId": "t1", "context": "⛁ 42% (84k)" }] }
```

`panes` is empty when no session can be matched. `context` shows the token
count alone if the window size is unknown. A pane's working directory is
not a session identifier.
