// Filter races and toast ownership (review blockers 1 and 6). Runs the real panel mod.
// node --experimental-vm-modules --test 'app/**/*.test.js'
import { test, before, beforeEach, afterEach } from "node:test";
import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";
import {
  Host, loadDefault, flush, jsonResult, layoutWith, LOCAL_JSON, HOME, parentDir, VISIBLE_MS, DEBOUNCE_MS,
} from "../../test-support/host-harness.js";

const usageMain = fileURLToPath(new URL("./main.js", import.meta.url));
const host = new Host();
const STALE_DIR = "/var/stale-open";
const ALL_SESSIONS = "/var/fresh-sessions";
const ALL_CACHE = "/var/fresh-cache/claude-limits-latest.json";
const DOCK_SESSIONS = "/var/usage-dock-sessions";
const PANEL_SESSIONS = "/var/usage-panel-sessions";
const DOCK_INSTANCE = "dock";
const PANEL_BINARY = "/opt/usagebar";
const DOCK_BINARY = "/opt/usagebar-dock";
const OPEN_MS = 111;
const ALL_MS = 222;

let Usage;

before(async () => {
  host.installGlobals();
  Usage = await loadDefault(usageMain, host);
});

beforeEach(() => {
  host.reset();
  host.installGlobals();
  host.files.set(LOCAL_JSON, JSON.stringify({ binary: PANEL_BINARY, configDir: "/opt/agent-usage" }));
});

afterEach(() => host.restoreGlobals());

function report(filter, extra = {}) {
  return {
    version: 1,
    generatedAtMs: extra.generatedAtMs ?? (filter === "all" ? ALL_MS : OPEN_MS),
    filter,
    limitPercent: "remaining",
    emptyMessage: filter === "all" ? "(no usage data yet)" : "(no agent panes open)",
    providers: [],
    apiUsage: [],
    lowCachePanes: [],
    watchDirs: extra.watchDirs ?? [],
    watchFiles: extra.watchFiles ?? [],
  };
}

test("the panel runs a Windows usagebar.exe with --config-dir instead of /usr/bin/env", async () => {
  const binary = "C:/Users/user-1/.local/bin/usagebar.exe", configDir = "C:/Users/user-1/.config/agent-usage";
  host.files.set(LOCAL_JSON, JSON.stringify({ binary, configDir }));
  const view = new Usage();
  view.init({}, host.cx);
  await flush();
  const [collect] = host.pending("collect");
  assert.ok(collect, `init collect missing: ${host.debug()}`);
  assert.equal(collect.raw.command, binary);
  assert.deepEqual(collect.raw.args.slice(0, 3), ["--config-dir", configDir, "collect"]);
  assert.equal(collect.env.HERDR_PLUGIN_CONFIG_DIR, configDir);
});

async function startOpenCollect({ layoutInstance, UsageView = Usage } = {}) {
  const view = new UsageView();
  host.props = layoutInstance === undefined ? {} : { layoutInstance };
  view.init({}, host.cx);
  await flush();
  const [collect] = host.pending("collect");
  assert.ok(collect, `init did not start an open-panes collect: ${host.debug()}`);
  assert.equal(collect.args.includes("--all"), false, "the in-flight collect must stay the original open-panes request");
  return { view, collect };
}

function publishedOpen(view) {
  return view.report?.filter === "open-panes" || view.report?.generatedAtMs === OPEN_MS;
}

test("a slow open-panes collect is not published after switching to All", async () => {
  const { view, collect } = await startOpenCollect();
  view.setFilter(true, host.cx);
  assert.equal(view.all, true);
  collect.settle(jsonResult(report("open-panes", { generatedAtMs: OPEN_MS, watchDirs: [STALE_DIR] })));
  await flush();
  assert.equal(publishedOpen(view), false, "the open-panes result must not flash after All is selected");
  assert.equal(view.error, null);
});

test("switching to All while collecting queues one All collect immediately", async () => {
  const { view, collect } = await startOpenCollect();
  const started = host.now;
  view.setFilter(true, host.cx);
  assert.equal(host.pending("collect").length, 1, "the in-flight collect must not be joined by a parallel one");
  collect.settle(jsonResult(report("open-panes", { generatedAtMs: OPEN_MS })));
  await flush();
  assert.equal(host.now, started, "the queued collect must not wait for the 15s timer");
  const follow = host.pending("collect");
  assert.equal(follow.length, 1, `All must be collected as soon as the open-panes collect finishes: ${host.debug()}`);
  assert.ok(follow[0].args.includes("--all"));
  assert.equal(publishedOpen(view), false);
  follow[0].settle(jsonResult(report("all", { generatedAtMs: ALL_MS })));
  await flush();
  assert.equal(view.report?.filter, "all");
  assert.equal(view.report?.generatedAtMs, ALL_MS);
});

test("a failed open-panes collect is not published after switching to All", async () => {
  const { view, collect } = await startOpenCollect();
  view.setFilter(true, host.cx);
  collect.settle({ code: 1, stdout: "", stderr: "collect failed" });
  await flush();
  assert.equal(view.error, null, "a stale failure must not replace the panel error");
  assert.equal(publishedOpen(view), false);
  const follow = host.pending("collect");
  assert.equal(follow.length, 1, `All must still be queued after the stale failure: ${host.debug()}`);
  assert.ok(follow[0].args.includes("--all"));
});

test("a stale open-panes completion does not register that report's watches", async () => {
  const { view, collect } = await startOpenCollect();
  view.setFilter(true, host.cx);
  collect.settle(jsonResult(report("open-panes", {
    generatedAtMs: OPEN_MS,
    watchDirs: [STALE_DIR],
    watchFiles: [`${STALE_DIR}/claude-limits-latest.json`],
  })));
  await flush();
  assert.equal(host.watched.has(STALE_DIR), false, "stale completion must not arm watches for the old filter");
});

test("the queued All collect publishes and watches only the All report", async () => {
  const { view, collect } = await startOpenCollect();
  view.setFilter(true, host.cx);
  collect.settle(jsonResult(report("open-panes", { generatedAtMs: OPEN_MS, watchDirs: [STALE_DIR] })));
  await flush();
  const [all] = host.pending("collect");
  assert.ok(all, `queued All collect missing: ${host.debug()}`);
  host.files.set(ALL_CACHE, "v1");
  all.settle(jsonResult(report("all", {
    generatedAtMs: ALL_MS,
    watchDirs: [ALL_SESSIONS],
    watchFiles: [ALL_CACHE],
  })));
  await flush();
  assert.equal(view.report?.filter, "all");
  assert.equal(host.watched.has(STALE_DIR), false);
  assert.equal(host.watched.has(ALL_SESSIONS), true, "All watchDirs must be armed from the matching report");
  assert.equal(host.watched.has(parentDir(ALL_CACHE)), true, "All watchFiles parents must be armed from the matching report");
});

test("rapid filter toggles coalesce to one collect for the latest filter", async () => {
  const { view, collect } = await startOpenCollect();
  view.setFilter(true, host.cx);
  view.setFilter(false, host.cx);
  view.setFilter(true, host.cx);
  assert.equal(host.pending("collect").length, 1, "toggles while busy must not start parallel collects");
  collect.settle(jsonResult(report("open-panes", { generatedAtMs: OPEN_MS })));
  await flush();
  assert.equal(publishedOpen(view), false);
  const follow = host.pending("collect");
  assert.equal(follow.length, 1, `three toggles must coalesce to one rerun: ${host.debug()}`);
  assert.ok(follow[0].args.includes("--all"), "the coalesced rerun must use the latest filter");
  view.setFilter(false, host.cx);
  follow[0].settle(jsonResult(report("all", { generatedAtMs: ALL_MS })));
  await flush();
  assert.notEqual(view.report?.filter, "all", "the in-flight All result is stale once Open panes is selected again");
  const again = host.pending("collect");
  assert.equal(again.length, 1, "a toggle during the queued collect must queue exactly one more rerun");
  assert.equal(again[0].args.includes("--all"), false);
});

test("rapid toggles back to open panes coalesce to one open collect", async () => {
  const { view, collect } = await startOpenCollect();
  view.setFilter(true, host.cx);
  view.setFilter(false, host.cx);
  collect.settle(jsonResult(report("open-panes", { generatedAtMs: OPEN_MS })));
  await flush();
  assert.equal(publishedOpen(view), false, "toggling away and back must not publish the pre-toggle collect");
  const follow = host.pending("collect");
  assert.equal(follow.length, 1, `latest open-panes selection must still rerun: ${host.debug()}`);
  assert.equal(follow[0].args.includes("--all"), false);
});

test("setFilter notifies the UI while a refresh is in flight", async () => {
  const { view } = await startOpenCollect();
  const before = host.uiNotifies;
  view.setFilter(true, host.cx);
  assert.ok(host.uiNotifies > before, "setFilter must repaint All even though the open-panes collect is still running");
});

test("a slow same-filter collect that spans two 15s ticks still publishes", async () => {
  host.layout = layoutWith({ panelHidden: false, active: "usage" });
  const view = new Usage();
  view.init({}, host.cx);
  await flush();
  const first = host.pending("collect")[0];
  assert.ok(first, `init collect missing: ${host.debug()}`);
  await host.advance(VISIBLE_MS);
  assert.equal(host.pending("collect").length, 1, "the visible timer must queue, not run beside the in-flight collect");
  first.settle(jsonResult(report("open-panes", { generatedAtMs: 1 })));
  await flush();
  assert.equal(view.report?.filter, "open-panes", "a same-filter result must publish even if the 15s timer fired");
  assert.equal(view.report?.generatedAtMs, 1);
  const second = host.pending("collect")[0];
  assert.ok(second, `the timer must queue one follow-up: ${host.debug()}`);
  await host.advance(VISIBLE_MS);
  assert.equal(host.pending("collect").length, 1);
  second.settle(jsonResult(report("open-panes", { generatedAtMs: 2 })));
  await flush();
  assert.equal(view.report?.generatedAtMs, 2, "the next slow collect must publish too, not starve");
  assert.equal(host.pending("collect").length, 1, "a later tick still queues exactly one follow-up");
});

test("submitting a new interval saves it and replaces visible polling", async () => {
  host.layout = layoutWith({ panelHidden: false, active: "usage" });
  const { view, collect } = await startOpenCollect();
  collect.settle(jsonResult(report("open-panes")));
  await flush();

  await host.advance(4000);
  assert.ok(texts(view.render(host.cx)).includes("Every 15s"));
  assert.equal(elementWithId(view.render(host.cx), "refresh-editor"), undefined);
  click(view, "edit-refresh-interval");
  await host.advance(0);
  const input = host.inputs.at(-1);
  assert.equal(input.value(), "15");
  assert.equal(input.focused, true);
  assert.deepEqual(input.selected_range(), { start: 0, end: 2 });
  input.type("7");
  assert.equal(host.storage.getItem("refresh-seconds"), null);
  click(view, "save-refresh-interval");
  assert.equal(host.storage.getItem("refresh-seconds"), "7");
  assert.equal(input.focused, false);
  assert.equal(elementWithId(view.render(host.cx), "refresh-editor"), undefined);
  assert.ok(texts(view.render(host.cx)).includes("✓ Saved · 7s"));

  await host.advance(2500);
  assert.ok(texts(view.render(host.cx)).includes("Every 7s"));
  await host.advance(4499);
  assert.equal(host.count("collect"), 1);
  await host.advance(1);
  const [refresh] = host.pending("collect");
  assert.ok(refresh, "the new poll is due seven seconds after applying it");
  refresh.settle(jsonResult(report("open-panes")));
  await flush();
  await host.advance(4000);
  assert.equal(host.count("collect"), 2, "the original 15-second timer was cancelled");
});

test("a saved interval loads without changing the hidden poll", async () => {
  host.storage.setItem("refresh-seconds", "5");
  const { collect } = await startOpenCollect();
  assert.equal(host.inputs.at(-1).value(), "5");
  collect.settle(jsonResult(report("open-panes")));
  await flush();

  await host.advance(59999);
  assert.equal(host.count("collect"), 1);
  await host.advance(1);
  assert.equal(host.count("collect"), 2);
});

for (const stored of ["-1", "4"]) {
  test(`an invalid stored interval (${stored}) uses the default poll`, async () => {
    host.layout = layoutWith({ panelHidden: false, active: "usage" });
    host.storage.setItem("refresh-seconds", stored);
    const { view, collect } = await startOpenCollect();
    assert.ok(texts(view.render(host.cx)).includes("Every 15s"));
    collect.settle(jsonResult(report("open-panes")));
    await flush();
    await host.advance(VISIBLE_MS - 1);
    assert.equal(host.count("collect"), 1);
    await host.advance(1);
    assert.equal(host.count("collect"), 2, "a collect starts at the default 15s");
  });
}

test("an invalid interval leaves the saved cadence in place", async () => {
  host.layout = layoutWith({ panelHidden: false, active: "usage" });
  host.storage.setItem("refresh-seconds", "6");
  const { view, collect } = await startOpenCollect();
  collect.settle(jsonResult(report("open-panes")));
  await flush();

  const input = host.inputs.at(-1);
  click(view, "edit-refresh-interval");
  input.type("4");
  input.submit();
  assert.equal(host.storage.getItem("refresh-seconds"), "6");
  assert.ok(texts(view.render(host.cx)).includes("Enter whole seconds (5 or more)."));
  click(view, "cancel-refresh-interval");
  assert.equal(elementWithId(view.render(host.cx), "refresh-editor"), undefined);
  await host.advance(6000);
  assert.equal(host.count("collect"), 2);
});

test("reopening the editor restores the saved interval, and Enter saves", async () => {
  host.storage.setItem("refresh-seconds", "12");
  const { view } = await startOpenCollect();
  const input = host.inputs.at(-1);
  click(view, "edit-refresh-interval");
  input.type("30");
  click(view, "cancel-refresh-interval");
  click(view, "edit-refresh-interval");
  assert.equal(input.value(), "12");
  input.type("18");
  input.submit();
  assert.equal(host.storage.getItem("refresh-seconds"), "18");
  assert.ok(texts(view.render(host.cx)).includes("✓ Saved · 18s"));
});

test("Escape discards edits and restores the manual refresh shortcut", async () => {
  const { view, collect } = await startOpenCollect();
  collect.settle(jsonResult(report("open-panes")));
  await flush();

  const press = (key) => view.render(host.cx).attrs.on_key_down({ key }, host.cx);
  click(view, "edit-refresh-interval");
  host.inputs.at(-1).type("600");
  press("r");
  await flush();
  assert.equal(host.count("collect"), 1);
  assert.equal(view.handle.focusCount, 0);
  press("escape");
  assert.equal(view.handle.focusCount, 1, "Escape returns focus to the panel");
  assert.equal(elementWithId(view.render(host.cx), "refresh-editor"), undefined);
  assert.equal(host.storage.getItem("refresh-seconds"), null);
  assert.ok(texts(view.render(host.cx)).includes("Every 15s"));
  press("r");
  await flush();
  assert.equal(host.count("collect"), 2);
});

test("saving works on a host whose InputState has no blur", async () => {
  const { view, collect } = await startOpenCollect();
  collect.settle(jsonResult(report("open-panes")));
  await flush();

  const input = host.inputs.at(-1);
  delete input.blur;
  click(view, "edit-refresh-interval");
  input.type("20");
  const notifies = host.uiNotifies;
  click(view, "save-refresh-interval");
  assert.equal(host.storage.getItem("refresh-seconds"), "20");
  assert.equal(elementWithId(view.render(host.cx), "refresh-editor"), undefined);
  assert.ok(host.uiNotifies > notifies, "the panel asks for a redraw");
  assert.equal(view.handle.focusCount, 1, "the panel handle is focused");
});

const SHOWN = () => layoutWith({ panelHidden: false, active: "usage" });
const HIDDEN = () => layoutWith({ panelHidden: true, active: "usage" });
const HIDDEN_MS = 60_000;

// Starts a watched panel with a saved interval; every later collect resolves at once.
async function startWithInterval(seconds, layout) {
  host.layout = layout;
  host.storage.setItem("refresh-seconds", String(seconds));
  const view = await startWatchedUsage();
  host.autoResolve = jsonResult(report("open-panes", { watchDirs: [DOCK_SESSIONS] }));
  return view;
}

test("a watch change seen while hidden is collected at the next 60s tick even if the panel is shown before it", async () => {
  await startWithInterval(600, HIDDEN());
  await host.advance(10_000);
  host.emitWatch(DOCK_SESSIONS);
  await flush();
  assert.equal(host.count("collect"), 1, "a hidden watch event does not collect at once");
  await host.advance(40_000);
  host.layout = SHOWN();
  await host.advance(HIDDEN_MS - 50_000 - 1);
  assert.equal(host.count("collect"), 1);
  await host.advance(1);
  assert.equal(host.count("collect"), 2, "the owed refresh is collected at t=60s");
  await host.advance(HIDDEN_MS);
  assert.equal(host.count("collect"), 2, "the debt is paid once");
});

test("a long-interval tick lost while hidden is made up at the next 60s tick", async () => {
  const view = await startWithInterval(15, SHOWN());
  // Saving through the editor at t=7s restarts the visible timer out of phase with the 60s one.
  await host.advance(7000);
  click(view, "edit-refresh-interval");
  host.inputs.at(-1).type("300");
  click(view, "save-refresh-interval");
  assert.equal(host.storage.getItem("refresh-seconds"), "300");
  // The visible tick is due at t=307s; the 60s ticks at 300s and 360s.
  await host.advance(299_000);
  assert.equal(host.count("collect"), 1, "a shown panel collects neither at 60s ticks nor before 307s");
  host.layout = HIDDEN();
  await host.advance(1000);
  host.layout = SHOWN();
  await host.advance(HIDDEN_MS - 7000 - 1);
  assert.equal(host.count("collect"), 1);
  await host.advance(1);
  assert.equal(host.count("collect"), 2, "the tick lost at 307s is made up at 360s, not at 607s");
  await host.advance(HIDDEN_MS);
  assert.equal(host.count("collect"), 2, "the debt is paid once");
});

test("a saved interval of 120s collects every 120s on a shown panel, not every 60s", async () => {
  await startWithInterval(120, SHOWN());
  const counts = [];
  for (let t = 60; t <= 240; t += 60) {
    await host.advance(HIDDEN_MS);
    counts.push(host.count("collect"));
  }
  assert.deepEqual(counts, [1, 2, 2, 3], "collects at 120s and 240s only");
});

test("a watch change seen while hidden and collecting is still owed when that collect ends", async () => {
  await startWithInterval(600, HIDDEN());
  host.autoResolve = false;
  await host.advance(HIDDEN_MS);
  const [running] = host.pending("collect");
  assert.ok(running, "the hidden 60s tick starts a collect");
  host.emitWatch(DOCK_SESSIONS);
  await flush();
  running.settle(jsonResult(report("open-panes", { watchDirs: [DOCK_SESSIONS] })));
  await flush();
  host.layout = SHOWN();
  await host.advance(HIDDEN_MS - 1);
  assert.equal(host.count("collect"), 2);
  await host.advance(1);
  assert.equal(host.count("collect"), 3, "that collect may have read old data, so one more runs at t=120s");
});

test("a visible tick lost while hidden and collecting owes nothing", async () => {
  host.layout = SHOWN();
  host.storage.setItem("refresh-seconds", "50");
  const { collect } = await startOpenCollect();
  await host.advance(49_000);
  host.layout = HIDDEN();
  await host.advance(1000);
  collect.settle(jsonResult(report("open-panes")));
  await flush();
  host.layout = SHOWN();
  await host.advance(HIDDEN_MS - 50_000);
  assert.equal(host.count("collect"), 1, "the running collect covered the 50s tick");
});

function usageBlock(id, layoutInstance, hidden = false) {
  const props = layoutInstance === undefined ? {} : { props: { layoutInstance } };
  return { id, type: "block", hidden, content: { mod: "agent-usage", ...props } };
}

test("the standalone usage dock follows its own visibility, not Files or Changes", async () => {
  const dock = usageBlock("usage-column", DOCK_INSTANCE, true);
  host.layout = layoutWith({ panelHidden: false, active: "changes" });
  host.layout.children.push(dock);
  const { collect: initial } = await startOpenCollect({ layoutInstance: DOCK_INSTANCE });
  initial.settle(jsonResult(report("open-panes")));
  await flush();

  await host.advance(VISIBLE_MS);
  assert.equal(host.pending("collect").length, 0);

  dock.hidden = false;
  await host.advance(VISIBLE_MS);
  const [collect] = host.pending("collect");
  assert.ok(collect, "opening Usage must refresh even with Changes selected");
  collect.settle(jsonResult(report("open-panes")));
  await flush();

  dock.hidden = true;
  await host.advance(VISIBLE_MS);
  assert.equal(host.pending("collect").length, 0);
});

async function startWatchedUsage({ dir = DOCK_SESSIONS, ...options } = {}) {
  const { view, collect } = await startOpenCollect(options);
  collect.settle(jsonResult(report("open-panes", { watchDirs: [dir] })));
  await flush();
  return view;
}

async function assertUsageFastRefresh(visible) {
  const before = host.count("collect");
  host.emitWatch(DOCK_SESSIONS);
  await flush();
  const afterWatch = before + Number(visible);
  assert.equal(host.count("collect"), afterWatch, `watch collect when Usage is ${visible ? "shown" : "hidden"}`);
  await host.advance(VISIBLE_MS);
  assert.equal(host.count("collect"), afterWatch + Number(visible), `15s collect when Usage is ${visible ? "shown" : "hidden"}`);
}

test("hiding and showing a standalone Usage ancestor pauses and resumes watch and 15s collects", async () => {
  host.layout.children = [{
    id: "dock-column", type: "column", children: [usageBlock("usage-dock")],
  }];
  await startWatchedUsage();
  host.autoResolve = jsonResult(report("open-panes"));

  host.run("layout.hide", { id: "dock-column" });
  await assertUsageFastRefresh(false);
  host.run("layout.show", { id: "dock-column" });
  await assertUsageFastRefresh(true);
});

test("selecting away from and back to a custom stack child pauses and resumes Usage watch and 15s collects", async () => {
  host.layout.children = [{
    id: "dock-stack", type: "stack", active: "dock-body", children: [
      { id: "dock-body", type: "column", children: [usageBlock("usage-dock")] },
      { id: "dock-files", type: "block", content: { mod: "files" } },
    ],
  }];
  await startWatchedUsage();
  host.autoResolve = jsonResult(report("open-panes"));

  host.run("layout.select", { stack: "dock-stack", child: "dock-files" });
  await assertUsageFastRefresh(false);
  host.run("layout.select", { stack: "dock-stack", child: "dock-body" });
  await assertUsageFastRefresh(true);
});

test("a hidden standalone Usage dock does not pause a visible Usage panel", async () => {
  host.layout = layoutWith({ active: "usage" });
  host.layout.children.push(usageBlock("usage-dock", DOCK_INSTANCE, true));
  await startWatchedUsage();
  host.autoResolve = jsonResult(report("open-panes"));

  await assertUsageFastRefresh(true);
});

for (const [selection, active] of [["absent", undefined], ["hidden", "dock-files"]]) {
  test(`the 15s timer follows the stack fallback when the active child is ${selection}`, async () => {
    host.layout.children = [{
      id: "dock-stack", type: "stack", active, children: [
        { id: "dock-files", type: "block", hidden: true, content: { mod: "files" } },
        usageBlock("usage-dock"),
        { id: "dock-changes", type: "block", content: { mod: "changes" } },
      ],
    }];
    const { collect } = await startOpenCollect();
    collect.settle(jsonResult(report("open-panes")));
    await flush();

    await host.advance(VISIBLE_MS);
    assert.equal(host.count("collect"), 2, "the first nonhidden stack child is the visible Usage dock");
  });
}

test("the stack fallback does not refresh Usage behind an earlier nonhidden child", async () => {
  host.layout.children = [{
    id: "dock-stack", type: "stack", active: "missing", children: [
      { id: "dock-files", type: "block", content: { mod: "files" } },
      usageBlock("usage-dock"),
    ],
  }];
  await startWatchedUsage();
  host.autoResolve = jsonResult(report("open-panes"));

  await assertUsageFastRefresh(false);
});

test("layout options reveal a saved hidden Usage ancestor and the later choice can hide it", async () => {
  host.layout.children = [{
    id: "dock-column", type: "column", hidden: true, children: [usageBlock("usage-dock")],
  }];
  host.layout.options = {
    dock: { kind: "switch", label: "Show dock", default: false, set: { on: { "dock-column": { hidden: false } } } },
    detail: {
      kind: "choice", label: "Detail", default: "follow",
      choices: [{ value: "follow", label: "Follow switch" }, { value: "hide", label: "Hide dock" }],
      set: { hide: { "dock-column": { hidden: true } } },
    },
  };
  await startWatchedUsage();
  host.autoResolve = jsonResult(report("open-panes"));

  await assertUsageFastRefresh(false);
  host.layoutOptionValues = { detail: "follow", dock: true };
  await assertUsageFastRefresh(true);
  host.layoutOptionValues = { detail: "hide", dock: true };
  await assertUsageFastRefresh(false);
});

test("layout options change the stack fallback when they hide or reveal the selected child", async () => {
  host.layout.children = [{
    id: "dock-stack", type: "stack", active: "dock-files", children: [
      usageBlock("usage-dock"),
      { id: "dock-files", type: "block", content: { mod: "files" } },
    ],
  }];
  host.layout.options = {
    focus: {
      kind: "switch", label: "Focus Usage", default: false,
      set: { on: { "dock-files": { hidden: true } }, off: { "dock-files": { hidden: false } } },
    },
  };
  await startWatchedUsage();
  host.autoResolve = jsonResult(report("open-panes"));

  host.layoutOptionValues = { focus: true };
  await assertUsageFastRefresh(true);
  host.layoutOptionValues = { focus: false };
  await assertUsageFastRefresh(false);
});

test("a legacy host without layoutOptions still refreshes using the raw layout", async () => {
  host.layout = layoutWith({ active: "usage" });
  host.layout.options = {
    dock: { kind: "switch", label: "Hide panel", default: false, set: { on: { panel: { hidden: true } } } },
  };
  host.layoutOptionValues = { dock: true };
  const LegacyUsage = await loadDefault(usageMain, host, { legacy: true });
  await startWatchedUsage({ UsageView: LegacyUsage });
  host.autoResolve = jsonResult(report("open-panes"));

  await assertUsageFastRefresh(true);
});

async function startUsageCopies(panelInstance, dockInstance) {
  const panel = await startWatchedUsage({ dir: PANEL_SESSIONS, layoutInstance: panelInstance });
  host.files.set(LOCAL_JSON, JSON.stringify({ binary: DOCK_BINARY, configDir: "/opt/agent-usage" }));
  const dock = await startWatchedUsage({ layoutInstance: dockInstance });
  host.autoResolve = jsonResult(report("open-panes"));
  return [panel, dock];
}

function copyCollects() {
  return [PANEL_BINARY, DOCK_BINARY].map((binary) =>
    host.calls.filter((call) => call.sub === "collect" && call.binary === binary).length);
}

test("only the visible Usage copy collects on watch and at the next 15s tick after each swap", async () => {
  host.layout = layoutWith({ active: "usage" });
  host.layout.children.push(usageBlock("usage-dock", DOCK_INSTANCE));
  await startUsageCopies(undefined, DOCK_INSTANCE);
  assert.deepEqual(copyCollects(), [1, 1], "both copies collect on mount");

  host.run("layout.hide", { id: "panel" });
  host.emitWatch(PANEL_SESSIONS);
  host.emitWatch(DOCK_SESSIONS);
  await flush();
  assert.deepEqual(copyCollects(), [1, 2], "only the visible standalone dock collects from its watch");
  await host.advance(VISIBLE_MS);
  assert.deepEqual(copyCollects(), [1, 3], "only the visible standalone dock collects at 15s");

  host.emitWatch(DOCK_SESSIONS);
  await flush();
  assert.deepEqual(copyCollects(), [1, 4], "the dock still collects while visible");
  host.emitWatch(DOCK_SESSIONS);
  await flush();
  assert.deepEqual(copyCollects(), [1, 4], "the next watch event is held inside the debounce window");

  host.run("layout.hide", { id: "usage-dock" });
  host.run("layout.show", { id: "panel" });
  await host.advance(DEBOUNCE_MS);
  assert.deepEqual(copyCollects(), [1, 4], "the dock's trailing watch does not collect with only the panel visible");
  host.emitWatch(DOCK_SESSIONS);
  host.emitWatch(PANEL_SESSIONS);
  await flush();
  assert.deepEqual(copyCollects(), [2, 4], "only the now-visible panel collects from its watch");
  await host.advance(VISIBLE_MS - DEBOUNCE_MS);
  assert.deepEqual(copyCollects(), [3, 4], "only the now-visible panel collects at the next 15s tick");
});

for (const [description, key] of [["unkeyed blocks", undefined], ["duplicate keys", DOCK_INSTANCE]]) {
  test(`Usage copies with ${description} keep initial and manual collects and the 60s cadence`, async () => {
    host.layout.children = [usageBlock("usage", key), usageBlock("usage-dock", key, true)];
    const copies = await startUsageCopies(key, key);
    assert.deepEqual(copyCollects(), [1, 1], "both copies collect on mount despite ambiguity");
    host.emitWatch(PANEL_SESSIONS);
    host.emitWatch(DOCK_SESSIONS);
    await flush();
    assert.deepEqual(copyCollects(), [1, 1], "neither ambiguous copy collects from its watch");

    for (const view of copies) view.render(host.cx).attrs.on_key_down({ key: "r" }, host.cx);
    await flush();
    assert.deepEqual(copyCollects(), [2, 2], "manual Refresh still works for both copies");
    for (let tick = 1; tick < 4; tick++) {
      await host.advance(VISIBLE_MS);
      assert.deepEqual(copyCollects(), [2, 2], `no fast collect on tick ${tick}`);
    }
    await host.advance(VISIBLE_MS);
    assert.deepEqual(copyCollects(), [3, 3], "both copies still collect at 60s");
  });
}

test("the usage panel does not call notify --json", async () => {
  const view = new Usage();
  view.init({}, host.cx);
  await flush();
  const [collect] = host.pending("collect");
  assert.ok(collect, `init collect missing: ${host.debug()}`);
  collect.settle(jsonResult(report("open-panes")));
  await flush();
  await host.advance(60000);
  assert.equal(host.count("notify"), 0, "toast polling belongs to tabs; the panel must not schedule notify --json");
});

function texts(tree) {
  if (typeof tree === "string") return [tree];
  return tree?.elements?.flatMap(texts) ?? [];
}

function elementWithId(tree, id) {
  if (tree?.attrs?.id === id) return tree;
  for (const child of tree?.elements ?? []) {
    const match = elementWithId(child, id);
    if (match) return match;
  }
}

function click(view, id) {
  const element = elementWithId(view.render(host.cx), id);
  assert.ok(element, `missing control ${id}`);
  element.attrs.on_click({}, host.cx);
}

async function renderCodex(overrides = {}) {
  const home = `${HOME}/.codex`;
  const codex = {
    providerId: "codex", family: "codex", label: "Codex", home, identity: home,
    status: "stale", source: "codex rollout", staleMinutes: 30, fetchedAtMs: host.now - 30 * 60_000,
    windows: [{ tag: "5h", band: "high", barFill: 0.73, displayPercent: 73, resetIn: "2h 14m" }],
    ...overrides,
  };
  const { view, collect } = await startOpenCollect();
  collect.settle(jsonResult({ ...report("open-panes"), providers: [codex] }));
  await flush();
  return texts(view.render(host.cx));
}

test("the Full panel separates the current Codex login from an older quota reading", async () => {
  const rendered = await renderCodex({ currentLoginEmail: "new-login@example.test" });
  assert.ok(rendered.includes("~/.codex"));
  assert.ok(rendered.includes("73% left"));
  assert.deepEqual(rendered.filter((text) => text.includes("new-login@example.test")), [
    "Current login: new-login@example.test · not used to match quota",
  ]);
});

test("the Full panel shows the current login even with no quota data", async () => {
  const rendered = await renderCodex({ status: "no-data", windows: [], currentLoginEmail: "new-login@example.test" });
  assert.ok(rendered.some((text) => text.startsWith("No usage yet")));
  assert.ok(rendered.includes("Current login: new-login@example.test"));
});

test("the Full panel omits the login note when the report has no login email", async () => {
  const rendered = await renderCodex();
  assert.ok(rendered.includes("~/.codex"));
  assert.ok(rendered.includes("73% left"));
  assert.ok(!rendered.some((text) => text.includes("Current login:")));
});

const deepseek = (over = {}) => ({
  backendId: "deepseek",
  label: "DeepSeek",
  hasCost: true,
  windows: [{ tag: "24h", tokensText: "332k", tokens: 332000, costText: "$0.02", costUsd: 0.02 }],
  models: [{ modelId: "deepseek-chat", tokensText: "332k", tokens: 332000, costUsd: 0.02 }],
  paneActivity: { tag: "24h", panes: [{ label: "api", shareText: "33.3", sharePercent: 33.333 }] },
  ...over,
});

async function renderReport(body, { compact = false, showPaneShare = false } = {}) {
  const { view, collect } = await startOpenCollect();
  collect.settle(jsonResult({ ...report("open-panes"), ...body }));
  await flush();
  if (showPaneShare) view.paths.showPaneShare = true;
  if (compact) view.setCompact(true, host.cx);
  return texts(view.render(host.cx));
}

test("displayGroups render in order and keep a folded profile label", async () => {
  const rendered = await renderReport({
    providers: [
      { providerId: "codex", family: "codex", label: "personal", profileLabel: "personal", identity: "/home/user-1/.codex", status: "ok", windows: [], source: "none", fetchedAtMs: 0 },
      { providerId: "codex-2", family: "codex", label: "work", profileLabel: "work", status: "ok", windows: [], source: "none", fetchedAtMs: 0 },
      { providerId: "zzz", family: "zzz", label: "desk", profileLabel: "desk", status: "no-data", windows: [], home: "/home/user-1/.zzz", source: "none", fetchedAtMs: 0 },
    ],
    displayGroups: [
      { family: "zzz", label: "Zed", members: [{ index: 2, alsoIn: [] }] },
      { family: "codex", label: "Codex", members: [{ index: 0, alsoIn: ["work"] }] },
    ],
  });
  const zed = rendered.indexOf("Zed");
  const codex = rendered.indexOf("Codex");
  assert.ok(zed >= 0 && codex > zed, `unknown family title stays first: ${rendered.join(" | ")}`);
  assert.ok(rendered.includes("~/.codex · also work"));
  assert.ok(rendered.includes("No usage yet · updates when Zed runs in ~/.zzz"));
  assert.equal(rendered.filter((text) => text === "work").length, 0);
});

test("an empty displayGroups list does not regroup providers", async () => {
  const rendered = await renderReport({
    emptyMessage: "(no agent panes open)",
    providers: [{ providerId: "codex", family: "codex", label: "Codex", status: "ok", windows: [], source: "none", fetchedAtMs: 0 }],
    displayGroups: [],
  });
  assert.ok(rendered.includes("No agent panes open"));
  assert.ok(!rendered.includes("Codex"));
});

const LONG_TOKENS = "9007199254740993";
const LONG_COST = "0.02000000000000000041";

function nodesMatching(rendered, re) {
  return rendered.filter((text) => re.test(String(text)));
}

test("Full and Compact show pay-as-you-go after subscriptions, with and without cost", async () => {
  const providers = [{
    providerId: "codex", family: "codex", label: "Codex", status: "ok", source: "none", fetchedAtMs: 0,
    windows: [{ tag: "5h", band: "high", barFill: 0.5, displayPercent: 50, resetIn: "1h" }],
  }];
  const apiUsage = [
    deepseek({
      windows: [
        { tag: "24h", tokensText: "332k", tokens: 332000, costText: "$0.02", costUsd: 0.02 },
        { tag: "7d", tokensText: "1.5m", tokens: 1500000, costText: "$1.25", costUsd: 1.25 },
        { tag: "30d", tokens: LONG_TOKENS, costUsd: LONG_COST },
      ],
    }),
    deepseek({ backendId: "ollama", label: "Ollama", hasCost: false, paneActivity: null, windows: [{ tag: "24h", tokensText: "9k", tokens: 9000, costText: "$1.00", costUsd: 1 }], models: [{ modelId: "llama", tokens: 15 }] }),
  ];
  for (const compact of [false, true]) {
    const rendered = await renderReport({ providers, apiUsage, lowCachePanes: [{ label: "Task A", hitPercent: 35 }] }, { compact, showPaneShare: true });
    const codexAt = rendered.indexOf("Codex");
    const deepAt = rendered.indexOf("DeepSeek");
    const ollamaAt = rendered.indexOf("Ollama");
    assert.ok(codexAt >= 0 && deepAt > codexAt && ollamaAt > deepAt, `order ${compact}: ${rendered.join(" | ")}`);
    for (const value of ["DeepSeek", "24h", "7d", "30d", "332k", "$0.02", "1.5m", "$1.25", LONG_TOKENS, LONG_COST, "9k"]) {
      assert.ok(rendered.some((text) => String(text).includes(value)), `${value} missing (${compact}): ${rendered.join(" | ")}`);
    }
    assert.ok(rendered.includes(LONG_TOKENS), "raw token fallback must stay intact");
    assert.ok(!rendered.some((text) => String(text).includes(LONG_TOKENS) && String(text) !== LONG_TOKENS));
    assert.ok(!rendered.includes("$1.00"));
    assert.ok(rendered.includes("⚠ low cache performance: Task A 35.0%"));
    if (compact) {
      assert.deepEqual(nodesMatching(rendered, /^(?:deepseek-chat|llama)\s/), []);
      assert.deepEqual(nodesMatching(rendered, /api\s+\S*%|33\.3%/), []);
    } else {
      assert.deepEqual(nodesMatching(rendered, /^deepseek-chat 332k$/), ["deepseek-chat 332k"]);
      assert.deepEqual(nodesMatching(rendered, /^llama 15$/), ["llama 15"]);
      assert.deepEqual(nodesMatching(rendered, /^api 33\.3%$/), ["api 33.3%"]);
    }
  }
});

test("a pay-as-you-go-only report is not an empty panel", async () => {
  const rendered = await renderReport({
    emptyMessage: "(no agent panes open)",
    providers: [],
    displayGroups: [],
    apiUsage: [deepseek({ hasCost: false, windows: [{ tag: "5h", tokens: 40, costUsd: 3 }] })],
  });
  assert.ok(rendered.includes("DeepSeek"));
  assert.ok(rendered.includes("40"));
  assert.equal(rendered.filter((text) => text === "3").length, 0);
  assert.ok(!rendered.includes("No agent panes open"));
});

test("Full shows primary and folded profile shares; Compact and a hidden share do not", async () => {
  const third = 1 / 3;
  const twoThirds = 2 / 3;
  const providers = [
    {
      providerId: "codex", family: "codex", label: "Codex", profileLabel: "personal", identity: "user@example",
      status: "ok", windows: [], source: "none", fetchedAtMs: 0,
      paneActivity: { tag: "5h", panes: [{ label: "api", shareText: "33.3", sharePercent: 33.333 }, { label: "web", sharePercent: 10 }] },
    },
    {
      providerId: "codex-2", family: "codex", label: "Codex", profileLabel: "", accountLabel: "work",
      status: "ok", windows: [], source: "none", fetchedAtMs: 0,
      paneActivity: { tag: "24h", panes: [{ label: "cli", sharePercent: twoThirds }] },
    },
    {
      providerId: "codex-3", family: "codex", label: "", profileLabel: "", accountLabel: "",
      status: "ok", windows: [], source: "none", fetchedAtMs: 0,
      paneActivity: { tag: "7d", panes: [{ label: "ide", sharePercent: third }] },
    },
  ];
  const body = {
    providers,
    displayGroups: [{
      family: "codex",
      label: "Codex",
      members: [{ index: 0, alsoIn: ["ignored"], alsoInIndices: [1, 2] }],
    }],
  };
  const primaryText = "api 33.3% · web 10%";
  const workText = `cli ${twoThirds}%`;
  const bareText = `ide ${third}%`;
  for (const compact of [false, true]) {
    for (const showPaneShare of [false, true]) {
      const rendered = await renderReport(body, { compact, showPaneShare });
      const show = !compact && showPaneShare;
      assert.equal(rendered.includes(primaryText), show, `primary ${compact} ${showPaneShare}`);
      assert.equal(rendered.includes(workText), show, `work ${compact} ${showPaneShare}`);
      assert.equal(rendered.includes(bareText), show, `bare ${compact} ${showPaneShare}`);
      assert.equal(rendered.includes("user@example · also work"), !compact);
      assert.ok(!rendered.some((text) => String(text).includes("ignored")));
      if (show) {
        assert.ok(rendered.includes("5h share"));
        assert.ok(!rendered.some((text) => String(text).startsWith("5h share ·")));
        assert.ok(rendered.includes("24h share · work"));
        assert.ok(rendered.includes("7d share"));
        assert.ok(!rendered.some((text) => /7d share\s*·/.test(String(text))));
        assert.ok(!rendered.some((text) => String(text).includes("33.3") && String(text).includes(String(twoThirds))));
        assert.ok(!rendered.some((text) => String(text).includes(String(third)) && String(text).includes(String(twoThirds))));
      } else {
        assert.deepEqual(nodesMatching(rendered, /share|api\s+33\.3%|cli\s+|ide\s+/), []);
      }
    }
  }
});

test("both quota diagnostics sit above pay-as-you-go in Full and Compact", async () => {
  const cases = [
    ["(subscription quotas disabled)", "Subscription quotas disabled"],
    ["(invalid [ui] providers; quotas disabled)", "Invalid [ui] providers; quotas disabled"],
  ];
  for (const [emptyMessage, title] of cases) {
    for (const compact of [false, true]) {
      const rendered = await renderReport({
        emptyMessage,
        providers: [],
        displayGroups: [],
        apiUsage: [deepseek()],
      }, { compact });
      const titleAt = rendered.indexOf(title);
      const nameAt = rendered.indexOf("DeepSeek");
      assert.ok(titleAt >= 0 && nameAt > titleAt, `${title} before DeepSeek (${compact}): ${rendered.join(" | ")}`);
      assert.ok(!rendered.includes("No usage data yet"));
      assert.ok(!rendered.includes("No agent panes open"));
      assert.ok(rendered.includes("(no usage data yet)") === false);
    }
  }
});

test("Compact pay-as-you-go-only still shows the backend window", async () => {
  const rendered = await renderReport({
    emptyMessage: "(no usage data yet)",
    providers: [],
    apiUsage: [deepseek()],
  }, { compact: true });
  assert.ok(rendered.includes("DeepSeek"));
  assert.ok(rendered.includes("24h"));
  assert.ok(rendered.includes("332k"));
  assert.ok(rendered.includes("$0.02"));
  assert.ok(!rendered.includes("No usage data yet"));
  assert.ok(!rendered.includes("deepseek-chat"));
});


test("Full nests quota periods once per scope; Compact keeps each complete tag", async () => {
  const meter = (id, label, durationTag, displayPercent) => ({
    scope: { id, label }, tag: [label, durationTag].filter(Boolean).join(" "), durationTag,
    displayPercent, band: "high", barFill: displayPercent / 100, resetIn: "2h 14m",
  });
  const windows = [
    meter("a", "North", "5h", 81), meter("b", "South", "7d", 82),
    { ...meter("a", "North", "7d", 83), runOut: { text: "empty in ~31m" } },
    meter("b", "South", "5h", 84), meter("c", "Solo", "24h", 85), meter("d", "Unknown", "", 86),
    { tag: "Old 7d", displayPercent: 87, band: "high", barFill: 0.87, resetIn: "" },
    { tag: "5h", durationTag: "5h", displayPercent: 88, band: "high", barFill: 0.88, resetIn: "" },
  ];
  const providers = [{ providerId: "zeta", family: "zeta", label: "Zeta", status: "ok", source: "local", fetchedAtMs: 0, windows }];
  const full = await renderReport({ providers });
  assert.deepEqual(nodesMatching(full, /^(North|South|5h|7d|Solo|Unknown|Old|8[1-8]%|⚠ empty)/), [
    "North", "5h", "81% left", "7d", "83% left", "⚠ empty in ~31m",
    "South", "7d", "82% left", "5h", "84% left", "Solo 24h", "85% left", "Unknown", "86% left", "Old 7d", "87% left",
    "5h", "88% left",
  ]);
  assert.equal(full.filter((text) => text === "2h 14m").length, 6);
  const compact = await renderReport({ providers }, { compact: true });
  assert.deepEqual(nodesMatching(compact, /^(North|South|Solo|Unknown|Old|5h|7d|\d+%|⚠)/), [
    "North 5h", "81%", "South 7d", "82%", "North 7d", "83%", "South 5h", "84%",
    "Solo 24h", "85%", "Unknown", "86%", "Old 7d", "87%", "5h", "88%", "⚠",
  ]);
});
