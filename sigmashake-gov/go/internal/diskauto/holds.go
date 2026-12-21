package diskauto

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

const HoldsMaxAge = 2 * Interval

const (
	holdsDirName  = "diskauto"
	holdsFileName = "holds.json"
)

var holdsNow = time.Now

type holdsDoc struct {
	WrittenAt time.Time `json:"written_at"`
	Holds     []Hold    `json:"holds"`
}

func HoldsPath(home string) string {
	return filepath.Join(home, ".sigmashake", holdsDirName, holdsFileName)
}

func WriteHolds(home string, holds []Hold) error {
	if holds == nil {
		holds = []Hold{}
	}
	data, err := json.Marshal(holdsDoc{WrittenAt: holdsNow().UTC(), Holds: holds})
	if err != nil {
		return err
	}
	path := HoldsPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), holdsFileName+".*.tmp")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(append(data, '\n'))
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

func ReadHolds(home string) ([]Hold, error) {
	data, err := os.ReadFile(HoldsPath(home))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the holds file: %w", err)
	}
	var doc holdsDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse the holds file: %w", err)
	}
	if age := holdsNow().Sub(doc.WrittenAt); age > HoldsMaxAge || age < -HoldsMaxAge {
		return nil, nil
	}
	return doc.Holds, nil
}

func withFileHolds(o Options) (Options, error) {
	holds, err := ReadHolds(o.Home)
	if err != nil {
		return o, err
	}
	o.Holds = append(append([]Hold(nil), o.Holds...), holds...)
	return o, nil
}

func tickWithHolds(ctx context.Context, o Options) (Report, error) {
	o, err := withFileHolds(o)
	if err != nil {
		return Report{}, err
	}
	return engineTick(ctx, o)
}

func runWithHolds(ctx context.Context, o Options) (Report, error) {
	o, err := withFileHolds(o)
	if err != nil {
		return Report{}, err
	}
	return engineRun(ctx, o)
}
