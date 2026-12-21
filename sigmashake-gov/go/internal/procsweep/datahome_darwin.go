package procsweep

import (
	"bytes"
	"encoding/binary"

	"golang.org/x/sys/unix"
)

func environOf(pid int) []byte {
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(b) < 4 {
		return nil
	}
	argc := int(int32(binary.NativeEndian.Uint32(b)))
	rest := b[4:]
	i := bytes.IndexByte(rest, 0)
	if argc < 1 || i < 0 {
		return nil
	}
	for i < len(rest) && rest[i] == 0 {
		i++
	}
	rest = rest[i:]
	for n := 0; n < argc; n++ {
		end := bytes.IndexByte(rest, 0)
		if end < 0 {
			return nil
		}
		rest = rest[end+1:]
	}
	return rest
}
