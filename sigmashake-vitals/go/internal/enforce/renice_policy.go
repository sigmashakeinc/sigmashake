package enforce

const (
	winNormalPriorityClass      uint32 = 0x00000020
	winBelowNormalPriorityClass uint32 = 0x00004000
)

func windowsPriorityClass(nice int) uint32 {
	if nice > 0 {
		return winBelowNormalPriorityClass
	}
	return winNormalPriorityClass
}
