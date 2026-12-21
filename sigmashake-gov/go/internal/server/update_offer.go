package server

import "github.com/sigmashakeinc/ssg-go/internal/devbuild"

func updateOffered(latest, running string) bool {
	if latest == "" || devbuild.IsVersion(running) {
		return false
	}
	return semverGT(latest, running)
}

const (
	ossNoticeID   = "oss-2026-12"
	ossNoticeURL  = "https://github.com/sigmashakeinc/sigmashake"
	ossNoticeText = "SigmaShake is now open source (Apache-2.0) and free. No license or subscription is needed. Source and releases: https://github.com/sigmashakeinc/sigmashake"

	ssgInstallShURL = "https://github.com/sigmashakeinc/sigmashake/releases/latest/download/install.sh"
)

type UpdateNotice struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	URL  string `json:"url,omitempty"`
}

func BuiltinUpdateNotice() *UpdateNotice {
	return &UpdateNotice{ID: ossNoticeID, Text: ossNoticeText, URL: ossNoticeURL}
}

var UpdateNoticeProvider func() *UpdateNotice

func currentUpdateNotice() *UpdateNotice {
	if p := UpdateNoticeProvider; p != nil {
		if n := p(); n != nil {
			return n
		}
	}
	return BuiltinUpdateNotice()
}
