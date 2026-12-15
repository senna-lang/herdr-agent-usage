package limits

type debugWindow struct {
	UsedPercentage float64         `json:"usedPercentage"`
	ResetsAt       *int64          `json:"resetsAt,omitempty"`
	WindowMinutes  *int            `json:"windowMinutes,omitempty"`
	Label          string          `json:"label,omitempty"`
	RunOut         *RunOutEstimate `json:"runOut,omitempty"`
}

// DebugProvider is the unversioned collect shape. Cache writes and v1 use ordered windows.
type DebugProvider struct {
	ProviderLimits
	// Shadow the embedded field without emitting it in the old shape.
	Windows                      []LimitWindow `json:"Windows,omitempty"`
	Primary, Secondary, Tertiary *debugWindow
	Extra                        []*debugWindow
}

// DebugSnapshot projects the legacy slots only at the command boundary.
func DebugSnapshot(p ProviderLimits) DebugProvider {
	out := DebugProvider{ProviderLimits: p}
	for i := range p.Windows {
		w := &p.Windows[i]
		legacy := &debugWindow{UsedPercentage: w.UsedPercentage, ResetsAt: w.ResetsAt, WindowMinutes: w.WindowMinutes, RunOut: w.RunOut}
		if w.Scope != nil {
			legacy.Label = windowTag(w)
		}
		switch w.Slot {
		case SlotPrimary:
			out.Primary = legacy
		case SlotSecondary:
			out.Secondary = legacy
		case SlotTertiary:
			out.Tertiary = legacy
		default:
			out.Extra = append(out.Extra, legacy)
		}
	}
	return out
}
