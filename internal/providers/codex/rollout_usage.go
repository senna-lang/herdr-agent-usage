package codex

import (
	"bufio"
	"bytes"
	"io"
	"os"
)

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
