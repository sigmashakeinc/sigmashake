package magpietts

import (
	"bytes"
	"encoding/binary"
	"errors"
)

const MaxWAVBytes = 1 << 20

const wavHeaderLen = 44

var (
	ErrBadWAV      = errors.New("magpietts: not a valid WAV")
	ErrWAVTooLarge = errors.New("magpietts: WAV too large")
)

func WrapWAV(pcm []byte) ([]byte, error) {
	if len(pcm) == 0 || len(pcm)%2 != 0 {
		return nil, ErrBadWAV
	}
	if len(pcm) > MaxWAVBytes-wavHeaderLen {
		return nil, ErrWAVTooLarge
	}
	out := make([]byte, wavHeaderLen, wavHeaderLen+len(pcm))
	copy(out[0:], "RIFF")
	binary.LittleEndian.PutUint32(out[4:], uint32(36+len(pcm)))
	copy(out[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(out[16:], 16)
	binary.LittleEndian.PutUint16(out[20:], 1)
	binary.LittleEndian.PutUint16(out[22:], 1)
	binary.LittleEndian.PutUint32(out[24:], SampleRate)
	binary.LittleEndian.PutUint32(out[28:], SampleRate*2)
	binary.LittleEndian.PutUint16(out[32:], 2)
	binary.LittleEndian.PutUint16(out[34:], 16)
	copy(out[36:], "data")
	binary.LittleEndian.PutUint32(out[40:], uint32(len(pcm)))
	return append(out, pcm...), nil
}

func CheckWAV(b []byte) error {
	if len(b) > MaxWAVBytes {
		return ErrWAVTooLarge
	}
	if len(b) <= wavHeaderLen || !bytes.Equal(b[0:4], []byte("RIFF")) || !bytes.Equal(b[8:16], []byte("WAVEfmt ")) ||
		!bytes.Equal(b[36:40], []byte("data")) {
		return ErrBadWAV
	}
	le := binary.LittleEndian
	dataLen := int(le.Uint32(b[40:]))
	switch {
	case int(le.Uint32(b[4:])) != len(b)-8,
		le.Uint32(b[16:]) != 16,
		le.Uint16(b[20:]) != 1,
		le.Uint16(b[22:]) != 1,
		le.Uint32(b[24:]) != SampleRate,
		le.Uint32(b[28:]) != SampleRate*2,
		le.Uint16(b[32:]) != 2,
		le.Uint16(b[34:]) != 16,
		dataLen != len(b)-wavHeaderLen,
		dataLen%2 != 0:
		return ErrBadWAV
	}
	return nil
}
