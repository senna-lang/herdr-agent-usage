import { agents, appHome, exec, home, readTextFile, terminals } from "herdr";
import { AGENT_IDS } from "./model.js";

const REFRESH_MS = 15000;
const CLI_TIMEOUT_MS = 10000;

function foregroundPid(terminal) {
  const pid = terminal?.foreground?.pid;
  return Number.isSafeInteger(pid) && pid > 0 ? pid : null;
}

async function usagebarBinary() {
  try {
    const local = JSON.parse(await readTextFile(`${appHome()}/mods/agent-usage/local.json`));
    if (typeof local?.binary === "string" && local.binary.trim()) return local.binary;
  } catch { /* The default also works without a local.json. */ }
  return `${home()}/.local/bin/usagebar`;
}

export default class PaneContext {
  constructor(cx, visible) {
    this.visible = visible;
    this.rows = new Map();
    this.started = false;
    this.busy = false;
    cx.timer.every(REFRESH_MS, (cx) => {
      if (!this.sync() || this.busy) return;
      this.refresh(cx);
    });
  }

  // A row object survives stock state/sort changes, but not a different pane,
  // provider, observed foreground process, or disappearance from the live list.
  updateRows(list, all) {
    const byAddress = new Map(all.map((terminal) => [terminal.address, terminal]));
    const rows = new Map();
    for (const a of list) {
      const paneId = a.address;
      if (!paneId || paneId.includes("/")) continue;
      const key = a.program?.key ?? a.app ?? "";
      const agent = AGENT_IDS[key] ?? key;
      if (typeof agent !== "string" || !agent) continue;
      const terminal = byAddress.get(paneId);
      if (terminal?.state !== "live") continue;
      const pid = foregroundPid(terminal);
      if (!pid) continue;
      const previous = this.rows.get(paneId);
      const row = previous?.pane === a.pane && previous?.agent === agent &&
        previous?.pid === pid
        ? previous : { paneId, pane: a.pane, agent, pid, text: null };
      rows.set(paneId, row);
    }
    this.rows = rows;
  }

  isVisible(visible) {
    if (!visible) {
      this.started = false;
      this.rows.clear();
    }
    return visible;
  }

  sync() {
    if (!this.isVisible(this.visible())) return false;
    this.updateRows(agents(), terminals());
    return true;
  }

  render(cx, visible, list, all) {
    if (!this.isVisible(visible)) return;
    this.updateRows(list, all);
    if (!this.started) this.refresh(cx);
  }

  text(address) {
    return this.rows.get(address)?.text;
  }

  refresh(cx) {
    if (this.busy || this.rows.size === 0) return;
    this.busy = true;
    this.started = true;
    const rows = this.rows;
    cx.spawn(async (cx) => {
      const sent = new Map();
      const measured = new Map();
      try {
        if (!this.isVisible(this.visible())) return;
        this.binary ??= await usagebarBinary();
        if (!this.sync()) return;
        const panes = [];
        for (const row of rows.values()) {
          if (this.rows.get(row.paneId) !== row) continue;
          sent.set(row.paneId, row);
          panes.push({ paneId: row.paneId, agent: row.agent, pid: row.pid });
        }
        if (!panes.length) return;
        const result = await exec(this.binary, ["pane-context", "--panes", JSON.stringify(panes)], { timeout: CLI_TIMEOUT_MS });
        if (result.code !== 0) return;
        const report = JSON.parse(result.stdout);
        if (report?.version !== 1 || !Array.isArray(report.panes)) return;
        for (const pane of report.panes) {
          const id = pane?.paneId;
          if (!sent.has(id)) continue;
          const text = typeof pane.context === "string" && !/[\r\n]/.test(pane.context) ? pane.context.trim() : "";
          measured.set(id, measured.has(id) ? null : text || null);
        }
      } catch { /* Unavailable context is not an Agents sidebar error. */ }
      finally {
        this.busy = false;
        if (this.sync()) {
          let changed = false;
          for (const [id, row] of sent) {
            if (this.rows.get(id) !== row) continue;
            const text = measured.get(id) ?? null;
            if (row.text === text) continue;
            row.text = text;
            changed = true;
          }
          if (changed) cx.notify();
        }
      }
    });
  }
}
