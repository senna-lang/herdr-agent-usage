package codex

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"sync"
)

// Codex writes session metadata once per rollout. Cache parsed provider
// labels here, independently of the session identity cache.
var rolloutModelProviderCache sync.Map // rollout path -> provider label (possibly empty)

// RolloutModelProvider reads the model provider from the first valid
// session_meta record, without scanning the rest of the conversation.
func RolloutModelProvider(path string) string {
	if provider, ok := rolloutModelProviderCache.Load(path); ok {
		return provider.(string)
	}

	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()

	reader := bufio.NewReader(file)
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil && err != io.EOF {
			return ""
		}
		if provider, ok := modelProviderFromLine(line); ok {
			rolloutModelProviderCache.Store(path, provider)
			return provider
		}
		if err == io.EOF {
			return ""
		}
	}
}

// ModelProviderFromLines reads the model provider from the first valid
// session_meta record in a rollout's lines.
func ModelProviderFromLines(lines []string) string {
	for _, line := range lines {
		if provider, ok := modelProviderFromLine([]byte(line)); ok {
			return provider
		}
	}
	return ""
}

func modelProviderFromLine(line []byte) (string, bool) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return "", false
	}
	var parsed struct {
		Type    string `json:"type"`
		Payload *struct {
			ModelProvider string `json:"model_provider"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(line, &parsed); err != nil || parsed.Type != "session_meta" || parsed.Payload == nil {
		return "", false
	}
	return parsed.Payload.ModelProvider, true
}

// ReadTokenCountLines selects candidate usage records from a Codex rollout.
// Only candidates reach the JSON decoder. Include Unicode escapes so escaped
// event names are still recognized by the caller.
func ReadTokenCountLines(path string) ([]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	reader := bufio.NewReaderSize(file, 64*1024)
	var usage []string
	for {
		line, err := reader.ReadBytes('\n')
		if bytes.Contains(line, []byte(`"token_count"`)) || bytes.Contains(line, []byte(`\u`)) {
			usage = append(usage, string(line))
		}
		if err == io.EOF {
			return usage, nil
		}
		if err != nil {
			return nil, err
		}
	}
}
