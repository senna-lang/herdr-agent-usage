package main

import (
	"errors"
	"os"
	"strings"
)

const configDirFlag = "--config-dir"

// applyConfigDirFlag consumes a leading `--config-dir DIR` (or
// `--config-dir=DIR`) and exports DIR as HERDR_PLUGIN_CONFIG_DIR for this
// process and the children it starts, then returns the remaining arguments.
//
// It exists for hosts that start usagebar without control over its
// environment: herdr-app's exec() takes no env option, and Windows has no
// /usr/bin/env to set the variable on the command line. Only a leading flag is
// read, so a subcommand's own arguments are never reinterpreted.
func applyConfigDirFlag(args []string) ([]string, error) {
	if len(args) == 0 {
		return args, nil
	}
	var dir string
	var rest []string
	switch {
	case args[0] == configDirFlag:
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, errors.New(configDirFlag + " needs a directory")
		}
		dir, rest = args[1], args[2:]
	case strings.HasPrefix(args[0], configDirFlag+"="):
		dir, rest = strings.TrimPrefix(args[0], configDirFlag+"="), args[1:]
		if strings.TrimSpace(dir) == "" {
			return nil, errors.New(configDirFlag + " needs a directory")
		}
	default:
		return args, nil
	}
	if err := os.Setenv("HERDR_PLUGIN_CONFIG_DIR", dir); err != nil {
		return nil, err
	}
	return rest, nil
}
