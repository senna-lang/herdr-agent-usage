package kimi

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
	"github.com/senna-lang/herdr-agent-usage/internal/fsutil"
)

const maxIndexLine = 1024 * 1024
const tailBytes = 4 * 1024 * 1024

type indexEntry struct {
	SessionID  string `json:"sessionId"`
	SessionDir string `json:"sessionDir"`
	WorkDir    string `json:"workDir"`
}

type wireRecord struct {
	Type       string `json:"type"`
	AgentID    string `json:"agentId"`
	UsageScope string `json:"usageScope"`
	Usage      struct {
		InputOther         *int `json:"inputOther"`
		InputCacheRead     *int `json:"inputCacheRead"`
		InputCacheCreation *int `json:"inputCacheCreation"`
	} `json:"usage"`
}

// ResolveUsageIn uses an exact index entry. A cwd is only a consistency check;
// it never selects among sessions because multiple panes can share one cwd.
func ResolveUsageIn(home, sessionID string, cwd *string) *core.ContextUsage {
	usage := resolveUsageIn(home, sessionID, cwd)
	if usage != nil && usage.ContextInvalidated {
		return nil
	}
	return usage
}

func resolveUsageIn(home, sessionID string, cwd *string) *core.ContextUsage {
	path := sessionWirePath(home, sessionID, cwd)
	if path == "" {
		return nil
	}
	lines, err := fsutil.ReadLastNLines(path, tailBytes)
	if err != nil {
		return nil
	}
	// The last completed turn request is a measured prompt size. Session-wide
	// usage.record totals would grow forever and are not context occupancy.
	for i := len(lines) - 1; i >= 0; i-- {
		var record wireRecord
		if json.Unmarshal([]byte(lines[i]), &record) != nil || record.AgentID != "main" {
			continue
		}
		if record.Type == "context.clear" || record.Type == "context.apply_compaction" {
			return nil
		}
		// Undo persists agent.switched, then context.undo, then context.undone.
		// Any of those invalidates an older main-turn measurement, so it must not be revived.
		if record.Type == "agent.switched" || record.Type == "context.undo" ||
			record.Type == "context.undone" {
			return &core.ContextUsage{ContextInvalidated: true}
		}
		if record.Type != "usage.record" || record.UsageScope != "turn" {
			continue
		}
		fresh, read, creation := record.Usage.InputOther, record.Usage.InputCacheRead, record.Usage.InputCacheCreation
		if fresh == nil || read == nil || creation == nil || *fresh < 0 || *read < 0 || *creation < 0 {
			return nil
		}
		return &core.ContextUsage{
			ContextTokens: *fresh + *read + *creation,
			Cache:         core.CacheFromTokenCounts(*fresh, *read, *creation),
		}
	}
	return nil
}

func sessionWirePath(home, sessionID string, cwd *string) string {
	if home == "" || sessionID == "" || filepath.Base(sessionID) != sessionID || sessionID == "." || sessionID == ".." {
		return ""
	}
	file, err := os.Open(filepath.Join(home, "session_index.jsonl"))
	if err != nil {
		return ""
	}
	defer file.Close()
	root := filepath.Join(home, "sessions")
	scan := bufio.NewScanner(file)
	scan.Buffer(make([]byte, 64*1024), maxIndexLine)
	var selected string
	for scan.Scan() {
		var entry indexEntry
		if json.Unmarshal(scan.Bytes(), &entry) != nil || entry.SessionID != sessionID {
			continue
		}
		if cwd != nil && *cwd != "" && filepath.Clean(entry.WorkDir) != filepath.Clean(*cwd) {
			continue
		}
		// The index is data, not authority to read arbitrary paths. Require the
		// documented sessions/<workspace>/<session> shape below this home.
		dir := filepath.Clean(entry.SessionDir)
		rel, err := filepath.Rel(root, dir)
		if err != nil || !filepath.IsAbs(dir) || strings.HasPrefix(rel, "..") || filepath.Base(dir) != sessionID || len(strings.Split(rel, string(filepath.Separator))) != 2 {
			continue
		}
		path := filepath.Join(dir, "agents", "main", "wire.jsonl")
		if !plainSessionPath(root, path) {
			continue
		}
		if selected != "" && selected != path {
			return ""
		}
		selected = path
	}
	if scan.Err() != nil {
		return ""
	}
	return selected
}

// Refuse symlinks in the index-selected path, including the wire file. An
// index entry must not redirect a usage read into credentials or another pane.
func plainSessionPath(root, path string) bool {
	for current := root; ; {
		info, err := os.Lstat(current)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return false
		}
		if current == path {
			return info.Mode().IsRegular()
		}
		rel, err := filepath.Rel(current, path)
		if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
			return false
		}
		current = filepath.Join(current, strings.Split(rel, string(filepath.Separator))[0])
	}
}
