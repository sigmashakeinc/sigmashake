package main

import (
	"os"
	"runtime"
	"strconv"
	"strings"
)

const shortMaxProcsEnv = "SSG_HOOK_MAXPROCS"

const shortMaxProcsDefault = 4

func shortMaxProcs(getenv func(string) string, numCPU int) int {
	if numCPU < 1 {
		numCPU = 1
	}
	for _, name := range []string{shortMaxProcsEnv, "GOMAXPROCS"} {
		n, err := strconv.Atoi(strings.TrimSpace(getenv(name)))
		if err == nil && n >= 1 {
			if n > numCPU {
				return numCPU
			}
			return n
		}
	}
	if shortMaxProcsDefault < numCPU {
		return shortMaxProcsDefault
	}
	return numCPU
}

var setProcs = runtime.GOMAXPROCS

func shortProcsCommand(args []string) bool {
	return len(args) > 0 && (args[0] == "hook" || args[0] == "test-rule")
}

func applyShortMaxProcs(args []string) {
	applyShortMaxProcsWith(args, os.Getenv, runtime.NumCPU())
}

func applyShortMaxProcsWith(args []string, getenv func(string) string, numCPU int) {
	if !shortProcsCommand(args) {
		return
	}
	want := shortMaxProcs(getenv, numCPU)
	cur := setProcs(0)
	if !shortProcsEnvSet(getenv) && cur < want {
		want = cur
	}
	if cur != want {
		setProcs(want)
	}
}

func shortProcsEnvSet(getenv func(string) string) bool {
	for _, name := range []string{shortMaxProcsEnv, "GOMAXPROCS"} {
		n, err := strconv.Atoi(strings.TrimSpace(getenv(name)))
		if err == nil && n >= 1 {
			return true
		}
	}
	return false
}
