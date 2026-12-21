package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/sigmashakeinc/sigmashake-vitals/internal/auditlog"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/datadir"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/store"
)

const (
	auditFileName     = "audit.jsonl"
	telemetryFileName = "telemetry.jsonl"
	telemetryRingSize = 120
)

func runAuditVerifyCmd(stdout, stderr io.Writer) int {
	dd, err := datadir.Path()
	if err != nil {
		fmt.Fprintf(stderr, "vitals audit-verify: datadir: %v\n", err)
		return 1
	}
	return runAuditVerify(dd, stdout, stderr)
}

func runAuditVerify(dd string, stdout, stderr io.Writer) int {
	rc := 0
	for _, name := range []string{auditFileName + ".1", auditFileName} {
		path := filepath.Join(dd, name)
		if _, err := os.Stat(path); err != nil {
			if name == auditFileName {
				fmt.Fprintf(stdout, "%s: no audit log yet\n", path)
			}
			continue
		}
		res, err := auditlog.Verify(path)
		if err != nil {
			fmt.Fprintf(stderr, "%s: CHAIN BROKEN: %v\n", path, err)
			rc = 1
			continue
		}
		fmt.Fprintf(stdout, "%s: ok, %d records, last seq %d\n", path, res.Records, res.LastSeq)
	}
	return rc
}

func runRestoreDrillCmd(stdout, stderr io.Writer) int {
	dd, err := datadir.Path()
	if err != nil {
		fmt.Fprintf(stderr, "vitals restore-drill: datadir: %v\n", err)
		return 1
	}
	return runRestoreDrill(dd, stdout, stderr)
}

func runRestoreDrill(dd string, stdout, stderr io.Writer) int {
	res, err := store.RestoreDrill(filepath.Join(dd, telemetryFileName), telemetryRingSize)
	if err != nil {
		fmt.Fprintf(stderr, "vitals restore-drill: FAILED: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "restore drill ok: %s, %d readable rows, %d unreadable lines, ring loaded %d rows\n",
		res.Backup, res.Valid, res.Invalid, res.Restored)
	return 0
}
