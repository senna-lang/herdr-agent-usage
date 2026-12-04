package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
	"github.com/senna-lang/herdr-agent-usage/internal/provider"
	"github.com/senna-lang/herdr-agent-usage/internal/providers"
)

type paneContextInput struct {
	PaneID string `json:"paneId"`
	Agent  string `json:"agent"`
	PID    int    `json:"pid"`
}

type paneContextMeasurement struct {
	PaneID  string `json:"paneId"`
	Context string `json:"context"`
}

type paneContextReport struct {
	Version int                      `json:"version"`
	Panes   []paneContextMeasurement `json:"panes"`
}

type openTranscriptLookup func(pids []int) map[int][]string

func runPaneContext(args []string, stdin io.Reader, stdout, stderr io.Writer, lookup openTranscriptLookup) int {
	panes, err := parsePaneContextInput(args, stdin)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "usagebar pane-context: %v\n", err)
		return 2
	}
	if err := json.NewEncoder(stdout).Encode(collectPaneContext(panes, lookup)); err != nil {
		_, _ = fmt.Fprintf(stderr, "usagebar pane-context: write JSON: %v\n", err)
		return 1
	}
	return 0
}

func parsePaneContextInput(args []string, stdin io.Reader) ([]paneContextInput, error) {
	raw, ok, err := hostFlagValue(args, "--panes")
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("--panes is required")
	}
	var data []byte
	if raw == "-" {
		data, err = io.ReadAll(stdin)
		if err != nil {
			return nil, fmt.Errorf("read --panes from stdin: %w", err)
		}
	} else {
		data = []byte(raw)
	}
	var panes []paneContextInput
	if err := json.Unmarshal(data, &panes); err != nil {
		return nil, fmt.Errorf("--panes: %w", err)
	}
	if panes == nil {
		return nil, errors.New("--panes must be a JSON array")
	}
	seen := make(map[string]struct{}, len(panes))
	for i, pane := range panes {
		if strings.TrimSpace(pane.PaneID) == "" {
			return nil, fmt.Errorf("--panes: entry %d requires paneId", i+1)
		}
		if _, found := seen[pane.PaneID]; found {
			return nil, fmt.Errorf("--panes: duplicate paneId %q", pane.PaneID)
		}
		seen[pane.PaneID] = struct{}{}
	}
	return panes, nil
}

func collectPaneContext(panes []paneContextInput, lookup openTranscriptLookup) paneContextReport {
	report := paneContextReport{Version: 1, Panes: []paneContextMeasurement{}}
	type candidate struct {
		pane     paneContextInput
		resolver provider.OpenTranscriptUsageProvider
	}
	var candidates []candidate
	var pids []int
	seen := make(map[int]struct{})
	for _, pane := range panes {
		if pane.PID <= 0 {
			continue
		}
		resolver, ok := providers.FindProvider(pane.Agent).(provider.OpenTranscriptUsageProvider)
		if !ok {
			continue
		}
		candidates = append(candidates, candidate{pane, resolver})
		if _, found := seen[pane.PID]; !found {
			seen[pane.PID] = struct{}{}
			pids = append(pids, pane.PID)
		}
	}
	if len(pids) == 0 {
		return report
	}
	pathsByPID := lookup(pids)
	for _, c := range candidates {
		paths := pathsByPID[c.pane.PID]
		if len(paths) == 0 {
			continue
		}
		if usage := c.resolver.ResolveOpenTranscriptUsage(paths); usage != nil {
			if text := core.FormatUsageStatus(*usage, core.FormatUsageOptions{}); text != "" {
				report.Panes = append(report.Panes, paneContextMeasurement{c.pane.PaneID, text})
			}
		}
	}
	return report
}
