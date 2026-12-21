package classes

import "slices"

type WtCreator struct {
	Path      string `json:"path"`
	Branch    string `json:"branch"`
	PaneScope string `json:"pane_scope"`
	RunID     string `json:"run_id"`
}

func WtLoadCreators(home string) (list []WtCreator, ok bool) {
	recs, ok := wtLoadRecords(home)
	list = make([]WtCreator, 0, len(recs))
	for _, r := range recs {
		list = append(list, WtCreator{Path: r.Path, Branch: r.Branch, PaneScope: r.PaneScope, RunID: r.RunID})
	}
	slices.SortFunc(list, func(a, b WtCreator) int {
		switch {
		case a.Path < b.Path:
			return -1
		case a.Path > b.Path:
			return 1
		}
		return 0
	})
	return list, ok
}
