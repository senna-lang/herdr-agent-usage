import { test, before, beforeEach, afterEach } from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { fileURLToPath } from "node:url";
import { Host, loadDefault, flush, jsonResult, LOCAL_JSON, HOME, VISIBLE_MS } from "../../test-support/host-harness.js";

const host = new Host();
const layout = JSON.parse(await readFile(new URL("../../layouts/agent-usage.json", import.meta.url), "utf8"));
const main = fileURLToPath(new URL("./main.js", import.meta.url));
const codexText = "⛁ 31% (310k)";
const cursorText = "⛁ 5.0k";
let Agents;

before(async () => { Agents = await loadDefault(main, host); });
beforeEach(() => {
  host.reset();
  host.installGlobals();
  host.layout = structuredClone(layout);
});
afterEach(() => host.restoreGlobals());

function agent(address, key = "codex", fields = {}) {
  return {
    address, pane: `pane-${address}`, title: `Title ${address}`, app: key, program: { key, name: key },
    space: "s1", space_name: "Workspace", tab: `tab-${address}`, status: "working", seq: 1,
    ...fields,
  };
}

function terminal(address, pid, fields = {}) {
  return { address, state: "live", ...(pid == null ? {} : { foreground: { pid } }), ...fields };
}

function fixture(list, all) {
  host.agents = () => list;
  host.terminals = () => all;
}

async function boot(AgentView = Agents) {
  const view = new AgentView();
  view.init({}, host.cx);
  view.render(host.cx);
  await flush();
  return view;
}

function node(tree, id) {
  if (tree?.attrs?.id === id) return tree;
  for (const child of tree?.elements ?? []) {
    const found = node(child, id);
    if (found) return found;
  }
}

function texts(tree) {
  if (typeof tree === "string") return [tree];
  return tree?.elements?.flatMap(texts) ?? [];
}

function render(view) { return view.render(host.cx); }
function panes(call) { return JSON.parse(call.args[2]); }
function report(rows) { return jsonResult({ version: 1, panes: rows }); }
function measured(paneId, context) { return { paneId, context }; }

async function finish(call, result) {
  call.settle(result);
  await flush();
}

test("one CLI batch maps independent root and kept helper rows without touching remote or unconfirmed rows", async () => {
  const custom = "/opt/My Tools/usagebar";
  host.files.set(LOCAL_JSON, JSON.stringify({ binary: custom }));
  fixture([
    agent("t1", "codex", { pinned: true, focused: true }), agent("t2", "cursor-agent"),
    agent("remote/t3"), agent("missing"), agent("offline"),
  ], [
    terminal("t1", 101), terminal("t2", 202, { parent: "t1", name: "Kept helper" }),
    terminal("remote/t3", 303), terminal("missing", -3), terminal("offline", 505, { state: "exited" }),
  ]);
  let probes = 0;
  host.hc = () => { probes += 1; };

  const view = await boot();
  assert.equal(probes, 0);
  assert.equal(host.count("pane-context"), 1);
  const [call] = host.pending("pane-context");
  assert.equal(call.binary, custom);
  assert.equal(call.args[1], "--panes");
  assert.deepEqual(panes(call), [
    { paneId: "t1", agent: "codex", pid: 101 },
    { paneId: "t2", agent: "cursor", pid: 202 },
  ]);
  assert.ok(Number.isFinite(call.raw.options.timeout) && call.raw.options.timeout > 0);

  await finish(call, report([
    measured("t2", cursorText), measured("missing", "not requested"), measured("t1", codexText),
    measured("unknown", "not a row"), measured("remote/t3", "not local"),
  ]));
  const tree = render(view);
  assert.ok(texts(node(tree, "ag-t1")).includes(codexText));
  assert.ok(!texts(node(tree, "ag-t1")).includes(cursorText));
  assert.equal(node(tree, "ag-t1").attrs.h, 42);
  assert.equal(node(tree, "sub-t2").attrs.h, 38);
  assert.ok(texts(node(tree, "sub-t2")).includes(cursorText));
  assert.equal(node(tree, "ag-t2"), undefined);
  for (const id of ["missing", "remote/t3", "offline"]) assert.equal(node(tree, `ag-${id}`).attrs.h, 30);
  assert.ok(!texts(tree).some((text) => text.startsWith("not ")));
  assert.equal(host.agentOrder[0], "t1");

  node(tree, "ag-t1").attrs.on_click();
  node(tree, "sub-t2").attrs.on_click();
  node(tree, "ag-t1").attrs.on_hover(true, host.cx);
  node(render(view), "pin-t1").attrs.on_click(null, host.cx);
  assert.deepEqual(host.runs, [
    { name: "pane.focus", args: { pane: "pane-t1" } },
    { name: "pane.focus", args: { terminal: "t2" } },
    { name: "terminal.pin", args: { terminal: "t1", pinned: false } },
  ]);
  node(tree, "fold-t1").attrs.on_click(null, host.cx);
  assert.equal(node(render(view), "sub-t2"), undefined);
  node(tree, "ag-sort").attrs.on_click();
  assert.equal(host.overlays[0].mod, "agents");
  assert.equal(host.overlays[0].props.sortMenu, true);
});

test("an empty batch neither loads the binary config nor starts usagebar", async () => {
  fixture([agent("remote/t1"), agent("unconfirmed"), agent("not-listed")], [
    terminal("remote/t1", 101), terminal("unconfirmed"),
  ]);
  let probes = 0;
  host.hc = () => { probes += 1; };
  const view = await boot();
  assert.equal(probes, 0);
  assert.deepEqual(host.reads, []);
  assert.deepEqual(host.calls, []);
  assert.equal(node(render(view), "ag-unconfirmed").attrs.h, 30);
});

test("an in-flight result cannot attach to a changed provider, closed pane, or replaced foreground process", async () => {
  fixture([agent("t1"), agent("t2"), agent("t3"), agent("t4")], [
    terminal("t1", 101), terminal("t2", 202), terminal("t3", 303), terminal("t4", 404),
  ]);
  const view = await boot();
  const [call] = host.pending("pane-context");
  // No render before completion: the host can change while exec is pending.
  fixture([agent("t1", "pi"), agent("t3"), agent("t4")], [
    terminal("t1", 101), terminal("t3", 333), terminal("t4", 404),
  ]);
  await finish(call, report([
    measured("t1", "old provider"), measured("t2", "closed"),
    measured("t3", "old process"), measured("t4", codexText),
  ]));
  fixture([...host.agents(), agent("t2", "codex", { pane: "new-pane" })], [...host.terminals(), terminal("t2", 212)]);
  const tree = render(view);
  assert.ok(texts(node(tree, "ag-t4")).includes(codexText));
  assert.ok(!texts(tree).some((text) => ["old provider", "closed", "old process"].includes(text)));
});

test("foreground disappearance in the same live terminal drops both visible and in-flight context", async () => {
  const a = agent("t1");
  fixture([a], [terminal("t1", 101)]);
  const view = await boot();
  await finish(host.pending("pane-context")[0], report([measured("t1", codexText)]));
  assert.ok(texts(node(render(view), "ag-t1")).includes(codexText));

  await host.advance(VISIBLE_MS);
  const [refresh] = host.pending("pane-context");
  const notifications = host.uiNotifies;
  fixture([a], [terminal("t1")]);
  await finish(refresh, report([measured("t1", "stale context")]));
  assert.equal(host.uiNotifies, notifications);

  // Even if the PID returns before the next render, the old result was discarded.
  fixture([a], [terminal("t1", 101)]);
  assert.equal(node(render(view), "ag-t1").attrs.h, 30);
});

test("one refresh stays in flight through both binary lookup and CLI execution; a failed refresh clears its metric", async (t) => {
  fixture([agent("t1")], [terminal("t1", 101)]);
  let finishRead;
  const config = new Promise((resolve) => { finishRead = resolve; });
  const read = t.mock.method(host, "readTextFile", () => config);
  const view = await boot();
  await host.advance(VISIBLE_MS * 2);
  assert.equal(read.mock.callCount(), 1);
  assert.equal(host.count("pane-context"), 0);

  finishRead(null);
  await flush();
  const [call] = host.pending("pane-context");
  assert.equal(call.binary, `${HOME}/.local/bin/usagebar`);
  await host.advance(VISIBLE_MS * 2);
  assert.equal(read.mock.callCount(), 1);
  assert.equal(host.count("pane-context"), 1);

  await finish(call, report([measured("t1", codexText)]));
  assert.ok(texts(render(view)).includes(codexText));
  await host.advance(VISIBLE_MS);
  const [refresh] = host.pending("pane-context");
  await finish(refresh, jsonResult(null, 1, "usagebar failed"));
  const tree = render(view);
  assert.equal(node(tree, "ag-t1").attrs.h, 30);
  assert.ok(!texts(tree).includes(codexText));
});

test("bad or ambiguous result entries are omitted, and a malformed reply clears all prior metrics", async () => {
  fixture([agent("t1"), agent("t2"), agent("t3")], [terminal("t1", 101), terminal("t2", 202), terminal("t3", 303)]);
  const view = await boot();
  await finish(host.pending("pane-context")[0], report([
    measured("t1", codexText), measured("t2", { context: "invalid" }),
    measured("t3", "ambiguous first"), measured("t3", "ambiguous second"),
  ]));
  const tree = render(view);
  assert.ok(texts(node(tree, "ag-t1")).includes(codexText));
  assert.equal(node(tree, "ag-t2").attrs.h, 30);
  assert.equal(node(tree, "ag-t3").attrs.h, 30);
  await host.advance(VISIBLE_MS);
  await finish(host.pending("pane-context")[0], jsonResult({ version: 1, panes: {} }));
  assert.ok(!texts(render(view)).includes(codexText));
});

test("the same measurements do not re-render; a valid omission clears just the omitted pane", async () => {
  fixture([agent("t1"), agent("t2", "cursor-agent")], [terminal("t1", 101), terminal("t2", 202)]);
  const view = await boot();
  const both = report([measured("t1", codexText), measured("t2", cursorText)]);
  const before = host.uiNotifies;
  await finish(host.pending("pane-context")[0], both);
  assert.equal(host.uiNotifies, before + 1);
  const tree = render(view);
  assert.ok(texts(node(tree, "ag-t1")).includes(codexText));
  assert.ok(texts(node(tree, "ag-t2")).includes(cursorText));

  await host.advance(VISIBLE_MS);
  const beforeSame = host.uiNotifies;
  await finish(host.pending("pane-context")[0], both);
  assert.equal(host.uiNotifies, beforeSame);

  await host.advance(VISIBLE_MS);
  const beforeOmission = host.uiNotifies;
  await finish(host.pending("pane-context")[0], report([measured("t2", cursorText)]));
  assert.equal(host.uiNotifies, beforeOmission + 1);
  const updated = render(view);
  assert.equal(node(updated, "ag-t1").attrs.h, 30);
  assert.ok(texts(node(updated, "ag-t2")).includes(cursorText));
});

test("window and sidebar visibility suspend polling and rail rows hide context", async () => {
  fixture([agent("t1")], [terminal("t1", 101)]);
  host.windowVisible = false;
  const view = await boot();
  await host.advance(VISIBLE_MS * 2);
  assert.equal(host.calls.length, 0);
  host.windowVisible = true;
  render(view);
  await flush();
  await finish(host.pending("pane-context")[0], report([measured("t1", codexText)]));
  assert.ok(texts(render(view)).includes(codexText));

  const sidebar = host.layout.children.find((node) => node.id === "sidebar");
  sidebar.size.px = 76;
  const rail = render(view);
  assert.equal(node(rail, "ag-t1").attrs.h, 26);
  assert.ok(!texts(rail).includes(codexText));
  await host.advance(VISIBLE_MS);
  sidebar.size.px = 268;
  sidebar.hidden = true;
  await host.advance(VISIBLE_MS);
  assert.equal(host.count("pane-context"), 1);
  sidebar.hidden = false;
  render(view);
  await flush();
  assert.equal(host.count("pane-context"), 2);
  await finish(host.pending("pane-context")[0], report([]));
});

for (const mode of ["checking", "sort overlay"]) {
  test(`the ${mode} never probes a foreground or starts usagebar`, async () => {
    fixture([agent("t1"), agent("t2")], [terminal("t1", 101), terminal("t2")]);
    let lookups = 0;
    host.hc = () => { lookups += 1; return jsonResult(terminal("t2", 202)); };
    if (mode === "checking") host.checking = true;
    else host.props = { sortMenu: true };
    const view = await boot();
    await host.advance(VISIBLE_MS * 2);
    render(view);
    await flush();
    assert.deepEqual(host.spawnErrors, []);
    assert.equal(lookups, 0);
    assert.deepEqual(host.calls, []);
    assert.deepEqual(host.reads, []);
  });
}

test("a host without the checking export or window visibility renders stock rows without polling", async () => {
  fixture([agent("t1"), agent("t2")], [terminal("t1", 101), terminal("t2")]);
  let probes = 0;
  host.hc = () => { probes += 1; };
  const view = await boot(await loadDefault(main, host, { legacy: true }));
  await host.advance(VISIBLE_MS * 2);
  const tree = render(view);
  for (const id of ["t1", "t2"]) assert.equal(node(tree, `ag-${id}`).attrs.h, 30);
  assert.equal(probes, 0);
  assert.deepEqual(host.calls, []);
  assert.deepEqual(host.reads, []);
  assert.deepEqual(host.spawnErrors, []);
});
