package magpietts

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

const (
	fieldText       = 1
	fieldLanguage   = 2
	fieldEncoding   = 3
	fieldSampleRate = 4
	fieldVoiceName  = 5
	fieldAudio      = 1

	encodingLinearPCM = 1

	wireVarint  = 0
	wireFixed64 = 1
	wireBytes   = 2
	wireFixed32 = 5
)

const SampleRate = 22050

var errProto = errors.New("magpietts: bad protobuf message")

func appendTag(b []byte, field, wire int) []byte {
	return binary.AppendUvarint(b, uint64(field)<<3|uint64(wire))
}

func appendString(b []byte, field int, s string) []byte {
	b = appendTag(b, field, wireBytes)
	b = binary.AppendUvarint(b, uint64(len(s)))
	return append(b, s...)
}

func appendVarintField(b []byte, field int, v uint64) []byte {
	b = appendTag(b, field, wireVarint)
	return binary.AppendUvarint(b, v)
}

func EncodeSynthesizeRequest(text, languageCode, voiceName string) []byte {
	b := make([]byte, 0, 32+len(text)+len(languageCode)+len(voiceName))
	b = appendString(b, fieldText, text)
	b = appendString(b, fieldLanguage, languageCode)
	b = appendVarintField(b, fieldEncoding, encodingLinearPCM)
	b = appendVarintField(b, fieldSampleRate, SampleRate)
	b = appendString(b, fieldVoiceName, voiceName)
	return b
}

func DecodeSynthesizeResponse(msg []byte) ([]byte, error) {
	var audio []byte
	for len(msg) > 0 {
		tag, n := binary.Uvarint(msg)
		if n <= 0 {
			return nil, errProto
		}
		field, wire := int(tag>>3), int(tag&7)
		rest, body, err := readValue(msg[n:], wire)
		if err != nil {
			return nil, err
		}
		msg = rest
		if wire == wireBytes && field == fieldAudio {
			audio = body
		}
	}
	return audio, nil
}

func readValue(msg []byte, wire int) (rest, body []byte, err error) {
	switch wire {
	case wireVarint:
		_, n := binary.Uvarint(msg)
		if n <= 0 {
			return nil, nil, errProto
		}
		return msg[n:], nil, nil
	case wireFixed64:
		return skipFixed(msg, 8)
	case wireFixed32:
		return skipFixed(msg, 4)
	case wireBytes:
		return readLengthDelimited(msg)
	default:
		return nil, nil, fmt.Errorf("%w: wire type %d", errProto, wire)
	}
}

func skipFixed(msg []byte, size int) (rest, body []byte, err error) {
	if len(msg) < size {
		return nil, nil, errProto
	}
	return msg[size:], nil, nil
}

func readLengthDelimited(msg []byte) (rest, body []byte, err error) {
	l, n := binary.Uvarint(msg)
	if n <= 0 || l > uint64(len(msg)-n) {
		return nil, nil, errProto
	}
	return msg[n+int(l):], msg[n : n+int(l)], nil
}

func frameMessage(msg []byte) []byte {
	out := make([]byte, 5, 5+len(msg))
	binary.BigEndian.PutUint32(out[1:], uint32(len(msg)))
	return append(out, msg...)
}

var (
	errFrame      = errors.New("magpietts: bad gRPC frame")
	errCompressed = errors.New("magpietts: compressed gRPC frame")
	errFrameSize  = errors.New("magpietts: gRPC frame too large")
)

func parseFrames(body []byte, maxMsg int) ([][]byte, error) {
	var msgs [][]byte
	for len(body) > 0 {
		if len(body) < 5 {
			return nil, errFrame
		}
		if body[0] != 0 {
			return nil, errCompressed
		}
		l := binary.BigEndian.Uint32(body[1:5])
		if uint64(l) > math.MaxInt32 || int(l) > maxMsg {
			return nil, errFrameSize
		}
		if int(l) > len(body)-5 {
			return nil, errFrame
		}
		msgs = append(msgs, body[5:5+int(l)])
		body = body[5+int(l):]
	}
	return msgs, nil
}
