package limits

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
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
	pl := ProviderLimits{ProviderID: "kimi", Label: "Kimi", Source: "none", FetchedAtMs: nowMs}
	home := opts.Home
	if home == "" {
		home = kimi.ResolveHome()
	}
	pl.Home = home
	pl.Installed = dirExists(home)
	base := opts.BaseURL
	if base == "" {
		base = os.Getenv("KIMI_CODE_BASE_URL")
	}
	if base == "" {
		base = kimiConfiguredBaseURL(home)
	}
	if base == "" {
		base = "https://api.kimi.com/coding/v1"
	}
	endpoint, ok := kimiUsageEndpoint(base)
	if !ok {
		pl.Note = strPtr("Kimi managed quota is unavailable for this endpoint")
		return pl
	}
	// Match the CLI's default and global managed OAuth keys. Never search the
	// credential directory for a token from an unrelated/custom endpoint.
	path := filepath.Join(home, "credentials", kimiCredentialName(base))
	data, err := os.ReadFile(path)
	if err != nil {
		pl.Action = "run /login in Kimi Code"
		pl.Note = strPtr("no Kimi managed login — run `/login` in Kimi Code")
		return pl
	}
	var cred struct {
		AccessToken string `json:"access_token"`
		ExpiresAt   int64  `json:"expires_at"`
	}
	// expires_at is Unix seconds. Keep one minute for clock skew and request time.
	if json.Unmarshal(data, &cred) != nil || cred.AccessToken == "" || cred.ExpiresAt <= nowMs/1000+60 {
		pl.Action = "run /login in Kimi Code"
		pl.Note = strPtr("Kimi login is expired or unavailable — run `/login` in Kimi Code")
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
	pl.Primary = kimiWindow(response.Usages["limit_5h"], 300, nowMs, response)
	pl.Secondary = kimiWindow(response.Usages["limit_7d"], 10080, nowMs, response)
	pl.Tertiary = kimiWindow(response.Usages["limit_month_code"], 43200, nowMs, response)
	if !pl.HasWindows() {
		pl.Note = strPtr("Kimi reports no verifiable quota windows")
	}
	return pl
}

func kimiConfiguredBaseURL(home string) string {
	var config struct {
		Providers map[string]struct {
			BaseURL string `toml:"base_url"`
		} `toml:"providers"`
	}
	if _, err := toml.DecodeFile(filepath.Join(home, "config.toml"), &config); err != nil {
		return ""
	}
	return config.Providers["managed:kimi-code"].BaseURL
}

func kimiCredentialName(base string) string {
	if strings.TrimRight(base, "/") == "https://api.kimi.com/coding/v1" {
		return "kimi-code.json"
	}
	key := fmt.Sprintf(`{"oauthHost":"https://auth.kimi.com","baseUrl":"%s"}`, strings.TrimRight(base, "/"))
	digest := sha256.Sum256([]byte(key))
	return fmt.Sprintf("kimi-code-env-%x.json", digest[:8])
}

func kimiUsageEndpoint(base string) (string, bool) {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Port() != "" || (u.Hostname() != "api.kimi.com" && u.Hostname() != "api.kimi.ai") || strings.TrimRight(u.Path, "/") != "/coding/v1" {
		return "", false
	}
	return "https://" + u.Hostname() + "/coding/v1/usages", true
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
		Ratio     *float64 `json:"used_ratio"`
		ResetTime string   `json:"reset_time"`
	}
	if json.Unmarshal(raw, &entry) != nil || entry.Ratio == nil || math.IsNaN(*entry.Ratio) || math.IsInf(*entry.Ratio, 0) || *entry.Ratio < 0 || *entry.Ratio > 1 {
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
		if !valid || math.Abs(*entry.Ratio-usedRatio) > .01 {
			return nil
		}
		corroborated = true
	}
	if *entry.Ratio == 0 && !corroborated {
		return nil
	}
	seconds := instant.Unix()
	return &LimitWindow{UsedPercentage: *entry.Ratio * 100, ResetsAt: &seconds, WindowMinutes: &minutes}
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
