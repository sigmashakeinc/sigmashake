package accept

type onceKey struct {
	keys  string
	label string
}

func plainYesDialog(d Decision) bool {
	return d.Kind == KindPermission
}

func (w *acceptWork) egressOnce(d Decision) bool {
	if !plainYesDialog(d) {
		return true
	}
	keys, label, ok := plainYes(d)
	if !ok || keys != d.Keys {
		w.e.skip(w.ctx, w.v, skipInfo{reason: SkipNoYesOption, label: d.Label, excerpt: d.Excerpt, retry: memoTTL,
			path: d.AskPath, marker: d.AskMarker, riskyPattern: d.RiskyPattern})
		return false
	}
	w.once = &onceKey{keys: keys, label: label}
	return true
}

func (w *acceptWork) answerKey(d Decision) (keys, label string) {
	switch {
	case w.net != nil:
		return w.net.keys, w.net.label
	case w.install != nil:
		return w.install.keys, w.install.label
	case w.once != nil:
		return w.once.keys, w.once.label
	}
	return d.Keys, d.Label
}
