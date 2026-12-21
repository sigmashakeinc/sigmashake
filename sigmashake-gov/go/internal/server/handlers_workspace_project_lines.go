package server

var wsplStreamingSlugs = map[string]struct{}{
	"sigmashake-chat":          {},
	"sigmashake-emotes":        {},
	"sigmashake-navi":          {},
	"sigmashake-navi-cache":    {},
	"sigmashake-obs":           {},
	"sigmashake-streamcord":    {},
	"sigmashake-trends":        {},
	"sigmashake-twitch":        {},
	"sigmashake-twitch-events": {},
	"sigmashake-vcs":           {},
	"sigmashake-yt-chat":       {},
}

func wsplDefaultLine(slug string) string {
	if _, ok := wsplStreamingSlugs[slug]; ok {
		return "non-production"
	}
	return "production"
}

func wsplResolveLine(slug string, overrides map[string]string) string {
	if overrides != nil {
		if line, ok := overrides[slug]; ok && wssetIsProjectLine(line) {
			return line
		}
	}
	return wsplDefaultLine(slug)
}

func wsplIsProductionOnlyParam(raw string) bool {
	return raw == "1" || raw == "true"
}
