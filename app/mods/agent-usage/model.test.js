// Run with: node --test "app/**/*.test.js"  (Node 22.12+). Fake data only.
import { test } from "node:test";
import assert from "node:assert/strict";
import {
  HOST_ICON_OVERRIDES, OPEN_COMMAND, bandColors, fillWidth, windowTagWidth, quotaWindowRows, emptyTitle, clock, tilde, sourceText, ago, openPanes,
  groupAccounts, groupName, accountTitle, hint, percentWord, shareLine, accountShareLines, apiWindowParts, apiModelsText,
  noDataText, metaText, calloutParts, compactName, compactPlaceholder, lowCacheText, emptyStateTitle, quotaPolicyTitle,
  footerText, parseRefreshSeconds, errorText, toastNotifications, hostIconSpec, GENERIC_USAGE_ICON,
  usagebarCommand,
} from "./model.js";

const HOME = "/home/user-1";
const row = (over = {}) => ({
  providerId: "claude", family: "claude", label: "Claude", profileLabel: "", accountLabel: "", groupLabel: "",
  identity: "", home: "", planType: null, status: "ok", windows: [], source: "claude statusLine cache",
  fetchedAtMs: 0, ...over,
});

test("usagebarCommand sets the config dir through /usr/bin/env on POSIX", () => {
  assert.deepEqual(usagebarCommand({ binary: "/opt/usagebar", configDir: "/opt/agent-usage" }, ["collect", "--all"]), {
    command: "/usr/bin/env",
    args: ["HERDR_PLUGIN_CONFIG_DIR=/opt/agent-usage", "/opt/usagebar", "collect", "--all"],
  });
});

test("usagebarCommand runs a Windows .exe directly with --config-dir", () => {
  const paths = { binary: "C:/Users/user-1/.local/bin/usagebar.EXE", configDir: "C:/Users/user-1/.config/agent-usage" };
  assert.deepEqual(usagebarCommand(paths, ["notify", "--json"]), {
    command: "C:/Users/user-1/.local/bin/usagebar.EXE",
    args: ["--config-dir", "C:/Users/user-1/.config/agent-usage", "notify", "--json"],
  });
});

test("bandColors maps the report bands to theme colours", () => {
  const t = { ansi1: "red", ansi2: "green", ansi3: "yellow" };
  assert.deepEqual(bandColors(t), { high: "green", mid: "yellow", low: "red" });
});

test("fillWidth clamps to 0-100% with one decimal", () => {
  assert.equal(fillWidth({ barFill: 0.4567 }), "45.7%");
  assert.equal(fillWidth({ barFill: 1.7 }), "100%");
  assert.equal(fillWidth({ barFill: -0.2 }), "0%");
});

test("windowTagWidth keeps 24px for standard tags and widens for bucket labels", () => {
  assert.equal(windowTagWidth([{ tag: "5h" }, { tag: "7d" }, { tag: "30d" }]), 24);
  assert.equal(windowTagWidth([]), 24);
  assert.equal(windowTagWidth([{ tag: "5h" }, { tag: "7d" }, { tag: "Fable 7d" }]), 62);
});

test("emptyTitle strips the parentheses and capitalises", () => {
  assert.equal(emptyTitle("(no agent panes open)"), "No agent panes open");
  assert.equal(emptyTitle("already plain"), "Already plain");
});

test("tilde and sourceText shorten the home dir", () => {
  assert.equal(tilde(`${HOME}/.claude`, HOME), "~/.claude");
  assert.equal(tilde("/etc/x", HOME), "/etc/x");
  assert.equal(tilde(undefined, HOME), "");
  assert.equal(tilde("/a", ""), "/a");
  assert.equal(sourceText("none", HOME), "no source");
  assert.equal(sourceText("", HOME), "no source");
  assert.equal(sourceText(`${HOME}/x.json`, HOME), "~/x.json");
});

test("ago words", () => {
  const now = 10_000_000_000;
  assert.equal(ago(now - 20_000, now), "just now");
  assert.equal(ago(now - 5 * 60_000, now), "5m ago");
  assert.equal(ago(now - 3 * 3_600_000, now), "3h ago");
  assert.equal(ago(now - 30 * 3_600_000, now), "30h ago");
  assert.equal(ago(now - 50 * 3_600_000, now), "2d ago");
  assert.equal(ago(now + 60_000, now), "just now");
});

test("clock is HH:MM", () => {
  assert.match(clock(0), /^\d\d:\d\d$/);
});

test("openPanes maps herdr agents to --panes entries", () => {
  const agents = [
    { address: "a1", pane: 1, program: { key: "antigravity" }, tab_name: "api", space_name: "Project Alpha" },
    { address: "a2", pane: 2, program: { key: "claude" }, tab_name: "3", space_name: "Project Alpha" },
    { address: "a3", pane: 3, app: "codex", tab_name: "", space_name: "Project Beta" },
    { address: "a4", pane: 4, tab_name: "x", space_name: "y" },
    { address: "a5", pane: 5, program: { key: "constructor" }, tab_name: "built-in", space_name: "Project" },
    { address: "a6", pane: 6, program: { key: "__proto__" }, tab_name: "proto", space_name: "Project" },
  ];
  const panes = [{ pane: 2, cwd: "/work/alpha" }];
  assert.deepEqual(openPanes(agents, panes), [
    { paneId: "a1", agent: "agy", label: "api", cwd: null },
    { paneId: "a2", agent: "claude", label: "Project Alpha 3", cwd: "/work/alpha" },
    { paneId: "a3", agent: "codex", label: "Project Beta", cwd: null },
    { paneId: "a5", agent: "constructor", label: "built-in", cwd: null },
    { paneId: "a6", agent: "__proto__", label: "proto", cwd: null },
  ]);
});

test("groupAccounts hides unused entries, folds shared accounts and groups by family", () => {
  const report = {
    providers: [
      row({ providerId: "claude", profileLabel: "personal" }),
      row({ providerId: "claude-2", profileLabel: "second", sameAccountAs: "claude" }),
      row({ providerId: "claude-3", profileLabel: "work" }),
      row({ providerId: "codex", family: "codex", label: "Codex" }),
      row({ providerId: "grok", family: "grok", label: "Grok", inUse: false }),
    ],
  };
  const groups = groupAccounts(report);
  assert.deepEqual(groups.map((g) => [g.family, g.members.map((m) => m.providerId)]), [
    ["claude", ["claude", "claude-3"]],
    ["codex", ["codex"]],
  ]);
  assert.deepEqual(groups[0].members[0].alsoIn, ["second"]);
  assert.deepEqual(groups[0].members[1].alsoIn, []);
  assert.equal(groups[0].members[0].alsoInIndices, undefined);
  assert.deepEqual(groupAccounts(null), []);
});

test("displayGroups keeps supplied order and folded profile labels", () => {
  const providers = [
    row({ providerId: "codex", family: "codex", label: "personal", profileLabel: "personal" }),
    row({ providerId: "codex-2", family: "codex", label: "work", profileLabel: "work", inUse: false }),
    row({ providerId: "zzz", family: "zzz", label: "Zed", profileLabel: "desk" }),
  ];
  const report = {
    providers,
    displayGroups: [
      { family: "zzz", label: "Zed", members: [{ index: 2, alsoIn: [] }] },
      { family: "codex", label: "Codex", members: [{ index: 0, alsoIn: ["work"] }] },
    ],
  };
  const groups = groupAccounts(report);
  assert.deepEqual(groups.map((g) => [g.family, g.label, g.members.map((m) => m.providerId)]), [
    ["zzz", "Zed", ["zzz"]],
    ["codex", "Codex", ["codex"]],
  ]);
  assert.equal(groups[1].members[0].profileLabel, "personal");
  assert.deepEqual(groups[1].members[0].alsoIn, ["work"]);
  assert.equal(groups[1].members[0].alsoInIndices, undefined);
  assert.equal(groups[1].members[0].familyTitle, "Codex");
  assert.equal(groupName(groups[0]), "Zed");
  assert.equal(groupName(groups[1]), "Codex");
  assert.deepEqual(groupAccounts({ providers, displayGroups: [] }), []);
});

test("alsoInIndices addresses providers and replaces legacy alias labels", () => {
  const providers = [
    row({ providerId: "codex", family: "codex", profileLabel: "personal", identity: "user@example" }),
    row({ providerId: "codex-2", family: "codex", profileLabel: "", accountLabel: "work" }),
    row({ providerId: "codex-3", family: "codex", profileLabel: "", accountLabel: "", label: "" }),
  ];
  const member = groupAccounts({
    providers,
    displayGroups: [{
      family: "codex",
      label: "Codex",
      members: [{ index: 0, alsoIn: ["stale"], alsoInIndices: [1, 2, 9] }],
    }],
  })[0].members[0];
  assert.deepEqual(member.alsoInIndices, [1, 2, 9]);
  assert.deepEqual(member.alsoIn, ["stale"]);
  assert.equal(hint(member, HOME, providers), "user@example · also work");
  const emptyIndices = groupAccounts({
    providers,
    displayGroups: [{ family: "codex", label: "Codex", members: [{ index: 0, alsoIn: ["work"], alsoInIndices: [] }] }],
  })[0].members[0];
  assert.equal(emptyIndices.alsoInIndices, undefined);
  assert.equal(hint(emptyIndices, HOME, providers), "user@example · also work");
});

test("groupName uses the report heading, including a supplied family title", () => {
  const lone = { family: "codex", members: [row({ family: "codex", label: "personal" })] };
  assert.equal(groupName(lone), "personal");
  assert.equal(groupName({ ...lone, label: "Codex" }), "Codex");
  const grouped = { family: "codex", members: [row({ family: "codex", groupLabel: "Codex" }), row({ family: "codex" })] };
  assert.equal(groupName(grouped), "Codex");
  const unlabeled = { family: "claude", members: [row({ groupLabel: "" }), row()] };
  assert.equal(groupName(unlabeled), "Claude");
  const unknown = { family: "zzz", members: [row({ family: "zzz", label: "Zed" })] };
  assert.equal(groupName(unknown), "Zed");
});

test("accountTitle prefers the profile, then account, then label", () => {
  assert.equal(accountTitle(row({ profileLabel: "a", accountLabel: "b" })), "a");
  assert.equal(accountTitle(row({ accountLabel: "b" })), "b");
  assert.equal(accountTitle(row()), "Claude");
});

test("hint shows the login or a shortened home plus shared dirs", () => {
  assert.equal(hint(row({ identity: "user-1@example", alsoIn: ["second"] }), HOME), "user-1@example · also second");
  assert.equal(hint(row({ family: "codex", identity: `${HOME}/.codex`, alsoIn: [] }), HOME), "~/.codex");
  assert.equal(hint(row({ family: "claude", identity: `${HOME}/.claude`, alsoIn: [] }), HOME), "~/.claude");
  assert.equal(hint(row({ family: "codex", identity: "", alsoIn: [] }), HOME), "");
});

test("percentWord follows limitPercent", () => {
  assert.equal(percentWord({ limitPercent: "used" }), "used");
  assert.equal(percentWord({ limitPercent: "remaining" }), "left");
  assert.equal(percentWord(null), "left");
});

test("shareLine is null unless enabled and non-empty", () => {
  const p = row({ paneActivity: { tag: "5h", panes: [{ label: "api", sharePercent: 70.6 }, { label: "web", sharePercent: 29.4 }] } });
  assert.equal(shareLine(p, false), null);
  assert.equal(shareLine(row(), true), null);
  assert.deepEqual(shareLine(p, true), { tag: "5h share", text: "api 70.6% · web 29.4%" });
  const fractional = row({ paneActivity: { tag: "5h", panes: [{ label: "api", shareText: "33.3", sharePercent: 33.333 }] } });
  assert.deepEqual(shareLine(fractional, true), { tag: "5h share", text: "api 33.3%" });
  const raw = row({ paneActivity: { tag: "24h", panes: [{ label: "web", sharePercent: 33.3 }] } });
  assert.deepEqual(shareLine(raw, true), { tag: "24h share", text: "web 33.3%" });
});

test("accountShareLines keeps the primary line and one unmodified line per indexed profile", () => {
  const third = 1 / 3;
  const twoThirds = 2 / 3;
  const providers = [
    row({
      paneActivity: { tag: "5h", panes: [{ label: "api", shareText: "33.3", sharePercent: 33.333 }, { label: "web", sharePercent: 10 }] },
    }),
    row({ profileLabel: "", accountLabel: "work", paneActivity: { tag: "24h", panes: [{ label: "cli", sharePercent: twoThirds }] } }),
    row({ profileLabel: "", accountLabel: "", label: "", paneActivity: { tag: "7d", panes: [{ label: "ide", sharePercent: third }] } }),
    row({ profileLabel: "quiet" }),
  ];
  const member = { ...providers[0], alsoIn: ["stale"], alsoInIndices: [1, 2, 3, 9, -1, 1.5] };
  assert.deepEqual(accountShareLines(providers, member, false), []);
  const lines = accountShareLines(providers, member, true);
  assert.deepEqual(lines[0], shareLine(providers[0], true));
  assert.deepEqual(lines[1], { tag: "24h share · work", text: `cli ${twoThirds}%` });
  assert.deepEqual(lines[2], { tag: "7d share", text: `ide ${third}%` });
  assert.equal(lines.length, 3);
  assert.equal(lines.some((line) => line.text.includes("33.3") && line.text.includes(String(twoThirds))), false);
  assert.deepEqual(accountShareLines(providers, providers[0], true), [shareLine(providers[0], true)]);
});

test("api window text uses formatted fields and hides cost unless hasCost", () => {
  const priced = { tag: "24h", tokensText: "332k", tokens: 332000, costText: "$0.02", costUsd: 0.02 };
  assert.deepEqual(apiWindowParts(priced, true), { tag: "24h", tokens: "332k", cost: "$0.02" });
  assert.deepEqual(apiWindowParts(priced, false), { tag: "24h", tokens: "332k", cost: "" });
  assert.deepEqual(apiWindowParts({ tag: "24h", tokens: 332000, costUsd: 0.02 }, true), { tag: "24h", tokens: "332000", cost: "0.02" });
  assert.equal(apiModelsText([{ modelId: "deepseek-chat", tokensText: "332k", tokens: 332000 }]), "deepseek-chat 332k");
  assert.equal(apiModelsText([{ modelId: "old", tokens: 12 }]), "old 12");
});

test("host icon overrides fall back without reading inherited names", () => {
  assert.equal(hostIconSpec("claude").icon, HOST_ICON_OVERRIDES.claude.icon);
  assert.equal(hostIconSpec("claude").tint, false);
  assert.equal(hostIconSpec("zzz").icon, GENERIC_USAGE_ICON);
  assert.equal(hostIconSpec("kilo").icon, GENERIC_USAGE_ICON);
  assert.equal(hostIconSpec("devin").icon, GENERIC_USAGE_ICON);
  assert.equal(hostIconSpec("constructor").icon, GENERIC_USAGE_ICON);
  assert.equal(hostIconSpec("__proto__").icon, GENERIC_USAGE_ICON);
  assert.equal(hostIconSpec("constructor").tint, true);
  assert.equal(hostIconSpec(undefined).icon, GENERIC_USAGE_ICON);
});

test("noDataText says where the data will appear", () => {
  assert.equal(noDataText(row({ label: "Codex", home: `${HOME}/.codex` }), HOME), "No usage yet · updates when Codex runs in ~/.codex");
  assert.equal(noDataText(row({ label: "personal", familyTitle: "Codex", home: `${HOME}/.codex` }), HOME), "No usage yet · updates when Codex runs in ~/.codex");
  assert.equal(noDataText(row({ home: "" }), HOME), "No usage yet");
});

test("metaText covers stale, fresh and window-less entries", () => {
  const now = 10_000_000_000;
  assert.equal(metaText(row({ status: "stale", staleMinutes: 42, source: "codex rollout" }), now, HOME), "stale ~42m ago · codex rollout");
  assert.equal(metaText(row({ windows: [{}], fetchedAtMs: now - 120_000 }), now, HOME), "claude statusLine cache · updated 2m ago");
  assert.equal(metaText(row({ source: "none" }), now, HOME), "no source");
});

test("calloutParts alternates text and code", () => {
  assert.deepEqual(calloutParts("token expired, run `grok login` now"), ["token expired, run ", "grok login", " now"]);
});

test("compactName and compactPlaceholder", () => {
  const lone = { family: "claude", members: [row({ label: "Claude", planType: "Max" })] };
  assert.equal(compactName(lone.members[0], lone), "Claude Max");
  const noPlan = { family: "claude", members: [row()] };
  assert.equal(compactName(noPlan.members[0], noPlan), "Claude");
  const two = { family: "claude", members: [row({ profileLabel: "work" }), row()] };
  assert.equal(compactName(two.members[0], two), "Claude work");
  const titled = { family: "codex", label: "Codex", members: [row({ family: "codex", label: "personal", profileLabel: "personal" }), row()] };
  assert.equal(compactName(titled.members[0], titled), "Codex personal");
  const single = { family: "codex", label: "Codex", members: [row({ family: "codex", label: "personal", planType: "Plus" })] };
  assert.equal(compactName(single.members[0], single), "Codex Plus");
  assert.equal(compactPlaceholder(row({ status: "needs-login", action: "grok login" })), "grok login");
  assert.equal(compactPlaceholder(row({ status: "needs-login", action: "run /login in Kimi Code" })), "run /login in Kimi Code");
  assert.equal(compactPlaceholder(row({ status: "no-data" })), "no usage yet");
  assert.equal(compactPlaceholder(row({ status: "unavailable" })), "no data");
});

test("lowCacheText lists panes with one decimal", () => {
  assert.equal(lowCacheText({ lowCachePanes: [{ label: "Task A", hitPercent: 35 }, { label: "Task B", hitPercent: 12.34 }] }),
    "⚠ low cache performance: Task A 35.0%, Task B 12.3%");
});

test("quotaPolicyTitle names only the two quota-disabled reports", () => {
  assert.equal(quotaPolicyTitle({ emptyMessage: "(subscription quotas disabled)" }), "Subscription quotas disabled");
  assert.equal(quotaPolicyTitle({ emptyMessage: "(invalid [ui] providers; quotas disabled)" }), "Invalid [ui] providers; quotas disabled");
  assert.equal(quotaPolicyTitle({ emptyMessage: "(no usage data yet)" }), "");
  assert.equal(quotaPolicyTitle({ emptyMessage: "(no agent panes open)" }), "");
  assert.equal(quotaPolicyTitle({}), "");
  assert.equal(quotaPolicyTitle(null), "");
});

test("emptyStateTitle prefers the report's wording", () => {
  assert.equal(emptyStateTitle(null, null, false), "Loading…");
  assert.equal(emptyStateTitle(null, "boom", false), "No data");
  assert.equal(emptyStateTitle({ emptyMessage: "(no usage data yet)" }, null, false), "No usage data yet");
  assert.equal(emptyStateTitle({}, null, false), "No agent panes open");
  assert.equal(emptyStateTitle({}, null, true), "No usage data yet");
});

test("refresh intervals use whole seconds of at least 5", () => {
  assert.equal(parseRefreshSeconds("5"), 5);
  assert.equal(parseRefreshSeconds(" 600 "), 600);
  for (const value of [null, "", "0", "-10", "0.9", "1", "4", "1.5", "5.5", "15s", "Infinity", "9007199254740991"]) {
    assert.equal(parseRefreshSeconds(value), null, String(value));
  }
});

test("footerText", () => {
  assert.match(footerText(1, false), /^Updated \d\d:\d\d$/);
  assert.equal(footerText(null, true), "Loading…");
  assert.equal(footerText(null, false), "");
});

test("errorText explains a missing binary", () => {
  assert.equal(errorText("spawn /x: No such file or directory", `${HOME}/.local/bin/usagebar`, HOME),
    "usagebar not found at ~/.local/bin/usagebar: run scripts/herdr-app-install.sh");
  assert.equal(errorText(new Error("bad"), "/x", HOME), "Error: bad");
});

test("toastNotifications maps toasts to notify arguments with the family icon", () => {
  const report = {
    providers: [
      { providerId: "claude-2", family: "claude" },
      { providerId: "odd", family: "zzz" },
      { providerId: "kilo-1", family: "kilo" },
      { providerId: "devin-1", family: "devin" },
      { providerId: "built-in", family: "constructor" },
      { providerId: "proto", family: "__proto__" },
    ],
  };
  const toasts = [
    { providerId: "claude-2", title: "Session limit · work", body: "20% remaining", level: "warning" },
    { providerId: "odd", title: "t", body: "b", level: "error" },
    { providerId: "kilo-1", title: "k", body: "b", level: "warning" },
    { providerId: "devin-1", title: "d", body: "b", level: "warning" },
    { providerId: "built-in", title: "c", body: "b", level: "warning" },
    { providerId: "proto", title: "p", body: "b", level: "warning" },
    { providerId: "missing", title: "m", body: "b", level: "warning" },
  ];
  const out = toastNotifications(toasts, report, undefined);
  assert.deepEqual(out[0], { title: "Session limit · work", body: "20% remaining", level: "warning", icon: HOST_ICON_OVERRIDES.claude.icon, action: { name: OPEN_COMMAND } });
  assert.equal(out[1].icon, GENERIC_USAGE_ICON);
  assert.equal(out[2].icon, GENERIC_USAGE_ICON);
  assert.equal(out[3].icon, GENERIC_USAGE_ICON);
  assert.equal(out[4].icon, GENERIC_USAGE_ICON);
  assert.equal(out[5].icon, GENERIC_USAGE_ICON);
  assert.equal(out[6].icon, undefined);
  assert.equal(toastNotifications(toasts, report, "custom.open")[0].action.name, "custom.open");
  assert.deepEqual(toastNotifications(undefined, report), []);
  assert.equal(toastNotifications(toasts, undefined)[0].icon, undefined);
  assert.equal(toastNotifications(toasts, undefined)[1].icon, undefined);
  assert.equal(toastNotifications([{ providerId: "odd", title: "t", body: "b", level: "error" }], null)[0].icon, undefined);
});


test("quotaWindowRows groups within one account by stable ID, not title or position", () => {
  const scoped = (id, label, durationTag) => ({ scope: { id, label }, durationTag, tag: [label, durationTag].filter(Boolean).join(" ") });
  const windows = [
    { tag: "24h" }, scoped("a", "A", "5h"), scoped("b", "B", "7d"),
    scoped("a", "Renamed", "7d"), scoped("c", "A", "30d"), scoped("b", "B", "5h"),
    scoped("d", "No period"), scoped("", "Unknown", "5h"), scoped("", "Unknown", "7d"),
    { tag: "Old 7d" },
  ];
  const rows = quotaWindowRows(windows);
  assert.deepEqual(rows.map(({ heading, tag, window }) => [heading, tag, windows.indexOf(window)]), [
    ["", "24h", 0], ["A", "5h", 1], ["", "7d", 3], ["B", "7d", 2], ["", "5h", 5],
    ["", "A 30d", 4], ["", "No period", 6], ["", "Unknown 5h", 7], ["", "Unknown 7d", 8], ["", "Old 7d", 9],
  ]);
  assert.equal(quotaWindowRows([windows[1]])[0].tag, "A 5h");
  const mixed = quotaWindowRows([scoped("x", "X", "5h"), scoped("x", "X")]);
  assert.deepEqual(mixed.map((row) => row.tag), ["5h", "—"]);
  assert.equal(windowTagWidth(mixed), 24);
});
