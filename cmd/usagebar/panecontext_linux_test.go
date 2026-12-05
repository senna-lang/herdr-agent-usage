package main

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestPaneContextLinuxUsesWritableTranscript(t *testing.T) {
	day := newPaneContextCodexDay(t)
	project := t.TempDir()
	readOnlyPath := writePaneContextCodexRollout(t, day, "019f656b-0657-78e2-b16f-9ed6b087283a", project, 2000)
	writablePath := writePaneContextCodexRollout(t, day, "019f656b-0657-78e2-b16f-9ed6b087283b", project, 6000)

	readOnly, err := os.Open(readOnlyPath)
	if err != nil {
		t.Fatal(err)
	}
	defer readOnly.Close()
	writable, err := os.OpenFile(writablePath, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer writable.Close()

	stdin := strings.NewReader(fmt.Sprintf(`[{"paneId":"window:2/pane:8","agent":"codex","pid":%d}]`, os.Getpid()))
	var stdout, stderr bytes.Buffer
	if code := runPaneContext([]string{"--panes", "-"}, stdin, &stdout, &stderr, lookupOpenTranscripts); code != 0 {
		t.Fatalf("exit %d: %s", code, &stderr)
	}
	assertPaneContextJSON(t, &stdout, `{"version":1,"panes":[{"paneId":"window:2/pane:8","context":"⛁ 60% (6.0k)"}]}`)
}
