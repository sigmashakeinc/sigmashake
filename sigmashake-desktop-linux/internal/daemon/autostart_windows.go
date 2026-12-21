//go:build windows

package daemon

import (
	"os"

	"golang.org/x/sys/windows/registry"
)

const autostartRegKey = `Software\Microsoft\Windows\CurrentVersion\Run`
const autostartRegValue = "SigmaShakeDesktop"

func setAutostartWindows(enabled bool) error {
	if err := guardAutostartGlobal("the HKCU Run registry change"); err != nil {
		return err
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, autostartRegKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !enabled {
		return k.DeleteValue(autostartRegValue)
	}
	ex, _ := os.Executable()
	return k.SetStringValue(autostartRegValue, `"`+ex+`"`)
}

func isAutostartEnabledWindows() (bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, autostartRegKey, registry.QUERY_VALUE)
	if err != nil {
		return false, nil
	}
	defer k.Close()
	_, _, err = k.GetStringValue(autostartRegValue)
	return err == nil, nil
}
