# Agent Usage

The stock Herdr window with one addition: a **Usage** button in the tab bar,
next to Files and Changes, that opens an Agent Usage panel in the right column.
The panel shows how much of each coding-agent subscription is left (Claude,
Codex, OpenCode Go, Grok, Antigravity, Kilo, Devin): every 5h / 7d / 30d
window with a coloured bar, the reset countdown and a run-out warning. When a
window drops below 50 / 20 / 10 / 5 % left, Herdr shows a toast that opens the
panel. The preview uses synthetic account data.

![Agent Usage](preview.png)

## What you see

- **Tab bar** (42px, the shipped `tabs` bar): after Files and Changes, a
  **Usage** button with a three-bar icon (`mods/agent-usage/usage.svg`), the
  same shape as its neighbours: h26, px8, gap 5, radius 6, text 12, `selected`
  background while the panel shows.
- **Panel** (right column, 368px, min 280, max 900): a card shaped like the
  shipped Changes panel, radius 10, 1px `border`, text 13.
  - Header, h42: **Agent Usage** in semibold, an `N accounts` chip, and an
    **Open panes | All** segmented control.
  - Per provider: a heading (icon 16, name 13 semibold, `2 accounts` when
    grouped), then per account a line with the profile name, plan (`muted`)
    and email or home path (11, `dim`, right-aligned).
  - Per window, a 22px row: tag (`5h`, mono 11.5), a 6px bar, `62% left`
    (or `used`), reset (`2h 14m`, `dim`). Bars are green ≥50% left, yellow
    ≥20%, red below (`ansi2` / `ansi3` / `ansi1`), track at 15% of the same
    colour. A `⚠ empty in ~38m` line sits under a window that will run out
    before it resets.
  - Under each account: where the numbers came from and how old they are
    (`statusLine cache · updated 1m ago`). Stale data dims the rows to 45%
    and turns that line yellow. An expired login shows a callout with the
    command to run (`grok login`).
  - A `⚠ low cache performance` line when an open pane's prompt-cache hit rate
    is low.
  - Footer, h40: `Updated 21:22 · every 15s`, a **Full | Compact** toggle and
    a **Refresh r** button.

## How it behaves

- Usage toggles the panel like Files and Changes: the first click selects
  `usage` in the `panel-body` stack and shows `panel`, the second hides it.
- `app/keys.json` is an opt-in fragment for the user's existing Desktop
  `keys.json` (the herdr-app home). It is not a replacement keymap. The install
  script does not write or remove it. Merge only the `layout:agent-usage`
  entry, `ctrl-shift-u` → `agent-usage-tabs.open-usage`, into that file.
  Before adopting or remapping, check `global`, `terminal`, and
  `layout:agent-usage`: a terminal binding wins over the layout, and the layout
  wins over global. If the chord is already assigned in any of those
  sections, use an unused chord instead. With this layout active,
  `Ctrl+Shift+U` from the focused terminal opens the same panel as the
  Usage button, whether the panel was hidden or showing Files or Changes.
  Pressing it again leaves Usage visible; the button still toggles. Delete
  the entry to remove the shortcut. The TUI's `config.toml` bindings are
  unchanged.
- **Open panes** lists the accounts behind the agents open in Herdr; **All**
  lists every configured account. **Compact** folds each account to one line.
  Both choices persist.
- The panel refreshes every 15s while shown and every 60s while hidden, and
  sooner when a Claude statusLine cache or a Codex session file changes (at
  most once per 3s). Click the panel and press `r` to refresh now.
- Toasts come from the tab bar, which is always visible: it polls every 15s,
  so they arrive even if the panel was never opened. Title
  `Session limit · work` / `Codex limit · personal`, body
  `N% remaining · resets in 1h 12m`; `warning` at 50 / 20, `error` at 10 / 5.
  Clicking one runs `agent-usage-tabs.open-usage`, which opens the panel.
- Agent statuses (working, blocked, done, idle) look exactly as in the stock
  window; this layout does not change them.

## Built from

- `layouts/agent-usage.json`: a clone of the shipped `main` layout (0.1.12,
  recorded in `cloned_from`). Two changes: the `tabs` block uses the
  `agent-usage-tabs` mod, and the `panel-body` stack gets a third child
  `{ "id": "usage", "type": "block", "content": { "mod": "agent-usage" } }`.
- `mods/agent-usage-tabs`: a clone of the shipped `tabs` mod. It adds the
  Usage button, the `open-usage` command (`nextCommand()`), a `showPanel`
  helper (`layout.select {stack: "panel-body", child}` then
  `layout.show {id: "panel"}`) and the toast poll, which runs
  `usagebar notify --json --panes <open panes>` and passes each toast to
  `notify()`.
- `mods/agent-usage` (`place: none`, focusable): the panel. `main.js` holds the
  view and the herdr calls; `model.js` holds the pure logic (report parsing,
  open-pane list, toast mapping, error text). It runs
  `usagebar collect --format v1 [--all] --panes <open panes>` through
  `exec("/usr/bin/env", ["HERDR_PLUGIN_CONFIG_DIR=<config dir>", <binary>, ...])`
  and uses `watchFolder` for faster refreshes. On Windows (`binary` ends in
  `.exe`) it runs `exec(<binary>, ["--config-dir", <config dir>, ...])` instead,
  since there is no `/usr/bin/env` and `exec()` takes no environment.
- The `usagebar` program from this repository (Go). It reads the files the
  agents already keep under the home folder and the providers' usage
  endpoints, and computes every percent, colour band and reset string. The
  mods only draw what it reports; the JSON contract is
  `docs/collect-json-v1.md`.
- Optional `mods/agent-usage/local.json`: `binary`, `configDir`,
  `openCommand`, `showPaneShare`.

## Watch out

- **It runs a program and reaches the network.** Both mods `exec` the
  `usagebar` binary, which reads agent state under the home folder (for
  example `~/.claude`, `~/.codex`, OpenCode's database) and calls the
  providers' usage endpoints with the agents' existing logins.
- **Install with the script, not by copying files.** From a clone of
  github.com/senna-lang/herdr-agent-usage run
  `scripts/herdr-app-install.sh install`. It needs Go. It builds `usagebar` to
  `~/.local/bin/usagebar`, seeds `~/.config/agent-usage/config.toml` with
  `[notify] delivery = "external"`, writes `local.json`, copies the two mods
  and the layout, runs `herdr-app check` on each mod and rolls back if one
  fails. It refuses to overwrite files it did not install;
  `scripts/herdr-app-install.sh uninstall` removes exactly what it added.
- **The shortcut is hand-merged.** `app/keys.json` stays in the repo. Install
  copies mods and the layout only, and uninstall removes only what that
  manifest recorded. Put the one `layout:agent-usage` entry into the existing
  Desktop `keys.json`; do not replace the file or another scope.
- **Copying by hand breaks things.** `mods/agent-usage-tabs/model.js` is a
  symlink to `../agent-usage/model.js` (Herdr loads modules only from the
  mod's own folder, so the installed copy must be a real file; a raw GitHub
  download of the link gives a one-line path, not code). The `*.test.js`
  files and `app/test-support` are development files and are not installed.
  Without the binary, the panel shows
  `usagebar not found at ~/.local/bin/usagebar` and no toasts arrive.
- **Windows**: install from Git Bash with Go on `PATH`; the script builds
  `~/.local/bin/usagebar.exe`, writes `C:/...` paths to `local.json` and copies
  the real `model.js` when the checkout has no symlinks. File watches split
  paths on `/` and `\`. There is no prebuilt Windows release binary yet.
- **The layout is a clone of `main` 0.1.12.** After a Herdr update, diff it
  and `mods/agent-usage-tabs/main.js` against the shipped `layouts/main.json`
  and `mods/tabs/main.js`, then re-apply only the additions listed in Built
  from.
- **Herdr TUI and the app together:** Claude's statusLine can point at only
  one usagebar config, and that config's `[notify] delivery` decides whether
  the TUI plugin or this app shows Claude's limit toasts. The README's
  herdr-app section describes the choice.
- Pay-as-you-go API spend is in the report but has no section in this panel.

## Done when

- `herdr-app check` passes for `mods/agent-usage` and `mods/agent-usage-tabs`.
- `herdr-app do layout.switch '{"name":"agent-usage"}'` shows the stock window
  with a Usage button after Files and Changes.
- Clicking Usage opens the panel on the right; clicking it again hides it.
- With an agent running in Herdr, **Open panes** lists its account with at
  least one window row and an `updated … ago` line; **All** lists every
  configured account.
- Pressing `r` with the panel focused changes the footer's `Updated` time.
- `HERDR_PLUGIN_CONFIG_DIR=~/.config/agent-usage ~/.local/bin/usagebar collect --format v1 --all --panes '[]'`
  exits 0 and prints JSON with `"version": 1`. Don't test with `notify --json`:
  it records the toasts it prints as shown.
