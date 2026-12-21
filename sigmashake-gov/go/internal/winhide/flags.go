package winhide

const (
	winDetachedProcess  = 0x00000008
	winCreateNewConsole = 0x00000010
)

func shouldAddNoWindow(existingCreationFlags uint32) bool {
	return existingCreationFlags&(winDetachedProcess|winCreateNewConsole) == 0
}
