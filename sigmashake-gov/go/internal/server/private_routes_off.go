//go:build !ssgprivate

package server

type privateRouterState struct{}

const privateBuild = false

func (r *Router) registerPrivateRoutes() {}

const ppAptPinnedFPR = ""

func ppb7FindMonorepoRoot() string { return "" }
