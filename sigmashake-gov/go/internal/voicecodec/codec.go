package voicecodec

import (
	"encoding/base64"
	"encoding/binary"
	"math"
)

func f32ToPCM16(f32 []byte) []byte {
	n := len(f32) / 4
	out := make([]byte, n*2)
	for i := 0; i < n; i++ {
		bits := binary.LittleEndian.Uint32(f32[i*4:])
		f := float64(math.Float32frombits(bits))
		if f > 1.0 {
			f = 1.0
		} else if f < -1.0 {
			f = -1.0
		}
		sample := int64(math.Round(f * 32767.0))
		binary.LittleEndian.PutUint16(out[i*2:], uint16(int16(sample)))
	}
	return out
}

func pcm16ToF32(pcm []byte) []byte {
	n := len(pcm) / 2
	out := make([]byte, n*4)
	for i := 0; i < n; i++ {
		s := int16(binary.LittleEndian.Uint16(pcm[i*2:]))
		f := float32(float64(s) / 32768.0)
		binary.LittleEndian.PutUint32(out[i*4:], math.Float32bits(f))
	}
	return out
}

func EncodeInput(f32 []byte) string {
	return base64.StdEncoding.EncodeToString(f32ToPCM16(f32))
}

func DecodeOutput(b64 string) ([]byte, error) {
	pcm, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, err
	}
	return pcm16ToF32(pcm), nil
}

func ResampleLinear(pcm []byte, from, to int) []byte {
	usable := len(pcm) - len(pcm)%2
	pcm = pcm[:usable]

	if from <= 0 || to <= 0 || from == to {
		return pcm
	}

	nIn := len(pcm) / 2
	if nIn == 0 {
		return []byte{}
	}

	in := make([]int, nIn)
	for i := 0; i < nIn; i++ {
		in[i] = int(int16(binary.LittleEndian.Uint16(pcm[i*2:])))
	}

	nOut := resampleOutLen(nIn, from, to)

	out := make([]byte, nOut*2)
	denom := nOut - 1
	if denom < 1 {
		denom = 1
	}
	for outI := 0; outI < nOut; outI++ {
		sample := resampleSampleAt(in, outI, denom)
		binary.LittleEndian.PutUint16(out[outI*2:], uint16(int16(sample)))
	}
	return out
}

func resampleOutLen(nIn, from, to int) int {
	if nIn == 1 {
		return 1
	}
	nOut := int(math.Round(float64(nIn) * float64(to) / float64(from)))
	if nOut < 1 {
		nOut = 1
	}
	return nOut
}

func resampleSampleAt(in []int, outI, denom int) int {
	nIn := len(in)
	inPos := float64(outI) * float64(nIn-1) / float64(denom)
	lo := int(inPos)
	if lo > nIn-1 {
		lo = nIn - 1
	}
	hi := lo + 1
	if hi > nIn-1 {
		hi = nIn - 1
	}
	frac := inPos - float64(lo)

	sLo := float64(in[lo])
	sHi := float64(in[hi])
	sample := int(math.Round(sLo + frac*(sHi-sLo)))

	if sample > 32767 {
		sample = 32767
	} else if sample < -32768 {
		sample = -32768
	}
	return sample
}
