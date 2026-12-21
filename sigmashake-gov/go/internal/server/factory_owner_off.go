//go:build !ssgprivate

package server

import (
	"context"
	"time"
)

func factoryAddOwnerStageRunners(map[string]func(factoryStageEnv) factoryPipelineStage) {}

func (r *Router) factorySvcTraffic(context.Context) factoryServiceStatus {
	return factoryNotInBuildRow("traffic")
}

func (r *Router) factorySvcMissionControl(context.Context) factoryServiceStatus {
	return factoryNotInBuildRow("mission-control")
}

func (r *Router) factorySvcPreflight(context.Context) factoryServiceStatus {
	return factoryNotInBuildRow("preflight")
}

func (r *Router) factorySvcMessageboard(context.Context) factoryServiceStatus {
	return factoryNotInBuildRow("messageboard")
}

func (r *Router) factoryComputeMachineInventory() (hosts []factoryHostJSON, versions []factoryVersionJSON, parity []factoryParityJSON, extra []factoryServiceStatus) {
	probes := r.factoryInventoryProbes()
	extra = make([]factoryServiceStatus, len(probes))
	fns := make([]func(), len(probes))
	for i, row := range probes {
		fns[i] = func() { extra[i] = factoryGuardRow(row) }
	}
	factoryParallel(fns...)

	hosts = []factoryHostJSON{}
	parity = []factoryParityJSON{}
	versions = []factoryVersionJSON{}
	if selfOS := factoryHostOSFromGOOS(factoryGOOS); selfOS != "" {
		stamp := factoryMarkerNow().UTC().Format(time.RFC3339)
		versions = append(versions, r.factorySelfSSGRow(selfOS, stamp))
	}
	return hosts, versions, parity, extra
}

func (r *Router) factoryPeerHookw(context.Context) (status, detail string, ok bool) {
	return "", "", false
}
