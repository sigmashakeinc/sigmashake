package daemon

import (
	"context"
	"fmt"
	"os"
)

func (d *Daemon) startBackgroundWatchers() {
	go d.watchParentServe()
	interval := legacySymlinkReconcileInterval
	go d.watchLegacySymlinkEvery(interval)
	d.startAuditSecretScrub()
	d.startAuditProtect()
}

func (d *Daemon) startAuditSecretScrub() {
	if d.database == nil {
		return
	}
	go d.runAuditSecretScrub()
}

func (d *Daemon) runAuditSecretScrub() {
	res, err := d.database.ScrubAuditInputSecrets(context.Background(), d.stopOnce.Load)
	switch {
	case err != nil:
		fmt.Fprintf(os.Stderr, "daemon: audit secret scrub failed: %v (scanned=%d rewritten=%d)\n",
			err, res.Scanned, res.Rewritten)
	case res.AlreadyDone:
	default:
		fmt.Fprintf(os.Stderr, "daemon: audit secret scrub: scanned=%d rewritten=%d skipped_signed=%d\n",
			res.Scanned, res.Rewritten, res.SkippedSigned)
	}
}
