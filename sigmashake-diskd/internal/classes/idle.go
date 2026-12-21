package classes

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"reflect"
	"time"

	"github.com/sigmashakeinc/diskd/internal/core"
	"github.com/sigmashakeinc/diskd/internal/guard"
)

const idleDay = 24 * time.Hour

func findAge(n int) time.Duration { return time.Duration(n+1) * idleDay }

var (
	ctimeOf = ctimeOS
	atimeOf = atimeOS
)

func ctimeOS(fi fs.FileInfo) (time.Time, bool) {
	return statTime(fi, []string{"Ctim", "Ctimespec"}, "CreationTime")
}

func atimeOS(fi fs.FileInfo) (time.Time, bool) {
	return statTime(fi, []string{"Atim", "Atimespec"}, "LastAccessTime")
}

func statTime(fi fs.FileInfo, unixNames []string, winName string) (time.Time, bool) {
	v, ok := sysStruct(fi)
	if !ok {
		return time.Time{}, false
	}
	if t, ok := unixTime(v, unixNames); ok {
		return t, true
	}
	return winTime(v, winName)
}

func sysStruct(fi fs.FileInfo) (reflect.Value, bool) {
	v := reflect.ValueOf(fi.Sys())
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return v, false
		}
		v = v.Elem()
	}
	return v, v.Kind() == reflect.Struct
}

func unixTime(v reflect.Value, names []string) (time.Time, bool) {
	for _, name := range names {
		f := v.FieldByName(name)
		if f.Kind() != reflect.Struct {
			continue
		}
		sec, nsec := f.FieldByName("Sec"), f.FieldByName("Nsec")
		if sec.CanInt() && nsec.CanInt() {
			return time.Unix(sec.Int(), nsec.Int()), true
		}
	}
	return time.Time{}, false
}

func winTime(v reflect.Value, name string) (time.Time, bool) {
	f := v.FieldByName(name)
	if f.Kind() != reflect.Struct {
		return time.Time{}, false
	}
	lo, hi := f.FieldByName("LowDateTime"), f.FieldByName("HighDateTime")
	if !lo.CanUint() || !hi.CanUint() {
		return time.Time{}, false
	}
	const epochDiff = 116444736000000000
	ticks := int64(hi.Uint())<<32 | int64(lo.Uint())
	return time.Unix(0, (ticks-epochDiff)*100), true
}

func recent(info fs.FileInfo, now time.Time, minAge time.Duration, reads bool) bool {
	if now.Sub(info.ModTime()) < minAge {
		return true
	}
	if ct, ok := ctimeOf(info); !ok || now.Sub(ct) < minAge {
		return true
	}
	if reads {
		if at, ok := atimeOf(info); !ok || now.Sub(at) < minAge {
			return true
		}
	}
	return false
}

func treeChanged(path string, now time.Time, minAge time.Duration, reads bool) (bool, error) {
	changed := false
	err := filepath.WalkDir(path, func(_ string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		if recent(info, now, minAge, reads && !d.IsDir()) {
			changed = true
			return filepath.SkipAll
		}
		return nil
	})
	return changed, err
}

func recordGuard(res *core.Result, keep func(path, reason string), path, reason string, freed int64, err error) bool {
	switch {
	case err == nil:
	case errors.Is(err, guard.ErrPartial):
		res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", path, err))
	case errors.Is(err, guard.ErrProtected), errors.Is(err, guard.ErrProtectedInterior),
		errors.Is(err, guard.ErrOutsideRoots), errors.Is(err, guard.ErrKeep):
		keep(path, err.Error())
		return false
	default:
		res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", path, err))
		return false
	}
	res.Removed = append(res.Removed, core.Item{Class: res.Class, Path: path, Reason: reason, Bytes: freed})
	res.FreedBytes += freed
	return true
}
