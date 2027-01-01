# Agent Usage

[![CI](https://github.com/senna-lang/herdr-agent-usage/actions/workflows/ci.yml/badge.svg)](https://github.com/senna-lang/herdr-agent-usage/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
![Go 1.26+](https://img.shields.io/badge/Go-1.26%2B-00ADD8?logo=go&logoColor=white)
![herdr 0.9.0+](https://img.shields.io/badge/herdr-0.9.0%2B-6E56CF)
![platforms: linux | macOS | windows](https://img.shields.io/badge/platforms-linux%20%7C%20macOS%20%7C%20windows-lightgrey)

Monitor context usage and provider rate limits for agents running in [Herdr](https://herdr.dev): a usage panel for the native Herdr app ([herdr-app](#herdr-app)) and a plugin for [Herdr TUI](https://herdr.dev/tui/). Both support macOS, Linux and Windows.

![Herdr app with the Agent Usage panel showing Claude, Codex, and OpenCode quota windows](app/preview.png)

*Herdr app with the Agent Usage panel. Design example with synthetic account data.*

- **Per-pane context meters** — every agent pane's sidebar label shows how much of its context window the session is using (`⛁ 13% (130k)` = 130k tokens, 13% of the window), updated after each completed turn.
- **Prompt-cache row** — session-cumulative hit rate (`cache hit 93.3%`) with remaining TTL only from a recorded expiry. ⚠️ when that TTL has already elapsed. ≥80% uses the default sidebar color; `$cache_mid` yellow ≥50%; `$cache_low` red otherwise.
- **Provider limit row** — a separate sidebar row shows the shortest account-limit window (`5h 72%`) without crowding the context meter.
- **Account rate-limit windows at a glance** — one live pane shows how much 5h / 7d / 30d allowance is left for Claude, Codex, OpenCode Go, and Grok, with reset countdowns and which open pane is burning it.
- **Low-allowance warnings** — optional toasts fire when a window drops below your thresholds (default 50 / 20 / 10 / 5 % left), before you hit the wall mid-task.
- **Pay-as-you-go API backends** — when a pane runs a direct API key instead of a subscription, there's no plan quota to show. Works with **any** provider a harness can reach (DeepSeek, OpenAI, Together, OpenRouter, Ollama, Bedrock, Vertex, a custom gateway, …), not just the one the screenshot happens to show. Detected across supported harnesses from what each records locally: OpenCode's per-message `providerID`, Codex's `model_provider`, Claude's deployment env (Bedrock / Vertex / Foundry / gateway), Grok custom models (`~/.grok/config.toml` `[model.*]` `base_url`), and OMP / Pi assistant `message.provider`. The sidebar shows the pane's current backend and what that backend spent in the session (e.g. `deepseek · Σ 425k $0.04`); the Agent Usage pane adds a per-backend block with rolling 24h / 7d / 30d totals for that provider, a per-model breakdown, and which open pane is spending it. Dollar cost is shown when the harness records it (OpenCode, OMP, and Pi today); otherwise the block is token-only.

## Agent Usage pane

![Agent Usage pane showing Claude, Codex, OpenCode Go, and Grok subscription limits alongside a DeepSeek pay-as-you-go API spend block, with sidebar cache-hit bands and a low-cache warning](docs/assets/agent-usage-pane.png?v=d9937a2)

- Auto-refreshes every **15s**. The pane tick updates sidebar `$limit` on open subscription panes and `$cache_*` on every open agent pane. Press **`r`** to refresh, **`q`** to quit. With the pane closed, `$limit` and `$cache_*` still refresh every **60s**. `$context` stays event-driven after the initial restore. After a Herdr restart or live handoff, a `[[startup]]` hook republishes `$title` / `$provider` / `$limit` / `$cache_*` / `$context` for every open agent pane so the sidebar is not blank until the next focus or turn.
- OpenCode Go may show three windows (**5h / 7d / 30d**). Other providers show whichever usage windows their data sources make available.
- Open pane **token share** is local activity share within the shortest window (including a **closed / other** bucket for usage outside open panes). It is not account quota attribution.
- Sidebar values ordinarily update after the agent has **settled** (not while `working`), so they match the last completed turn. `$cache_*` also refreshes on the periodic path to keep an evidence-backed TTL current. If the session cannot be resolved, the `$context` and `$cache_*` tokens are cleared rather than showing another session’s numbers.
- After a Claude Code **compaction**, the meter shows `⛁ compacted (14k)` — the boundary’s own post-compaction estimate — instead of the stale pre-compact size, until the next completed turn reports real usage again. Its cache row clears until post-compaction cache counters exist.

```bash
herdr plugin action invoke usagebar.open-limits
```

## Requirements

These are for the Herdr TUI plugin. The herdr-app panel has its own
requirements in [herdr-app](#herdr-app).

| | Herdr TUI plugin | herdr-app panel |
| --- | --- | --- |
| macOS | Yes | Yes |
| Linux | Yes | Yes |
| Windows | Yes: Windows PowerShell 5.1 runs the build hook. A source install needs Go ≥ 1.26 until the installed ref publishes Windows `.exe` files and `SHA256SUMS` | Yes: install from Git Bash with Go ([details](#herdr-app)) |

- **Herdr ≥ 0.9.0.** This minimum is global: Herdr has no per-platform gate, so macOS and Linux rise with Windows. 0.9.0 is the first tagged Herdr release with the Windows pane resolver ([herdr#3666](https://github.com/herdrdev/herdr/pull/3666)). Windows runtime was manually tested on Herdr 0.9.5. Sidebar tokens still require 0.7.4+. `herdr plugin update` still requires 0.9.4+.
- **Go ≥ 1.26** to build from source.
- Agent integrations for reliable session matching (recommended):

```bash
herdr integration install codex
herdr integration install opencode
herdr integration install omp
herdr integration install pi
# Claude Code integration recommended when you use Claude panes
```

## Install

```bash
herdr plugin install senna-lang/herdr-agent-usage
# non-interactive shells (CI, coding agents) need --yes
```

Plugin install does **not** rewrite `~/.config/herdr/config.toml` (sidebar rows, toast delivery, keybindings). Run setup after install:

```bash
herdr plugin action invoke usagebar.setup
# optional: append toast delivery if missing
herdr plugin action invoke usagebar.enable-toast
herdr server reload-config
```

`herdr plugin install` provisions the `usagebar` binary via the manifest's `[[build]]` hook. It builds with the local Go toolchain (≥ 1.26) when that toolchain is available, and otherwise downloads the prebuilt binary of the exact `v<version>` in `herdr-plugin.toml` from [GitHub Releases](https://github.com/senna-lang/herdr-agent-usage/releases). macOS and Linux assets are `usagebar-<os>-<arch>`. The release workflow builds `usagebar-windows-amd64.exe` and `usagebar-windows-arm64.exe` when a tag is published. Published tags v0.5.28 and v0.5.29 do not include them, so a Windows install of this checkout requires Go ≥ 1.26. To build manually, run `make build` in the plugin root. On Windows, from the plugin root:

```powershell
powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File bin\ensure-binary.ps1 --build
```

Those are the flags the Windows `[[build]]` hook uses, with `--build` so a failed compile is reported instead of downloading a release. `go build` renames a running `bin\usagebar.exe`, so this works while the limits pane still holds the old binary.

Actions and the limits pane run `bin/usagebar` directly on every platform. Herdr rejects two actions with the same id even when their `platforms` differ, so they cannot have per-platform wrappers; on Windows Herdr resolves `bin/usagebar` to `bin\usagebar.exe`. On Windows the event and startup hooks run the binary directly as well, and `bin\ensure-binary.ps1` is the build hook.

Release downloads are pinned to the version in `herdr-plugin.toml`: the binary and `SHA256SUMS` must come from that exact `v<version>` release. There is no automatic fallback to `latest`. The macOS and Linux installer requires `shasum` or `sha256sum` and verifies the selected file before making it executable or running it. The Windows installer hashes with .NET SHA-256 and does not need those tools. It stages under `bin\.usagebar-download.<random>` and does not remove a killed install's directory automatically; delete that directory by hand when no install is running. Missing or invalid checksums, unavailable release assets, or verification failures abort installation without replacing the existing binary; a failed install hook lets Herdr retain the previous working installation.

A release download that is SIGKILLed can leave a staging directory behind in `bin/`, because SIGKILL skips the installer's cleanup trap. Staging directories are named `bin/.usagebar-download.<scope>.<pid>.<random>`. The `<pid>` is the staging subshell that created the directory, not the installer shell that spawned it. The `<scope>` names the boot and, on Linux, the PID namespace that issued that PID: `linux-<boot_id>-pidns<namespace>` on Linux and `darwin-<kern.bootsessionuuid>` on macOS. `bin/` can be shared by installers in several containers or boots, so a bare PID means nothing outside its scope. On the next release download, the installer removes a staging directory only when its scope equals the current installer's scope and the process listing of that PID namespace confirms the PID is no longer running. Directories from another boot or PID namespace, names it cannot parse, and every directory when the current scope is unavailable are left in place; a reused PID or unavailable process listing also leaves a directory in place. An installer that cannot identify its scope stages under `bin/.usagebar-download.unscoped.<random>`, which is never removed automatically. Legacy `bin/.usagebar-download.<random>` directories and owner-only `bin/.usagebar-download.<pid>.<random>` directories from earlier development builds that were never released are never removed automatically either; delete them by hand only when no install is running in any container that shares `bin/`. If temporary directories are unavailable outside `bin/`, an interrupted PID probe can also leave a `bin/usagebar-owner.<random>` directory that requires manual removal.

On Linux the installer also leaves every staging directory in place unless `/proc` shows its own PID namespace: `/proc/self/ns/pid` and `/proc/$$/ns/pid` must name the same namespace, and the innermost `NSpid` value in `/proc/$$/status` must be the installer's own PID. Any unreadable or malformed value skips cleanup only; the install itself still proceeds.

Installing on Windows requires a Windows-capable source ref. The released v0.5.28 and v0.5.29 refs themselves do not support Windows, because neither tagged manifest declares it, regardless of whether Go is installed. A Windows-capable source checkout can build on Windows using Go ≥ 1.26 when its manifest pins a release tag without Windows assets (`make build`, or the Windows command above); for an unreleased checkout, that source build is the only path. The version in that selected source ref's manifest, not the CLI `--ref` itself, determines the exact prebuilt release tag. `herdr plugin install senna-lang/herdr-agent-usage --ref v<version>` avoids Go only when that manifest release publishes the matching asset and `SHA256SUMS` and they verify. It never selects `latest`. If verification fails, do not bypass it: check the release assets and retry, or build from source. These checksums detect corruption and artifact mix-ups relative to the release metadata; they do not independently authenticate a compromised publisher.

## Update

On Herdr 0.9.4+:

```bash
herdr plugin update usagebar --yes
```

That refetches the GitHub-managed checkout and runs `[[build]]` again. Running plugin panes keep their original files; new invocations pick up the update without a config reload. Startup hooks run at the next server start. Locally linked plugins are left alone — rebuild those with `make build` (Windows: `powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File bin\ensure-binary.ps1 --build`, which works while the limits pane still runs the old binary).

On Herdr older than 0.9.4 there is no separate update command:

```bash
herdr plugin install senna-lang/herdr-agent-usage --yes
```

## Let an LLM set it up

Copy the prompt in [docs/LLM-SETUP.md](docs/LLM-SETUP.md) into an LLM coding agent.
The agent can install the plugin and guide you through the remaining setup.

- **Toasts:** The agent must ask for your approval before enabling toast notifications.
- **Keybindings:** The recommended shortcuts are `ctrl+shift+u` to open the limits pane and `ctrl+shift+m` to refresh meters (single chords; no Herdr prefix). If either shortcut is already in use, the agent must ask which shortcut to use instead.

## Quick start

1. Install the plugin and run **setup** (above).
2. Open a workspace with at least one agent pane.
3. Add the sidebar rows printed by `usagebar.setup` to your Herdr config, then run `herdr server reload-config`.
4. After an agent turn completes (or you focus the pane), the sidebar shows provider limit remaining above context usage. `$limit` also refreshes on its own while the pane sits idle. A Herdr restart restores the same tokens via the plugin startup hook.
5. Open the limits pane:

```bash
herdr plugin action invoke usagebar.open-limits
```

6. Optional keybindings in **your** `~/.config/herdr/config.toml`:

```toml
[[keys.command]]
key = "ctrl+shift+u"
type = "plugin_action"
command = "usagebar.open-limits"
description = "Agent Usage: open limits pane"

[[keys.command]]
key = "ctrl+shift+m"
type = "plugin_action"
command = "usagebar.refresh"
description = "Agent Usage: refresh sidebar meters"
```

On Mac that is **Control+Shift+U** / **Control+Shift+M** (not Command). Then `herdr server reload-config`.

## Actions

| Action | Command | What it does |
| --- | --- | --- |
| Open limits pane | `usagebar.open-limits` | Split pane with provider windows |
| Refresh meters | `usagebar.refresh` | Recompute sidebar `$limit`, `$cache`, and `$context` tokens for the target pane |
| Setup | `usagebar.setup` | Seed plugin config, show sidebar/toast/key snippets, report Herdr toast status |
| Enable toast | `usagebar.enable-toast` | Append `[ui.toast]` only if missing (never overwrites) |
| Check for updates | `usagebar.check-updates` | Check GitHub Releases now and show the release/update instructions |

```bash
herdr plugin action list --plugin usagebar
herdr plugin action invoke usagebar.setup
```

## What you get

| Surface | What it shows |
| --- | --- |
| **Sidebar `$context` row** | Per-pane context usage: `⛁ 13% (130k)` when the window size is known, or the token count alone |
| **Sidebar `$cache_*` row** | Session-cumulative prompt-cache hit rate (`cache hit 93.3%`), plus remaining TTL only from a recorded expiry. ⚠️ when that TTL has already elapsed. Exactly one of `$cache_high` / `$cache_mid` / `$cache_low` is set. High uses the default sidebar color; mid/low are yellow/red in `config.toml` |
| **Sidebar `$limit` row** | Provider limit window, refreshed with the Agent Usage pane (15s) or every 60s while that pane is closed. `[ui] sidebar_windows` picks the shape: `shortest` (default, `5h 72%`), `all` (`5h 72% · 7d 90% · 30d 41%`), or `compact` (`72% 3h · 90% 3d · 41% 12d`). Pay-as-you-go panes show what that pane spent on its backend (`Σ 425k $0.04`, scoped to the pane's session and backend) instead |
| **Sidebar limit colour bands** | Exactly one of `$limit_high` / `$limit_mid` / `$limit_low` is set, chosen by the tightest window: ≥50% left uses the default colour, 50%→25% yellow, <25% red. For per-number colours, `$limit_5h_*`, `$limit_7d_*`, and `$limit_30d_*` carry one window each |
| **Sidebar `$provider` row** | Subscription provider (`opencode-go`, `grok`, `claude`, …) on a subscription pane, or the backend actually billed on a pay-as-you-go pane (`deepseek`). The adjacent burn total is scoped to that same backend in the pane's session |
| **Agent Usage pane** | One block per billing provider, independent of harness. Subscription providers show plan windows and cross-harness pane activity. Pay-as-you-go backends show one merged 24h / 7d / 30d block, model breakdown, and pane share even when multiple harnesses use the same backend. Prompt-cache data stays sidebar-only, except red-band panes (<50% session hit rate), which produce a `⚠ low cache performance` warning |
| **Toasts** (optional) | Remaining-limit warnings at configured thresholds (default 50 / 20 / 10 / 5 % left) |

For Claude Code, the context meter uses the window size reported by the
session's statusLine when available. Token counts still come from the transcript.
The observed size is scoped to the Claude profile and expires after 24 hours;
without a recent observation the meter falls back to the model's default.
When a pane refresh or periodic sidebar update finds the same session in
multiple profiles, it clears the previous account, context and cache values.
Once the session matches just one profile again, the periodic update restores
its readings, even with quota collection turned off. A pane event with quotas
disabled keeps the last account and context readings if the transcript is only
temporarily missing.

### Supported agents

| Agent | Sidebar context + limit | Limits pane | Notes |
| --- | --- | --- | --- |
| Antigravity CLI | Yes | Yes | Context + weekly quota from the CLI statusLine (opt-in, no config file — run `/statusline` inside `agy`; see `usagebar setup`). Two separate weekly allotments: native Gemini models and third-party models (Claude, GPT, …) routed through it |
| Claude Code | Yes | Yes | Subscription windows from `~/.claude.json` / statusLine cache. Pay-as-you-go (API key, Bedrock, Vertex, Foundry, gateway) hides those windows and labels the backend from deployment env / settings. The accounts behind a better-ccflare proxy can be shown as extra rows, see [better-ccflare](#better-ccflare) |
| Codex | Yes | Yes | Context + rate windows from local rollouts; custom `model_provider` panes are pay-as-you-go |
| OpenCode | Yes | Yes | The `opencode-go` subscription keeps no usage numbers on disk, so its windows come from opencode.ai, authenticated by `OPENCODE_GO_COOKIE` or a browser session imported via the Keychain ([details](#opencode-go-official-usage)); without either it degrades to a local SQLite estimate. Other backends (e.g. DeepSeek) show token/cost spend instead of plan windows |
| Cursor | Context only | No | Context occupancy from the CLI statusLine (`cli-config.json`), which is the only local surface reporting it. No plan windows exist locally, so `$limit` stays empty and Cursor contributes no limits-pane block. See [docs/cursor-contract.md](docs/cursor-contract.md) |
| Hermes Agent | Yes | No | Exact session lookup in the active profile's read-only `state.db`; reports anchored context, cumulative prompt-cache rate, backend identity, and session token/cost burn. No rolling quota is inferred. See [docs/hermes-contract.md](docs/hermes-contract.md) |
| Grok | Yes | Yes | Context from `signals.json`; SuperGrok credits when auth is present. Custom models (`~/.grok/config.toml` `[model.*]` with `base_url`) are pay-as-you-go and labelled from the endpoint host (openai, ollama, …) |
| OMP (Oh My Pi) | Yes | Yes | Session jsonl plus its credential metadata. Subscription routes: OpenCode Go, Grok OAuth, Anthropic OAuth → Claude, and OpenAI Codex OAuth → Codex. API-key backends show backend-scoped session burn |
| Kilo Code | Yes | Yes | Context from the session store's `step-finish` parts; Kilo Pass monthly credit window from the account's own allowance, authenticated with the gateway login in `auth.json`. Kilo publishes no 5h/7d bucket, so those stay empty. Without a Kilo Pass the account pays from a shared credit balance, which Kilo reports without a limit — that shows as a balance note, never a fabricated percentage. A Kilo pane running on OpenCode Go routes to that account's windows. See [docs/kilo-contract.md](docs/kilo-contract.md) |
| Kimi Code CLI | Yes | Yes | Exact session lookup through `$KIMI_CODE_HOME/session_index.jsonl` (default `~/.kimi-code`); the latest main-agent turn's recorded input tokens give the last measured prompt size. No context-window denominator is inferred. Managed subscription quota is read from the official `/coding/v1/usages` endpoint using the CLI’s unexpired OAuth access token, without token refresh. Zero ratios require matching independent absolute counters; inconsistent windows are hidden. Users must run `herdr integration install kimi` to provide the exact session ID; without it, the context row stays empty. This targets the current TypeScript Kimi Code CLI, not the retired Python `kimi-cli`. |
| Pi coding agent | Yes | Yes | Session jsonl plus `~/.pi/agent/auth.json`; context windows come from Pi's `models-store.json` / `models.json`, and session trees plus compaction boundaries are respected. Uses the same recognized OAuth/subscription routes and pay-as-you-go rules as OMP |
| Devin | Yes | Yes | Context occupancy from the newest request's `context_input_tokens` in `cli/sessions.db` (no local context-limit catalog, so the count has no denominator); daily and weekly plan-quota windows from the seat-status call Devin's own tooling makes, authenticated with the CLI login in `credentials.toml`. A non-zero extra-usage balance shows as a note, never a bar. Session-wide token aggregates are deliberately not read — the store grows to tens of GB and per-request dedup would parse every node — so `$cache_*` shows the newest request's rate and the limits pane shows no token-share row. See [docs/devin-contract.md](docs/devin-contract.md) |

Percentages in the limits pane default to **remaining** (`% left`). Higher is safer.

Kimi Code CLI's [session layout](https://github.com/MoonshotAI/kimi-code/blob/main/docs/en/configuration/data-locations.md) and [durable usage records](https://github.com/MoonshotAI/kimi-code/blob/main/packages/agent-core-v2/src/features/usage/agent/usageOps.ts) support the context reading above. The CLI obtains plan quota through an authenticated [managed usage request](https://github.com/MoonshotAI/kimi-code/blob/main/packages/oauth/src/managed-usage.ts), not a local session record. Because of reported [zero-ratio inconsistencies](https://github.com/MoonshotAI/kimi-code/issues/3908), this collector joins `usages` ratios to the separate `usage` and `limits` counters by window and reset time, hides uncorroborated zero windows, and rejects conflicting values. The endpoint is restricted to `https://api.kimi.com/coding/v1/usages` or `https://api.kimi.ai/coding/v1/usages`; redirects and custom hosts are rejected. It selects the managed base URL from Kimi’s `config.toml` when no environment override is set.

Quota is temporarily unavailable when the access token is about to expire, has an unknown expiry, or has expired but has a refresh token. Run `/login` in Kimi Code if the managed login is missing, has no access token, or has an expired access token without a refresh token. If the credential file cannot be decoded and the error persists, try signing in again.

Set `[ui] limit_percent = "used"` to show consumption instead; the bar fills as
the window burns, but colour still tracks remaining headroom. Set `[ui] cache_display = false`
to hide cache data from both the sidebar and Agent Usage pane.

`[ui] sidebar_windows` controls how much the `$limit` row shows:

| Value | Row |
| --- | --- |
| `shortest` (default) | `5h 72%` — the numerically tightest window |
| `all` | `5h 72% · 7d 90% · 30d 41%` — every window, tagged |
| `compact` | `72% 3h · 90% 3d · 41% 12d` — every window with its reset countdown |

Countdowns use days once the reset is a day or more, else hours, else minutes,
and are omitted when the provider reports no reset time.

Colour is per token, from Herdr config. For a single colour driven by the
tightest window:

```toml
["$limit_high", { token = "$limit_mid", fg = "#e0af68" }, { token = "$limit_low", fg = "#f7768e" }],
```

For one colour per number, use the per-window tokens (`$limit_5h_*`,
`$limit_7d_*`, `$limit_30d_*`) in the same exclusive shape:

```toml
["$limit_5h_high", { token = "$limit_5h_mid", fg = "#e0af68" }, { token = "$limit_5h_low", fg = "#f7768e" },
 "$limit_7d_high", { token = "$limit_7d_mid", fg = "#e0af68" }, { token = "$limit_7d_low", fg = "#f7768e" },
 "$limit_30d_high", { token = "$limit_30d_mid", fg = "#e0af68" }, { token = "$limit_30d_low", fg = "#f7768e" }],
```

Herdr joins the tokens of one row with `·`, so the token text carries no
separator of its own.


## Configuration

### Sidebar rows (Herdr 0.7.4+)

Add `$title`, `$provider`, `$limit`, and one `$cache_*` row so the existing
context text remains unchanged:

```toml
[ui.sidebar.agents]
row_gap = 0
rows = [
  ["state_icon", "$title"],
  ["$provider", "$limit_5h_high", { token = "$limit_5h_mid", fg = "#e0af68" }, { token = "$limit_5h_low", fg = "#f7768e" },
                 "$limit_7d_high", { token = "$limit_7d_mid", fg = "#e0af68" }, { token = "$limit_7d_low", fg = "#f7768e" },
                 "$limit_30d_high", { token = "$limit_30d_mid", fg = "#e0af68" }, { token = "$limit_30d_low", fg = "#f7768e" }],
  ["$cache_high", { token = "$cache_mid", fg = "#e0af68" }, { token = "$cache_low", fg = "#f7768e" }],
  ["$context"],
]
```

`$title` replaces Herdr's built-in `tab`/`pane` tokens, which render blank
whenever a tab still carries its auto-assigned numeric label (e.g. a
never-renamed tab 1 reports `"1"`) and the pane itself was never renamed.
`$title` falls back to the workspace ("space") name in that case, then
appends a pane rename when present: `tab` → `space` → `space・pane`.

`$provider` replaces Herdr's built-in `agent` token: it renders the quota
provider (`opencode-go`, `grok`, `claude`, …) on a subscription pane, and the
backend (`deepseek`) on a pay-as-you-go pane. Herdr joins row tokens with `·`
and has no separator setting, so the harness and billing identity are not
shown side by side. This makes the standard display `title`,
`provider · limit`, then context. Run `herdr server reload-config` after
editing. The limit disappears automatically when the matching provider has no
limit data. `$context` is shortened to fit the sidebar. Where Herdr reports the
live sidebar width (0.8.x) that width is used, so a drag-resized sidebar is
followed; on Herdr 0.9+ it is not reported, so `[ui] sidebar_width` from your
Herdr config (default 26 columns) is used instead.

On multi-account panes, the account label occupies the limit row and the
current limits appear before the context meter. Until a context meter is
available, the context row shows only the current limits; periodic refreshes
never recover a meter from an older combined row.

### Sidebar progress bars

Set `[ui] sidebar_bars = true` in the plugin config to add eight-column progress
bars to the per-window `$limit_5h_*`, `$limit_7d_*`, and `$limit_30d_*` tokens.
Bars default off, preserving existing layouts. Use a separate sidebar row per
window; the combined `$limit` token is unchanged. `limit_percent = "used"` makes
bars fill with consumption; `"remaining"` fills with remaining allowance. Warning
colours always follow remaining headroom. Missing windows stay blank. Reset
countdowns are retained, so allow enough sidebar width for them.

```toml
# Plugin config: merge into the existing [ui] section.
[ui]
limit_percent = "used"
sidebar_bars = true
```

Example sidebar rows (used mode):

```text
5h ██░░░░░░ 25%
7d ██████░░ 75%
```

These are account-wide rolling quotas, not conversation-specific token budgets.
Bar mode uses the same rounded and clamped remaining percentage as the Agent
Usage pane for colour: green at ≥50%, yellow at ≥20%, red below 20%. Legacy
non-bar sidebar thresholds remain unchanged. Herdr colours each token as a whole; the sidebar cannot
reproduce the pane's independently coloured bar, percentage and dim countdown.

Example Herdr layout (merge into the existing sidebar configuration):

```toml
[ui.sidebar.agents]
rows = [
  ["state_icon", { token = "$title", bold = true }],
  ["$provider", "state_text"],
  [{ token = "$limit_5h_high", fg = "#1bd96a" }, { token = "$limit_5h_mid", fg = "#e0af68" }, { token = "$limit_5h_low", fg = "#ff5555" }],
  [{ token = "$limit_7d_high", fg = "#1bd96a" }, { token = "$limit_7d_mid", fg = "#e0af68" }, { token = "$limit_7d_low", fg = "#ff5555" }],
  [{ token = "$limit_5h_warning", fg = "#ff5555" }],
  [{ token = "$limit_7d_warning", fg = "#ff5555" }],
  ["$context"],
  [{ token = "$cache_high", dim = true }, { token = "$cache_mid", fg = "#e0af68" }, { token = "$cache_low", fg = "#ff5555" }],
]
```

Optional `$limit_<window>_warning` rows (5h, 7d, 30d) show `quota nearly used`
below 20% remaining or `quota exhausted` at zero. When the collected snapshot
includes the pane's run-out estimate, `empty in ~...` takes precedence over the
near-limit warning. The separate pane enriches snapshots with usage history;
the idle watcher and agent-event collectors currently do not, so those paths
only show threshold warnings. No estimate is inferred from a missing history.
Warnings clear on recovery or absent windows, following the existing retention
policy for wholly empty working updates. Warnings are off when sidebar bars are off.


### Plugin config

```bash
herdr plugin config-dir usagebar
# → ~/.config/herdr/plugins/config/usagebar/config.toml
```

Created on first `usagebar.setup` (or when missing):

```toml
[notify]
enabled = true
remaining_thresholds = [50, 20, 10, 5]

[ui]
limit_percent = "remaining"  # or "used"
cache_display = true         # false hides sidebar and pane cache displays
# providers = ["claude", "codex"]  # optional subscription quota allowlist
```

`enabled = false` suppresses all Agent Usage toasts, including remaining-limit
warnings and update-available notices; statusLine summaries and cached limits
continue to refresh. `remaining_thresholds` accepts remaining percentages from
1 through 100 (for example `[30, 10]`); each threshold can notify once per
window, from least to most severe. `limit_percent = "used"` inverts the displayed
number (and bar fill) on the pane, sidebar `$limit`, statusLine, and toast body;
notify firing stays on remaining thresholds. `cache_display = false` clears cache
metadata from every sidebar pane and suppresses the Agent Usage low-cache warning.
`providers = ["claude", "codex"]` (optional, under `[ui]`) limits subscription quota
collection to those families. Use family IDs (`claude`, `codex`, `opencode`,
`grok`, `agy`, `kilo`, `devin`), not profile IDs: all configured profiles in an
allowed family are eligible. Omit `providers` to allow all quota families, or
set `providers = []` to disable quota collection. A blank, unknown, or otherwise
invalid entry disables all quota collection; `usagebar setup` explains the
error. This does not filter pay-as-you-go usage or context. `--all` only skips
open-pane subscription filtering; it still respects the allowlist and `inUse`.
`delivery = "external"` (optional, under `[notify]`; the default is `"herdr"`) is
for a host that posts toasts itself: the herdr hooks and the Claude statusLine
bridge stay silent, and `usagebar notify --json` returns the toasts due now.

For the direct statusLine path, see the [executable toast specification and verification guide](quint-specs/README.md).


### Multiple Claude accounts

Add one `[[claude.profiles]]` block per account to the plugin config. Each
profile owns its own limits cache, notify state, and transcript root under its
`config_dir`, so accounts never share readings. With no profile configured the
plugin tracks a single account at `~/.claude` (unchanged behavior).

```toml
[[claude.profiles]]
id = "base"                    # provider id; must be unique
label = "personal"             # optional, shown in the pane and toasts
config_dir = "~/.claude"       # the default account

[[claude.profiles]]
id = "work"
config_dir = "~/.claude-work"  # started via CLAUDE_CONFIG_DIR=~/.claude-work claude
```

- **Declare the default account too.** Bare `claude` sets no
  `CLAUDE_CONFIG_DIR` — the convention is to set it only for *additional*
  accounts — so once any profile exists, the account at `~/.claude` needs an
  entry of its own to be recorded.
- `config_dir` may use `~`; it is expanded and each account is matched to its
  profile by the resolved path. `claude_json_path` is optional and only needed
  for a non-default `.claude.json` location.
- A statusLine invocation whose config dir matches no profile writes nothing
  and names the mismatch on stderr rather than attributing usage to the wrong
  account. `usagebar setup` lists the resolved profiles and warns when an entry
  was ignored or the default account is uncovered.

### better-ccflare

A [better-ccflare](https://github.com/tombii/better-ccflare) proxy spreads the
Claude traffic of one machine over several Anthropic accounts, and no local
file records their quotas. Set the proxy's address in the plugin config to show
them:

```toml
[ccflare]
url = "http://ccflare.example.lan:8080"
```

- **One Claude row per Anthropic account**, labeled `ccflare <name>` and listed
  after the local Claude rows, with the 5h, weekly and model-scoped weekly
  windows the proxy reports. These rows say nothing about which account served
  a pane, so they carry no token share or spend.
- **All** always shows the rows. **Open panes** shows them once when at least
  one open Claude pane uses the proxy: its `ANTHROPIC_BASE_URL` must have the
  same scheme, host, port and base path as `url`. It is resolved from
  `usagebar`'s own environment plus the user and project Claude settings. A
  base URL set only in the shell that started Claude is not visible; use
  **All** then. The same applies if your dashboard has a different address than
  the proxy endpoint (`usagebar collect --all` on the command line). A pane
  without a known working directory does not count as using the proxy.
- `[ui] providers` without `"claude"` hides the rows and stops the requests.
- Only the limits pane, `usagebar collect` and the Desktop panel read this
  source. The pane sidebar and toasts do not use it. Panes behind the proxy
  still count as pay-as-you-go there.
- On a failure, the accounts seen last stay listed without windows and with a
  short note such as `ccflare: timeout` or `ccflare: access denied (HTTP 401)`.
  If the cache cannot be locked or written, the proxy is not asked and the note
  is `ccflare: cache unavailable`.
- The request carries no credentials, so a dashboard that requires a login
  cannot be read. A `url` with a user name, password, query or fragment is
  rejected.

### Multiple Codex accounts

Add one `[[codex.profiles]]` block per `CODEX_HOME` to the plugin config. Each
profile is collected from that home's rollouts and `auth.json`, so accounts
never share readings. With no profile configured the plugin tracks a single
account at `~/.codex` (unchanged behavior).

```toml
[[codex.profiles]]
id = "codex"                   # provider id; must be unique
label = "personal"             # optional, shown in the pane
codex_home = "~/.codex"        # the default account

[[codex.profiles]]
id = "dev"
label = "product"
codex_home = "~/.codex-dev"    # started via CODEX_HOME=~/.codex-dev codex
```

- **Declare the default account too.** Bare `codex` sets no `CODEX_HOME` — the
  convention is to set it only for *additional* accounts — so once any profile
  exists, the account at `~/.codex` needs an entry of its own to be recorded.
- `codex_home` may use `~`; it is expanded and each pane is matched to its
  profile by the session file under that home. An unresolved multi-profile
  pane is left unassigned rather than counted against the wrong account.
- `usagebar setup` lists the resolved profiles and warns when an entry was
  ignored or the default account is uncovered.

### Multiple Grok accounts

Add one `[[grok.profiles]]` block per `GROK_HOME` to the plugin config. Each
profile reads only that home's `auth.json` and session artifacts. With no
profile configured the plugin keeps the existing single-account behavior.

```toml
[[grok.profiles]]
id = "grok"
label = "personal"
grok_home = "~/.grok"          # the default account

[[grok.profiles]]
id = "grok-work"
label = "work"
grok_home = "~/.grok-work"     # start Grok with GROK_HOME=~/.grok-work
```

- Once any profile exists, declare the default `~/.grok` account explicitly.
- `grok_home` may use `~`. In multi-profile mode, a pane is assigned only when
  exactly one configured home contains its session; unknown or duplicate
  matches are left unassigned.

### Grok billing RPC (opt-in)

Grok quota collection tries the authenticated Web billing API first. If that
cannot supply a meter, the `grok agent stdio` / `x.ai/billing` fallback is now
**disabled by default**. Only the exact environment value
`USAGEBAR_ENABLE_GROK_RPC=1` enables it; unset, empty, `0`, and other values
leave it disabled.

To retain the previous process-based fallback, set this in the environment
inherited by Herdr's plugin processes:

```sh
export USAGEBAR_ENABLE_GROK_RPC=1
```

Restart Herdr from that environment if it is already running. When enabled,
`GROK_BIN` still selects the executable (otherwise `grok` is resolved from
`PATH`). The probe has a four-second timeout and sends only `initialize` and
`x.ai/billing`, with filesystem and terminal capabilities disabled; it sends
no generation prompt. The external CLI's own startup behavior is outside the
plugin's control.

**Migration:** installations that previously obtained quota only through agent
stdio must opt in to keep those details. With RPC disabled, Web billing and
account-matched observations from another agent still work, and per-pane
context meters are unchanged. If neither quota source is available, meters
show `—`, not zero usage. The no-meter note distinguishes disabled RPC, an
unavailable executable, and a probe that failed to return usable billing data.

### Multiple OpenCode accounts

Add one `[[opencode.profiles]]` block per OpenCode data directory. Each
profile reads only its `opencode.db`; accounts never share session, token, or
context attribution. With no profile configured the plugin uses
`$XDG_DATA_HOME/opencode`, or `~/.local/share/opencode`.

```toml
[[opencode.profiles]]
id = "opencode"
label = "personal"
data_dir = "~/.local/share/opencode"  # the default account

[[opencode.profiles]]
id = "opencode-work"
label = "work"
data_dir = "~/.local/share/opencode-work"
```

- Once any profile exists, declare the default data directory explicitly.
- `data_dir` may use `~`. In multi-profile mode, a pane is assigned only when
  exactly one configured database contains its session; unknown or duplicate
  matches are left unassigned.

### Herdr toast delivery

Required for notifications to appear on screen:

```bash
herdr plugin action invoke usagebar.enable-toast
herdr server reload-config
```

Or paste manually into `~/.config/herdr/config.toml`:

```toml
[ui.toast]
delivery = "herdr" # or "system" / "terminal"

[ui.toast.herdr]
position = "bottom-left"
```

`usagebar.enable-toast` **appends only when `[ui.toast]` is missing**. Existing toast settings are left alone.

### OpenCode Go official usage

**OpenCode Go is the only supported subscription with no local source of usage
truth, which is why it — and only it — needs the Keychain step below.**

The other subscription collectors can use the following sources, including
account-matched observations recorded by another agent:

| provider | usage sources |
| --- | --- |
| Claude | `~/.claude.json` `cachedUsageUtilization` (+ statusLine cache), or another agent's observation of the same account |
| Codex | `rate_limits` inside `event_msg` / `token_count` in the rollout jsonl, or another agent's observation of the same account |
| Grok | authenticated Web billing, optional [agent stdio billing RPC](#grok-billing-rpc-opt-in), or another agent's observation of the same account |
| **OpenCode Go** | **none of its own** (an observation by another agent still counts) |

`opencode.db` has no usage table at all, its `account` table is empty (auth is
an API key in `auth.json`), and the OpenCode CLI never persists limit state.
There is nothing on the machine to read. So the official 5h / 7d / 30d
percentages can only come from opencode.ai over the network, and that request
has to be authenticated — hence a browser session, and hence the Keychain,
which is where the browser keeps the key to its own cookies.

Anything else for this provider is an estimate, and an estimate cannot be made
correct here: the amounts recorded locally are list-price arithmetic, not what
opencode-go bills against the plan, and no set of caps reproduces the published
percentages across all three windows.

Two ways to authenticate that fetch, tried in this order:

1. `OPENCODE_GO_COOKIE` — an explicit Cookie request header, which always wins:

   ```bash
   export OPENCODE_GO_COOKIE='auth=…'
   ```

2. **A local browser session**, imported automatically — the zero-setup path,
   and the reason the Keychain is involved. If you are signed in to opencode.ai
   in Chrome, Arc, Brave, Edge, or Chromium, the plugin reads that profile's
   cookie for `opencode.ai` and reuses it. Chromium stores cookie values
   encrypted, with the key held in the login Keychain as
   `<Browser> Safe Storage`, so reading the cookie means reading that one
   Keychain item:

   - macOS asks for access the first time. Choose *Always Allow* to keep later
     refreshes silent.
   - The Keychain is only consulted for a profile that actually has an
     opencode.ai cookie, so browsers where you are not signed in never raise a
     prompt.
   - The cookie database is opened read-only (`immutable=1`); nothing is ever
     written back to the browser.
   - The cookie itself is never persisted by this plugin. Only the resolved
     usage snapshot is cached (2 min; 10 min after a fetch failure, 30 s when no
     session was found so a fresh sign-in takes effect promptly).
   - Opt out entirely with `USAGEBAR_DISABLE_BROWSER_COOKIES=1`, and use option
     1 instead if you would rather paste a header than grant Keychain access.

Without either, usage falls back to an estimate from local
`~/.local/share/opencode/opencode.db` (5h rolling, UTC week, calendar month),
labeled `est.` in the panel note. The saved complete event history under
`~/.claude/herdr-usagebar/` is reused while the main database and its WAL are
unchanged, without opening SQLite. When the main DB or WAL changes, the next refresh reads the complete history and recomputes the local estimate.
Be aware that this estimate only sees spend recorded by the OpenCode
CLI itself: sessions billed to the same subscription through another harness
(OMP / Pi) are not in that database, so a pane can look idle while the real
window is nearly full.

To see which stage is working:

```bash
usagebar opencode-check
```

It prints the browser profiles found, which profile supplied the session (cookie
names only, never values), and the fetched windows.

### Claude statusLine (optional)

For Claude 5h / 7d windows and toasts, pipe the status line through this plugin. Chain with an existing command rather than replacing it.

```json
{
  "statusLine": {
    "type": "command",
    "command": "bash /path/to/herdr-agent-usage/bin/run-statusline.sh"
  }
}
```

On Windows, do not save a direct path to `usagebar.exe`. Run `herdr plugin action invoke usagebar.setup` and paste the `statusLine` command it prints. That command resolves the current plugin through Herdr on each launch, so a later update does not leave Claude pointing at a removed checkout. Chain it with an existing statusLine rather than replacing one.

## Rate-limit alerts

Thresholds fire once per window at the configured remaining levels (default **50% / 20% / 10% / 5% left**).

1. Enable toast delivery (`usagebar.enable-toast` or manual snippet).
2. **Claude** — statusLine (above) caches utilization and notifies.
3. **Codex / OpenCode / Grok** — after a settled agent turn, the plugin can display a toast based on the shortest available limit window without the Claude status line.

Claude statusLine records each threshold before requesting its toast. If that
save fails, it skips the toast and can retry on a later update. If the process
stops after saving or delivery is unconfirmed, the toast may be missed rather
than repeated.

## Releasing (maintainers)

1. Update `version` in `herdr-plugin.toml`, commit it, and push `main`.
2. Run `scripts/release.sh vX.Y.Z` from a clean, up-to-date `main` checkout.

The script waits for CI on that exact commit before it creates and pushes the
tag. The tag-triggered Release workflow repeats vet, build, test, formatting,
lint, and vulnerability checks before it creates a GitHub Release.

## Upstream drift monitoring

Agent Usage reads implementation details owned by the supported harnesses:
session JSONL, SQLite schemas, auth credential kinds, model catalogs, and
subscription-limit response shapes. Those are contracts in practice, but they
are not stable APIs.

Two scheduled workflows keep those dependencies visible:

- **Model drift** compares the Claude context-window resolver with LiteLLM's
  model catalog.
- **Upstream contract drift** compares the latest official npm releases of
  Claude Code, Codex CLI, OpenCode, Grok Build, OMP, and Pi with the versions
  recorded in `scripts/contractdrift/contracts.json`. It also checks the
  provider-owned limit semantics recorded in
  `scripts/contractdrift/provider-contracts.json` against official Claude,
  Codex, OpenCode Go, and Grok pages. These semantic checks cover the concepts
  the implementation depends on (window units, used/left meaning, shared
  provider ownership, and subscription/API separation), not brittle whole-page
  hashes.

A harness version difference opens or updates one audit issue. It does not
claim the plugin is broken. The issue lists the exact local/session/auth/limit
contracts to recheck. After running the sanitized fixture tests and an
authenticated live-pane smoke test, update the implementation if necessary or
advance that harness's `testedVersion`. Provider responses that require a real
subscription cannot be safely exercised by public CI, so the live smoke step
remains mandatory before advancing those baselines.

There are therefore three drift gates: a harness release signal, public
provider-semantic assertions, and an authenticated live response check. The
last gate is intentionally manual because CI must not contain personal
subscription credentials. In particular, OpenCode Go's unauthenticated local
fallback currently assumes fixed 5h / 7d / 30d USD caps; those constants must
be revalidated whenever the published Go quota model changes.

## JSON quota collection

For a quota dashboard that does not display pane activity or API spend, use:

```sh
usagebar collect --all --quotas-only
```

This retains subscription quota windows and run-out estimates, but skips pane
activity, API spend, and cache diagnostics. With `--all`, it does not list
Herdr panes or compute transcript activity for panes. If `HERDR_PANE_ID` is set,
it may still query that pane to resolve the working directory. Without `--all`,
it lists Herdr panes to select active subscription providers. Plain `collect`
and the interactive panel retain the full activity data.

A host that draws the panel itself can use two more commands, both documented in
[docs/collect-json-v1.md](docs/collect-json-v1.md):

```sh
usagebar collect --format v1 [--all] [--quotas-only] [--panes JSON|-]
usagebar notify --json [--panes JSON|-]
```

`collect --format v1` prints a versioned report with every display value
precomputed. `notify --json` prints the toasts due now and records them as shown,
honouring `[notify] enabled` and the pay-as-you-go gate. `--panes` supplies the
open agent panes as a JSON array (or `-` for stdin) instead of asking Herdr.

## herdr-app

[herdr-app](https://herdr.dev) (the desktop herdr) does not load herdr
plugins; `app/` holds an Agent Usage panel for it instead: a `usage` panel in
the right column beside Files and Changes, a Usage button in the tab bar, and
per-agent context usage in the left Agents list, and rate-limit toasts
through herdr-app's own notifications
([design](docs/design/herdr-app/SPEC.md)). It needs Go and herdr-app, not the
herdr TUI or this plugin installed in it. [`app/RECIPE.md`](app/RECIPE.md)
describes the layout for the [Herdr gallery](https://herdr.dev/gallery/) and
for agents that rebuild it.

```sh
scripts/herdr-app-install.sh install     # build, copy, herdr-app check
herdr-app do layout.switch '{"name":"agent-usage"}'
herdr-app do layout.switch '{"name":"main"}'   # back to the stock layout
scripts/herdr-app-install.sh uninstall   # remove exactly what install added
```

- **What it adds** to `~/.config/herdr-app`: `mods/agent-usage` (the panel),
  `mods/agent-usage-tabs` (the tab bar with the Usage button),
  `mods/agent-usage-agents` (the Agents list with context usage), and
  `layouts/agent-usage.json` (a clone of `main` that uses those mods and adds
  Usage to the right panel stack).
  It refuses to install over anything it did not install itself.
- **Pay-as-you-go:** Full and Compact list a backend when collect reports usage
  for an open pane actually routed to a direct API, including a panel that has
  only those backends. There is no separate pay-as-you-go panel setting. Both
  modes show the backend name, window tags, token counts, and recorded cost
  (`24h` / `7d` / `30d` when present). Compact puts the name on its own row.
  Full adds model detail when present. Pane shares (subscription, folded
  profiles, and these backends) appear in Full only when the Desktop mod
  `local.json` sets `"showPaneShare": true`; that setting is off by default.
  Compact shows neither shares nor model details. These rows can appear beside
  a disabled or invalid `[ui] providers` diagnostic. The usual no-agent or
  no-data wording does not replace or accompany them. All does not add them.
- **Context in Agents:** The expanded sidebar shows context used beside each
  measurable session (for example `⛁ 42% (84k)`), or a token count when the
  context window is unknown. It refreshes independently of the right Usage
  panel. On macOS and Linux it can show local Claude Code, Codex, OMP and Pi
  sessions when Desktop reports a foreground process holding an identifiable
  transcript open. Unverified sessions and older Desktop versions without
  the required APIs keep their normal Agents rows without context.
  The sidebar never guesses from the working directory.
- **Shortcut (opt-in):** `app/keys.json` is a fragment for the Desktop keymap in
  the herdr-app home (`~/.config/herdr-app/keys.json`, or `$HERDR_APP_HOME/keys.json`).
  Install and uninstall leave that file alone. Merge only this entry into the
  existing file; leave every other scope and binding as they are:

  ```json
  "layout:agent-usage": {
    "ctrl-shift-u": "agent-usage-tabs.open-usage"
  }
  ```

  Before adopting or remapping, check `global`, `terminal`, and
  `layout:agent-usage`. A terminal binding wins over the layout, and the layout
  wins over global. If `ctrl-shift-u` is already assigned in any of those
  sections, keep that binding and use an unused chord for the new entry.
  With the `agent-usage` layout active, press `Ctrl+Shift+U` from a focused
  terminal to open the same panel as the Usage button. The shortcut shows the
  panel when hidden, switches from Files or Changes, and leaves Usage open
  when pressed again. Delete the entry to remove the shortcut.
  Bindings in the Herdr TUI config (`~/.config/herdr/config.toml`)
  stay as they are.
- **Upgrade failures:** the binary, mods, layout and `local.json` are staged
  before replacing installed files. Previous copies are kept until every mod
  passes `herdr-app check` and the ownership manifest is committed. A command
  failure before that point restores the old contents and modes, removes new
  targets and leaves the previous manifest, user config and unrelated files
  alone. If both rename and copy recovery fail, the old backup is retained
  and its recovery path is printed. This handles command errors, not process
  crashes, `SIGKILL` or power loss.
- **Vendored files:** The `agent-usage` layout and `agent-usage-tabs` derive from
  herdr-app 0.1.12's shipped `main` layout and `tabs` mod; `agent-usage-agents`
  derives from 0.1.20's `agents` mod. To re-sync after a herdr-app update,
  diff against the corresponding files in the herdr-app home and re-apply
  the changes listed in [`app/RECIPE.md`](app/RECIPE.md).
- **Binary:** `~/.local/bin/usagebar` (`AGENT_USAGE_BIN`). **Config:**
  `~/.config/agent-usage/config.toml` (`AGENT_USAGE_CONFIG_DIR`), the same
  format as the plugin config above, so `[[claude.profiles]]`,
  `[[codex.profiles]]` and friends work unchanged. The panel runs
  `usagebar collect --format v1`; the always-visible tab bar polls
  `usagebar notify --json` even before the Usage panel has been opened
  ([contract](docs/collect-json-v1.md)). Both point usagebar at that folder
  (`HERDR_PLUGIN_CONFIG_DIR` through `/usr/bin/env`, or `--config-dir` on
  Windows); install seeds it with `[notify] delivery = "external"`.
- **Codex login email (optional):** To show the current login in the Desktop
  Usage panel, add this to the Desktop config above:

  ```toml
  [codex]
  show_email = true
  ```

  The default is off. When enabled, `usagebar collect --format v1` includes
  `currentLoginEmail` if the local `auth.json` ID token has an email claim.
  The panel labels it **Current login** and keeps `CODEX_HOME` as the quota
  row's identity: a saved rollout may predate an account switch. The email
  does not identify the quota's owner or affect account matching. TUI panels
  and notifications do not show the email.
- **Claude model-scoped weekly limits (optional):** To show model-scoped weekly
  quotas such as `Fable 7d`, `Opus 7d`, or `Sonnet 7d` alongside the `5h` and
  `7d` bars, add this to your plugin `config.toml`:

  ```toml
  [claude]
  show_model_limits = true
  ```

  The default is off. When enabled, `usagebar` queries Anthropic's
  `/api/oauth/usage` endpoint using each profile's `.credentials.json` (cached
  locally for 3 minutes, with a 10-minute backoff on failure) and merges any
  model-scoped weekly limits returned by the account onto fresher `statusLine`
  readings.
- **Claude statusLine (optional, recommended):** it keeps the 5h window fresh.
  Use one command for every Claude config dir; it routes by
  `CLAUDE_CONFIG_DIR` and must see the same config:
  `HERDR_PLUGIN_CONFIG_DIR=$HOME/.config/agent-usage $HOME/.local/bin/usagebar statusline`.
  On Windows, call `usagebar.exe --config-dir ~/.config/agent-usage statusline`
  from the statusLine command (a bash script: pipe its stdin to that command and
  drop the output).
  Without it, Claude limits come from each dir's `.claude.json`.
  **Using both herdr TUI and herdr-app:** a statusLine command pointing at this
  external-delivery config also suppresses Claude's statusLine toasts in the
  TUI. Choose one delivery owner: keep this config for herdr-app notifications,
  or point statusLine at the TUI plugin config with `delivery = "herdr"`.
  Different config directories do not provide independent Claude delivery:
  the profile's cache and notification state are shared.
- **Antigravity statusLine (optional):** The Desktop Usage panel reads weekly
  quotas from the snapshot written by Antigravity's statusLine. Context usage
  appears in `agy` itself, not in the Desktop panel. Run one of these inside
  `agy`, using the installed binary's path:
  - Linux: `/statusline "/home/<you>/.local/bin/usagebar" antigravity-statusline`
  - macOS: `/statusline "/Users/<you>/.local/bin/usagebar" antigravity-statusline`
  - Windows: `/statusline "C:\Users\<you>\.local\bin\usagebar.exe" antigravity-statusline`

  If the binary is on `PATH`, use `usagebar` (or `usagebar.exe` on Windows)
  instead of its full path. If the default plugin config and the Desktop
  config use different quota allowlists, insert `--config-dir "<Desktop config dir>"`
  before `antigravity-statusline` so the writer uses the Desktop policy.
  Both the writer and the panel must allow `agy`. Select **All** in the panel
  if `agy` runs outside a recognized Desktop pane. `/statusline delete`
  restores the built-in Antigravity status line.
- **Windows:** run the install script from Git Bash (Git for Windows), with Go
  and herdr-app on `PATH`. It builds `~/.local/bin/usagebar.exe` and writes
  `C:/...` paths into `local.json`; the mods run the `.exe` directly with
  `--config-dir`, since Windows has no `/usr/bin/env` and herdr-app's `exec()`
  takes no environment. A checkout without symlink support is fine: install
  copies the target of `agent-usage-tabs/model.js`. The herdr TUI plugin
  supports Windows too (see [Install](#install)).
- Config dirs share windows only when the observation proves the same account.
  For Claude, the statusLine bridge records email and organization UUID with
  the windows; both must match the current login. Legacy untagged caches and
  readings without organization provenance stay local to their profile.
  Proven duplicates appear once, marked "also <label>" for the other dir.
  Folded aliases may also carry `alsoInIndices` into the original `providers`
  rows; blank `alsoIn` labels can be omitted. Each folded profile keeps its own
  pane share and original denominator. In Open panes mode, only the selected
  profiles are fetched unless one has a proven account key; only then are
  siblings fetched for sharing. All mode still respects `[ui] providers` and
  `inUse`; it only skips the open-pane subscription filter.
- The panel lists configured profiles, providers with readings, and installed
  harnesses, including those whose quota fetch failed. Claude installation
  evidence comes from its login/settings/project files, not the
  `herdr-usagebar` directory usagebar creates itself.
  To restrict subscription quotas in the panel, herdr pane, and sidebar, set
  `[ui] providers = ["claude", "codex"]`. The panel draws `displayGroups`,
  including `[]`, as the ordered folded subscription list and does not turn
  raw `providers` into display rows. Older v1 without that field uses legacy
  grouping. All mode still respects this allowlist and `inUse`, and considers
  configured profiles in the allowed families that remain in use. An empty list
  disables quotas; an invalid list also disables quotas and `usagebar setup`
  explains why. Pay-as-you-go rows are unaffected by that allowlist.
- The panel's pure logic is in `app/mods/agent-usage/model.js`; the view and
  herdr calls stay in `main.js`. herdr-app loads a mod's modules only from its
  own folder, so `app/mods/agent-usage-tabs/model.js` is a link to that single
  file and the installer copies it as a real file. Model and real-module
  lifecycle tests run with
  `node --experimental-vm-modules --test "app/**/*.test.js"` (Node 22.12 or
  later). Lifecycle tests stub the herdr/GPUI host, not the mod implementation;
  they do not replace running `herdr-app check` (the installer does) or native
  visual checks. CI currently runs only Go checks. The installer excludes test
  files and does not install `app/test-support`.
- The visible panel refreshes every 15 seconds by default. Click **Every 15s**
  in the footer, enter a whole number of seconds (5 or more) and click **Save**
  or press Enter. The footer confirms the saved interval and the panel
  remembers it across restarts. Escape or **Cancel** discards edits.
  The hidden panel still refreshes every 60 seconds. The setting only
  affects the visible Desktop panel. Toast polling and the TUI are unchanged.
  Changes to an exact statusLine cache file or a Codex rollout trigger earlier
  visible refreshes; history and notification-state writes do not. Watch-driven
  refreshes are spaced at least 3s apart, including events received during a
  collect; the latest held event runs after the deadline. Hidden watch events
  wait for the normal hidden cadence. Click the panel and press `r` to refresh.

## Data handling

Local usage is read from files that the agents already keep on your machine:

| Harness | Local sources read |
| --- | --- |
| Antigravity CLI | Snapshots under `~/.gemini/antigravity-cli/herdr-usagebar/` (or `USAGEBAR_STATE_DIR`), written from the CLI statusLine payload — the only local surface reporting context and quota usage; Antigravity's own `conversations/*.db` is not read (SQLite with protobuf-encoded columns; see [docs/antigravity-contract.md](docs/antigravity-contract.md)) |
| Claude Code | `~/.claude.json`, statusLine cache under `~/.claude/herdr-usagebar/`, `settings.json` (deployment env) |
| Codex | rollout files under `~/.codex/sessions/` |
| OpenCode | `~/.local/share/opencode/opencode.db` (session usage), `~/.local/share/opencode/auth.json` (credential kind only), and — for OpenCode Go's official windows — the `opencode.ai` cookie in a local Chromium profile plus that browser's Keychain "Safe Storage" password (read-only, never persisted; see [OpenCode Go official usage](#opencode-go-official-usage)) |
| Cursor | Context snapshots under `~/.cursor/herdr-usagebar/` (or `USAGEBAR_STATE_DIR`), written from the CLI statusLine payload. The location is fixed rather than following `CURSOR_CONFIG_DIR`, which only the Cursor process can see; no Cursor file is read or modified |
| Grok | `~/.grok/sessions/**/signals.json`, `~/.grok/auth.json` (credentials for the credits fetch), `~/.grok/config.toml` (custom-model base URLs) |
| OMP | `~/.omp/agent/sessions/**/*.jsonl`, `~/.omp/agent/models.db` (context window lookup), `~/.omp/agent/agent.db` (credential kind, and the `usage_history` windows OMP records for the accounts it drives) |
| Pi coding agent | `~/.pi/agent/sessions/**/*.jsonl`, `~/.pi/agent/models-store.json` and `~/.pi/agent/models.json` (or the matching `PI_CODING_AGENT_DIR`), `~/.pi/agent/auth.json` (credential kind only) |
| Kilo Code | `~/.local/share/kilo/kilo.db` (opened read-only: session usage, backend, credential kind), `~/.local/share/kilo/auth.json` (gateway login for the allowance fetch; the refresh token is never read), `~/.cache/kilo/models.json` (context window). Respects `KILO_DB`, `KILO_DATA_DIR`, `KILO_MODELS_PATH` |
| Devin | `~/.local/share/devin/cli/sessions.db` (opened read-only: the newest request's context and token metrics — indexed single-row reads only, never a session scan), `~/.local/share/devin/credentials.toml` (seat API key + server URL for the quota fetch; the key is never persisted). Respects `DEVIN_DATA_DIR` |

Pay-as-you-go detection is not tied to any one harness: it reads the same
per-harness files above (the backend a session used is already recorded there —
OpenCode's `providerID`, Codex's `model_provider`, Claude's deployment env,
Grok's `config.toml`, OMP/Pi `message.provider`). Direct network calls are the
authenticated provider usage fetches (Grok credits, OpenCode Go usage), skipped
when their credentials are absent. The optional [Grok billing RPC](#grok-billing-rpc-opt-in)
also launches the vendor CLI; its own startup behavior is outside the plugin's
control.

### Where a window comes from

A rate-limit window belongs to the **account**, not to the agent that observed
it. Every collector already treats windows as account-wide, so the plugin
treats the observer as interchangeable too: when a provider's own artifacts
are absent, the account's newest observation by any agent on the machine is
used instead.

That is what makes a subscription driven entirely through another harness
report real numbers. A Claude Team account driven by OMP writes no
`~/.claude.json` utilization and no statusLine cache, because the Claude CLI
never runs — but OMP records the same windows in `~/.omp/agent/agent.db`
(`usage_history`), and those are the account's windows regardless of who
asked for them.

Borrowing is deliberately conservative:

- **The freshest reading wins, not the closest one.** A provider's own
  artifacts are consulted first, but `~/.claude.json` and a Codex rollout are
  caches with a timestamp, not live truth. When another agent observed the
  same window more recently, that number is shown — otherwise an idle CLI's
  old snapshot would under-report usage right as a limit approaches. Live
  authenticated fetches (Grok, OpenCode Go) are by definition current, so
  nothing outranks them.
- **The account must match.** If identities are known and none is the pane's
  account, nothing is borrowed — showing another account's numbers is worse
  than showing none. When no observer named the account, a borrow happens only
  if exactly one account was observed for that provider.
- **A borrowed row says so.** It carries the account (or `account unverified`),
  the observer, and the age of the observation, e.g.
  `account you@example.com · via OMP · ~3m ago`.

A combination with no observer left is reported honestly rather than guessed:
Pi never persists windows of its own, so a Claude or Codex account used
exclusively through Pi, on a machine where neither the vendor CLI nor OMP has
ever touched that account, still shows its "no data" note. Grok and OpenCode Go
are unaffected either way — their usage fetches are authenticated over the
network and need no local observer at all.

### Harness and billing identity

The agent running in a pane and the account paying for a turn are separate.
The plugin resolves a session's backend **and authentication kind**, then uses
the matching quota collector. Today the supported subscription routes are:

| Harness | Session provider + auth | Limit account shown |
| --- | --- | --- |
| Claude Code | Claude login | Claude |
| Codex | ChatGPT login | Codex |
| OpenCode | `opencode-go` | OpenCode Go |
| OpenCode | OpenAI / Codex OAuth | Codex |
| OpenCode | `xai-oauth` | Grok |
| OpenCode | `anthropic` + OAuth | Claude |
| OMP / Pi | `opencode-go` | OpenCode Go |
| OMP / Pi | `xai-oauth` | Grok |
| OMP / Pi | `anthropic` + OAuth | Claude |
| OMP / Pi | `openai` / `openai-codex` + OAuth | Codex |
| Kilo Code | `kilo` (gateway login) | Kilo |
| Kilo Code | `opencode-go` | OpenCode Go |
| Kilo Code | `xai-oauth` | Grok |
| Kilo Code | `anthropic` + OAuth | Claude |
| Kilo Code | `openai` / `openai-codex` + OAuth | Codex |

The same provider id with an API key is pay-as-you-go, so it is never routed
to a subscription limit by name alone. A subscription whose collector is not
implemented (for example Copilot) is intentionally not presented as API
spend; add its collector and an explicit route first. The two OpenCode rows
for Grok and Claude fire only when OpenCode's own `auth.json` holds a real
OAuth credential for that provider; OpenCode's documentation does not offer
those subscriptions, so most installs never hit them. A credential filed
under one provider is never accepted as evidence for another.

The Usage pane keys both subscription and API blocks by billing provider, not
by harness. For example, OpenCode and OMP using OpenCode Go produce one
`OpenCode · Go` block; OpenCode and OMP using the same DeepSeek API produce one
merged `DeepSeek · API` block. Harness-specific code is limited to reading its
session and credential formats before emitting the common provider identity
and usage observations.

Network requests happen in the following cases:

- `opencode.ai` — only when a session is available: `OPENCODE_GO_COOKIE`, or an `opencode.ai` cookie in a local Chromium profile. Results are cached for 2 minutes (10 after a failure), so a sidebar refresh does not mean a request. Disable with `USAGEBAR_DISABLE_BROWSER_COOKIES=1`
- `grok.com` — only when `~/.grok/auth.json` exists (you ran `grok login`)
- `api.kimi.com` or `api.kimi.ai` — only with an unexpired Kimi Code managed OAuth login. One read-only GET per collection to the official `/coding/v1/usages` endpoint. Custom hosts and redirects are rejected; the access token is never refreshed or stored by this plugin.
- `api.kilo.ai` — only when `~/.local/share/kilo/auth.json` holds a Kilo Gateway device login (you ran `kilo auth login`). Two GETs per refresh: the credit balance and the Kilo Pass allowance. The host is pinned and redirects are not followed, so the login is never replayed elsewhere; `KILO_API_URL` is deliberately not honoured. Results are cached for 2 minutes (10 after a failure) and keyed to the login, so a second account never sees the first one's numbers. The gateway token is never written to disk
- the `api_server_url` recorded in `~/.local/share/devin/credentials.toml` (`server.codeium.com` by default) — only when that file holds a Devin CLI login (you ran `devin login`). One POST per refresh: the seat status carrying daily/weekly quota. The host must be https, redirects are not followed, and results are cached for 2 minutes (10 after a failure) keyed to the login's hash; the key itself is never written to disk
- the `[ccflare] url` you configured — only while its rows are shown (see [better-ccflare](#better-ccflare)). One `GET <url>/api/accounts` without credentials; redirects are not followed and the request times out after 15 seconds. The result is cached for 90 seconds (5 minutes after a failure) and shared by every `usagebar` process on the machine. The cache holds the account names, ids and readings and a hash of the URL, not the URL itself
- `api.github.com` — on the first pane focus, to check this plugin's latest public release. After a successful check, automatic checks wait until 24 hours have elapsed since that check started. If a check fails, the next focus event can retry. The request has no credentials and sends no usage or session data. Disable with `USAGEBAR_DISABLE_UPDATE_CHECK=1` (any non-empty value): no request is made and no update-check lock or state is created, including for the **Check for updates** action, which prints a disabled message instead. Usage monitoring is unaffected, and `notify.enabled = false` alone does not stop the check.

No telemetry, no analytics, or usage/session data is sent. State written by the plugin (config, notification state, update-check state, usage history) stays under `~/.config/herdr/plugins/config/usagebar/` and `~/.claude/herdr-usagebar/`.

State files written by the plugin (caches, usage history, notification state, heartbeats, update-check state, statusLine snapshots) are created owner-only (`0600`) through a private temporary file and an atomic rename, and directories the plugin creates for that state are `0700`. A pre-existing `0644` state file becomes `0600` the next time the plugin rewrites it; existing directories, including `~/.claude` and any directory named by an override such as `USAGEBAR_STATE_DIR`, keep their current mode and are never chmod-ed. If a state path is a symlink, the rewrite replaces the link with a regular file instead of writing through it. The update-check lock file is created owner-only and stays in place after a check; the operating system releases the lock when the checker exits. The plugin and Herdr configuration files are user config and keep their usual modes.

## Limitations

- **Not a billing dashboard.** Local transcripts / rollouts / signals (and optional OpenCode web / Grok.com credits) can differ from official consoles (other machines, server-side windows).
- **Herdr core config is not rewritten on install.** Use `usagebar.setup` / `usagebar.enable-toast` or edit by hand.
- On Herdr 0.9+, `$context` length follows the configured `ui.sidebar_width`, not a drag-resized or per-client sidebar.

## Contributing

Bug fixes and documentation improvements are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md) before starting a larger change.

## License

[MIT](LICENSE)
