package limitscore

import (
	"encoding/json"
	"strings"
)

// UnmarshalJSON also accepts pre-Windows quota cache entries and debug output.
// Old labels carried no stable identity; retain only their display information.
func (p *ProviderLimits) UnmarshalJSON(data []byte) error {
	type snapshot ProviderLimits
	type legacyWindow struct {
		LimitWindow
		Label string `json:"label"`
	}
	var raw struct {
		snapshot
		Primary, Secondary, Tertiary *legacyWindow
		Extra                        []*legacyWindow
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*p = ProviderLimits(raw.snapshot)
	if p.Windows != nil {
		return nil
	}
	decode := func(old *legacyWindow) *LimitWindow {
		if old == nil {
			return nil
		}
		w := &old.LimitWindow
		if w.Scope == nil && old.Label != "" {
			label := old.Label
			// Only scoped weekly readings had a composite label in old caches.
			if w.WindowMinutes != nil && *w.WindowMinutes == 7*24*60 {
				label = strings.TrimSuffix(label, " 7d")
			}
			w.Scope = &LimitScope{Label: label}
		}
		return w
	}
	extra := make([]*LimitWindow, len(raw.Extra))
	for i, w := range raw.Extra {
		extra[i] = decode(w)
	}
	p.Windows = WindowsFromSlots(decode(raw.Primary), decode(raw.Secondary), decode(raw.Tertiary), extra...)
	return nil
}
