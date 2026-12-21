package server

func fillSessionLivePreview(row *terminalSessionJSON, previewOf string, allowed bool, liveCwd func() string) {
	if previewOf != "" {
		row.PreviewOf = previewOf
		return
	}
	if !allowed {
		return
	}
	cwd := row.Cwd
	if !row.Dormant {
		if c := liveCwd(); c != "" {
			cwd = c
		}
	}
	row.ProjectDir, _ = livePreviewKey(cwd)
}
