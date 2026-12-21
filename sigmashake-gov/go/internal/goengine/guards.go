package goengine

import (
	"encoding/binary"
	"math/bits"
	"sync"
	"time"
)

const loopThreshold = 5

type LoopGuard struct {
	hashes [loopThreshold]uint64
	head   int
}

func (g *LoopGuard) Check(command string) bool {
	h := wyhash(command)
	g.hashes[g.head] = h
	g.head = (g.head + 1) % loopThreshold

	first := g.hashes[0]
	if first == 0 {
		return false
	}
	for _, v := range g.hashes {
		if v != first {
			return false
		}
	}
	g.hashes = [loopThreshold]uint64{}
	return true
}

const (
	rateLimitBuckets  = 64
	rateLimitBurst    = 50
	rateLimitRefillMs = 100
)

type rateBucket struct {
	pid          uint32
	tokens       uint32
	lastUpdateMs int64
}

type RateLimiter struct {
	buckets [rateLimitBuckets]rateBucket
}

func (rl *RateLimiter) Check(pid uint32, nowMs int64) bool {
	if pid == 0 {
		return false
	}

	b := rl.rateLimiterBucket(pid)

	if b.pid != pid {
		b.pid = pid
		b.tokens = rateLimitBurst
		b.lastUpdateMs = nowMs
	}

	b.refill(nowMs)

	if b.tokens == 0 {
		return true
	}
	b.tokens--
	return false
}

func (rl *RateLimiter) rateLimiterBucket(pid uint32) *rateBucket {
	var empty *rateBucket
	oldest := &rl.buckets[0]

	for i := range rl.buckets {
		b := &rl.buckets[i]
		if b.pid == pid {
			return b
		}
		if b.pid == 0 && empty == nil {
			empty = b
		}
		if b.lastUpdateMs < oldest.lastUpdateMs {
			oldest = b
		}
	}

	if empty != nil {
		return empty
	}
	return oldest
}

func (b *rateBucket) refill(nowMs int64) {
	elapsed := nowMs - b.lastUpdateMs
	if elapsed <= 0 {
		return
	}
	generated := elapsed / rateLimitRefillMs
	if generated >= rateLimitBurst {
		generated = rateLimitBurst
	}
	if generated > 0 {
		newTokens := b.tokens + uint32(generated)
		if newTokens > rateLimitBurst {
			newTokens = rateLimitBurst
		}
		b.tokens = newTokens
		b.lastUpdateMs += generated * rateLimitRefillMs
	}
}

const (
	thrashWindow        = 10
	thrashHammingThresh = 12
)

type ThrashDetector struct {
	hashes [thrashWindow]uint64
	head   int
	count  int
}

func (td *ThrashDetector) Check(command string) bool {
	h := wyhash(command)

	filled := td.count
	if filled > thrashWindow {
		filled = thrashWindow
	}

	var similar int
	for i := 0; i < filled; i++ {
		if hammingDistance(h, td.hashes[i]) <= thrashHammingThresh {
			similar++
		}
	}

	td.hashes[td.head] = h
	td.head = (td.head + 1) % thrashWindow
	td.count++

	return filled >= thrashWindow-1 && similar >= thrashWindow-1
}

type Guards struct {
	mu     sync.Mutex
	loop   LoopGuard
	rate   RateLimiter
	thrash ThrashDetector
}

type GuardResult int

const (
	GuardAllow     GuardResult = 0
	GuardLoop      GuardResult = -2
	GuardRateLimit GuardResult = -3
	GuardThrash    GuardResult = -4
)

func (g *Guards) Check(tool, command string, pid uint32, nowMs int64) GuardResult {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.rate.Check(pid, nowMs) {
		return GuardRateLimit
	}

	if tool == "Bash" {
		if g.loop.Check(command) {
			return GuardLoop
		}
		if g.thrash.Check(command) {
			return GuardThrash
		}
	}

	return GuardAllow
}

const (
	wyS0 = uint64(0xa0761d6478bd642f)
	wyS1 = uint64(0xe7037ed1a0b428db)
	wyS2 = uint64(0x8ebc6af09c88c6e3)
	wyS3 = uint64(0x589965cc75374cc3)
)

func wyhash(s string) uint64 {
	return wyhashBytes([]byte(s))
}

func wyhashBytes(data []byte) uint64 {
	state0 := wymix(wyS0, wyS1)

	length := len(data)
	var a, b uint64

	if length <= 16 {
		wySmallKey(data, &a, &b)
	} else {
		i := 0
		if length >= 48 {
			s0, s1, s2 := state0, state0, state0
			for ; i+48 < length; i += 48 {
				s0 = wymix(wyRead8(data, i+0)^wyS1, wyRead8(data, i+8)^s0)
				s1 = wymix(wyRead8(data, i+16)^wyS2, wyRead8(data, i+24)^s1)
				s2 = wymix(wyRead8(data, i+32)^wyS3, wyRead8(data, i+40)^s2)
			}
			state0 = s0 ^ s1 ^ s2
		}
		for ; i+16 < length; i += 16 {
			state0 = wymix(wyRead8(data, i)^wyS1, wyRead8(data, i+8)^state0)
		}
		a = wyRead8(data, length-16)
		b = wyRead8(data, length-8)
	}

	a ^= wyS1
	b ^= state0
	hi, lo := bits.Mul64(a, b)
	a = lo
	b = hi
	return wymix(a^wyS0^uint64(length), b^wyS1)
}

func wySmallKey(data []byte, a, b *uint64) {
	n := len(data)
	if n >= 4 {
		end := n - 4
		quarter := (n >> 3) << 2
		*a = uint64(binary.LittleEndian.Uint32(data[0:]))<<32 | uint64(binary.LittleEndian.Uint32(data[quarter:]))
		*b = uint64(binary.LittleEndian.Uint32(data[end:]))<<32 | uint64(binary.LittleEndian.Uint32(data[end-quarter:]))
	} else if n > 0 {
		*a = uint64(data[0])<<16 | uint64(data[n>>1])<<8 | uint64(data[n-1])
		*b = 0
	} else {
		*a = 0
		*b = 0
	}
}

func wyRead8(data []byte, i int) uint64 {
	return binary.LittleEndian.Uint64(data[i : i+8])
}

func wymix(a, b uint64) uint64 {
	hi, lo := bits.Mul64(a, b)
	return hi ^ lo
}

func hammingDistance(a, b uint64) int {
	return bits.OnesCount64(a ^ b)
}

func nowMs() int64 {
	return time.Now().UnixMilli()
}
