package terminal

import (
	"bytes"
	"strconv"
)

const sizeMarkerPrefix = "\x1b]5522;ssg-size;"

func sizeMarker(cols, rows uint16) []byte {
	b := make([]byte, 0, len(sizeMarkerPrefix)+12)
	b = append(b, sizeMarkerPrefix...)
	b = strconv.AppendUint(b, uint64(cols), 10)
	b = append(b, ';')
	b = strconv.AppendUint(b, uint64(rows), 10)
	return append(b, 0x07)
}

func stripSizeMarkers(b []byte) []byte {
	if !bytes.Contains(b, []byte(sizeMarkerPrefix)) {
		return b
	}
	out := make([]byte, 0, len(b))
	for len(b) > 0 {
		i := bytes.Index(b, []byte(sizeMarkerPrefix))
		if i < 0 {
			break
		}
		rest := b[i+len(sizeMarkerPrefix):]
		end := bytes.IndexByte(rest, 0x07)
		if end < 0 {
			break
		}
		out = append(out, b[:i]...)
		b = rest[end+1:]
	}
	return append(out, b...)
}

var trackedModes = [...]uint16{1049, 1047, 47, 1000, 1002, 1003, 1006, 1015, 2004}

const modeCursor = 25

const (
	psGround uint8 = iota
	psEsc
	psCSI
	psOSC
	psOSCEsc
	psStr
	psStrEsc
)

const vtPbufCap = 48

const vtSgrCap = 128

const vtAltModes uint16 = 1<<0 | 1<<1 | 1<<2

type vtRegion struct{ top, bottom uint16 }

type vtState struct {
	cols, rows   uint16
	modes        uint16
	cursorHidden bool
	region       [2]vtRegion
	sgr          [vtSgrCap]byte
	sgrLen       uint8
	inter        byte

	ps   uint8
	priv bool
	bad  bool
	over bool
	esci bool
	plen uint8
	pbuf [vtPbufCap]byte
}

func (v *vtState) feed(b []byte) {
	for len(b) > 0 {
		if v.ps == psGround {
			i := bytes.IndexByte(b, 0x1b)
			if i < 0 {
				return
			}
			b = b[i:]
		}
		v.step(b[0])
		b = b[1:]
	}
}

func (v *vtState) step(c byte) {
	switch v.ps {
	case psGround:
		v.stepGround(c)
	case psEsc:
		v.stepEsc(c)
	case psCSI:
		v.stepCSI(c)
	case psOSC:
		v.stepOSC(c)
	case psOSCEsc:
		v.stepOSCEsc(c)
	case psStr:
		v.stepStr(c)
	case psStrEsc:
		v.stepStrEsc(c)
	}
}

func (v *vtState) stepGround(c byte) {
	if c == 0x1b {
		v.ps = psEsc
	}
}

func (v *vtState) stepOSC(c byte) {
	switch {
	case c == 0x07:
		v.finishOSC()
	case c == 0x1b:
		v.ps = psOSCEsc
	case isCancelByte(c):
		v.ps = psGround
	default:
		v.addParam(c)
	}
}

func (v *vtState) stepOSCEsc(c byte) {
	if c == '\\' {
		v.finishOSC()
		return
	}
	v.ps = psEsc
	v.stepEsc(c)
}

func (v *vtState) stepStr(c byte) {
	switch {
	case c == 0x1b:
		v.ps = psStrEsc
	case isCancelByte(c):
		v.ps = psGround
	}
}

func (v *vtState) stepStrEsc(c byte) {
	if c == '\\' {
		v.ps = psGround
		return
	}
	v.ps = psEsc
	v.stepEsc(c)
}

func isCancelByte(c byte) bool {
	return c == 0x18 || c == 0x1a
}

func isIntermediateByte(c byte) bool {
	return c >= 0x20 && c <= 0x2f
}

func (v *vtState) stepEsc(c byte) {
	esci := v.esci
	v.esci = false
	switch c {
	case '[':
		v.ps = psCSI
		v.resetParams()
	case ']':
		v.ps = psOSC
		v.resetParams()
	case 'P', 'X', '^', '_':
		v.ps = psStr
	case 'c':
		v.modes = 0
		v.cursorHidden = false
		v.region = [2]vtRegion{}
		v.sgrLen = 0
		v.ps = psGround
	case '8':
		if !esci {
			v.sgrLen = 0
		}
		v.ps = psGround
	case 0x1b:
		v.ps = psEsc
	default:
		v.stepEscOther(c)
	}
}

func (v *vtState) stepEscOther(c byte) {
	if isIntermediateByte(c) {
		v.ps = psEsc
		v.esci = true
		return
	}
	v.ps = psGround
}

func (v *vtState) stepCSI(c byte) {
	switch {
	case c == 0x1b:
		v.ps = psEsc
	case isCancelByte(c):
		v.ps = psGround
	case c >= 0x30 && c <= 0x3f:
		v.stepCSIParam(c)
	case isIntermediateByte(c):
		v.bad = true
		v.inter = c
	case c >= 0x40 && c <= 0x7e:
		v.finishCSI(c)
		v.ps = psGround
	}
}

func (v *vtState) stepCSIParam(c byte) {
	if v.plen == 0 && !v.priv && c == '?' {
		v.priv = true
		return
	}
	if c == '?' || c == '<' || c == '=' || c == '>' {
		v.bad = true
		return
	}
	v.addParam(c)
}

func (v *vtState) resetParams() {
	v.priv = false
	v.bad = false
	v.over = false
	v.inter = 0
	v.plen = 0
}

func (v *vtState) addParam(c byte) {
	if int(v.plen) >= len(v.pbuf) {
		v.over = true
		return
	}
	v.pbuf[v.plen] = c
	v.plen++
}

func (v *vtState) finishCSI(final byte) {
	switch {
	case v.inter == '!' && final == 'p' && v.plen == 0:
		v.clearRegion()
		v.sgrLen = 0
	case v.bad:
	case v.priv:
		v.finishPrivate(final)
	case final == 'm':
		v.finishSGR()
	case final == 'r':
		v.finishRegion()
	case final == 'u':
		v.sgrLen = 0
	}
}

func (v *vtState) finishPrivate(final byte) {
	switch {
	case !v.over:
		v.finishModes(final)
	case final == 'l':
		v.sgrLen = 0
	}
}

func (v *vtState) activeBuffer() int {
	if v.modes&vtAltModes != 0 {
		return 1
	}
	return 0
}

func (v *vtState) clearRegion() { v.region[v.activeBuffer()] = vtRegion{} }

func parseRegionParams(p []byte) (top, bottom uint16, ok bool) {
	first, rest, _ := bytes.Cut(p, []byte(";"))
	var n [2]uint16
	for i, field := range [2][]byte{first, rest} {
		if len(field) == 0 {
			continue
		}
		x, fieldOK := parseUint16(field)
		if !fieldOK {
			return 0, 0, false
		}
		n[i] = x
	}
	return n[0], n[1], true
}

func regionFor(top, bottom, rows uint16) (vtRegion, bool) {
	top = max(top, 1)
	if bottom == 0 || bottom > rows {
		bottom = rows
	}
	if bottom <= top {
		return vtRegion{}, false
	}
	if top == 1 && bottom == rows {
		return vtRegion{}, true
	}
	return vtRegion{top, bottom}, true
}

func (v *vtState) finishRegion() {
	top, bottom, ok := parseRegionParams(v.pbuf[:v.plen])
	if v.over || !ok {
		v.clearRegion()
		return
	}
	if v.rows == 0 {
		return
	}
	if r, valid := regionFor(top, bottom, v.rows); valid {
		v.region[v.activeBuffer()] = r
	}
}

func (v *vtState) finishSGR() {
	if v.over {
		v.sgrLen = 0
		return
	}
	p := v.pbuf[:v.plen]
	first, _, _ := bytes.Cut(p, []byte{';'})
	n, ok := parseUint16(first)
	reset := len(first) == 0 || ok && n == 0
	if reset {
		v.sgrLen = 0
	}
	if len(p) == 0 || reset && len(p) == len(first) {
		return
	}
	need := len(p) + 3
	for int(v.sgrLen)+need > len(v.sgr) {
		i := bytes.IndexByte(v.sgr[1:v.sgrLen], 0x1b) + 1
		if i == 0 {
			v.sgrLen = 0
			break
		}
		v.sgrLen = uint8(copy(v.sgr[:], v.sgr[i:v.sgrLen]))
	}
	s := append(append(append(v.sgr[:v.sgrLen], "\x1b["...), p...), 'm')
	v.sgrLen = uint8(len(s))
}

func (v *vtState) finishModes(final byte) {
	if final != 'h' && final != 'l' {
		return
	}
	on := final == 'h'
	params := v.pbuf[:v.plen]
	for len(params) > 0 {
		var one []byte
		if i := bytes.IndexByte(params, ';'); i >= 0 {
			one, params = params[:i], params[i+1:]
		} else {
			one, params = params, nil
		}
		n, ok := parseUint16(one)
		if ok {
			v.setMode(n, on)
		}
	}
}

func (v *vtState) setMode(n uint16, on bool) {
	if !on && (n == 1049 || n == 1048) {
		v.sgrLen = 0
	}
	if n == modeCursor {
		v.cursorHidden = !on
		return
	}
	for i, m := range trackedModes {
		if m != n {
			continue
		}
		wasAlt := v.modes&vtAltModes != 0
		if on {
			v.modes |= 1 << uint(i)
		} else {
			v.modes &^= 1 << uint(i)
		}
		if wasAlt && v.modes&vtAltModes == 0 {
			v.region[1] = vtRegion{}
		}
		return
	}
}

func parseSizeMarker(p []byte) (cols, rows uint16, ok bool) {
	const payloadPrefix = "5522;ssg-size;"
	if !bytes.HasPrefix(p, []byte(payloadPrefix)) {
		return 0, 0, false
	}
	rest := p[len(payloadPrefix):]
	i := bytes.IndexByte(rest, ';')
	if i < 0 {
		return 0, 0, false
	}
	cols, ok1 := parseUint16(rest[:i])
	rows, ok2 := parseUint16(rest[i+1:])
	return cols, rows, ok1 && ok2 && cols != 0 && rows != 0
}

func (v *vtState) setSize(cols, rows uint16) {
	if cols != v.cols || rows != v.rows {
		v.region = [2]vtRegion{}
	}
	v.cols, v.rows = cols, rows
}

func (v *vtState) finishOSC() {
	v.ps = psGround
	if v.bad || v.over {
		return
	}
	if cols, rows, ok := parseSizeMarker(v.pbuf[:v.plen]); ok {
		v.setSize(cols, rows)
	}
}

func parseUint16(b []byte) (uint16, bool) {
	if len(b) == 0 || len(b) > 5 {
		return 0, false
	}
	n := 0
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	if n > 0xffff {
		return 0, false
	}
	return uint16(n), true
}

func (v *vtState) preamble() []byte {
	var out []byte
	if v.cols > 0 && v.rows > 0 {
		out = append(out, sizeMarker(v.cols, v.rows)...)
	}
	out = v.region[0].appendTo(out)
	for i, m := range trackedModes {
		if v.modes&(1<<uint(i)) != 0 {
			out = append(out, "\x1b[?"...)
			out = strconv.AppendUint(out, uint64(m), 10)
			out = append(out, 'h')
		}
	}
	out = v.region[1].appendTo(out)
	out = append(out, v.sgr[:v.sgrLen]...)
	if v.cursorHidden {
		out = append(out, "\x1b[?25l"...)
	}
	return out
}

func (r vtRegion) appendTo(out []byte) []byte {
	if r.top == 0 {
		return out
	}
	out = append(out, "\x1b["...)
	out = strconv.AppendUint(out, uint64(r.top), 10)
	out = append(out, ';')
	out = strconv.AppendUint(out, uint64(r.bottom), 10)
	return append(out, 'r')
}

func replayWindow(snap []byte, start vtState, cut bool, replayCap int) ([]byte, vtState) {
	kept := capReplay(snap, replayCap)
	if cut && len(kept) == len(snap) {
		if i := bytes.IndexByte(snap, '\n'); i >= 0 && i+1 < len(snap) {
			kept = snap[i+1:]
		}
	}
	st := start
	st.feed(snap[:len(snap)-len(kept)])
	kept = skipToGround(kept, &st)
	return kept, st
}

func skipToGround(kept []byte, st *vtState) []byte {
	i := 0
	for i < len(kept) && st.ps != psGround {
		c := kept[i]
		if c == 0x1b {
			if (st.ps == psOSC || st.ps == psStr) && i+1 < len(kept) && kept[i+1] == '\\' {
				st.feed(kept[i : i+2])
				i += 2
				continue
			}
			break
		}
		st.step(c)
		i++
	}
	return kept[i:]
}
