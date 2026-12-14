/**
 * Renders a list of ProviderLimits as text for a plugin pane.
 *
 * Quota percentages default to remaining (headroom). [ui] limit_percent = "used"
 * inverts the number and bar fill so they track consumption; colour still
 * follows remaining headroom. Herdr's plugin pane clips the top lines when
 * the viewport hugs the bottom, so we render in three tiers based on the
 * pane's rows budget:
 *   1. rich      : header + quota bars + extras (pane/note)
 *   2. rich-slim : header + quota bars (no pane/note)
 *   3. compact   : 1 line per provider (inline mini bar)
 */

package limits

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/senna-lang/herdr-agent-usage/internal/bar"
	"github.com/senna-lang/herdr-agent-usage/internal/core"
)

// PanelLayout gathers external layout dependencies (color/width/height).
type PanelLayout struct {
	Columns int
	Rows    int
	Color   bool
	// EmptyMessage replaces the default "(no usage data yet)" text when the
	// provider list is empty (e.g. "(no agent panes open)" for active-only mode).
	EmptyMessage string
	// LimitPercent selects remaining (default) vs used presentation.
	LimitPercent core.LimitPercent
	// LowCachePanes are the only prompt-cache details shown in Agent Usage.
	// The collector includes only red-band (<50%) session hit rates.
	LowCachePanes []LowCachePane
	// Collected is set for a snapshot that already ran MarkInUse. The panel
	// then hides InUse false. A configured no-reading row is already in use
	// and stays. Hand-built readings leave it false so a zero InUse still renders.
	Collected bool
}

// LowCachePane identifies an open pane whose session-cumulative cache hit rate
// is in the red band. It is omitted from the Agent Usage pane otherwise.
type LowCachePane struct {
	Label      string
	HitPercent float64
}

var defaultLayout = PanelLayout{Columns: 44, Rows: 9999, Color: false}

const (
	ruleChar       = "─"
	minBar         = 8
	maxBar         = 22
	richMinColumns = 32
	gutter         = " "
)

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func remainingOf(used float64) int {
	return int(math.Max(0, math.Min(100, math.Round(100-used))))
}

func formatResetIn(ms int64) string {
	if ms <= 0 {
		return "soon"
	}
	totalMin := ms / 60_000
	days := totalMin / (60 * 24)
	hours := (totalMin % (60 * 24)) / 60
	mins := totalMin % 60
	if days > 0 {
		return fmt.Sprintf("%dd %dh", days, hours)
	}
	if hours > 0 {
		return fmt.Sprintf("%dh %dm", hours, mins)
	}
	return fmt.Sprintf("%dm", mins)
}

func windowTag(w *LimitWindow, fallback string) string {
	if w != nil && w.Label != "" {
		return w.Label
	}
	if w == nil || w.WindowMinutes == nil {
		return fallback
	}
	return minutesTag(*w.WindowMinutes)
}

func minutesTag(mins int) string {
	if mins <= 360 {
		return "5h"
	}
	if mins == 24*60 {
		return "24h"
	}
	if mins >= 9000 && mins < 20*24*60 {
		return "7d"
	}
	if mins >= 20*24*60 {
		return "30d"
	}
	return strconv.Itoa(mins) + "m"
}

func shareText(sharePercent float64) string {
	if sharePercent == math.Trunc(sharePercent) {
		return strconv.FormatFloat(sharePercent, 'f', 0, 64)
	}
	return strconv.FormatFloat(sharePercent, 'f', 1, 64)
}

func barWidth(columns int) int {
	reserved := 32
	w := columns - reserved
	if w < minBar {
		return minBar
	}
	if w > maxBar {
		return maxBar
	}
	return w
}

func plainWidth(s string) int {
	return utf8.RuneCountInString(ansiRe.ReplaceAllString(s, ""))
}

func ruleWidth(columns int) int {
	w := columns - 2
	if w < 16 {
		return 16
	}
	if w > 60 {
		return 60
	}
	return w
}

func padEnd(s string, n int) string {
	for utf8.RuneCountInString(s) < n {
		s += " "
	}
	return s
}

func windowLine(view windowView, w *LimitWindow, tagWidth int, layout PanelLayout) string {
	tagCol := padEnd(view.tag, tagWidth)
	cols := barWidth(layout.Columns - (tagWidth - 3))
	if w == nil {
		track := bar.Dim(strings.Repeat("░", cols), layout.Color)
		return "  " + tagCol + "  " + track + "   " + bar.Dim("—", layout.Color)
	}
	tone := view.band
	barStr := bar.Colorize(bar.RenderBar(view.fill, cols), tone, layout.Color)
	word := "left"
	if layout.LimitPercent.Used() {
		word = "used"
	}
	pct := bar.Colorize(fmt.Sprintf("%3d%% %s", view.display, word), tone, layout.Color)
	line := "  " + tagCol + "  " + barStr + "   " + pct
	if view.resetIn != "" {
		tail := "    " + view.resetIn
		if plainWidth(line)+utf8.RuneCountInString(tail) <= layout.Columns-1 {
			line += "    " + bar.Dim(view.resetIn, layout.Color)
		}
	}
	return line
}

func runOutLine(view windowView, layout PanelLayout) string {
	if view.warnText == "" {
		return ""
	}
	return "      " + bar.Colorize("⚠ "+view.warnText, bar.ToneLow, layout.Color)
}

func formatShortDuration(minutes float64) string {
	totalMin := int(math.Max(0, math.Round(minutes)))
	if totalMin < 1 {
		return "<1m"
	}
	days := totalMin / (60 * 24)
	hours := (totalMin % (60 * 24)) / 60
	mins := totalMin % 60
	if days > 0 {
		return fmt.Sprintf("%dd %dh", days, hours)
	}
	if hours > 0 {
		return fmt.Sprintf("%dh %dm", hours, mins)
	}
	return fmt.Sprintf("%dm", mins)
}

func inlineWindow(view windowView, w *LimitWindow, layout PanelLayout) string {
	if w == nil {
		return view.tag + " " + bar.Dim("—", layout.Color)
	}
	tone := view.band
	barStr := bar.Colorize(bar.RenderBar(view.fill, 5), tone, layout.Color)
	pct := bar.Colorize(fmt.Sprintf("%d%%", view.display), tone, layout.Color)
	warn := ""
	if view.warnText != "" {
		warn = bar.Colorize("⚠", bar.ToneLow, layout.Color)
	}
	return view.tag + " " + barStr + " " + pct + warn
}

func paneActivityLine(activity ProviderPaneActivity, layout PanelLayout) string {
	if len(activity.Panes) == 0 {
		return ""
	}
	tag := minutesTag(activity.WindowMinutes)
	labelText := tag + " share"
	prefix := 1 + 2 + len(labelText) + 2
	budget := int(math.Max(8, float64(layout.Columns)-float64(prefix)-3))
	var parts []string
	used := 0
	shown := 0
	for _, pane := range activity.Panes {
		piece := pane.Label + " " + shareText(pane.SharePercent) + "%"
		add := 0
		if len(parts) > 0 {
			add = 3
		}
		add += len(piece)
		if used+add > budget && shown > 0 {
			break
		}
		parts = append(parts, piece)
		used += add
		shown++
	}
	overflow := len(activity.Panes) - shown
	tail := ""
	if overflow > 0 {
		tail = fmt.Sprintf(" +%d", overflow)
	}
	label := bar.Dim(labelText, layout.Color)
	return "  " + label + "  " + strings.Join(parts, " · ") + tail
}

// noteLine renders p.Note (stale-cache warnings, account identity, spend
// summaries, …), truncated to fit the pane width. Empty when there is no
// note — callers only append it when non-empty.
func noteLine(note *string, layout PanelLayout) string {
	if note == nil || *note == "" {
		return ""
	}
	return "  " + bar.Dim(truncatePanelText(*note, layout.Columns), layout.Color)
}

// lowCacheWarningLine renders the only cache diagnostic in Agent Usage: panes
// that have a red-band session hit rate. A single line preserves the panel's
// provider-first layout and is always included in the row budget.
func lowCacheWarningLine(panes []LowCachePane, layout PanelLayout) string {
	if len(panes) == 0 {
		return ""
	}

	parts := make([]string, 0, len(panes))
	for _, pane := range panes {
		parts = append(parts, fmt.Sprintf("%s %.1f%%", pane.Label, pane.HitPercent))
	}
	text := truncatePanelText("⚠ low cache performance: "+strings.Join(parts, ", "), layout.Columns)
	return "  " + bar.Colorize(text, bar.ToneLow, layout.Color)
}

func truncatePanelText(text string, columns int) string {
	budget := max(columns-3, 8) // "  " prefix + 1 margin
	if utf8.RuneCountInString(text) <= budget {
		return text
	}
	runes := []rune(text)
	return string(runes[:budget-1]) + "…"
}

func providerHeader(p ProviderLimits, layout PanelLayout) string {
	name := bar.Bold(p.Label, layout.Color)
	if p.PlanType != nil {
		return name + " " + bar.Dim("·", layout.Color) + " " + *p.PlanType
	}
	return name
}

// apiWindowLine renders one rolling usage row. Tokens are the base metric —
// every harness reports them — and USD is an optional trailing column, since
// only OpenCode prices its messages: "  24h  332k     $0.02".
func apiWindowLine(w APIUsageWindow, withCost bool, layout PanelLayout) string {
	tagCol := padEnd(minutesTag(w.WindowMinutes), 3)
	tokens := formatCompactTokens(w.Tokens)
	if !withCost {
		return "  " + tagCol + "  " + bar.Dim(tokens, layout.Color)
	}
	return "  " + tagCol + "  " + bar.Dim(padEnd(tokens, 7), layout.Color) + "  " + costText(true, w.CostUSD)
}

// apiModelsLine renders the per-model token breakdown, dropping models that
// do not fit and reporting the remainder as "+N" — same budgeting as the
// share row. Tokens rather than USD: the per-model amounts are small enough
// that cost rounding collapses distinct models to the same "$0.02", and the
// window rows above already carry the spend.
func apiModelsLine(models []APIModelUsage, layout PanelLayout) string {
	if len(models) == 0 {
		return ""
	}
	labelText := "models"
	prefix := 1 + 2 + len(labelText) + 2
	budget := int(math.Max(8, float64(layout.Columns)-float64(prefix)-3))
	var parts []string
	used, shown := 0, 0
	for _, m := range models {
		piece := m.ModelID + " " + formatCompactTokens(m.Tokens)
		// Measure display width, not bytes: model ids are ASCII today but the
		// byte length would silently truncate anything wider.
		add := plainWidth(piece)
		if len(parts) > 0 {
			add += 3
		}
		if used+add > budget && shown > 0 {
			break
		}
		parts = append(parts, piece)
		used += add
		shown++
	}
	tail := ""
	if overflow := len(models) - shown; overflow > 0 {
		tail = fmt.Sprintf(" +%d", overflow)
	}
	return "  " + bar.Dim(labelText, layout.Color) + "  " + strings.Join(parts, " · ") + tail
}

// apiProviderHeader renders "DeepSeek · API".
func apiProviderHeader(p APIProviderUsage, layout PanelLayout) string {
	return bar.Bold(p.Label, layout.Color) + " " + bar.Dim("·", layout.Color) + " API"
}

// apiRichBlock is the full pay-as-you-go block: header, rolling windows,
// model breakdown, and pane share.
func apiRichBlock(p APIProviderUsage, layout PanelLayout, withExtras bool) []string {
	lines := []string{apiProviderHeader(p, layout)}
	for _, w := range p.Windows {
		lines = append(lines, apiWindowLine(w, p.HasCost, layout))
	}
	if !withExtras {
		return lines
	}
	if modelsLine := apiModelsLine(p.Models, layout); modelsLine != "" {
		lines = append(lines, modelsLine)
	}
	if p.PaneActivity != nil {
		if paneLine := paneActivityLine(*p.PaneActivity, layout); paneLine != "" {
			lines = append(lines, paneLine)
		}
	}
	return lines
}

// apiCompactLine collapses a block to one line for the tightest tier,
// keeping tokens as the metric so every backend reads the same way.
func apiCompactLine(p APIProviderUsage, layout PanelLayout) string {
	line := bar.Bold(p.Label, layout.Color)
	width := plainWidth(line) + 1
	for _, w := range p.Windows {
		seg := "  " + minutesTag(w.WindowMinutes) + " " + formatCompactTokens(w.Tokens)
		if width+plainWidth(seg) > layout.Columns {
			break
		}
		line += seg
		width += plainWidth(seg)
	}
	return line
}

func richBlock(p ProviderLimits, layout PanelLayout, withExtras bool, nowMs int64, member displayMember, providers []ProviderLimits, contentWidth int) []string {
	lines := []string{providerHeader(p, layout)}
	if hint := aliasHint(member.AlsoIn, contentWidth, layout.Color); hint != "" {
		lines = append(lines, hint)
	}
	slots := presentLimitSlots(p)
	if len(slots) == 0 {
		slots = emptyRichSlots()
	}
	tagWidth := 3
	for _, slot := range slots {
		tagWidth = max(tagWidth, utf8.RuneCountInString(windowTag(slot.window, slot.fallback)))
	}
	for _, slot := range slots {
		view := viewWindow(slot, layout.LimitPercent, nowMs)
		lines = append(lines, windowLine(view, slot.window, tagWidth, layout))
		if warn := runOutLine(view, layout); warn != "" {
			lines = append(lines, warn)
		}
	}
	if withExtras && p.PaneActivity != nil {
		if paneLine := paneActivityLine(*p.PaneActivity, layout); paneLine != "" {
			lines = append(lines, paneLine)
		}
	}
	if withExtras {
		lines = append(lines, foldedPaneLines(member.AlsoInIndices, providers, layout, contentWidth)...)
		if note := noteLine(p.Note, layout); note != "" {
			lines = append(lines, note)
		}
	}
	return lines
}

// foldedPaneLines renders each folded row's own share line. Percentages stay
// on that row; they are not summed into the anchor. The alias name is a
// suffix only when it fits the real content width.
func foldedPaneLines(indices []int, providers []ProviderLimits, layout PanelLayout, contentWidth int) []string {
	if len(indices) == 0 || providers == nil {
		return nil
	}
	lines := make([]string, 0, len(indices))
	for _, index := range indices {
		row := providers[index]
		if row.PaneActivity == nil {
			continue
		}
		line := paneActivityLine(*row.PaneActivity, layout)
		if line == "" {
			continue
		}
		lines = append(lines, appendAliasShareSuffix(line, aliasLabel(row), contentWidth))
	}
	return lines
}

// appendAliasShareSuffix keeps the share text intact and appends the folded
// row's name only when the separator and name fit.
func appendAliasShareSuffix(line, name string, contentWidth int) string {
	if name == "" {
		return line
	}
	suffix := " · " + name
	if plainWidth(line)+plainWidth(suffix) > contentWidth {
		return line
	}
	return line + suffix
}

// aliasHint is the rich "also ..." line. contentWidth is the outer panel
// width minus the gutter and any group indent, and it includes this line's
// own two-space prefix. Compact lines do not use this path.
func aliasHint(alsoIn []string, contentWidth int, color bool) string {
	if len(alsoIn) == 0 {
		return ""
	}
	const prefix = "  "
	text := "also " + strings.Join(alsoIn, ", ")
	budget := contentWidth - plainWidth(prefix)
	if budget <= 0 {
		return ""
	}
	if plainWidth(text) > budget {
		text = truncateRunes(text, budget)
	}
	return prefix + bar.Dim(text, color)
}

// truncateRunes shortens text to budget runes, keeping one rune for the ellipsis.
func truncateRunes(text string, budget int) string {
	if budget <= 0 {
		return ""
	}
	runes := []rune(text)
	if len(runes) <= budget {
		return text
	}
	if budget == 1 {
		return "…"
	}
	return string(runes[:budget-1]) + "…"
}

func compactLine(p ProviderLimits, layout PanelLayout, nowMs int64, alsoIn []string) string {
	name := bar.Bold(p.Label, layout.Color)
	var windows []string
	for _, slot := range presentLimitSlots(p) {
		view := viewWindow(slot, layout.LimitPercent, nowMs)
		windows = append(windows, inlineWindow(view, slot.window, layout))
	}

	line := name
	width := plainWidth(name) + 1
	for _, win := range windows {
		seg := "  " + win
		if width+plainWidth(seg) > layout.Columns {
			break
		}
		line += seg
		width += plainWidth(seg)
	}
	if len(alsoIn) > 0 {
		seg := "  " + bar.Dim("also "+strings.Join(alsoIn, ", "), layout.Color)
		if width+plainWidth(seg) <= layout.Columns {
			line += seg
		}
	}
	return line
}

// FormatProviderBlock renders one provider (default = rich, with extras).
func FormatProviderBlock(p ProviderLimits, layout PanelLayout, nowMs int64) string {
	if layout.Columns == 0 {
		layout = defaultLayout
	}
	if nowMs == 0 {
		nowMs = time.Now().UnixMilli()
	}
	return strings.Join(richBlock(p, layout, true, nowMs, displayMember{}, nil, layout.Columns-len(gutter)), "\n")
}

// FormatLimitsPanel renders subscription providers only. Prefer
// FormatUsagePanel when pay-as-you-go blocks may be present.
func FormatLimitsPanel(providers []ProviderLimits, nowMs int64, layout PanelLayout) string {
	return FormatUsagePanel(providers, nil, nowMs, layout)
}

// FormatUsagePanel renders the full panel — subscription blocks first, then
// pay-as-you-go spend blocks — stepping down rich -> rich-slim -> compact.
// Both kinds share one row budget so a short pane degrades uniformly.
func FormatUsagePanel(providers []ProviderLimits, apiUsage []APIProviderUsage, nowMs int64, layout PanelLayout) string {
	if layout.Columns == 0 && layout.Rows == 0 {
		layout = defaultLayout
	}
	if layout.Rows == 0 {
		layout.Rows = defaultLayout.Rows
	}
	if layout.Columns == 0 {
		layout.Columns = defaultLayout.Columns
	}
	if nowMs == 0 {
		nowMs = time.Now().UnixMilli()
	}

	timeStr := time.UnixMilli(nowMs).Local().Format("15:04")
	rule := strings.Repeat(ruleChar, ruleWidth(layout.Columns))
	footerText := fittingFooter(timeStr, layout.Columns-1)
	footer := bar.Dim(footerText, layout.Color)
	warning := lowCacheWarningLine(layout.LowCachePanes, layout)
	if visibleProviderCount(providers, layout.Collected) == 0 && len(apiUsage) == 0 {
		empty := layout.EmptyMessage
		if empty == "" {
			empty = "(no usage data yet)"
		}
		lines := []string{"", empty}
		if warning != "" {
			lines = append(lines, warning)
		}
		lines = append(lines, "", rule, footer, "")
		return strings.Join(indent(lines), "\n")
	}

	blocks := make([]panelBlock, 0, len(providers)+len(apiUsage))
	blocks = append(blocks, buildProviderBlocks(providers, layout, nowMs)...)
	for _, p := range apiUsage {
		blocks = append(blocks, apiBlock(p, layout))
	}

	warningRows := 0
	if warning != "" {
		warningRows = 1
	}
	chrome := 5 + warningRows
	bodyBudget := int(math.Max(1, float64(layout.Rows)-float64(chrome)))
	body := renderBody(blocks, layout, bodyBudget)
	lines := []string{"", body}
	if warning != "" {
		lines = append(lines, warning)
	}
	lines = append(lines, "", rule, footer, "")
	return strings.Join(indent(lines), "\n")
}

func fittingFooter(timeStr string, width int) string {
	variants := []string{
		"Updated " + timeStr + "  ·  q quit  ·  r refresh",
		timeStr + "  ·  q quit  ·  r refresh",
		timeStr + " · q · r",
		"q · r",
	}
	for _, v := range variants {
		if utf8.RuneCountInString(v) <= width {
			return v
		}
	}
	return variants[len(variants)-1]
}

func indent(lines []string) []string {
	var out []string
	for _, block := range lines {
		for _, line := range strings.Split(block, "\n") {
			if len(line) > 0 {
				out = append(out, gutter+line)
			} else {
				out = append(out, line)
			}
		}
	}
	return out
}

// panelBlock renders one provider entry at a given detail tier, so
// subscription and pay-as-you-go blocks share the same row budget.
type panelBlock struct {
	rich     func() []string
	richSlim func() []string
	compact  func() []string
}

func visibleProviderCount(providers []ProviderLimits, collected bool) int {
	n := 0
	for _, p := range providers {
		if shownInDisplay(p, collected) {
			n++
		}
	}
	return n
}

func subscriptionBlock(p ProviderLimits, providers []ProviderLimits, layout PanelLayout, nowMs int64, member displayMember) panelBlock {
	contentWidth := layout.Columns - len(gutter)
	return panelBlock{
		rich:     func() []string { return richBlock(p, layout, true, nowMs, member, providers, contentWidth) },
		richSlim: func() []string { return richBlock(p, layout, false, nowMs, member, providers, contentWidth) },
		compact:  func() []string { return []string{compactLine(p, layout, nowMs, member.AlsoIn)} },
	}
}

// buildProviderBlocks follows planDisplayGroups. Two or more visible members
// share the family heading. A single visible member keeps its own label.
// Folded duplicates are alias hints, not extra blocks.
func buildProviderBlocks(providers []ProviderLimits, layout PanelLayout, nowMs int64) []panelBlock {
	groups := planDisplayGroups(providers, layout.Collected)
	blocks := make([]panelBlock, 0, len(groups))
	for _, group := range groups {
		if len(group.Members) >= 2 {
			blocks = append(blocks, groupedSubscriptionBlock(group, providers, layout, nowMs))
			continue
		}
		member := group.Members[0]
		blocks = append(blocks, subscriptionBlock(providers[member.Index], providers, layout, nowMs, member))
	}
	return blocks
}

// groupedSubscriptionBlock renders a shared heading followed by each member
// indented two spaces. The member line uses the account label, then the
// profile label, then the row label, so accounts under one heading stay distinct.
// inner.Columns stays clamped for bars; alias hints and share suffixes use
// the real width after the gutter and this indent.
func groupedSubscriptionBlock(group displayGroup, providers []ProviderLimits, layout PanelLayout, nowMs int64) panelBlock {
	inner := layout
	inner.Columns = max(layout.Columns-2, richMinColumns)
	contentWidth := layout.Columns - len(gutter) - 2

	memberRow := func(member displayMember) ProviderLimits {
		row := providers[member.Index]
		row.Label = groupedMemberLabel(row)
		return row
	}

	render := func(withExtras bool) []string {
		lines := []string{bar.Bold(group.Label, layout.Color)}
		for i, member := range group.Members {
			if i > 0 {
				lines = append(lines, "")
			}
			sub := richBlock(memberRow(member), inner, withExtras, nowMs, member, providers, contentWidth)
			lines = append(lines, indentLines(sub, "  ")...)
		}
		return lines
	}

	return panelBlock{
		rich:     func() []string { return render(true) },
		richSlim: func() []string { return render(false) },
		compact: func() []string {
			lines := []string{bar.Bold(group.Label, layout.Color)}
			for _, member := range group.Members {
				lines = append(lines, "  "+compactLine(memberRow(member), inner, nowMs, member.AlsoIn))
			}
			return lines
		},
	}
}

func indentLines(lines []string, prefix string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		if l == "" {
			out[i] = l
			continue
		}
		out[i] = prefix + l
	}
	return out
}

func apiBlock(p APIProviderUsage, layout PanelLayout) panelBlock {
	return panelBlock{
		rich:     func() []string { return apiRichBlock(p, layout, true) },
		richSlim: func() []string { return apiRichBlock(p, layout, false) },
		compact:  func() []string { return []string{apiCompactLine(p, layout)} },
	}
}

func renderBody(blocks []panelBlock, layout PanelLayout, bodyBudget int) string {
	type tier func(panelBlock) []string
	var tiers []tier
	if layout.Columns >= richMinColumns {
		tiers = append(tiers,
			func(b panelBlock) []string { return b.rich() },
			func(b panelBlock) []string { return b.richSlim() },
		)
	}
	tiers = append(tiers, func(b panelBlock) []string { return b.compact() })

	for ti, render := range tiers {
		rendered := make([][]string, len(blocks))
		allSingle := true
		for i, b := range blocks {
			rendered[i] = render(b)
			if len(rendered[i]) != 1 {
				allSingle = false
			}
		}
		spacer := 1
		if allSingle {
			spacer = 0
		}
		total := 0
		for _, r := range rendered {
			total += len(r)
		}
		total += int(math.Max(0, float64(len(rendered)-1))) * spacer
		last := ti == len(tiers)-1
		if total <= bodyBudget || last {
			parts := make([]string, len(rendered))
			for i, r := range rendered {
				parts[i] = strings.Join(r, "\n")
			}
			if spacer == 1 {
				return strings.Join(parts, "\n\n")
			}
			return strings.Join(parts, "\n")
		}
	}
	parts := make([]string, len(blocks))
	for i, b := range blocks {
		parts[i] = strings.Join(b.compact(), "\n")
	}
	return strings.Join(parts, "\n")
}
