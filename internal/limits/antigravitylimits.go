/**
 * Antigravity CLI limit collection.
 *
 * Antigravity keeps no local limits file the way Claude's statusLine cache
 * does; its statusLine payload is the only local surface, exactly like this
 * provider's context resolution. The collector therefore reads the newest
 * fresh snapshot across every session under sessionsDir rather than one keyed
 * by pane or session: quota is billed per Google account, not per
 * conversation, so whichever pane last reported the account's usage speaks
 * for the whole account.
 */
package limits

import (
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/providers/antigravity"
)

// CollectAntigravityLimitsOptions injects the sessions directory for tests.
type CollectAntigravityLimitsOptions struct {
	SessionsDir string
}

// CollectAntigravityLimits builds a ProviderLimits from the freshest
// Antigravity statusLine snapshot across every known session.
//
// The report distinguishes the 5h and weekly allotments for Gemini and
// third-party models. The legacy slots keep both weekly allotments.
func CollectAntigravityLimits(nowMs int64, opts CollectAntigravityLimitsOptions) ProviderLimits {
	const providerID = "agy"
	const label = "Antigravity"

	sessionsDir := opts.SessionsDir
	if sessionsDir == "" {
		stateDir := antigravity.StateDir()
		if stateDir == "" {
			note := "no home directory"
			return ProviderLimits{ProviderID: providerID, Label: label, Source: "none", FetchedAtMs: nowMs, Note: &note}
		}
		sessionsDir = antigravity.SessionsDir(stateDir)
	}

	snap, ok := antigravity.LatestFreshSnapshot(sessionsDir, nowMs)
	if !ok {
		note := "no statusLine observation yet — see docs/antigravity-contract.md"
		return ProviderLimits{ProviderID: providerID, Label: label, Source: "none", FetchedAtMs: nowMs, Note: &note, NoReadingYet: true}
	}

	pl := ProviderLimits{
		ProviderID:  providerID,
		Label:       label,
		Source:      "antigravity statusLine",
		FetchedAtMs: nowMs,
		// The Google login agy reported in its statusLine payload.
		Identity: snap.Email,
	}
	if snap.PlanTier != "" {
		plan := snap.PlanTier
		pl.PlanType = &plan
	}
	for _, bucket := range []struct {
		id, group, legacySlot string
		minutes               int
	}{
		{"gemini-5h", "Gemini", "", 5 * 60},
		{"gemini-weekly", "Gemini", "primary", 7 * 24 * 60},
		{"3p-5h", "Third-party", "", 5 * 60},
		{"3p-weekly", "Third-party", "secondary", 7 * 24 * 60},
	} {
		w, ok := snap.Quota[bucket.id]
		if !ok {
			continue
		}
		window := quotaLimitWindow(w, bucket.minutes)
		pl.NamedWindows = append(pl.NamedWindows, NamedLimitWindow{
			ID: bucket.id, Group: bucket.group, LegacySlot: bucket.legacySlot, Window: window,
		})
		switch bucket.legacySlot {
		case "primary":
			pl.Primary = &window
		case "secondary":
			pl.Secondary = &window
		}
	}
	return pl
}

// quotaLimitWindow converts one statusLine quota bucket into a LimitWindow.
// ResetsAt is parsed from the bucket's own absolute reset_time rather than
// derived from a relative "seconds remaining" figure, which would only be
// accurate at the instant it was captured.
func quotaLimitWindow(w antigravity.QuotaWindow, minutes int) LimitWindow {
	used := (1 - w.RemainingFraction) * 100
	if used < 0 {
		used = 0
	}
	if used > 100 {
		used = 100
	}
	window := LimitWindow{UsedPercentage: used, WindowMinutes: &minutes}
	if t, err := time.Parse(time.RFC3339, w.ResetTime); err == nil {
		resetsAt := t.Unix()
		window.ResetsAt = &resetsAt
	}
	return window
}
