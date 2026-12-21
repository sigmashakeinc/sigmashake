package perfprof

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
)

var maxProfileBytes = 64 << 20

var maxProfileItems = 1 << 21

var ErrBadProfile = errors.New("perfprof: bad pprof profile")

func badProfile(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrBadProfile, fmt.Sprintf(format, args...))
}

type valueType struct {
	Type int64
	Unit int64
}

type pprofSample struct {
	Locs   []uint64
	Values []int64
}

type pprofLine struct {
	FuncID uint64
	Line   int64
}

type pprofLocation struct {
	Address uint64
	Lines   []pprofLine
}

type pprofFunction struct {
	Name string
	File string
}

type pprofProfile struct {
	SampleTypes   []valueType
	Samples       []pprofSample
	Locations     map[uint64]pprofLocation
	Functions     map[uint64]pprofFunction
	Strings       []string
	TimeNanos     int64
	DurationNanos int64
	PeriodType    valueType
	Period        int64
}

func (p *pprofProfile) str(i int64) string {
	if i < 0 || i >= int64(len(p.Strings)) {
		return ""
	}
	return p.Strings[i]
}

func decodeProfile(data []byte) (*pprofProfile, error) {
	raw := data
	if len(data) >= 2 && data[0] == 0x1f && data[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, badProfile("gzip header: %v", err)
		}
		raw, err = io.ReadAll(io.LimitReader(zr, int64(maxProfileBytes)+1))
		if err != nil {
			return nil, badProfile("gzip body: %v", err)
		}
		if len(raw) > maxProfileBytes {
			return nil, badProfile("profile is larger than %d bytes", maxProfileBytes)
		}
	}
	if len(raw) == 0 {
		return nil, badProfile("empty input")
	}
	return parseProfileMessage(raw)
}

type pbReader struct {
	b   []byte
	pos int
	err error
}

func (r *pbReader) done() bool { return r.err != nil || r.pos >= len(r.b) }

func (r *pbReader) varint() uint64 {
	if r.err != nil {
		return 0
	}
	var v uint64
	for shift := uint(0); shift < 64; shift += 7 {
		if r.pos >= len(r.b) {
			r.err = badProfile("truncated varint")
			return 0
		}
		c := r.b[r.pos]
		r.pos++
		v |= uint64(c&0x7f) << shift
		if c < 0x80 {
			return v
		}
	}
	r.err = badProfile("varint is too long")
	return 0
}

func (r *pbReader) bytesField() []byte {
	n := r.varint()
	if r.err != nil {
		return nil
	}
	if n > uint64(len(r.b)-r.pos) {
		r.err = badProfile("field length %d is past the end", n)
		return nil
	}
	out := r.b[r.pos : r.pos+int(n)]
	r.pos += int(n)
	return out
}

func (r *pbReader) next() (field int, wire int) {
	k := r.varint()
	return int(k >> 3), int(k & 7)
}

func (r *pbReader) skip(wire int) {
	switch wire {
	case 0:
		r.varint()
	case 1:
		r.advance(8)
	case 2:
		r.bytesField()
	case 5:
		r.advance(4)
	default:
		r.err = badProfile("unsupported wire type %d", wire)
	}
}

func (r *pbReader) advance(n int) {
	if r.err != nil {
		return
	}
	if n > len(r.b)-r.pos {
		r.err = badProfile("truncated fixed field")
		return
	}
	r.pos += n
}

func (r *pbReader) repeatedInts(wire int, dst []uint64) []uint64 {
	switch wire {
	case 0:
		return append(dst, r.varint())
	case 2:
		sub := pbReader{b: r.bytesField()}
		for !sub.done() {
			dst = append(dst, sub.varint())
			if len(dst) > maxProfileItems {
				r.err = badProfile("too many packed values")
				return dst
			}
		}
		if sub.err != nil {
			r.err = sub.err
		}
		return dst
	default:
		r.err = badProfile("bad wire type %d for an integer list", wire)
		return dst
	}
}

type rawFunc struct {
	id         uint64
	name, file int64
}

type profileParser struct {
	p     *pprofProfile
	funcs []rawFunc
}

type fieldID struct {
	field, wire int
}

type fieldHandler func(ps *profileParser, r *pbReader) error

var profileFields = map[fieldID]fieldHandler{
	{1, 2}:  (*profileParser).sampleType,
	{2, 2}:  (*profileParser).sample,
	{4, 2}:  (*profileParser).location,
	{5, 2}:  (*profileParser).function,
	{6, 2}:  (*profileParser).str,
	{9, 0}:  func(ps *profileParser, r *pbReader) error { ps.p.TimeNanos = int64(r.varint()); return nil },
	{10, 0}: func(ps *profileParser, r *pbReader) error { ps.p.DurationNanos = int64(r.varint()); return nil },
	{11, 2}: func(ps *profileParser, r *pbReader) error {
		ps.p.PeriodType = parseValueType(r.bytesField())
		return nil
	},
	{12, 0}: func(ps *profileParser, r *pbReader) error { ps.p.Period = int64(r.varint()); return nil },
}

func (ps *profileParser) sampleType(r *pbReader) error {
	ps.p.SampleTypes = append(ps.p.SampleTypes, parseValueType(r.bytesField()))
	return nil
}

func (ps *profileParser) sample(r *pbReader) error {
	if len(ps.p.Samples) >= maxProfileItems {
		return badProfile("too many samples")
	}
	s, err := parseSample(r.bytesField())
	if err != nil {
		return err
	}
	ps.p.Samples = append(ps.p.Samples, s)
	return nil
}

func (ps *profileParser) location(r *pbReader) error {
	if len(ps.p.Locations) >= maxProfileItems {
		return badProfile("too many locations")
	}
	id, loc, err := parseLocation(r.bytesField())
	if err != nil {
		return err
	}
	ps.p.Locations[id] = loc
	return nil
}

func (ps *profileParser) function(r *pbReader) error {
	if len(ps.funcs) >= maxProfileItems {
		return badProfile("too many functions")
	}
	id, name, file, err := parseFunction(r.bytesField())
	if err != nil {
		return err
	}
	ps.funcs = append(ps.funcs, rawFunc{id: id, name: name, file: file})
	return nil
}

func (ps *profileParser) str(r *pbReader) error {
	if len(ps.p.Strings) >= maxProfileItems {
		return badProfile("too many strings")
	}
	ps.p.Strings = append(ps.p.Strings, string(r.bytesField()))
	return nil
}

func (ps *profileParser) resolveFunctions() {
	for _, f := range ps.funcs {
		ps.p.Functions[f.id] = pprofFunction{Name: ps.p.str(f.name), File: ps.p.str(f.file)}
	}
}

func parseProfileMessage(raw []byte) (*pprofProfile, error) {
	ps := &profileParser{p: &pprofProfile{
		Locations: map[uint64]pprofLocation{},
		Functions: map[uint64]pprofFunction{},
	}}
	r := pbReader{b: raw}
	for !r.done() {
		field, wire := r.next()
		if r.err != nil {
			break
		}
		handle, known := profileFields[fieldID{field, wire}]
		if !known {
			r.skip(wire)
			continue
		}
		if err := handle(ps, &r); err != nil {
			return nil, err
		}
	}
	if r.err != nil {
		return nil, r.err
	}
	ps.resolveFunctions()
	if len(ps.p.Samples) == 0 && len(ps.p.Strings) == 0 {
		return nil, badProfile("no samples and no string table")
	}
	return ps.p, nil
}

func parseValueType(b []byte) valueType {
	var vt valueType
	r := pbReader{b: b}
	for !r.done() {
		field, wire := r.next()
		switch {
		case field == 1 && wire == 0:
			vt.Type = int64(r.varint())
		case field == 2 && wire == 0:
			vt.Unit = int64(r.varint())
		default:
			r.skip(wire)
		}
	}
	return vt
}

func parseSample(b []byte) (pprofSample, error) {
	var s pprofSample
	r := pbReader{b: b}
	for !r.done() {
		field, wire := r.next()
		switch {
		case field == 1:
			s.Locs = r.repeatedInts(wire, s.Locs)
		case field == 2:
			var vals []uint64
			vals = r.repeatedInts(wire, vals)
			for _, v := range vals {
				s.Values = append(s.Values, int64(v))
			}
		default:
			r.skip(wire)
		}
	}
	return s, r.err
}

func parseLocation(b []byte) (uint64, pprofLocation, error) {
	var id uint64
	var loc pprofLocation
	r := pbReader{b: b}
	for !r.done() {
		field, wire := r.next()
		switch {
		case field == 1 && wire == 0:
			id = r.varint()
		case field == 3 && wire == 0:
			loc.Address = r.varint()
		case field == 4 && wire == 2:
			line, err := parseLine(r.bytesField())
			if err != nil {
				return 0, loc, err
			}
			loc.Lines = append(loc.Lines, line)
		default:
			r.skip(wire)
		}
	}
	return id, loc, r.err
}

func parseLine(b []byte) (pprofLine, error) {
	var l pprofLine
	r := pbReader{b: b}
	for !r.done() {
		field, wire := r.next()
		switch {
		case field == 1 && wire == 0:
			l.FuncID = r.varint()
		case field == 2 && wire == 0:
			l.Line = int64(r.varint())
		default:
			r.skip(wire)
		}
	}
	return l, r.err
}

func parseFunction(b []byte) (id uint64, name, file int64, err error) {
	r := pbReader{b: b}
	for !r.done() {
		field, wire := r.next()
		switch {
		case field == 1 && wire == 0:
			id = r.varint()
		case field == 2 && wire == 0:
			name = int64(r.varint())
		case field == 4 && wire == 0:
			file = int64(r.varint())
		default:
			r.skip(wire)
		}
	}
	return id, name, file, r.err
}
