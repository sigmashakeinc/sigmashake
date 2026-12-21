//go:build !linux && !darwin

package terminal

func hostBootID() string {
	return ""
}
