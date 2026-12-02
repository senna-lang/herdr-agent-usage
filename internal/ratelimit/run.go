/**
 * Reads rate_limits from the statusLine stdin and sends notifications when
 * a window crosses a bucket threshold (5h and 7d). Toast body presentation
 * follows LimitPercent; bucket decisions stay remaining-based.
 */
package ratelimit

import "github.com/senna-lang/herdr-agent-usage/internal/core"

// ShowNotificationFn displays a toast; returns whether it was shown.
type ShowNotificationFn func(title, body string) bool

// DeliverFn delivers one due toast with the bucket that fired it; it
// returns whether the toast was shown (and so may be recorded as such).
type DeliverFn func(bucket Bucket, text NotificationText) bool

func decideWindow(
	input *RateWindowInput,
	previous *WindowState,
	thresholds []int,
) (*WindowState, *Bucket) {
	if input == nil {
		return previous, nil
	}
	decision := DecideBucketWithThresholds(WindowInput{
		UsedPercentage: input.UsedPercentage,
		ResetsAt:       input.ResetsAt,
	}, previous, thresholds)
	return &decision.NewState, decision.BucketToNotify
}

// ProcessWindowWith applies the configured bucket decision for one Claude
// window and passes any fired bucket to the delivery callback.
func ProcessWindowWith(
	key WindowKey,
	input *RateWindowInput,
	previous *WindowState,
	nowMs int64,
	thresholds []int,
	deliver DeliverFn,
	percent core.LimitPercent,
) *WindowState {
	next, bucket := decideWindow(input, previous, thresholds)
	if bucket == nil {
		return next
	}
	text := FormatNotificationBody(key, *bucket, input.ResetsAt, nowMs, percent)
	return ApplyNotifyResult(previous, *next, deliver(*bucket, text))
}

// RunRateLimitCheck parses stdin JSON and updates Claude notify state under lock
// in the default (env/CLAUDE_CONFIG_DIR-derived) state dir.
func RunRateLimitCheck(stdinJSON string, nowMs int64, notify ShowNotificationFn) {
	RunRateLimitCheckIn("", stdinJSON, nowMs, notify)
}

// RunRateLimitCheckIn is RunRateLimitCheck scoped to an explicit per-profile
// state dir, so two Claude accounts keep independent notify state.
func RunRateLimitCheckIn(stateDir string, stdinJSON string, nowMs int64, notify ShowNotificationFn) {
	RunRateLimitCheckWithThresholdsIn(stateDir, stdinJSON, nowMs, nil, notify, "")
}

// RunRateLimitCheckWithThresholdsIn applies the configured remaining-percent
// thresholds to one profile's statusline rate-limit update.
func RunRateLimitCheckWithThresholdsIn(
	stateDir string,
	stdinJSON string,
	nowMs int64,
	thresholds []int,
	notify ShowNotificationFn,
	percent core.LimitPercent,
) {
	if notify == nil {
		return
	}
	rateLimits := ParseRateLimits(stdinJSON)
	if rateLimits == nil {
		return
	}
	if rateLimits.FiveHour == nil && rateLimits.SevenDay == nil {
		return
	}
	release, ok := acquireLock(stateDir)
	if !ok {
		return
	}
	defer release()

	current := readClaudeStateIn(stateDir)
	fiveHour, fiveHourBucket := decideWindow(rateLimits.FiveHour, current.FiveHour, thresholds)
	sevenDay, sevenDayBucket := decideWindow(rateLimits.SevenDay, current.SevenDay, thresholds)
	if err := writeClaudeStateIn(stateDir, ClaudeNotifyState{FiveHour: fiveHour, SevenDay: sevenDay}); err != nil {
		return
	}

	// A false result does not prove the toast was never shown. Keep both
	// buckets recorded so the same threshold is not delivered again.
	if fiveHourBucket != nil {
		text := FormatNotificationBody(WindowFiveHour, *fiveHourBucket, rateLimits.FiveHour.ResetsAt, nowMs, percent)
		notify(text.Title, text.Body)
	}
	if sevenDayBucket != nil {
		text := FormatNotificationBody(WindowSevenDay, *sevenDayBucket, rateLimits.SevenDay.ResetsAt, nowMs, percent)
		notify(text.Title, text.Body)
	}
}
