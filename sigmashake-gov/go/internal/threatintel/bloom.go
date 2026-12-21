package threatintel

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
)

type BloomDigest struct {
	Bits  string `json:"bits"`
	M     int    `json:"m"`
	K     int    `json:"k"`
	Count int    `json:"count"`

	HiConfBits string `json:"hi_conf_bits,omitempty"`
}

func DeserializeBloom(raw []byte) (*BloomDigest, error) {
	var d BloomDigest
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("threatintel: deserializeBloom: %w", err)
	}
	if d.Bits == "" {
		return nil, fmt.Errorf("threatintel: deserializeBloom: missing bits field")
	}
	if d.M <= 0 {
		return nil, fmt.Errorf("threatintel: deserializeBloom: invalid m=%d", d.M)
	}
	if d.K <= 0 {
		return nil, fmt.Errorf("threatintel: deserializeBloom: invalid k=%d", d.K)
	}
	return &d, nil
}

func SerializeBloom(d *BloomDigest) ([]byte, error) {
	return json.Marshal(d)
}

func bloomTest(d *BloomDigest, valueHash string) (bool, error) {
	bits, err := base64.StdEncoding.DecodeString(d.Bits)
	if err != nil {
		return false, fmt.Errorf("threatintel: bloomTest: base64 decode: %w", err)
	}
	positions, err := hashPositions(valueHash, d.K, d.M)
	if err != nil {
		return false, fmt.Errorf("threatintel: bloomTest: %w", err)
	}
	for _, pos := range positions {
		byteIdx := pos / 8
		bitIdx := uint(pos % 8)
		if byteIdx >= len(bits) {
			return false, fmt.Errorf("threatintel: bloomTest: pos %d out of range (bits len=%d)", pos, len(bits))
		}
		if bits[byteIdx]&(1<<bitIdx) == 0 {
			return false, nil
		}
	}
	return true, nil
}

func hashPositions(valueHash string, k, m int) ([]int, error) {
	if len(valueHash) < 64 {
		return nil, fmt.Errorf("hashPositions: valueHash too short (%d chars, want 64)", len(valueHash))
	}
	positions := make([]int, k)
	for i := 0; i < k; i++ {
		groupIdx := i % 8
		hex8 := valueHash[groupIdx*8 : groupIdx*8+8]
		var n uint64
		_, err := fmt.Sscanf(hex8, "%x", &n)
		if err != nil {
			return nil, fmt.Errorf("hashPositions: parse hex8 %q: %w", hex8, err)
		}
		n32 := uint32(n)
		if i >= 8 {
			xorVal := uint32(i) * uint32(0x9e3779b9)
			n32 = n32 ^ xorVal
		}
		positions[i] = int(n32 % uint32(m)) //nolint:gosec
	}
	return positions, nil
}

func bloomTestBits(d *BloomDigest, bits64, valueHash string) (hit, hasLayer bool, err error) {
	if bits64 == "" {
		return false, false, nil
	}
	probe := &BloomDigest{Bits: bits64, M: d.M, K: d.K}
	h, err := bloomTest(probe, valueHash)
	if err != nil {
		return false, true, err
	}
	return h, true, nil
}

func BuildBloom(valueHashes []string, mBits, k int) (*BloomDigest, error) {
	if mBits <= 0 {
		return nil, fmt.Errorf("BuildBloom: m must be > 0")
	}
	if k <= 0 {
		return nil, fmt.Errorf("BuildBloom: k must be > 0")
	}
	byteLen := int(math.Ceil(float64(mBits) / 8.0))
	bits := make([]byte, byteLen)

	for _, vh := range valueHashes {
		positions, err := hashPositions(vh, k, mBits)
		if err != nil {
			return nil, fmt.Errorf("BuildBloom: %w", err)
		}
		for _, pos := range positions {
			bits[pos/8] |= 1 << uint(pos%8)
		}
	}

	return &BloomDigest{
		Bits:  base64.StdEncoding.EncodeToString(bits),
		M:     mBits,
		K:     k,
		Count: len(valueHashes),
	}, nil
}

func BuildBloomBits(valueHashes []string, mBits, k int) (string, error) {
	d, err := BuildBloom(valueHashes, mBits, k)
	if err != nil {
		return "", err
	}
	return d.Bits, nil
}
