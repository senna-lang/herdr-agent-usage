/**
 * Package-wide test defaults.
 */
package limits

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestMain points the window pool at a path that cannot exist.
//
// Collectors now fall back to another agent's observations, so without this a
// developer's real ~/.omp/agent/agent.db would leak into every "no data"
// assertion and the suite would pass or fail depending on whose machine ran
// it. A test that wants observations overrides the variable with t.Setenv.
//
// The OpenCode Go collector stores per-database state; it goes to a scratch
// directory instead of the developer's ~/.claude/herdr-usagebar.
func TestMain(m *testing.M) {
	_ = os.Setenv("USAGEBAR_OMP_AGENT_DB", filepath.Join(os.TempDir(), "usagebar-absent-agent.db"))
	stateDir, err := os.MkdirTemp("", "usagebar-opencode-go-state-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "create opencode-go state dir:", err)
		os.Exit(1)
	}
	_ = os.Setenv(openCodeGoStateDirEnv, stateDir)
	code := m.Run()
	_ = os.RemoveAll(stateDir)
	os.Exit(code)
}
