package limits

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/senna-lang/herdr-agent-usage/internal/limitscore"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/kimi"
)

// Kimi's managed usage endpoint is the only source of account quota. The CLI
// token is read but never refreshed or persisted by this collector.
type CollectKimiLimitsOptions struct {
	Home    string
	BaseURL string
	Fetch   func(endpoint, token string) ([]byte, error)
}

func CollectKimiLimits(nowMs int64, opts CollectKimiLimitsOptions) ProviderLimits {
	const (
		loginAction = "run /login in Kimi Code"
		decodeNote  = "If this persists, run `/login` — could not decode Kimi credential"
	)
	pl := ProviderLimits{ProviderID: "kimi", Label: "Kimi", Source: "none", FetchedAtMs: nowMs}
	home := opts.Home
	if home == "" {
		home = kimi.ResolveHome()
	}
	pl.Home = home
	pl.Installed = dirExists(home)
	endpoint, filename, err := kimiManagedCredential(home, opts.BaseURL)
	if err != nil {
		pl.Note = strPtr("Kimi managed quota is unavailable for this endpoint or login")
		return pl
	}
	path := filepath.Join(home, "credentials", filename)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		pl.Action = loginAction
		pl.Note = strPtr("no Kimi managed login — run `/login` in Kimi Code")
		return pl
	}
	if err != nil {
		pl.Note = strPtr("Kimi managed credential could not be read")
		return pl
	}
	var cred *struct {
		AccessToken string `json:"access_token"`
		ExpiresAt   int64  `json:"expires_at"`
	}
	if json.Unmarshal(data, &cred) != nil || cred == nil {
		pl.Note = strPtr(decodeNote)
		return pl
	}
	if cred.AccessToken == "" {
		pl.Action = loginAction
		pl.Note = strPtr("no usable Kimi managed login — run `/login` in Kimi Code")
		return pl
	}
	if cred.ExpiresAt == 0 {
		pl.Note = strPtr("Kimi managed credential has no known access token expiry")
		return pl
	}
	// Keep one minute for clock skew and request time.
	nowSeconds := nowMs / 1000
	if cred.ExpiresAt <= nowSeconds+60 {
		if cred.ExpiresAt <= nowSeconds {
			// Refresh metadata only matters once the access token has expired.
			var renewal struct {
				RefreshToken string `json:"refresh_token"`
			}
			if json.Unmarshal(data, &renewal) != nil {
				pl.Note = strPtr(decodeNote)
				return pl
			}
			if renewal.RefreshToken == "" {
				pl.Action = loginAction
				pl.Note = strPtr("Run `/login` — Kimi access token expired")
				return pl
			}
		}
		pl.Note = strPtr("Kimi quota unavailable until Kimi Code renews its access token")
		return pl
	}
	fetch := opts.Fetch
	if fetch == nil {
		fetch = fetchKimiUsage
	}
	body, err := fetch(endpoint, cred.AccessToken)
	if err != nil {
		pl.Note = strPtr("Kimi quota could not be read")
		return pl
	}
	response, ok := parseKimiUsage(body)
	if !ok {
		return pl
	}
	pl.Source = "kimi managed api"
	pl.Windows = limitscore.WindowsFromSlots(
		identifiedWindow(kimiWindow(response.Usages["limit_5h"], 300, nowMs, response), "kimi:5h"),
		identifiedWindow(kimiWindow(response.Usages["limit_7d"], 10080, nowMs, response), "kimi:7d"),
		identifiedWindow(kimiWindow(response.Usages["limit_month_code"], 43200, nowMs, response), "kimi:month-code"),
	)
	if !pl.HasWindows() {
		pl.Note = strPtr("Kimi reports no verifiable quota windows")
	}
	return pl
}

// kimiManagedCredential resolves the managed Kimi usage endpoint and the
// credential filename. A missing or different provider key selects the derived
// file credential. Storage is enforced only when no base or OAuth host
// override is present and the configured key equals the derived key.
func kimiManagedCredential(home, baseOverride string) (endpoint, filename string, err error) {
	var doc struct {
		Providers map[string]struct {
			BaseURL string `toml:"base_url"`
			OAuth   struct {
				Storage   string `toml:"storage"`
				Key       string `toml:"key"`
				OAuthHost string `toml:"oauth_host"`
			} `toml:"oauth"`
		} `toml:"providers"`
	}
	_, err = toml.DecodeFile(filepath.Join(home, "config.toml"), &doc)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", "", err
	}

	p := doc.Providers["managed:kimi-code"]
	envBase := os.Getenv("KIMI_CODE_BASE_URL")
	oauthEnv, oauthSet := "", false
	if v, ok := os.LookupEnv("KIMI_CODE_OAUTH_HOST"); ok {
		oauthEnv, oauthSet = v, true
	} else if v, ok := os.LookupEnv("KIMI_OAUTH_HOST"); ok {
		oauthEnv, oauthSet = v, true
	}

	base := baseOverride
	if base == "" {
		base = envBase
	}
	if base == "" {
		base = p.BaseURL
	}
	if base == "" {
		base = "https://api.kimi.com/coding/v1"
	}
	base = strings.TrimRight(base, "/")

	oauth := oauthEnv
	if !oauthSet && oauth == "" && baseOverride == "" && envBase == "" {
		oauth = p.OAuth.OAuthHost
	}
	if !oauthSet && oauth == "" {
		oauth = "https://auth.kimi.com"
	}
	oauth = strings.TrimRight(strings.TrimSpace(oauth), "/")

	endpoint, ok := kimiUsageEndpoint(base)
	if !ok || (oauth != "https://auth.kimi.com" && oauth != "https://auth.kimi.ai") {
		return "", "", fmt.Errorf("kimi endpoint not allowed")
	}

	key := "oauth/kimi-code"
	if oauth != "https://auth.kimi.com" || base != "https://api.kimi.com/coding/v1" {
		sum := sha256.Sum256([]byte(fmt.Sprintf(`{"oauthHost":%q,"baseUrl":%q}`, oauth, base)))
		key = "oauth/kimi-code-env-" + fmt.Sprintf("%x", sum[:8])
	}

	if baseOverride == "" && envBase == "" && !oauthSet && p.OAuth.Key == key {
		if s := p.OAuth.Storage; s != "" && s != "file" {
			return "", "", fmt.Errorf("kimi oauth storage %q", s)
		}
	}
	return endpoint, strings.TrimPrefix(key, "oauth/") + ".json", nil
}

func kimiUsageEndpoint(base string) (string, bool) {
	scheme, rest, found := strings.Cut(strings.TrimRight(base, "/"), "://")
	if !found || strings.ToLower(scheme) != "https" {
		return "", false
	}
	switch rest {
	case "api.kimi.com/coding/v1":
		return "https://api.kimi.com/coding/v1/usages", true
	case "api.kimi.ai/coding/v1":
		return "https://api.kimi.ai/coding/v1/usages", true
	default:
		return "", false
	}
}

func fetchKimiUsage(endpoint, token string) ([]byte, error) {
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("usage request failed")
	}
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}

type kimiCounters struct {
	Limit     json.Number `json:"limit"`
	Used      json.Number `json:"used"`
	Remaining json.Number `json:"remaining"`
	ResetTime string      `json:"resetTime"`
}

type kimiUsageResponse struct {
	Usages map[string]json.RawMessage `json:"usages"`
	Usage  kimiCounters               `json:"usage"`
	Limits []struct {
		Window struct {
			Duration int    `json:"duration"`
			TimeUnit string `json:"timeUnit"`
		} `json:"window"`
		Detail kimiCounters `json:"detail"`
	} `json:"limits"`
}

func parseKimiUsage(body []byte) (kimiUsageResponse, bool) {
	var envelope struct {
		Code *int            `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(body, &envelope) != nil {
		return kimiUsageResponse{}, false
	}
	if envelope.Code != nil {
		if *envelope.Code != 0 || len(envelope.Data) == 0 {
			return kimiUsageResponse{}, false
		}
		body = envelope.Data
	}
	var response kimiUsageResponse
	if json.Unmarshal(body, &response) != nil || response.Usages == nil {
		return kimiUsageResponse{}, false
	}
	return response, true
}

func kimiWindow(raw json.RawMessage, minutes int, nowMs int64, response kimiUsageResponse) *LimitWindow {
	if len(raw) == 0 {
		return nil
	}
	var entry struct {
		Ratio     *json.Number `json:"used_ratio"`
		ResetTime string       `json:"reset_time"`
	}
	if json.Unmarshal(raw, &entry) != nil || entry.Ratio == nil {
		return nil
	}
	ratio, err := entry.Ratio.Float64()
	if err != nil || math.IsNaN(ratio) || math.IsInf(ratio, 0) || ratio < 0 || ratio > 1 {
		return nil
	}
	instant, err := time.Parse(time.RFC3339Nano, entry.ResetTime)
	if err != nil || instant.UnixMilli() <= nowMs {
		return nil
	}
	// Absolute counters are separate from usages. Join only the same duration
	// and reset, allowing the subsecond precision difference in the API.
	counters := kimiWindowCounters(response, minutes)
	corroborated := false
	for _, counter := range counters {
		reset, err := time.Parse(time.RFC3339Nano, counter.ResetTime)
		if err != nil || math.Abs(float64(reset.Sub(instant))) > float64(2*time.Second) {
			continue
		}
		usedRatio, valid := kimiCounterRatio(counter)
		if ratio == 0 {
			if !valid || usedRatio != 0 {
				return nil
			}
			if counter.Remaining != "" {
				rem, _ := counter.Remaining.Float64()
				lim, _ := counter.Limit.Float64()
				if rem != lim {
					return nil
				}
			}
		} else if !valid || math.Abs(ratio-usedRatio) > .01 {
			return nil
		}
		corroborated = true
	}
	if ratio == 0 && !corroborated {
		return nil
	}
	seconds := instant.Unix()
	return &LimitWindow{UsedPercentage: ratio * 100, ResetsAt: &seconds, WindowMinutes: &minutes}
}

func kimiWindowCounters(response kimiUsageResponse, minutes int) []kimiCounters {
	var counters []kimiCounters
	if minutes == 10080 && response.Usage.ResetTime != "" {
		counters = append(counters, response.Usage)
	}
	for _, limit := range response.Limits {
		if limit.Window.Duration == minutes && limit.Window.TimeUnit == "TIME_UNIT_MINUTE" {
			counters = append(counters, limit.Detail)
		}
	}
	return counters
}

func kimiCounterRatio(counter kimiCounters) (float64, bool) {
	limit, err := counter.Limit.Float64()
	if err != nil || limit <= 0 {
		return 0, false
	}
	used := 0.0
	if counter.Used != "" {
		used, err = counter.Used.Float64()
	} else if counter.Remaining != "" {
		remaining, parseErr := counter.Remaining.Float64()
		err = parseErr
		used = limit - remaining
	} else {
		return 0, false
	}
	if err != nil || used < 0 || used > limit {
		return 0, false
	}
	if counter.Used != "" && counter.Remaining != "" {
		remaining, err := counter.Remaining.Float64()
		if err != nil || math.Abs(used+remaining-limit) > .01 {
			return 0, false
		}
	}
	return used / limit, true
}
