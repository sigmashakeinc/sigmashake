package config

import (
	"strconv"
	"strings"
)

const (
	ScanIntervalHoursDefault = 24
	ScanIntervalHoursMin     = 1
	ScanIntervalHoursMax     = 24 * 365
)

func ScanAutoEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(configValue("scan", "auto"))) {
	case "false", "0", "no", "off":
		return false
	}
	return true
}

func ScanIntervalHours() int {
	s := strings.TrimSpace(configValue("scan", "interval_hours"))
	if s == "" {
		return ScanIntervalHoursDefault
	}
	n, err := strconv.Atoi(s)
	switch {
	case err != nil:
		return ScanIntervalHoursDefault
	case n < ScanIntervalHoursMin:
		return ScanIntervalHoursMin
	case n > ScanIntervalHoursMax:
		return ScanIntervalHoursMax
	}
	return n
}
