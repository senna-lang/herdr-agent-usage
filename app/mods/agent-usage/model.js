// Pure logic of the Agent Usage panel: report data in, display data out.
// No herdr or gpui imports, so `node --test` can run it (model.test.js).
// main.js holds the view and the herdr calls.

// The command a toast runs to open this panel: the tab bar mod that hosts the
// Usage button. local.json `openCommand` overrides it for layouts whose tab bar
// is another clone (e.g. one combined with other mods).
export const OPEN_COMMAND = "agent-usage-tabs.open-usage";

// The program and arguments that run usagebar with the panel's config dir.
// herdr-app's exec() takes no environment, so a POSIX host sets
// HERDR_PLUGIN_CONFIG_DIR through /usr/bin/env. Windows has no /usr/bin/env:
// a .exe binary gets usagebar's leading --config-dir flag instead.
export function usagebarCommand(paths, args) {
  const { binary, configDir } = paths;
  if (/\.exe$/i.test(binary)) return { command: binary, args: ["--config-dir", configDir, ...args] };
  return { command: "/usr/bin/env", args: [`HERDR_PLUGIN_CONFIG_DIR=${configDir}`, binary, ...args] };
}

// Partial host icon overrides. Headings come from the report. A family with
// no own entry uses the generic usage glyph. Lookups ignore inherited names.
export const GENERIC_USAGE_ICON = "mods/agent-usage/usage.svg";
export const HOST_ICON_OVERRIDES = {
  claude: { icon: "icons/claude.svg", tint: false },
  codex: { icon: "icons/codex.svg", tint: false },
  opencode: { icon: "icons/opencode.svg", tint: true },
  grok: { icon: "icons/grok.svg", tint: true },
  agy: { icon: "icons/antigravity.svg", tint: false },
};

function ownEntry(table, key) {
  if (typeof key !== "string" || !Object.hasOwn(table, key)) return undefined;
  return table[key];
}

export function hostIconSpec(family) {
  return ownEntry(HOST_ICON_OVERRIDES, family) ?? { icon: GENERIC_USAGE_ICON, tint: true };
}
// herdr-app program keys that differ from usagebar's agent ids.
export const AGENT_IDS = { antigravity: "agy", "cursor-agent": "cursor" };

// Bar colours by the report's colour band.
export const bandColors = (t) => ({ high: t.ansi2, mid: t.ansi3, low: t.ansi1 });

// A bar's fill as a width; the report's fraction is clamped to 0-100%.
export const fillWidth = (w) => `${Math.round(Math.max(0, Math.min(1, w.barFill)) * 1000) / 10}%`;

// A v1 tag is already complete for compact rows and singletons. Only use
// structured duration text under a heading; never split an older display tag.
export function quotaWindowRows(windows) {
  const groups = [], byScope = new Map();
  for (const w of windows) {
    const id = w.scope?.id;
    let group = id && byScope.get(id);
    if (!group) {
      group = [];
      groups.push(group);
      if (id) byScope.set(id, group);
    }
    group.push(w);
  }
  const rows = [];
  for (const group of groups) {
    const scope = group[0].scope;
    const grouped = group.length > 1;
    for (const [index, w] of group.entries()) {
      rows.push({
        window: w,
        heading: grouped && index === 0 ? scope.label || scope.id : "",
        tag: grouped ? w.durationTag || "—" : w.tag,
      });
    }
  }
  return rows;
}

// Width of the monospace window-tag column for one account: 24 px fits
// standard 2-3 char tags ("5h", "7d", "30d"); wider bucket tags ("Fable 7d")
// widen the column so every bar in the account stays aligned.
export function windowTagWidth(windows) {
  const longest = Math.max(3, ...(windows ?? []).map((w) => String(w?.tag ?? "").length));
  return longest <= 3 ? 24 : longest * 7 + 6;
}

// The report's empty-list wording ("(no agent panes open)") as a title.
export const emptyTitle = (message) => message.replace(/^\((.*)\)$/, "$1").replace(/^./, (c) => c.toUpperCase());

export const clock = (ms) => new Date(ms).toTimeString().slice(0, 5);
export const tilde = (path, homeDir) => (path && homeDir && path.startsWith(homeDir) ? "~" + path.slice(homeDir.length) : path ?? "");
export const sourceText = (source, homeDir) => (!source || source === "none" ? "no source" : tilde(source, homeDir));

export function ago(ms, now) {
  const min = Math.max(0, Math.round((now - ms) / 60000));
  if (min < 1) return "just now";
  if (min < 60) return `${min}m ago`;
  const h = Math.floor(min / 60);
  return h < 48 ? `${h}h ago` : `${Math.floor(h / 24)}d ago`;
}

// The open agent panes, in the shape `--panes` takes. `agents` and `panes`
// are herdr-app's agents() and panes() lists.
export function openPanes(agents, panes) {
  const byPane = new Map(panes.map((p) => [p.pane, p]));
  return agents.map((a) => {
    const key = a.program?.key ?? a.app ?? "";
    // The pane share names a pane by its tab (or space and tab number when
    // the tab is unnamed); usagebar adds the short terminal address only to
    // tell two panes of one tab apart.
    const label = /^\d+$/.test(a.tab_name ?? "") ? `${a.space_name} ${a.tab_name}` : a.tab_name || a.space_name;
    return { paneId: a.address, agent: ownEntry(AGENT_IDS, key) ?? key, label, cwd: byPane.get(a.pane)?.cwd ?? null };
  }).filter((p) => p.agent);
}

// A nonempty alsoInIndices list is the alias set. An omitted or empty list
// keeps the legacy alsoIn labels and does not invent aliases.
function aliasIndices(member) {
  const indices = member?.alsoInIndices;
  return Array.isArray(indices) && indices.length > 0 ? indices : undefined;
}

// Subscription rows in display order. displayGroups, even [], is already
// ordered and folded: member.index is into report.providers. alsoInIndices,
// when nonempty, are the other profiles in that same provider list; alsoIn
// remains the older profile-label list. Older reports keep the local grouping
// and only the primary row's own pane share.
export function groupAccounts(report) {
  if (Array.isArray(report?.displayGroups)) {
    const providers = report.providers ?? [];
    return report.displayGroups.map((g) => ({
      family: g.family,
      label: g.label,
      members: (g.members ?? []).map((m) => {
        const indices = aliasIndices(m);
        return {
          ...(providers[m?.index] ?? {}),
          alsoIn: m?.alsoIn ?? [],
          ...(indices ? { alsoInIndices: indices } : {}),
          familyTitle: g.label,
        };
      }),
    }));
  }
  // Providers with nothing on this machine (usagebar's inUse) never show.
  const providers = (report?.providers ?? []).filter((p) => p.inUse !== false);
  const alsoIn = new Map();
  for (const p of providers) {
    if (!p.sameAccountAs) continue;
    alsoIn.set(p.sameAccountAs, [...(alsoIn.get(p.sameAccountAs) ?? []), p.profileLabel || p.label]);
  }
  const groups = [];
  for (const p of providers.filter((p) => !p.sameAccountAs)) {
    const last = groups[groups.length - 1];
    const row = { ...p, alsoIn: alsoIn.get(p.providerId) ?? [] };
    if (last && last.family === p.family) last.members.push(row);
    else groups.push({ family: p.family, members: [row] });
  }
  return groups;
}

// displayGroups.label titles every group, including a singleton.
// Legacy headings are the report's own groupLabel or label.
export function groupName(g) {
  if (g.label) return g.label;
  const first = g.members[0];
  return g.members.length > 1 ? first.groupLabel || first.label : first.label;
}

export const accountTitle = (p) => p.profileLabel || p.accountLabel || p.label;

// Labels of folded profiles. Indices address report.providers and win when
// nonempty; each label is the profile, account, or provider name. A missing
// row or a row with no name contributes nothing. Otherwise the legacy alsoIn
// strings are used as given.
function aliasLabels(p, providers) {
  const indices = aliasIndices(p);
  if (!indices) return p?.alsoIn ?? [];
  return indices.map((index) => accountTitle(providers?.[index] ?? {})).filter(Boolean);
}

// The line right of an account: its login or home, and the dirs sharing it.
export function hint(p, homeDir, providers) {
  const identity = p.identity?.includes("@") ? p.identity : tilde(p.identity, homeDir);
  return [identity, ...aliasLabels(p, providers).map((label) => `also ${label}`)].filter(Boolean).join(" · ");
}

export const percentWord = (report) => (report?.limitPercent === "used" ? "used" : "left");

// The per-pane token split line, or null when there is nothing to show.
// shareText is already formatted and has no percent sign. Older panes only
// have sharePercent; print that number unchanged.
function shareAmount(pane) {
  if (pane.shareText != null && pane.shareText !== "") return String(pane.shareText);
  if (pane.sharePercent != null) return String(pane.sharePercent);
  return "";
}

export function shareLine(p, enabled) {
  const share = enabled ? (p.paneActivity?.panes ?? []) : [];
  if (!share.length) return null;
  return { tag: `${p.paneActivity.tag} share`, text: share.map((s) => `${s.label} ${shareAmount(s)}%`).join(" · ") };
}

// Full-view share rows for one displayed account. The primary line is the
// account's own shareLine. Each alsoInIndices entry adds that provider's own
// line, unmodified, and names the profile on the tag when it has one. Shares
// are never added together. Alias pane data is read here, only while the
// lines are being shown.
export function accountShareLines(providers, member, enabled) {
  if (!enabled || !member) return [];
  const lines = [];
  const primary = shareLine(member, true);
  if (primary) lines.push(primary);
  for (const index of aliasIndices(member) ?? []) {
    if (!Number.isInteger(index) || index < 0) continue;
    const profile = providers?.[index];
    const line = profile ? shareLine(profile, true) : null;
    if (!line) continue;
    const name = accountTitle(profile);
    lines.push(name ? { tag: `${line.tag} · ${name}`, text: line.text } : line);
  }
  return lines;
}

// Go supplies tokensText and costText. Raw numbers are the older-v1 fallback.
export function apiWindowParts(window, hasCost) {
  const tokens = window?.tokensText ?? (window?.tokens != null ? String(window.tokens) : "");
  const cost = hasCost ? (window?.costText ?? (window?.costUsd != null ? String(window.costUsd) : "")) : "";
  return { tag: window?.tag ?? "", tokens, cost };
}

export function apiModelsText(models) {
  return (models ?? [])
    .map((model) => `${model.modelId} ${model.tokensText ?? (model.tokens != null ? String(model.tokens) : "")}`.trim())
    .filter(Boolean)
    .join(" · ");
}

// Nothing recorded yet is a normal state, not a problem: say when it fills in.
export function noDataText(p, homeDir) {
  const agent = p.familyTitle || p.label;
  return p.home ? `No usage yet · updates when ${agent} runs in ${tilde(p.home, homeDir)}` : "No usage yet";
}

// The source / freshness line under an account.
export function metaText(p, now, homeDir) {
  const stale = p.status === "stale";
  const parts = stale
    ? [`stale ~${p.staleMinutes}m ago`, sourceText(p.source, homeDir)]
    : p.windows.length ? [sourceText(p.source, homeDir), `updated ${ago(p.fetchedAtMs, now)}`] : [sourceText(p.source, homeDir)];
  return parts.join(" · ");
}

// A note split into text and `code` parts: odd entries are code.
export const calloutParts = (note) => note.split("`");

// The one-line account name in the compact view.
export function compactName(p, g) {
  const family = g.label || p.groupLabel || g.members[0]?.label || p.label;
  if (g.members.length > 1) return `${family} ${accountTitle(p)}`;
  const title = g.label || p.label;
  return p.planType ? `${title} ${p.planType}` : title;
}

// What the compact view says for an account with no window.
export const compactPlaceholder = (p) => (p.status === "needs-login" ? p.action : p.status === "no-data" ? "no usage yet" : "no data");

export const lowCacheText = (report) =>
  "⚠ low cache performance: " + (report?.lowCachePanes ?? []).map((p) => `${p.label} ${p.hitPercent.toFixed(1)}%`).join(", ");

// Quota policy notes that may sit above a pay-as-you-go list. Other empty
// reasons, including the ordinary "no data" lines, stay in the empty state.
const QUOTA_POLICY_EMPTY = new Set([
  "(subscription quotas disabled)",
  "(invalid [ui] providers; quotas disabled)",
]);

export function quotaPolicyTitle(report) {
  const message = report?.emptyMessage;
  if (!QUOTA_POLICY_EMPTY.has(message)) return "";
  return emptyTitle(message);
}

// The title of the empty state.
export function emptyStateTitle(report, error, all) {
  if (!report) return error ? "No data" : "Loading…";
  if (report.emptyMessage) return emptyTitle(report.emptyMessage);
  return all ? "No usage data yet" : "No agent panes open";
}

export function footerText(updatedAt, busy) {
  return updatedAt ? `Updated ${clock(updatedAt)}` : busy ? "Loading…" : "";
}

// Some quota reads are not cached, so every collect sends their provider a request. This caps that rate.
export const MIN_REFRESH_SECONDS = 5;

export function parseRefreshSeconds(value) {
  const seconds = Number(value);
  return seconds >= MIN_REFRESH_SECONDS && Number.isInteger(seconds) && Number.isSafeInteger(seconds * 1000)
    ? seconds
    : null;
}

// A failed usagebar run as a one-line message.
export function errorText(message, binary, homeDir) {
  return String(message).includes("No such file")
    ? `usagebar not found at ${tilde(binary, homeDir)}: run scripts/herdr-app-install.sh`
    : String(message);
}

// The toasts of `notify --json` as herdr-app notify() arguments. `report` is
// the last collect report (it maps a provider to its family icon).
export function toastNotifications(toasts, report, openCommand) {
  const families = new Map((report?.providers ?? []).map((p) => [p.providerId, p.family]));
  return (toasts ?? []).map((toast) => {
    // A provider absent from this report has no family to icon. A mapped
    // family without a host override uses the same glyph as the panel.
    const mapped = families.has(toast.providerId);
    const override = mapped ? ownEntry(HOST_ICON_OVERRIDES, families.get(toast.providerId)) : undefined;
    return {
      title: toast.title,
      body: toast.body,
      level: toast.level,
      icon: mapped ? (override?.icon ?? GENERIC_USAGE_ICON) : undefined,
      action: { name: openCommand ?? OPEN_COMMAND },
    };
  });
}
