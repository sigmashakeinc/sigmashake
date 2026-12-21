package flow

const End = "__flow_end__"

type Outcome struct {
	Writes map[string]any
	Label  string
}

type Router func(from string, outcome Outcome, st *State) ([]string, error)

func Static(next ...string) Router {
	fixed := append([]string(nil), next...)
	return func(string, Outcome, *State) ([]string, error) {
		return fixed, nil
	}
}
