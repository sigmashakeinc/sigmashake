package shellguard

import (
	"strconv"

	"sigmashake.com/ssfw/generated/ssfw"
)

type EngineInfo struct {
	Floor   string `json:"engineFloor"`
	Version string `json:"engineVersion"`
	Status  string `json:"engineStatus"`
	Ok      bool   `json:"engineOk"`
}

type Engine struct {
	Info    EngineInfo
	Warning string
}

func WebKitVersion(major, minor uint) string {
	return strconv.FormatUint(uint64(major), 10) + "." + strconv.FormatUint(uint64(minor), 10)
}

func CheckEngine(version string) Engine {
	record := ssfw.EngineRecord(osName, version)
	return Engine{
		Info: EngineInfo{
			Floor:   record.Floor,
			Version: record.Version,
			Status:  string(record.Status),
			Ok:      record.Ok,
		},
		Warning: ssfw.EngineWarning(osName, version),
	}
}
