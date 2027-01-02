// Agent Usage for herdr-app: the herdr-agent-usage plugin's limits pane as a
// panel in the right column (docs/design/herdr-app/SPEC.md).
//
// Data comes from the usagebar binary: `collect --format v1` for the panel
// (docs/collect-json-v1.md). Toasts are polled by the always-shown tabs mod.
// Collect uses the saved refresh interval while visible and polls every 60 s while hidden.
// A refresh skipped while hidden (a file change, or a visible tick) is owed: the
// 60 s timer pays it even if the panel is shown again before that tick.
// `watchFiles` are exact Claude cache files: the parent folder is watched and
// a change counts only when that file's content changes. `watchDirs` are Codex
// sessions trees. Paths come from local.json next to this file (written by
// scripts/herdr-app-install.sh), else the defaults below.
// The pure data-to-display logic lives in ./model.js (tested with `node --test`).

import { View, div, svg, image } from "gpui-kit";
import { v_flex, h_flex, Input, InputState } from "gpui-base";
import * as herdr from "herdr";
import { exec, home, appHome, readTextFile, watchFolder, agents, panes, layout, props as viewProps, theme, settings } from "herdr";
import { usageVisible } from "./layout-visibility.js";
import {
  hostIconSpec, bandColors, fillWidth, windowTagWidth, quotaWindowRows, openPanes, groupAccounts, groupName, accountTitle, hint, percentWord,
  shareLine, accountShareLines, apiWindowParts, apiModelsText, noDataText, metaText, calloutParts, compactName, compactPlaceholder,
  lowCacheText, emptyStateTitle, quotaPolicyTitle, footerText, errorText, parseRefreshSeconds, MIN_REFRESH_SECONDS,
  usagebarCommand,
} from "./model.js";

const DEFAULT_REFRESH_SECONDS = 15;
const HIDDEN_REFRESH_MS = 60_000;
const WATCH_DEBOUNCE_MS = 3000;
const INTERVAL_SAVED_MS = 2500;

function parentDir(file) {
  const i = Math.max(String(file).lastIndexOf("/"), String(file).lastIndexOf("\\"));
  return i <= 0 ? String(file) : String(file).slice(0, i);
}
// The monospace face of the user's terminal, for tags and code.
const monoFont = () => settings().font_family ?? "JetBrains Mono";

export default class AgentUsage extends View {
  init(_props, cx) {
    this.layoutInstance = viewProps()?.layoutInstance;
    this.handle = cx.focus_handle();
    this.report = null; this.error = null; this.busy = false; this.updatedAt = null;
    this.all = localStorage.getItem("filter") === "all";
    this.compact = localStorage.getItem("view") === "compact";
    this.refreshSeconds = parseRefreshSeconds(localStorage.getItem("refresh-seconds")) ?? DEFAULT_REFRESH_SECONDS;
    this.refreshInput = InputState.new({ value: String(this.refreshSeconds) });
    this.editingRefreshInterval = false;
    this.refreshInputError = false;
    this.refreshIntervalSaved = false;
    this.refreshInput.on("change", (_e, cx) => {
      this.refreshInputError = false;
      cx.notify();
    });
    this.refreshInput.on("submit", (_e, cx) => this.saveRefreshInterval(cx));
    this.watching = new Set(); this.watchedFiles = new Map(); this.fingerprints = new Map();
    this.lastWatchRefresh = 0; this.watchTrailing = false; this.watchDeadline = 0;
    this.generation = 0; this.rerun = false; this.refreshOwed = false;
    this.paths = { binary: `${home()}/.local/bin/usagebar`, configDir: `${home()}/.config/agent-usage` };
    cx.spawn(async (cx) => {
      try {
        const local = JSON.parse((await readTextFile(`${appHome()}/mods/agent-usage/local.json`)) ?? "{}");
        this.paths = { ...this.paths, ...local };
      } catch { /* defaults */ }
      this.refresh(cx);
    });
    this.startVisibleTimer(cx);
    cx.timer.every(HIDDEN_REFRESH_MS, (cx) => {
      if (!this.shown() || this.refreshOwed) this.refresh(cx);
    });
    // The trailing watch refresh respects the hidden cadence.
    cx.timer.every(WATCH_DEBOUNCE_MS, (cx) => this.pumpWatch(cx));
  }

  close() {
    this.refreshInput.release();
  }

  startVisibleTimer(cx) {
    this.visibleTimer?.cancel();
    this.visibleTimer = cx.timer.every(this.refreshSeconds * 1000, (cx) => {
      if (this.shown()) this.refresh(cx);
      // A running collect already covers this tick; otherwise the next 60 s tick makes it up.
      else if (!this.busy) this.refreshOwed = true;
    });
  }

  openRefreshEditor(cx) {
    const value = String(this.refreshSeconds);
    this.editingRefreshInterval = true;
    this.refreshInputError = false;
    this.refreshIntervalSaved = false;
    this.refreshInput.set_value(value);
    this.refreshInput.set_selected_range({ start: 0, end: value.length });
    cx.notify();
    cx.timer.after(0, () => {
      if (this.editingRefreshInterval) this.refreshInput.focus();
    });
  }

  closeRefreshEditor(cx) {
    this.editingRefreshInterval = false;
    // Desktop before 0.1.18 has no InputState.blur.
    this.refreshInput.blur?.();
    this.handle.focus();
    cx.notify();
  }

  saveRefreshInterval(cx) {
    const seconds = parseRefreshSeconds(this.refreshInput.value());
    if (seconds === null) {
      this.refreshInputError = true;
      cx.notify();
      return;
    }
    localStorage.setItem("refresh-seconds", String(seconds));
    if (this.refreshSeconds !== seconds) {
      this.refreshSeconds = seconds;
      this.startVisibleTimer(cx);
    }
    this.refreshIntervalSaved = true;
    this.savedNoticeTimer?.cancel();
    this.savedNoticeTimer = cx.timer.after(INTERVAL_SAVED_MS, (cx) => {
      this.refreshIntervalSaved = false;
      cx.notify();
    });
    this.closeRefreshEditor(cx);
  }

  shown() {
    const root = layout();
    return usageVisible(root, this.layoutInstance, root?.options && herdr.layoutOptions?.());
  }

  usagebar(args) {
    const { command, args: argv } = usagebarCommand(this.paths, args);
    return exec(command, argv);
  }

  // A filter change invalidates a collect. A slow same-selection refresh still
  // publishes, then the single queued rerun runs from finally.
  refresh(cx) {
    const token = this.generation;
    if (this.busy) { this.rerun = true; return; }
    this.busy = true; this.rerun = false;
    // This collect pays any refresh skipped while hidden.
    this.refreshOwed = false;
    const wantAll = this.all;
    const panesArg = JSON.stringify(openPanes(agents(), panes()));
    cx.spawn(async (cx) => {
      let stale = () => token !== this.generation || wantAll !== this.all;
      try {
        const r = await this.usagebar(["collect", "--format", "v1", ...(wantAll ? ["--all"] : []), "--panes", panesArg]);
        if (r.code !== 0) throw new Error((r.stderr || r.stdout).trim() || `usagebar exited ${r.code}`);
        const report = JSON.parse(r.stdout);
        if (report.version !== 1) throw new Error(`unsupported usagebar report version ${report.version}`);
        if (stale()) return;
        this.report = report; this.error = null; this.updatedAt = Date.now();
        this.watch(report, cx);
      } catch (e) {
        if (stale()) return;
        this.error = errorText(e?.message ?? e, this.paths.binary, home());
      } finally {
        this.busy = false;
        if (this.rerun) this.refresh(cx);
        else this.pumpWatch(cx);
        cx.notify();
      }
    });
    cx.notify();
  }

  // Hidden watches are owed to the 60 s timer, even while a collect runs (it may have read
  // the old data). Visible ones refresh, coalescing while a collect is in flight or inside
  // the debounce window without dropping the last one.
  requestWatchRefresh(cx) {
    if (!this.shown()) { this.refreshOwed = true; return; }
    const now = Date.now();
    // A busy collect holds a watch event to the debounce deadline, so an early finish cannot rerun it.
    if (this.busy || now - this.lastWatchRefresh < WATCH_DEBOUNCE_MS) {
      this.watchTrailing = true;
      this.watchDeadline = this.lastWatchRefresh + WATCH_DEBOUNCE_MS;
      return;
    }
    this.lastWatchRefresh = now;
    this.watchTrailing = false;
    this.refresh(cx);
  }

  pumpWatch(cx) {
    if (!this.watchTrailing || this.busy || Date.now() < this.watchDeadline || !this.shown()) return;
    this.watchTrailing = false;
    this.lastWatchRefresh = Date.now();
    this.refresh(cx);
  }

  // Parent folders of exact cache files, plus Codex sessions trees.
  // A folder that can't be watched just leaves the timer in charge.
  watch(report, cx) {
    const files = Array.isArray(report?.watchFiles) ? report.watchFiles : [];
    const dirs = Array.isArray(report?.watchDirs) ? report.watchDirs : [];
    const parents = new Set();
    for (const file of files) {
      if (!file) continue;
      const parent = parentDir(file);
      parents.add(parent);
      const group = this.watchedFiles.get(parent) ?? new Set();
      group.add(file);
      this.watchedFiles.set(parent, group);
      this.armFiles(parent, cx);
    }
    for (const dir of dirs) {
      if (dir && !parents.has(dir)) this.armDir(dir, cx);
    }
  }

  armFiles(parent, cx) {
    if (this.watching.has(parent)) return;
    this.watching.add(parent);
    cx.spawn(async (cx) => {
      try {
        await this.seedFingerprints(parent);
        if (await this.fingerprintsChanged(parent)) this.requestWatchRefresh(cx);
        for (;;) {
          await watchFolder(parent);
          if (await this.fingerprintsChanged(parent)) this.requestWatchRefresh(cx);
        }
      } catch { this.watching.delete(parent); }
    });
  }

  armDir(dir, cx) {
    const key = `dir:${dir}`;
    if (this.watching.has(key)) return;
    this.watching.add(key);
    cx.spawn(async (cx) => {
      try {
        for (;;) {
          await watchFolder(dir);
          this.requestWatchRefresh(cx);
        }
      } catch { this.watching.delete(key); }
    });
  }

  async seedFingerprints(parent) {
    for (const file of this.watchedFiles.get(parent) ?? []) this.fingerprints.set(file, await readTextFile(file));
  }

  async fingerprintsChanged(parent) {
    let changed = false;
    for (const file of this.watchedFiles.get(parent) ?? []) {
      const next = await readTextFile(file);
      if (next !== this.fingerprints.get(file)) { this.fingerprints.set(file, next); changed = true; }
    }
    return changed;
  }

  setFilter(all, cx) {
    if (this.all === all) return;
    this.all = all; this.generation += 1; localStorage.setItem("filter", all ? "all" : "open");
    this.report = null; this.error = null;
    cx.notify();
    this.refresh(cx);
  }

  setCompact(compact, cx) {
    this.compact = compact; localStorage.setItem("view", compact ? "compact" : "full"); cx.notify();
  }

  render(cx) {
    const t = theme(), now = Date.now(), groups = groupAccounts(this.report);
    const api = this.report?.apiUsage ?? [];
    const count = groups.reduce((n, g) => n + g.members.length, 0);
    const hasRows = count > 0 || api.length > 0;
    // Only a recognized quota-policy note, and only when PAYG is all that is shown.
    const quotaTitle = count === 0 && api.length > 0 ? quotaPolicyTitle(this.report) : "";
    return v_flex().id("agent-usage").size_full().min_h(0).rounded(10).overflow_hidden().bg(t.background).border_1().border_color(t.border)
      .text_color(t.foreground).text_size(13).track_focus(this.handle)
      .on_mouse_down("left", () => this.handle.focus())
      .on_key_down((e, cx) => {
        if (this.editingRefreshInterval && e.key === "escape") {
          this.closeRefreshEditor(cx);
          cx.stop_propagation();
        } else if (!this.editingRefreshInterval && e.key === "r") {
          this.refresh(cx);
          cx.stop_propagation();
        }
      })
      .child(this.header(t, count, cx))
      .when(Boolean(this.error), (el) => el.child(div().px(14).py(6).text_size(11.5).text_color(t.ansi1).border_b(1).border_color(t.border).child(this.error)))
      .child(!hasRows ? this.empty(t) : v_flex().id("agent-usage-list").flex_1().min_h(0).overflow_y_scrollbar()
        .when(Boolean(quotaTitle), (el) => el.child(div().px(14).py(6).text_size(11.5).text_color(t.ansi1).child(quotaTitle)))
        .when(this.compact, (el) => el.py(6).children([
          ...groups.flatMap((g) => g.members.map((p) => this.compactRow(p, g, t))),
          ...api.map((a) => this.compactApi(a, t)),
        ]))
        .when(!this.compact, (el) => el.children([
          ...groups.map((g, i) => this.group(g, i, t, now)),
          ...api.map((a, i) => this.apiBlock(a, groups.length + i, t)),
        ]))
        .when((this.report?.lowCachePanes ?? []).length > 0, (el) => el.child(div().px(14).py(8).text_size(11.5).text_color(t.ansi1)
          .child(lowCacheText(this.report)))))
      .child(this.footer(t));
  }

  header(t, count, cx) {
    const seg = (id, label, on, action) => div().id(id).h(22).px(8).flex().items_center().rounded(5).text_size(12)
      .bg(on ? t.raised : t.background).border_1().border_color(on ? t.border : t.background).text_color(on ? t.foreground : t.muted)
      .cursor_pointer().on_click(action).child(label);
    return h_flex().h(42).flex_none().px(14).gap(8).items_center().border_b(1).border_color(t.border)
      .child(div().font_semibold().child("Agent Usage"))
      .when(count > 0, (el) => el.child(div().px(5).py(1).rounded(4).border_1().border_color(t.border).text_size(10).text_color(t.muted)
        .child(`${count} ${count === 1 ? "account" : "accounts"}`)))
      .child(div().flex_1())
      .child(h_flex().p(2).gap(2).rounded(7).bg(t.chrome)
        .child(seg("filter-open", "Open panes", !this.all, (_e, cx) => this.setFilter(false, cx)))
        .child(seg("filter-all", "All", this.all, (_e, cx) => this.setFilter(true, cx))));
  }

  icon(family, t, size = 16) {
    const f = hostIconSpec(family);
    return f.tint ? svg(f.icon).size(size).flex_none().text_color(t.foreground) : image(f.icon).size(size).flex_none();
  }

  group(g, index, t, now) {
    const first = g.members[0] ?? {}, grouped = g.members.length > 1;
    const name = groupName(g);
    const heading = h_flex().h(34).gap(9).items_center()
      .child(this.icon(g.family, t))
      .child(div().font_semibold().child(name))
      .when(!grouped && Boolean(first.planType), (el) => el.child(div().text_color(t.muted).child(`· ${first.planType}`)))
      .child(div().flex_1())
      .child(div().text_size(grouped ? 12 : 11).text_color(t.dim).max_w(240).truncate()
        .child(grouped ? `${g.members.length} accounts` : hint(first, home(), this.report?.providers)));
    return v_flex().id(`group-${index}`).px(14).pt(6).pb(10).when(index > 0, (el) => el.border_t(1).border_color(t.border))
      .child(heading)
      .children(g.members.map((p) => this.account(p, grouped, t, now)));
  }

  account(p, grouped, t, now) {
    const bands = bandColors(t);
    const stale = p.status === "stale";
    const word = percentWord(this.report);
    const rows = [];
    if (grouped) {
      rows.push(h_flex().h(26).gap(5).items_center().text_size(12.5)
        .child(div().font_medium().child(accountTitle(p)))
        .when(Boolean(p.planType), (el) => el.child(div().text_color(t.muted).child(`· ${p.planType}`)))
        .child(div().flex_1())
        .child(div().text_size(11).text_color(t.dim).max_w(240).truncate().child(hint(p, home(), this.report?.providers))));
    }
    const windows = quotaWindowRows(p.windows);
    const tagW = windowTagWidth(windows);
    for (const { window: w, heading, tag } of windows) {
      if (heading) {
        rows.push(div().pt(4).text_size(12).font_medium().text_color(t.muted).truncate()
          .when(stale, (el) => el.opacity(0.45)).child(heading));
      }
      const band = bands[w.band] ?? t.muted;
      rows.push(h_flex().h(22).gap(8).items_center().when(stale, (el) => el.opacity(0.45))
        .child(div().w(tagW).flex_none().font_family(monoFont()).text_size(11.5).text_color(t.muted).child(tag))
        .child(div().flex_1().min_w(0).h(6).rounded(3).bg(band + "26")
          .child(div().h_full().rounded(3).bg(band).w(fillWidth(w))))
        .child(div().w(62).flex_none().text_right().text_size(12).text_color(band).child(`${w.displayPercent}% ${word}`))
        .child(div().w(54).flex_none().text_right().text_size(11.5).text_color(t.dim).child(w.resetIn)));
      if (w.runOut?.text) {
        rows.push(div().pl(tagW + 8).h(20).flex().items_center().text_size(11.5).text_color(t.ansi1).child(`⚠ ${w.runOut.text}`));
      }
    }
    // Hidden unless local.json sets "showPaneShare": true (the per-pane split is noisy).
    // Full only. Each indexed profile keeps its own line; Compact never shows these.
    for (const share of accountShareLines(this.report?.providers, p, this.paths.showPaneShare)) {
      rows.push(this.shareRow(share, t));
    }
    if (p.currentLoginEmail) {
      const caveat = p.windows.length ? " · not used to match quota" : "";
      rows.push(div().py(2).text_size(11).text_color(t.dim).child(`Current login: ${p.currentLoginEmail}${caveat}`));
    }
    if (p.status === "no-data") {
      rows.push(div().py(3).text_size(12).text_color(t.dim).child(noDataText(p, home())));
      return v_flex().pl(25).when(grouped, (el) => el.pt(4)).children(rows);
    }
    // The boxed callout is for something the user must fix (a login).
    if (p.status === "needs-login" && p.note) rows.push(this.callout(p.note, t));
    else if (p.note && !stale) rows.push(div().py(2).text_size(11.5).text_color(t.dim).child(p.note));
    rows.push(div().py(2).text_size(11).text_color(stale ? t.ansi3 : t.dim).child(metaText(p, now, home())));
    return v_flex().pl(25).when(grouped, (el) => el.pt(4)).children(rows);
  }

  // One pane-share line. The tag and the amounts stay in separate text nodes.
  shareRow(share, t) {
    return h_flex().gap(6).py(2).items_start().text_size(11.5)
      .child(div().flex_none().text_color(t.dim).child(share.tag))
      .child(div().flex_1().min_w(0).text_color(t.muted).child(share.text));
  }

  // A note with the command to run drawn as code (`grok login`).
  callout(note, t) {
    const parts = calloutParts(note);
    return h_flex().my(4).px(10).py(7).gap(0).flex_wrap().items_center().rounded(7).bg("#ffffff08").border_1().border_color(t.border)
      .text_size(12).text_color(t.muted)
      // Words are separate items so a long note wraps around the code.
      .children(parts.flatMap((part, i) => (i % 2
        ? [div().mr(4).px(4).rounded(4).bg(t.raised).text_color(t.foreground).font_family(monoFont()).child(part)]
        : part.split(/\s+/).filter(Boolean).map((word) => div().mr(4).child(word)))));
  }

  apiBlock(a, index, t) {
    const rows = [];
    for (const w of a.windows ?? []) {
      const parts = apiWindowParts(w, a.hasCost);
      rows.push(h_flex().h(22).gap(8).items_center()
        .child(div().w(24).flex_none().font_family(monoFont()).text_size(11.5).text_color(t.muted).child(parts.tag))
        .child(div().flex_1().min_w(0).text_size(12).text_color(t.muted).child(parts.tokens))
        .when(Boolean(parts.cost), (el) => el.child(div().flex_none().text_size(12).text_color(t.foreground).child(parts.cost))));
    }
    const models = apiModelsText(a.models);
    if (models) {
      rows.push(h_flex().gap(6).py(2).items_start().text_size(11.5)
        .child(div().flex_none().text_color(t.dim).child("models"))
        .child(div().flex_1().min_w(0).text_color(t.muted).child(models)));
    }
    const share = shareLine(a, this.paths.showPaneShare);
    if (share) rows.push(this.shareRow(share, t));
    return v_flex().id(`api-${a.backendId ?? index}`).px(14).pt(6).pb(10)
      .when(index > 0, (el) => el.border_t(1).border_color(t.border))
      .child(h_flex().h(34).gap(9).items_center()
        .child(this.icon(a.family, t))
        .child(div().font_semibold().child(a.label ?? "")))
      .children(rows.map((row) => v_flex().pl(25).child(row)));
  }

  // Name on its own row. Every reported window follows in a wrapping row so a
  // long raw token or cost string keeps its text and can sit beside or below
  // the others. Compact shows neither models nor pane shares.
  compactApi(a, t) {
    const mono = monoFont();
    return v_flex().px(14).py(4).gap(4)
      .child(h_flex().gap(8).items_center()
        .child(this.icon(a.family, t))
        .child(div().flex_1().min_w(0).text_color(t.muted).child(a.label ?? "")))
      .child(h_flex().gap(8).flex_wrap().items_center()
        .children((a.windows ?? []).map((w) => {
          const parts = apiWindowParts(w, a.hasCost);
          return h_flex().gap(4).flex_wrap().items_center()
            .child(div().font_family(mono).text_size(11.5).text_color(t.dim).child(parts.tag))
            .child(div().text_size(12).text_color(t.muted).child(parts.tokens))
            .when(Boolean(parts.cost), (el) => el.child(div().text_size(12).text_color(t.foreground).child(parts.cost)));
        })));
  }

  compactRow(p, g, t) {
    const bands = bandColors(t);
    const name = compactName(p, g);
    const mono = monoFont();
    const scoped = p.windows.some((w) => w.scope);
    const row = scoped ? h_flex().flex_wrap().py(4) : h_flex().h(30);
    return row.px(14).gap(8).items_center().when(p.status === "stale", (el) => el.opacity(0.45))
      .child(this.icon(g.family, t))
      .child(div().flex_1().min_w(0).truncate().text_color(t.muted).child(name))
      .children(p.windows.map((w) => h_flex().gap(4).items_center().flex_none()
        .child(div().font_family(mono).text_size(11.5).text_color(t.dim).child(w.tag))
        .child(div().w(18).h(6).rounded(3).bg(bands[w.band] + "26").child(div().h_full().rounded(3).bg(bands[w.band]).w(fillWidth(w))))
        .child(div().w(34).text_right().text_size(12).text_color(bands[w.band]).child(`${w.displayPercent}%`))))
      .when(p.windows.some((w) => w.runOut?.text), (el) => el.child(div().text_size(12).text_color(t.ansi1).child("⚠")))
      .when(!p.windows.length, (el) => el.child(div().text_size(11.5).text_color(t.dim)
        .child(compactPlaceholder(p))));
  }

  empty(t) {
    const open = !this.all;
    const title = emptyStateTitle(this.report, this.error, this.all);
    return v_flex().flex_1().min_h(0).items_center().justify_center().gap(6).px(24)
      .child(div().font_semibold().text_size(14).child(title))
      .when(Boolean(this.report) && open, (el) => el.child(div().text_center().text_size(12.5).text_color(t.dim)
        .child("Limits show for providers with an open agent pane. Choose All to see every configured account.")));
  }

  refreshEditor(t) {
    return v_flex().id("refresh-editor").px(14).pb(8).gap(4).bg(t.chrome).border_b(1).border_color(t.border)
      .child(h_flex().pt(8).gap(7).items_center()
        .child(div().text_color(t.foreground).font_medium().child("Auto-refresh"))
        .child(h_flex().w(54).h(26).px(7).flex_none().items_center().rounded(6).bg(t.background).border_1()
          .border_color(this.refreshInputError ? t.ansi1 : t.accent)
          .on_mouse_down("left", (_e, cx) => cx.stop_propagation())
          .child(Input.new(this.refreshInput).id("refresh-seconds").h_full().w_full().text_color(t.foreground)))
        .child(div().child("s"))
        .child(div().flex_1())
        .child(h_flex().id("cancel-refresh-interval").h(26).px(8).flex_none().items_center().rounded(6)
          .text_color(t.muted).cursor_pointer().hover((s) => s.bg(t.hover))
          .on_click((_e, cx) => this.closeRefreshEditor(cx)).child("Cancel"))
        .child(h_flex().id("save-refresh-interval").h(26).px(11).flex_none().items_center().rounded(6)
          .bg(t.solid).text_color(t.solid_foreground).font_medium().cursor_pointer().hover((s) => s.opacity(0.88))
          .on_click((_e, cx) => this.saveRefreshInterval(cx)).child("Save")))
      .when(this.refreshInputError, (el) => el.child(div().text_color(t.ansi1).child(`Enter whole seconds (${MIN_REFRESH_SECONDS} or more).`)));
  }

  footer(t) {
    const seg = (id, label, on, action) => div().id(id).px(6).h(20).flex().items_center().rounded(5).text_size(11)
      .text_color(on ? t.foreground : t.dim).when(on, (el) => el.bg(t.raised)).cursor_pointer().on_click(action).child(label);
    const interval = `${this.refreshSeconds}s`;
    const intervalLabel = this.refreshIntervalSaved ? `✓ Saved · ${interval}` : `Every ${interval}`;
    return v_flex().flex_none().border_t(1).border_color(t.border).text_size(11.5).text_color(t.dim)
      .when(this.editingRefreshInterval, (el) => el.child(this.refreshEditor(t)))
      .child(h_flex().h(40).px(14).gap(8).items_center()
        .child(h_flex().id("edit-refresh-interval").h(26).px(8).gap(4).flex_none().items_center().rounded(6)
          .border_1().border_color(t.border)
          .text_color(this.refreshIntervalSaved ? t.ansi2 : t.muted)
          .when(this.editingRefreshInterval, (el) => el.bg(t.raised))
          .cursor_pointer().hover((s) => s.bg(t.hover))
          .tooltip("Change the auto-refresh interval")
          .on_click((_e, cx) => this.editingRefreshInterval ? this.closeRefreshEditor(cx) : this.openRefreshEditor(cx))
          .child(intervalLabel))
        .child(div().flex_1().min_w(0).truncate().child(footerText(this.updatedAt, this.busy)))
        .child(h_flex().gap(1)
          .child(seg("view-full", "Full", !this.compact, (_e, cx) => this.setCompact(false, cx)))
          .child(seg("view-compact", "Compact", this.compact, (_e, cx) => this.setCompact(true, cx))))
        .child(h_flex().id("refresh").h(26).px(10).gap(6).items_center().rounded(7).bg(t.raised).text_size(12).text_color(t.foreground)
          .cursor_pointer().hover((s) => s.bg(t.hover)).on_click((_e, cx) => this.refresh(cx))
          .child(div().text_color(this.busy ? t.dim : t.foreground).child("Refresh"))
          .child(div().font_family(monoFont()).text_size(11).text_color(t.dim).child("r"))));
  }
}
