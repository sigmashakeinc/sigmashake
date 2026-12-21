package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"

	"github.com/sigmashakeinc/ssg-desktop/internal/update"
)

var lookPath = exec.LookPath

var pinnedPubkeyHex = update.UPDATE_SIGNING_PUBKEY

type handler func(args []string, stdout, stderr io.Writer) int

var commands = map[string]handler{
	"vulncheck":         runVulncheck,
	"vulncheck-verdict": runVulncheckVerdict,

	"provenance-statement": runProvenanceStatement,
	"provenance-sign":      runProvenanceSign,
	"provenance-verify":    runProvenanceVerify,
	"vex-sign":             runVEXSign,
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "supplychain: missing subcommand")
		writeUsage(stderr)
		return 2
	}
	h, ok := commands[args[0]]
	if !ok {
		fmt.Fprintf(stderr, "supplychain: unknown subcommand %q\n", args[0])
		writeUsage(stderr)
		return 2
	}
	return h(args[1:], stdout, stderr)
}

func writeUsage(w io.Writer) {
	names := make([]string, 0, len(commands))
	for n := range commands {
		names = append(names, n)
	}
	sort.Strings(names)
	fmt.Fprintf(w, "usage: supplychain <%s> [flags]\n", strings.Join(names, "|"))
}
