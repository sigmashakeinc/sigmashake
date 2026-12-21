package server

import "net/url"

const attachTagMax = 12

type attachTags struct {
	Page string
	Inst string
}

func sanitizeAttachTag(v string) string {
	out := make([]byte, 0, attachTagMax)
	for i := 0; i < len(v) && len(out) < attachTagMax; i++ {
		c := v[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			out = append(out, c)
		}
	}
	return string(out)
}

func attachTagsOf(q url.Values) attachTags {
	return attachTags{
		Page: sanitizeAttachTag(q.Get("pg")),
		Inst: sanitizeAttachTag(q.Get("inst")),
	}
}

func (t attachTags) logFields() string {
	page, inst := t.Page, t.Inst
	if page == "" {
		page = "-"
	}
	if inst == "" {
		inst = "-"
	}
	return " pg=" + page + " inst=" + inst
}
