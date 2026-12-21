package goengine

import "strings"

const (
	FieldCommand    = 0
	FieldPath       = 1
	FieldContent    = 2
	FieldTool       = 3
	FieldCustomByte = 0xFE
	FieldPathReal   = 4
	NumFields       = 5
)

const (
	OpContains             = 0
	OpGlob                 = 1
	OpRegex                = 2
	OpStartsWith           = 3
	OpEndsWith             = 4
	OpEquals               = 5
	OpWord                 = 6
	OpLineContains         = 7
	OpLineRegex            = 8
	OpLengthGt             = 9
	OpLengthLt             = 10
	OpTokensGt             = 11
	OpTokensLt             = 12
	OpThreatMatch          = 13
	OpThreatMatchAsk       = 14
	OpOwnedEgress          = 15
	OpOwnedEgressPipeShell = 16
)

const (
	CapExecute = uint8(0)
	CapRead    = uint8(1)
	CapWrite   = uint8(2)
	CapSearch  = uint8(3)
	CapAgent   = uint8(4)
	CapNetwork = uint8(5)
	NumCaps    = 6
)

const (
	TargetExecution = uint8(0)
	TargetRead      = uint8(1)
	TargetWrite     = uint8(2)
	TargetEdit      = uint8(3)
	TargetSearch    = uint8(4)
	TargetAgent     = uint8(5)
	TargetNetwork   = uint8(6)
	TargetAny       = uint8(7)
)

func TargetToCapMask(target uint8) uint8 {
	switch target {
	case TargetExecution:
		return 1 << CapExecute
	case TargetRead:
		return 1 << CapRead
	case TargetWrite:
		return 1 << CapWrite
	case TargetEdit:
		return 1 << CapWrite
	case TargetSearch:
		return 1 << CapSearch
	case TargetAgent:
		return 1 << CapAgent
	case TargetNetwork:
		return 1 << CapNetwork
	case TargetAny:
		return 0x3F
	default:
		return 0
	}
}

func TargetNameCapMask(name string) uint8 {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "execution":
		return TargetToCapMask(TargetExecution)
	case "read":
		return TargetToCapMask(TargetRead)
	case "write":
		return TargetToCapMask(TargetWrite)
	case "edit":
		return TargetToCapMask(TargetEdit)
	case "search":
		return TargetToCapMask(TargetSearch)
	case "agent":
		return TargetToCapMask(TargetAgent)
	case "network":
		return TargetToCapMask(TargetNetwork)
	}
	return TargetToCapMask(TargetAny)
}

const (
	DecisionAllow  = 0
	DecisionBlock  = 1
	DecisionLog    = 2
	DecisionShadow = 3
	DecisionAsk    = 4
	DecisionForce  = 5
)

func DecisionString(d int) string {
	switch d {
	case DecisionAllow:
		return "allow"
	case DecisionBlock:
		return "block"
	case DecisionLog:
		return "log"
	case DecisionShadow:
		return "shadow"
	case DecisionAsk:
		return "ask"
	case DecisionForce:
		return "force"
	default:
		return "allow"
	}
}

const (
	CapTool    = 256
	CapCommand = 32768
	CapPath    = 4096
	CapContent = 32768
)
