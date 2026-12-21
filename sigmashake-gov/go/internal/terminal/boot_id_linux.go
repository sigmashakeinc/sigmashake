//go:build linux

package terminal

func hostBootID() string {
	return readBootIDFile(bootIDPath)
}
