package claude

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/fsutil"
)

const (
	contextWindowTTL         = 24 * time.Hour
	contextWindowLockTimeout = 250 * time.Millisecond
)

// ContextWindowObservation is a Claude statusline's denominator for one session.
// Use ParseContextWindowObservation to obtain a valid observation.
type ContextWindowObservation struct {
	sessionID    string
	windowTokens int
}

// ParseContextWindowObservation reads only the session UUID and context window
// size. Occupancy and cache counters still come from the transcript.
func ParseContextWindowObservation(data []byte) (ContextWindowObservation, bool) {
	var input struct {
		SessionID     string `json:"session_id"`
		ContextWindow struct {
			Size int `json:"context_window_size"`
		} `json:"context_window"`
	}
	if err := json.Unmarshal(data, &input); err != nil || input.ContextWindow.Size <= 0 ||
		!openTranscriptName.MatchString(input.SessionID+".jsonl") {
		return ContextWindowObservation{}, false
	}
	return ContextWindowObservation{strings.ToLower(input.SessionID), input.ContextWindow.Size}, true
}

type contextWindowRecord struct {
	WindowTokens int   `json:"window_tokens"`
	ObservedAtMs int64 `json:"observed_at_ms"`
}

// WriteContextWindowObservation stores a denominator beside the transcripts
// for this resolved active profile, independently of quota and notify state.
func (p ClaudeProfile) WriteContextWindowObservation(configDir string, observation ContextWindowObservation, nowMs int64) error {
	if observation.sessionID == "" || nowMs <= 0 {
		return nil
	}
	projectsRoot := p.ProjectsRoot
	if p.Implicit && configDir != "" {
		if strings.IndexByte(configDir, 0) >= 0 {
			return nil
		}
		home, _ := os.UserHomeDir()
		active := normalizePath(configDir, home)
		if !filepath.IsAbs(active) {
			return nil
		}
		// The implicit quota account stays anchored to the default. The
		// observation must instead follow the actual transcript directory.
		if active != normalizePath(p.ConfigDir, home) {
			projectsRoot = derivedProjectsRoot(active)
		}
	}
	path := contextWindowCachePath(projectsRoot)
	if path == "" {
		return nil
	}
	if err := fsutil.MkdirPrivate(filepath.Dir(path)); err != nil {
		return err
	}
	// Keep the lock file in place so every writer locks the same inode.
	lock, err := fsutil.OpenPrivateLock(path + ".lock")
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := fsutil.LockExclusiveFor(lock, contextWindowLockTimeout); err != nil {
		return err
	}
	windows, err := readContextWindows(path)
	if err != nil {
		return err
	}
	changed := false
	for id, window := range windows {
		if window.WindowTokens <= 0 || window.ObservedAtMs <= 0 || window.ObservedAtMs <= nowMs-contextWindowTTL.Milliseconds() {
			delete(windows, id)
			changed = true
		}
	}
	// Future entries are unusable to readers, but can be newer observations
	// captured by another writer before this call acquired the lock.
	if windows[observation.sessionID].ObservedAtMs <= nowMs {
		if windows == nil {
			windows = make(map[string]contextWindowRecord)
		}
		windows[observation.sessionID] = contextWindowRecord{observation.windowTokens, nowMs}
		changed = true
	}
	if !changed {
		return nil
	}
	data, err := json.Marshal(windows)
	if err != nil {
		return err
	}
	return fsutil.WritePrivateFile(path, data)
}

func contextWindowCachePath(projectsRoot string) string {
	if !filepath.IsAbs(projectsRoot) || strings.IndexByte(projectsRoot, 0) >= 0 {
		return ""
	}
	projectsRoot = filepath.Clean(projectsRoot)
	root, err := filepath.EvalSymlinks(projectsRoot)
	if errors.Is(err, os.ErrNotExist) {
		// Early statusLine callbacks can precede creation of the projects
		// directory and its parents. Stop at the first actual entry, even
		// if it is a dangling symlink that EvalSymlinks will reject.
		ancestor := projectsRoot
		for {
			_, err := os.Lstat(ancestor)
			if err == nil {
				break
			}
			if !errors.Is(err, os.ErrNotExist) {
				return ""
			}
			parent := filepath.Dir(ancestor)
			if parent == ancestor {
				return ""
			}
			ancestor = parent
		}
		root, err = filepath.EvalSymlinks(ancestor)
		if err != nil {
			return ""
		}
		// Dir preserves the cleaned path's prefix, so reattach the
		// missing suffix without resolving those entries.
		root = filepath.Join(root, projectsRoot[len(ancestor):])
	} else if err != nil {
		return ""
	}
	parent := filepath.Dir(root)
	if parent == root {
		return ""
	}
	return filepath.Join(derivedStateDir(parent), "claude-context-windows-"+filepath.Base(root)+".json")
}

func readContextWindows(path string) (map[string]contextWindowRecord, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var windows map[string]contextWindowRecord
	if err := json.Unmarshal(data, &windows); err != nil {
		return nil, nil
	}
	return windows, nil
}

func contextWindowForTranscript(transcriptPath string, nowMs int64) int {
	name := filepath.Base(transcriptPath)
	if !openTranscriptName.MatchString(name) {
		return 0
	}
	path := contextWindowCachePath(filepath.Dir(filepath.Dir(transcriptPath)))
	if path == "" {
		return 0
	}
	windows, err := readContextWindows(path)
	if err != nil {
		return 0
	}
	window := windows[strings.ToLower(strings.TrimSuffix(name, ".jsonl"))]
	if window.WindowTokens <= 0 || window.ObservedAtMs <= 0 || window.ObservedAtMs <= nowMs-contextWindowTTL.Milliseconds() || window.ObservedAtMs > nowMs {
		return 0
	}
	return window.WindowTokens
}
