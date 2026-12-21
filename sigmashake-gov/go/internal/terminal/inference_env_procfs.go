//go:build !windows && !darwin

package terminal

import "os"

func readProcessEnv(pid int) ([]string, error) {
	f, err := os.Open(procPath(pid, "environ"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readEnvBlock(f)
}
