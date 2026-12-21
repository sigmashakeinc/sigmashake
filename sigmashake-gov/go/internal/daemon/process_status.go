package daemon

type processLiveness uint8

const (
	processDead processLiveness = iota
	processAlive
	processUnknown
)
