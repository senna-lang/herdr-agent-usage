package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func lookupOpenTranscripts(pids []int) map[int][]string {
	paths := make(map[int][]string)
	for _, pid := range pids {
		proc := filepath.Join("/proc", strconv.Itoa(pid))
		fdDir := filepath.Join(proc, "fd")
		entries, err := os.ReadDir(fdDir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			if _, err := strconv.ParseUint(name, 10, 64); err != nil {
				continue
			}
			fd := filepath.Join(fdDir, name)
			path, err := os.Readlink(fd)
			if err != nil || !filepath.IsAbs(path) {
				continue
			}
			if !isWritableFD(filepath.Join(proc, "fdinfo", name)) {
				continue
			}
			if info, err := os.Stat(fd); err == nil && info.Mode().IsRegular() {
				addOpenTranscript(paths, pid, path)
			}
		}
	}
	return paths
}

func isWritableFD(fdinfo string) bool {
	raw, err := os.ReadFile(fdinfo)
	if err != nil {
		return false
	}
	for line := range strings.SplitSeq(string(raw), "\n") {
		if value, ok := strings.CutPrefix(line, "flags:"); ok {
			flags, err := strconv.ParseUint(strings.TrimSpace(value), 8, 64)
			access := flags & unix.O_ACCMODE
			return err == nil && (access == unix.O_WRONLY || access == unix.O_RDWR)
		}
	}
	return false
}
