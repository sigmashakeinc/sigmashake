package config

import "net/url"

func FleetEndpointOK(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return false
	}
	return u.Scheme == "https" || (u.Scheme == "http" && fleetLoopbackHostName(u.Hostname()))
}

const fleetAutoEnrollOptOutFile = "fleet-autoenroll-off"

func FleetAutoEnrollOptOutPath() string { return Path(fleetAutoEnrollOptOutFile) }
