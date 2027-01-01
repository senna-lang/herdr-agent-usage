function instanceKey(value) {
  return typeof value === "string" && value.length > 0 ? value : undefined;
}

// Match in the raw tree, including hidden and inactive branches. False marks
// an ambiguous match, while null means no matching block has been found yet.
function matchUsage(node, key, match = null) {
  if (!node) return match;
  if (node.type === "block") {
    if (node.content?.mod !== "agent-usage" || instanceKey(node.content?.props?.layoutInstance) !== key) return match;
    return match === null ? node : false;
  }
  if (node.children && (node.type === "row" || node.type === "column" || node.type === "stack")) {
    for (const child of node.children) {
      match = matchUsage(child, key, match);
      if (match === false) break;
    }
  }
  return match;
}

function hiddenOverrides(options, resolved) {
  if (!options || !resolved) return;
  let overrides;
  // Later selected declarations win, but only if they set hidden.
  for (const key in options) {
    if (!Object.hasOwn(options, key) || !Object.hasOwn(resolved, key)) continue;
    const option = options[key];
    const value = resolved[key];
    let selection;
    if (option?.kind === "switch" && typeof value === "boolean") selection = value ? "on" : "off";
    else if (option?.kind === "choice" && typeof value === "string") selection = value;
    else continue;
    const patches = option.set?.[selection];
    for (const id in patches) {
      if (!Object.hasOwn(patches, id)) continue;
      const hidden = patches[id]?.hidden;
      if (typeof hidden === "boolean") (overrides ??= new Map()).set(id, hidden);
    }
  }
  return overrides;
}

function isHidden(node, overrides) {
  return overrides?.get(node.id) ?? node.hidden;
}

function isVisible(node, target, overrides) {
  if (!node || isHidden(node, overrides)) return false;
  if (node.type === "block") return node === target;
  const { children } = node;
  if (!children) return false;

  if (node.type === "stack") {
    const { active } = node;
    let first;
    for (const child of children) {
      if (!child || isHidden(child, overrides)) continue;
      if (active != null && child.id === active) return isVisible(child, target, overrides);
      first ??= child;
    }
    // Herdr shows the first nonhidden child when the active child is unavailable.
    return isVisible(first, target, overrides);
  }

  if (node.type === "row" || node.type === "column") {
    for (const child of children) {
      if (isVisible(child, target, overrides)) return true;
    }
  }
  return false;
}

export function usageVisible(root, layoutInstance, resolvedOptions) {
  const target = matchUsage(root, instanceKey(layoutInstance));
  return Boolean(target && isVisible(root, target, hiddenOverrides(root.options, resolvedOptions)));
}
