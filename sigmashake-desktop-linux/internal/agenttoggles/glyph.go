package agenttoggles

import "regexp"

var (
	glyphTagRe  = regexp.MustCompile(`<\s*/?\s*([^\s/>]+)`)
	glyphBadRe  = regexp.MustCompile(`(?i)\son[a-z]+\s*=|href\s*=|javascript:|xmlns|http-equiv|<\s*!|<\s*\?`)
	glyphShapes = map[string]bool{"path": true, "circle": true, "rect": true, "line": true, "polyline": true, "polygon": true, "ellipse": true, "g": true}
)

func GlyphProblem(markup string) string {
	for _, m := range glyphTagRe.FindAllStringSubmatch(markup, -1) {
		if !glyphShapes[m[1]] {
			return "element " + m[1]
		}
	}
	if glyphBadRe.MatchString(markup) {
		return "event handler, link or markup declaration"
	}
	return ""
}

func SafeGlyph(markup string) string {
	if GlyphProblem(markup) != "" {
		return ""
	}
	return markup
}
