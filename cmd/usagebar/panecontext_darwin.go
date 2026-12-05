package main

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

func lookupOpenTranscripts(pids []int) map[int][]string {
	var pidCSV strings.Builder
	for i, pid := range pids {
		if i > 0 {
			pidCSV.WriteByte(',')
		}
		pidCSV.WriteString(strconv.Itoa(pid))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// lsof may exit nonzero when one PID has vanished, while still emitting
	// evidence for the others. A timeout invalidates the entire lookup.
	out, _ := exec.CommandContext(ctx, "/usr/sbin/lsof", "-nP", "-a", "-p", pidCSV.String(), "-F0pftan").Output()
	if ctx.Err() != nil {
		return nil
	}
	return parseLsofOpenTranscripts(out)
}
