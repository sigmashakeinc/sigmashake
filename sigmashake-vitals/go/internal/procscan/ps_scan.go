package procscan

import (
	"errors"
	"fmt"
	"time"

	"github.com/sigmashakeinc/sigmashake-vitals/internal/vmodel"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/vmodel/pscache"
)

type psBackend struct {
	get  func() ([]pscache.Row, error)
	ncpu int
}

func (b *psBackend) scan(_ time.Time, _ float64) ([]vmodel.Proc, error) {
	rows, err := b.get()
	if err != nil && len(rows) == 0 {
		return nil, fmt.Errorf("procscan: ps: %w", err)
	}
	procs := procsFromRows(rows, b.ncpu)
	var st *pscache.ErrStale
	if errors.As(err, &st) {
		return procs, err
	}
	return procs, nil
}

func procsFromRows(rows []pscache.Row, ncpu int) []vmodel.Proc {
	if ncpu < 1 {
		ncpu = 1
	}
	procs := make([]vmodel.Proc, 0, len(rows))
	for _, r := range rows {
		procs = append(procs, vmodel.Proc{
			PID:      r.PID,
			PPID:     r.PPID,
			Comm:     r.Comm,
			Cmdline:  r.Args,
			CPUPct:   r.CPUPct / float64(ncpu),
			CPUKnown: true,
			RSSMB:    r.RSSKiB / 1024,
		})
	}
	return procs
}
