/**
 * Grok (xAI SuperGrok) limit collection: auth parsing, the web billing and
 * opt-in agent stdio billing sources, and the identity / borrowed-window fallback.
 */
package limits

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/planlabels"
)

// grokLoginAction is the command that restores a missing or expired Grok login.
const grokLoginAction = "grok login"

// grokCursorAuthKey is the auth.json entry of a login made through Cursor.
const grokCursorAuthKey = "cursor::session"

// GrokAuthEntry is one auth.json entry.
type GrokAuthEntry struct {
	// ViaCursor marks a login that bills a Cursor plan instead of an xAI account.
	ViaCursor bool
	Email     *string
	AuthMode  *string
	TeamID    *string
	ExpiresAt *string
	Key       *string
}

// ParseGrokAuthJSON prefers SuperGrok (auth.x.ai), then an older xAI login, then
// a Cursor login, then whatever single entry remains.
func ParseGrokAuthJSON(raw string) *GrokAuthEntry {
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return nil
	}
	if len(obj) == 0 {
		return nil
	}
	var preferredKey string
	var preferredVal any
	for k, v := range obj {
		if strings.Contains(k, "auth.x.ai") {
			preferredKey, preferredVal = k, v
			break
		}
	}
	if preferredKey == "" {
		for k, v := range obj {
			if strings.Contains(k, "accounts.x.ai") {
				preferredKey, preferredVal = k, v
				break
			}
		}
	}
	if preferredKey == "" {
		if v, ok := obj[grokCursorAuthKey]; ok {
			preferredKey, preferredVal = grokCursorAuthKey, v
		}
	}
	if preferredKey == "" {
		for _, v := range obj {
			preferredVal = v
			break
		}
	}
	vm, ok := preferredVal.(map[string]any)
	if !ok {
		return nil
	}
	entry := &GrokAuthEntry{ViaCursor: preferredKey == grokCursorAuthKey}
	if s, ok := vm["email"].(string); ok {
		entry.Email = &s
	}
	if s, ok := vm["auth_mode"].(string); ok {
		entry.AuthMode = &s
	}
	if s, ok := vm["team_id"].(string); ok {
		entry.TeamID = &s
	}
	if s, ok := vm["expires_at"].(string); ok {
		entry.ExpiresAt = &s
	}
	if s, ok := vm["key"].(string); ok {
		entry.Key = &s
	}
	return entry
}

// ResolveGrokAuthPath returns $GROK_HOME/auth.json or ~/.grok/auth.json.
func ResolveGrokAuthPath() string {
	if home := os.Getenv("GROK_HOME"); home != "" {
		return filepath.Join(home, "auth.json")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".grok", "auth.json")
}

// ProviderLimitsFromBillingResult builds a window from x.ai/billing JSON-RPC result (cents).
func ProviderLimitsFromBillingResult(result any, nowMs int64, email *string) *ProviderLimits {
	r, ok := result.(map[string]any)
	if !ok {
		return nil
	}
	limitCents := nestedVal(r, "monthlyLimit", "val")
	usedCents := nestedVal(r, "usage", "totalUsed", "val")
	if usedCents == nil {
		usedCents = nestedVal(r, "usage", "includedUsed", "val")
	}
	if limitCents == nil || *limitCents <= 0 || usedCents == nil {
		return nil
	}
	usedPercentage := math.Min(100, math.Max(0, (*usedCents / *limitCents)*100))
	wm := 30 * 24 * 60
	primary := &LimitWindow{ID: "xai-oauth:included:1mo", UsedPercentage: usedPercentage, WindowMinutes: &wm}
	if cycle, ok := r["billingCycle"].(map[string]any); ok {
		if end, ok := cycle["billingPeriodEnd"].(string); ok && end != "" {
			if sec := parseResetsAtEpochSeconds(end); sec != nil {
				primary.ResetsAt = sec
			}
		}
	}
	note := fmt.Sprintf("used $%.2f / $%.2f", *usedCents/100, *limitCents/100)
	if email != nil {
		note = "account " + *email + " · " + note
	}
	return &ProviderLimits{
		ProviderID:  "grok",
		Label:       "Grok",
		Windows:     []LimitWindow{primary.InSlot(SlotPrimary)},
		Source:      "grok agent stdio x.ai/billing",
		FetchedAtMs: nowMs,
		Note:        &note,
	}
}

func nestedVal(m map[string]any, keys ...string) *float64 {
	cur := any(m)
	for _, k := range keys {
		obj, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = obj[k]
	}
	switch v := cur.(type) {
	case float64:
		return &v
	case int:
		f := float64(v)
		return &f
	case int64:
		f := float64(v)
		return &f
	default:
		return nil
	}
}

// CollectGrokLimitsOptions injects optional network helpers for tests.
type CollectGrokLimitsOptions struct {
	AuthPath        string
	FetchWebBilling func(key string) *LimitWindow // returns primary window from web
	FetchPlanTier   func(key string) *string
	// TryBillingRPC replaces the agent stdio x.ai/billing probe. When set, no grok
	// process is launched, and a nil answer is reported as a failed probe.
	TryBillingRPC func(nowMs int64, email *string) *ProviderLimits
	// FeedsRoutedPanes marks the row that panes routed from other harnesses draw
	// on. Only then does a Cursor login keep an observed xAI account.
	FeedsRoutedPanes bool
}

// grokRPCEnv opts in to the agent stdio billing probe. Only the exact value
// "1" enables it: launching the vendor CLI is a side effect the user must
// choose deliberately, so unset, empty, and every other value keep it off.
const grokRPCEnv = "USAGEBAR_ENABLE_GROK_RPC"

// Brief diagnostic reasons for a probe that produced no windows. Each names the
// one step that stopped, so the identity-only note says what was actually tried.
const (
	grokRPCDisabledReason    = "agent stdio RPC disabled; set USAGEBAR_ENABLE_GROK_RPC=1 to probe"
	grokRPCUnavailableReason = "grok executable unavailable"
	grokRPCFailedReason      = "agent stdio x.ai/billing probe failed"
)

// TryGrokBillingRPC runs `grok agent stdio` x.ai/billing when the probe is
// opted in via USAGEBAR_ENABLE_GROK_RPC=1. Otherwise it returns nil and starts
// no process.
func TryGrokBillingRPC(nowMs int64, email *string) *ProviderLimits {
	probed, _ := tryGrokBillingRPC(nowMs, email)
	return probed
}

// tryGrokBillingRPC is TryGrokBillingRPC with a diagnosis. The reason is empty
// on success; otherwise it says whether the probe was disabled, the grok
// executable could not be found, or the probe ran without a usable reply.
func tryGrokBillingRPC(nowMs int64, email *string) (*ProviderLimits, string) {
	// The opt-in gate runs before any lookup or command construction, so a
	// disabled probe never touches the executable path or spawns a process.
	if os.Getenv(grokRPCEnv) != "1" {
		return nil, grokRPCDisabledReason
	}
	// Resolve the executable once and launch that exact path, so the reason
	// reported for a missing binary is the one the launch itself would hit.
	name := os.Getenv("GROK_BIN")
	if name == "" {
		name = "grok"
	}
	binary, err := exec.LookPath(name)
	if err != nil {
		return nil, grokRPCUnavailableReason
	}
	// Two line-delimited JSON-RPC requests: an initialize that declares file and
	// terminal capabilities as false, then x.ai/billing. Nothing else is ever
	// requested from the CLI.
	initMsg := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": "1",
			"clientCapabilities": map[string]any{
				"fs":       map[string]any{"readTextFile": false, "writeTextFile": false},
				"terminal": false,
			},
		},
	}
	billingMsg := map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "x.ai/billing",
		"params":  map[string]any{},
	}
	initB, _ := json.Marshal(initMsg)
	billB, _ := json.Marshal(billingMsg)
	input := string(initB) + "\n" + string(billB) + "\n"

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "agent", "stdio")
	cmd.Stdin = strings.NewReader(input)
	var stdoutBuf bytes.Buffer
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = nil
	runErr := cmd.Run()
	stdout := stdoutBuf.Bytes()
	// A non-zero exit still counts when it left a reply on stdout.
	if runErr != nil && len(stdout) == 0 {
		return nil, grokRPCFailedReason
	}
	// The x.ai/billing reply is the first line whose request id is 2.
	var result map[string]any
	for _, line := range strings.Split(string(stdout), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var msg struct {
			ID     *int           `json:"id"`
			Result map[string]any `json:"result"`
		}
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			continue
		}
		if msg.ID != nil && *msg.ID == 2 && msg.Result != nil {
			result = msg.Result
			break
		}
	}
	if result == nil {
		return nil, grokRPCFailedReason
	}
	probed := ProviderLimitsFromBillingResult(result, nowMs, email)
	if probed == nil {
		return nil, grokRPCFailedReason
	}
	return probed, ""
}

// CollectGrokLimits reads auth and applies identity / web billing.
// When opts fetchers are nil, production HTTP implementations are used.
// Every dead end falls back to another agent's observation of the same xAI
// account (see windowpool.go): Grok's meters need a fresh `grok login`, which
// a subscription driven through another harness never performs. A Cursor login
// is the exception: the observed account is not its own, so it is returned
// RoutedOnly.
func CollectGrokLimits(nowMs int64, opts CollectGrokLimitsOptions) ProviderLimits {
	path := opts.AuthPath
	if path == "" {
		path = ResolveGrokAuthPath()
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if b := borrowGrokWindows(nil, nil, nowMs); b != nil {
			return *b
		}
		note := "no ~/.grok/auth.json — run `" + grokLoginAction + "`"
		return ProviderLimits{ProviderID: "grok", Label: "Grok", Source: "none", FetchedAtMs: nowMs, Note: &note, Action: grokLoginAction}
	}
	auth := ParseGrokAuthJSON(string(raw))
	if auth == nil {
		if b := borrowGrokWindows(nil, nil, nowMs); b != nil {
			return *b
		}
		note := "no ~/.grok/auth.json — run `" + grokLoginAction + "`"
		return ProviderLimits{ProviderID: "grok", Label: "Grok", Source: "none", FetchedAtMs: nowMs, Note: &note, Action: grokLoginAction}
	}

	// A Cursor login bills a Cursor plan. Stop before any xAI step: grok.com must
	// not receive its token. An xAI account observed by another harness is not
	// this login's, so only panes routed to xAI from another harness may draw on
	// it, and only the row they draw on borrows it.
	if auth.ViaCursor {
		if opts.FeedsRoutedPanes {
			if b := borrowGrokWindows(nil, nil, nowMs); b != nil {
				b.RoutedOnly = true
				return *b
			}
		}
		note := "signed in through Cursor · plan limits are not supported"
		return ProviderLimits{
			ProviderID: "grok", Label: "Grok",
			Source: "grok auth.json (identity only)", FetchedAtMs: nowMs, Note: &note,
		}
	}

	if auth.ExpiresAt != nil {
		if t, err := time.Parse(time.RFC3339, *auth.ExpiresAt); err == nil && t.UnixMilli() < nowMs {
			if b := borrowGrokWindows(auth.Email, nil, nowMs); b != nil {
				return *b
			}
			note := "token expired"
			if auth.Email != nil {
				note = fmt.Sprintf("token expired (%s) — run `%s`", *auth.Email, grokLoginAction)
			} else {
				note = "token expired (unknown) — run `" + grokLoginAction + "`"
			}
			return ProviderLimits{ProviderID: "grok", Label: "Grok", Source: "grok auth.json", FetchedAtMs: nowMs, Note: &note, Action: grokLoginAction}
		}
	}

	fetchPlan := opts.FetchPlanTier
	if fetchPlan == nil {
		fetchPlan = func(key string) *string {
			return FetchGrokSubscriptionTier(key, "")
		}
	}
	fetchWeb := opts.FetchWebBilling
	if fetchWeb == nil {
		fetchWeb = func(key string) *LimitWindow {
			snap := FetchGrokWebBilling(key, "")
			if snap == nil {
				return nil
			}
			return LimitWindowFromWebBilling(*snap, nowMs)
		}
	}

	var plan *string
	if auth.Key != nil && *auth.Key != "" {
		if tier := fetchPlan(*auth.Key); tier != nil {
			plan = planlabels.GrokPlanLabel(tier)
		}
	}

	if auth.Key != nil && *auth.Key != "" {
		if primary := fetchWeb(*auth.Key); primary != nil {
			var note *string
			if auth.Email != nil {
				n := "account " + *auth.Email
				note = &n
			}
			return ProviderLimits{
				ProviderID: "grok", Label: "Grok", Windows: []LimitWindow{primary.InSlot(SlotPrimary)}, PlanType: plan,
				Source: "grok.com GetGrokCreditsConfig", FetchedAtMs: nowMs, Note: note,
			}
		}
	}

	// An injected probe replaces the real launch entirely, so its nil answer has
	// no finer diagnosis and reports the generic failure.
	var probed *ProviderLimits
	var probeReason string
	if opts.TryBillingRPC != nil {
		probed = opts.TryBillingRPC(nowMs, auth.Email)
		if probed == nil {
			probeReason = grokRPCFailedReason
		}
	} else {
		probed, probeReason = tryGrokBillingRPC(nowMs, auth.Email)
	}
	if probed != nil {
		probed.PlanType = plan
		return *probed
	}

	if b := borrowGrokWindows(auth.Email, plan, nowMs); b != nil {
		return *b
	}
	email := "signed in"
	if auth.Email != nil {
		email = *auth.Email
	}
	note := email + " · rate meters unavailable (web billing failed; " + probeReason + ")"
	return ProviderLimits{
		ProviderID: "grok", Label: "Grok", PlanType: plan,
		Source: "grok auth.json (identity only)", FetchedAtMs: nowMs, Note: &note,
	}
}

// borrowGrokWindows takes another agent's observation of this xAI account
// when Grok's own meters are unavailable. A plan tier already resolved from
// grok.com is kept: it is first-hand even when the windows are not. With a nil
// email it takes the only observed account, and the caller decides how that may
// be shown.
func borrowGrokWindows(email *string, plan *string, nowMs int64) *ProviderLimits {
	account := ""
	if email != nil {
		account = *email
	}
	borrowed := borrowWindows("grok", "Grok", account, nowMs)
	if borrowed != nil && plan != nil {
		borrowed.PlanType = plan
	}
	return borrowed
}
