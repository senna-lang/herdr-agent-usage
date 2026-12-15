/**
 * Ties the rate and projection pieces together and attaches a `runOut`
 * estimate to each window. The rate is chosen by window length:
 *
 *   - Short window (session, <= ShortWindowMaxMin): the recent
 *     instantaneous pace from history (approach B) — catches a burst you're
 *     doing right now.
 *   - Long window (weekly / monthly): elapsed-average
 *     `used% / elapsedMinutes` where elapsed is inferred from
 *     windowMinutes − timeToReset. A min-elapsed floor dampens the rate
 *     right after reset so a tiny numerator does not explode the pace.
 *     Needs no history.
 *
 * Pure: takes the previous history in and returns the next history out, so
 * persistence (IO) lives entirely in the caller (the pane loop).
 */
package limits

import (
	"crypto/sha256"
	"fmt"
	"math"
	"slices"
)

// RunOutOptions bundles history + rate options for EnrichRunOut.
type RunOutOptions struct {
	History HistoryOptions
	Rate    RateOptions
}

// DefaultRunOutOptions are production defaults.
var DefaultRunOutOptions = RunOutOptions{
	History: DefaultHistoryOptions,
	Rate:    DefaultRateOptions,
}

// ShortWindowMaxMin: windows at or below this length use the instantaneous recent rate.
const ShortWindowMaxMin = 360

// LongWindowMinElapsedMin floors elapsed minutes for long-window pace.
// Prevents "5% used in the first 10 minutes" from projecting an absurd rate.
// 12h sits between "a few hours" and "one day".
const LongWindowMinElapsedMin = 12 * 60

// Legacy provider:slot keys prove neither the reading's owner nor the meter.
// Start cold instead of carrying a burst across a login or plan change.
func historyKey(p ProviderLimits, id string) string {
	if id == "" {
		return ""
	}
	parts := [5]string{"profile", p.Family, p.ProviderID, p.ProfileID, id}
	if p.Account != "" && p.Family != "" {
		parts = [5]string{"account", p.Family, p.Account, "", id}
	} else if p.ProviderID == "" {
		return ""
	}
	// Quote each component before hashing so separators inside IDs cannot alias.
	return fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%q", parts)))
}

// ElapsedAverageRatePerMin is the long-window pace (%/min): used% divided by
// minutes elapsed since the window started (inferred from ResetsAt), not by
// the full window length.
//
// elapsed = clamp(windowMinutes − timeToReset, minElapsed, windowMinutes)
// When ResetsAt is missing, falls back to used% / windowMinutes.
func ElapsedAverageRatePerMin(w LimitWindow, nowMs int64, minElapsedMin int) *float64 {
	if w.WindowMinutes == nil || *w.WindowMinutes <= 0 {
		return nil
	}
	used := math.Max(0, math.Min(100, w.UsedPercentage))
	if used <= 0 {
		return nil
	}

	windowMin := float64(*w.WindowMinutes)
	floor := float64(minElapsedMin)
	if floor < 1 {
		floor = 1
	}
	if floor > windowMin {
		floor = windowMin
	}

	if w.ResetsAt == nil || *w.ResetsAt <= 0 {
		rate := used / windowMin
		return &rate
	}

	timeToResetMin := float64(*w.ResetsAt*1000-nowMs) / 60_000
	rawElapsed := windowMin - timeToResetMin
	elapsed := math.Min(windowMin, math.Max(floor, rawElapsed))
	rate := used / elapsed
	return &rate
}

// EnrichRunOutResult is the enriched providers plus updated history.
type EnrichRunOutResult struct {
	Providers []ProviderLimits
	History   UsageHistory
}

// EnrichRunOut records samples for short windows, then returns the providers
// with runOut attached and the updated history.
func EnrichRunOut(
	providers []ProviderLimits,
	prevHistory UsageHistory,
	nowMs int64,
	opts RunOutOptions,
) EnrichRunOutResult {
	history := make(UsageHistory, len(prevHistory))
	for k, series := range prevHistory {
		if len(k) == sha256.Size*2 && len(series) > 0 && series[len(series)-1].T >= nowMs-opts.History.HorizonMs {
			history[k] = series
		}
	}
	next := slices.Clone(providers)
	sampled := make(map[string]bool)
	for i, p := range providers {
		next[i].Windows = slices.Clone(p.Windows)
		for j := range next[i].Windows {
			w := &next[i].Windows[j]
			var rate *float64
			if w.WindowMinutes != nil && *w.WindowMinutes > ShortWindowMaxMin {
				rate = ElapsedAverageRatePerMin(*w, nowMs, LongWindowMinElapsedMin)
			} else if uniqueWindowID(p.Windows, j) && isFinite(w.UsedPercentage) {
				if key := historyKey(p, w.ID); key != "" {
					// A proven account can be shown under multiple configured profiles.
					if !sampled[key] {
						history[key] = recordSeries(history[key], UsageSample{T: nowMs, Used: w.UsedPercentage}, opts.History)
						sampled[key] = true
					}
					rate = RecentRatePerMin(history[key], nowMs, opts.Rate)
				}
			}
			w.RunOut = nil
			if estimate := ProjectRunOut(*w, rate, nowMs); estimate != nil && estimate.EmptyBeforeReset {
				w.RunOut = estimate
			}
		}
	}
	return EnrichRunOutResult{Providers: next, History: history}
}

// A missing or repeated ID cannot safely select a historical series.
func uniqueWindowID(windows []LimitWindow, index int) bool {
	id := windows[index].ID
	if id == "" {
		return false
	}
	for j := range windows {
		if j != index && windows[j].ID == id {
			return false
		}
	}
	return true
}
