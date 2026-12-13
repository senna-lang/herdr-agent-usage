# Named extra limit windows

A provider can report limit windows beyond the three fixed slots (Primary = 5h/session,
Secondary = weekly, Tertiary = monthly). Each extra window carries a stable id and a short
label, so the reader can tell two weekly limits apart.

## Why

`limitscore.ProviderLimits` holds exactly three window pointers and `LimitWindow` has no name
(`internal/limitscore/types.go`). Providers with more windows lose information today:

- Antigravity puts its two weekly allotments into Primary and Secondary; both render as `7d`.
- Grok's per-product sub-meters and Claude's extra usage are dropped for lack of a slot
  (`internal/limitscore/windowpool.go`).
- Anthropic plans have a model-scoped weekly limit next to the overall weekly limit; a source
  that reports both (better-ccflare's `limits[]` kind `weekly_scoped`, follow-up change) has
  nowhere to put the second one.

## Contract

In `internal/limitscore`:

```go
// NamedWindow is a limit window outside the three fixed slots. ID is stable and unique
// within one ProviderLimits (lowercase, kebab-case, e.g. "weekly-scoped-fable"); Label is a
// short human name for display (e.g. "Fable 7d").
type NamedWindow struct {
	ID     string
	Label  string
	Window LimitWindow
}

type ProviderLimits struct {
	// ... existing fields unchanged ...
	// Extra holds windows that do not fit Primary/Secondary/Tertiary, in provider order.
	Extra []NamedWindow
}
```

Rules:

- Provider-neutral: shared code treats every entry alike and never branches on ID values.
- No provider populates `Extra` in this change; the first consumer is a follow-up.
- `Extra` counts as windows wherever "has any window" decides behavior (`HasWindows`, status).

## Behavior per consumer

| Consumer | This change |
|---|---|
| `HasWindows` / `Status()` (`limitscore/types.go`) | an entry in `Extra` counts as a window |
| `expireElapsedWindows` (`internal/limits/collect.go`) | applies to `Extra` exactly as to the slots |
| `withWindowsOf` / `ShareAccountWindows` (`internal/limits/sameaccount.go`) | copies `Extra` together with the slots |
| `collect --format v1` (`internal/limits/collectreport.go`) | appends one `windows[]` entry per `Extra` item after the slot entries: `slot: "extra"`, `id`, `label`, `tag` from `minutesTag(WindowMinutes)` (empty when unknown), all other fields as for slots. Slot entries stay byte-identical. `id` and `label` are new optional fields (`omitempty`), present only on extra entries. |
| `docs/collect-json-v1.md` | documents `slot: "extra"`, `id`, `label` as additive fields |
| TUI pane (`internal/limits/formatpanel.go`, rich and compact) | renders extra windows after the slots, label in place of the tag |
| herdr-app panel (`app/mods/agent-usage/main.js`, `model.js`) | shows `w.label` instead of `w.tag` when present; the tag column fits the label (truncate, no clipping of the bar); compact view includes extras |

Out of scope, unchanged on purpose (follow-ups if wanted):

- Sidebar `$limit` and its tag picks (`formatsidebar.go`, `SidebarWindowTags`), and
  `MinRemainingPercent`.
- Run-out estimates and history keys (`runout.go`): extra windows get no `RunOut`.
- Notifications and toasts (`pendingtoasts.go`, `primarynotify.go`).

## Tests

- `collectreport`: no extras → output unchanged; extras appended after slots in order, with
  `slot`, `id`, `label`, `tag`; unknown `WindowMinutes` → empty tag.
- `collect.go`: `expireElapsedWindows` zeroes an elapsed extra window like a slot.
- `sameaccount.go`: shared windows carry `Extra`.
- `limitscore`: `HasWindows`/`Status` with only `Extra`.
- `formatpanel.go`: rich and compact output list the extra window with its label.
- herdr-app panel JS: a report window with `label` renders the label; without it, the tag.

## Checks

From the repository root, as in `CONTRIBUTING.md`: `gofmt -l .` (no output), `go vet ./...`,
`go test ./...`, `go build ./...`; JS tests with `node --test` on the changed app tests.
Shared code keeps the `AGENTS.md` rules: no provider-name branches, domain names, comments on
non-obvious ordering.
