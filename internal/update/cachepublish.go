/**
 * Fans session-cumulative cache diagnostics out to open panes as `$cache_*`.
 *
 * Unlike account-level limits, cache data belongs to each session. This
 * publisher reads every open pane's resolved usage but writes only cache
 * metadata, which it clears when the user opts out.
 */
package update

import (
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
	"github.com/senna-lang/herdr-agent-usage/internal/herdrcli"
	"github.com/senna-lang/herdr-agent-usage/internal/limits"
	"github.com/senna-lang/herdr-agent-usage/internal/provider"
)

// PublishOpenPaneCaches refreshes the $cache token for every open agent pane.
// It deliberately does not re-collect provider limits or alter $context.
func PublishOpenPaneCaches(now time.Time) {
	if !limits.ResolvedCacheDisplay() {
		clearOpenPaneCacheTokensWith(
			herdrMetadataTokenWriter,
			ListOpenPaneSnapshots,
			herdrcli.GetPaneInfo,
		)
		return
	}

	profiles := loadPaneProfiles()
	publishOpenPaneCachesWith(
		herdrMetadataTokenWriter,
		ListOpenPaneSnapshots,
		herdrcli.GetPaneInfo,
		profiles.resolver.Resolve,
		profiles.usageForPane,
		now,
	)
}

// clearOpenPaneCacheTokensWith removes all cache metadata immediately after a
// user opt-out. It intentionally clears working panes too: retaining stale
// cache text would violate an explicit display preference.
func clearOpenPaneCacheTokensWith(
	writer metadataTokenWriter,
	listSnapshots func() ([]limits.OpenPaneSnapshot, bool),
	getPane func(string) herdrcli.PaneInfo,
) {
	snapshots, ok := listSnapshots()
	if !ok {
		return
	}
	for _, snapshot := range snapshots {
		pane := getPane(snapshot.PaneID)
		writeCacheHitTokensWith(writer, pane.Tokens, snapshot.PaneID, "", 0, false, false)
	}
}

func publishOpenPaneCachesWith(
	writer metadataTokenWriter,
	listSnapshots func() ([]limits.OpenPaneSnapshot, bool),
	getPane func(string) herdrcli.PaneInfo,
	resolveProvider func(limits.OpenPaneSnapshot) (string, provider.PaneProfileMatch),
	resolveUsage func(string, herdrcli.PaneInfo, string) *core.ContextUsage,
	now time.Time,
) {
	snapshots, ok := listSnapshots()
	if !ok {
		return
	}
	for _, listed := range snapshots {
		pane := getPane(listed.PaneID)
		snapshot, matches := livePaneSnapshot(listed, pane)
		if !matches {
			continue
		}
		providerID, match := resolveProvider(snapshot)
		if match == provider.PaneProfileAmbiguous {
			// Profile lookup can outlive the pane binding. Clear only the
			// cache tokens still owned by the session we inspected.
			live := getPane(snapshot.PaneID)
			if _, matches := livePaneSnapshot(snapshot, live); matches {
				writeCacheHitTokensWith(writer, live.Tokens, snapshot.PaneID, "", 0, false, false)
			}
			continue
		}
		var usage *core.ContextUsage
		if match == provider.PaneProfileResolved {
			usage = resolveUsage(snapshot.PaneID, pane, providerID)
		}
		writePaneCacheUsage(writer, pane.Tokens, snapshot.PaneID, usage, now.Unix(), false, paneWorking(pane))
	}
}

func paneWorking(pane herdrcli.PaneInfo) bool {
	return pane.AgentStatus != nil && *pane.AgentStatus == "working"
}

func writePaneCacheUsage(
	writer metadataTokenWriter,
	tokens map[string]string,
	paneID string,
	usage *core.ContextUsage,
	nowUnix int64,
	force, retainExistingOnEmpty bool,
) {
	if usage != nil && usage.ContextInvalidated {
		writeCacheHitTokensWith(writer, tokens, paneID, "", 0, force, false)
		return
	}
	cacheText := ""
	hit := 0.0
	if usage != nil {
		if cache := core.SidebarCache(*usage); cache != nil {
			cacheText = core.FormatCacheStatus(*cache, nowUnix)
			hit = cache.HitPercent
		}
	}
	writeCacheHitTokensWith(writer, tokens, paneID, cacheText, hit, force, retainExistingOnEmpty)
}
