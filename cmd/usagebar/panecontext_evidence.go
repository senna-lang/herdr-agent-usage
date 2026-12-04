package main

import (
	"bytes"
	"path/filepath"
	"slices"
	"strconv"
)

func addOpenTranscript(paths map[int][]string, pid int, path string) {
	if !slices.Contains(paths[pid], path) {
		paths[pid] = append(paths[pid], path)
	}
}

// parseLsofOpenTranscripts reads -F0pftan fields. Newlines mark record
// boundaries only after a NUL, and are not delimiters inside filenames.
func parseLsofOpenTranscripts(out []byte) map[int][]string {
	paths := make(map[int][]string)
	var pid int
	var numericFD, writable, regular bool
	var path string
	finishFile := func() {
		if pid > 0 && numericFD && writable && regular && filepath.IsAbs(path) {
			addOpenTranscript(paths, pid, path)
		}
		numericFD, writable, regular, path = false, false, false, ""
	}
	for len(out) > 0 {
		if out[0] == '\n' {
			finishFile()
			out = out[1:]
		}
		field, rest, ok := bytes.Cut(out, []byte{0})
		if !ok {
			return paths // Do not use an unterminated field or its file record.
		}
		out = rest
		if len(field) == 0 {
			continue
		}
		value := field[1:]
		switch field[0] {
		case 'p':
			finishFile()
			parsed, err := strconv.Atoi(string(value))
			pid = 0
			if err == nil {
				pid = parsed
			}
		case 'f':
			finishFile()
			_, err := strconv.ParseUint(string(value), 10, 64)
			numericFD = err == nil
		case 'a':
			writable = bytes.Equal(value, []byte("w")) || bytes.Equal(value, []byte("u"))
		case 't':
			regular = bytes.Equal(value, []byte("REG"))
		case 'n':
			path = string(value)
		}
	}
	finishFile()
	return paths
}
