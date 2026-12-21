package server

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var wstfTsSpecRe = lazyRe(`\.(test|spec)\.[tj]sx?$`)

var (
	wstfSwiftRe  = lazyRe(`(Tests?|Spec)\.swift$`)
	wstfRustRe   = lazyRe(`_tests?\.rs$`)
	wstfPythonRe = lazyRe(`^test_.+\.py$|_test\.py$`)
	wstfKotlinRe = lazyRe(`(Tests?|Spec)\.kt$`)
	wstfJavaRe   = lazyRe(`(Tests?|IT)\.java$`)
)

type wstfTestState string

const (
	wstfNeverRun      wstfTestState = "NEVER_RUN"
	wstfStale         wstfTestState = "STALE"
	wstfFailed        wstfTestState = "FAILED"
	wstfFresh         wstfTestState = "FRESH"
	wstfNoTests       wstfTestState = "NO_TESTS"
	wstfNotApplicable wstfTestState = "NOT_APPLICABLE"
)

const (
	wstfNAPrefix           = "not applicable on "
	wstfRationaleReadBytes = 1024
	wstfRationaleMaxChars  = 160
)

func wstfReadRationale(path string) string {
	f, err := os.Open(path + ".rationale")
	if err != nil {
		return ""
	}
	defer f.Close()
	buf := make([]byte, wstfRationaleReadBytes)
	n, _ := f.Read(buf)
	line := strings.SplitN(string(buf[:n]), "\n", 2)[0]
	line = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, line)
	line = strings.Join(strings.Fields(line), " ")
	if r := []rune(line); len(r) > wstfRationaleMaxChars {
		line = string(r[:wstfRationaleMaxChars-1]) + "…"
	}
	return line
}

func wstfNotApplicableWhy(body, path string) string {
	if strings.ToLower(strings.TrimSpace(body)) != "skip" {
		return ""
	}
	why := wstfReadRationale(path)
	if strings.HasPrefix(strings.ToLower(why), wstfNAPrefix) {
		return why
	}
	return ""
}

const wstfFreshWindow = 7 * 24 * time.Hour

const wstfMaxScanDepth = 6

var wstfSkipDirNames = map[string]bool{
	"node_modules": true,
	"vendor":       true,
	".git":         true,
	"dist":         true,
	"dist-plugin":  true,
	"build":        true,
	"target":       true,
	"_build":       true,
	"deps":         true,
	".next":        true,
	"coverage":     true,
}

func wstfCountTestFiles(dir string) map[string]int {
	counts := map[string]int{}
	wstfWalkCount(dir, 0, "", counts)
	return counts
}

func wstfWalkCount(current string, depth int, dirName string, counts map[string]int) {
	if depth > wstfMaxScanDepth {
		return
	}
	entries, err := os.ReadDir(current)
	if err != nil {
		return
	}
	for _, entry := range entries {
		wstfCountEntry(current, depth, dirName, entry, counts)
	}
}

func wstfCountEntry(current string, depth int, dirName string, entry os.DirEntry, counts map[string]int) {
	name := entry.Name()
	if strings.HasPrefix(name, ".") {
		return
	}
	if entry.IsDir() {
		if wstfSkipDirNames[name] {
			return
		}
		wstfWalkCount(filepath.Join(current, name), depth+1, name, counts)
		return
	}
	if !entry.Type().IsRegular() {
		return
	}
	if lang := wstfTestFileLang(name, dirName); lang != "" {
		counts[lang]++
	}
}

func wstfTestFileLang(name, dirName string) string {
	switch {
	case strings.HasSuffix(name, "_test.go"):
		return "go"
	case wstfTsSpecRe().MatchString(name):
		return "ts"
	case strings.HasSuffix(name, "_test.exs"):
		return "elixir"
	case wstfSwiftRe().MatchString(name):
		return "swift"
	}
	return wstfTestFileLangMore(name, dirName)
}

func wstfTestFileLangMore(name, dirName string) string {
	switch {
	case wstfRustRe().MatchString(name),
		dirName == "tests" && strings.HasSuffix(name, ".rs"):
		return "rust"
	case wstfPythonRe().MatchString(name):
		return "python"
	case wstfKotlinRe().MatchString(name):
		return "kotlin"
	case wstfJavaRe().MatchString(name):
		return "java"
	}
	return ""
}

func wstfTotalTestFileCount(dir string) int {
	total := 0
	for _, n := range wstfCountTestFiles(dir) {
		total += n
	}
	return total
}

type wstfSentinel struct {
	exists bool
	mtime  *time.Time
	body   *string
	naWhy  string
}

func wstfReadSentinel(dir string) wstfSentinel {
	sentinel := filepath.Join(dir, ".last-test-result")
	fi, statErr := os.Stat(sentinel)
	if statErr != nil {
		return wstfSentinel{}
	}
	raw, readErr := os.ReadFile(sentinel)
	if readErr != nil {
		return wstfSentinel{}
	}
	body := strings.TrimSpace(string(raw))
	mtime := fi.ModTime()
	return wstfSentinel{
		exists: true,
		mtime:  &mtime,
		body:   &body,
		naWhy:  wstfNotApplicableWhy(body, sentinel),
	}
}

func wstfClassify(testFileCount int, sentinel wstfSentinel) (wstfTestState, string) {
	sentinelRecordsARun := sentinel.exists && sentinel.mtime != nil
	if sentinelRecordsARun && sentinel.naWhy != "" {
		naAge := time.Since(*sentinel.mtime)
		if naAge >= wstfFreshWindow {
			return wstfStale, fmt.Sprintf(
				"n/a — %s (stale, %d day(s) old)",
				sentinel.naWhy, int(naAge/(24*time.Hour)),
			)
		}
		return wstfNotApplicable, "n/a — " + sentinel.naWhy
	}
	if testFileCount == 0 && !sentinelRecordsARun {
		return wstfNoTests, "No test files found — genuinely nothing to run."
	}
	if !sentinel.exists || sentinel.mtime == nil {
		return wstfNeverRun, fmt.Sprintf(
			"%d real test file(s) found, but .last-test-result has never been written — the test run this service needs has never happened (or was never wired to record a result).",
			testFileCount,
		)
	}
	return wstfClassifyRecorded(testFileCount, sentinel)
}

func wstfClassifyRecorded(testFileCount int, sentinel wstfSentinel) (wstfTestState, string) {
	ageMs := time.Since(*sentinel.mtime)
	ageDays := int(ageMs / (24 * time.Hour))
	isFresh := ageMs < wstfFreshWindow
	body := ""
	if sentinel.body != nil {
		body = *sentinel.body
	}
	passed := body == "ok"
	explicitFail := body == "fail"
	unscanned := ""
	if testFileCount == 0 {
		unscanned = " (No file matched the test-file scanner, so this state rests on the recorded run alone — the suite exists in a layout or language the scanner does not recognise.)"
	}
	if !isFresh {
		return wstfStale, fmt.Sprintf(
			"Last recorded test run is %d day(s) old (sentinel: %q) — outside the 7-day freshness window.%s",
			ageDays, body, unscanned,
		)
	}
	if passed {
		return wstfFresh, fmt.Sprintf("Last recorded test run passed %d day(s) ago.%s", ageDays, unscanned)
	}
	if explicitFail {
		return wstfFailed, fmt.Sprintf("Last recorded test run FAILED %d day(s) ago.%s", ageDays, unscanned)
	}
	if testFileCount == 0 {
		return wstfNeverRun, fmt.Sprintf(
			"A .last-test-result sentinel exists but its body (%q) is not a real recorded pass/fail, and no file matched the test-file scanner — no trustworthy test run is on record.",
			body,
		)
	}
	return wstfNeverRun, fmt.Sprintf(
		"%d real test file(s) found, but the sentinel body (%q) is not a real recorded pass/fail — no trustworthy test run is on record.",
		testFileCount, body,
	)
}
