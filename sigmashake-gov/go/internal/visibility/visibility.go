package visibility

import "fmt"

type ShareVisibility string

const (
	Public  ShareVisibility = "public"
	Private ShareVisibility = "private"
)

type Source string

const (
	SourceFlag    Source = "flag"
	SourceDefault Source = "default"
)

type Resolution struct {
	Visibility ShareVisibility
	Source     Source
}

func ResolveShareVisibility(wantsPublic, wantsPrivate bool) Resolution {
	switch {
	case wantsPrivate:
		return Resolution{Visibility: Private, Source: SourceFlag}
	case wantsPublic:
		return Resolution{Visibility: Public, Source: SourceFlag}
	default:
		return Resolution{Visibility: Public, Source: SourceDefault}
	}
}

type Artifact string

const (
	ArtifactPlugin  Artifact = "plugin"
	ArtifactRuleset Artifact = "ruleset"
)

func FormatVisibilityNotice(res Resolution, artifact Artifact) string {
	why := ""
	if res.Source == SourceDefault {
		why = " (default)"
	}
	if res.Visibility == Public {
		return fmt.Sprintf(
			"  \U0001f310 Visibility: PUBLIC%s — anyone can view, install, and fork this %s.",
			why, artifact,
		)
	}
	scope := "you"
	if artifact == ArtifactRuleset {
		scope = "your org"
	}
	return fmt.Sprintf("  \U0001f512 Visibility: PRIVATE%s — kept to %s; not listed on the public marketplace.", why, scope)
}
