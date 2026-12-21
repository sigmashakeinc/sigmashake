package accept

type PendingView struct {
	Kind    string
	ID      string
	Excerpt string
	Options []HeldOption
}

func ViewPending(screen string) (PendingView, bool) {
	d := Decide(screen)
	if d.Risky {
		return PendingView{}, false
	}
	var kind string
	switch d.Kind {
	case KindPermission:
		kind = "permission"
	case KindFormSingle:
		kind = "choice"
	default:
		return PendingView{}, false
	}
	snap, ok := snapshotDialog(screen)
	if !ok || len(snap.options) == 0 {
		return PendingView{}, false
	}
	return PendingView{Kind: kind, ID: dialogID(snap.sig), Excerpt: snap.excerpt, Options: snap.options}, true
}
