package plan

type Plan struct {
	FleetEnrolled bool
}

func (Plan) Label() string {
	return "Free (open source)"
}

func GetPlan(fleetEnrolled bool) Plan {
	return Plan{FleetEnrolled: fleetEnrolled}
}

func GetEvalLimit() (limit int, unlimited bool) {
	return 0, true
}
