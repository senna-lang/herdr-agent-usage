//go:build !darwin && !linux

package main

func lookupOpenTranscripts([]int) map[int][]string { return nil }
