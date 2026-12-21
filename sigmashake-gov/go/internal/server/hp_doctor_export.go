package server

func HooksFileRunsSsg(path, home, projectRoot, event string) bool {
	body, ok := hpReadBoundedRegular(path, hpConfigReadMaxBytes)
	if !ok {
		return false
	}
	doc, ok := hpJSONObject(body)
	if !ok {
		return false
	}
	hpResolveDocForms(doc, hpFormEnv{Home: home, Root: projectRoot}, false)
	return hpFindRuns(hpCollectBlockingCommands(doc), "hook", event).runnable
}

func CursorHooksFileRunsSsg(path, home, projectRoot string) bool {
	return HooksFileRunsSsg(path, home, projectRoot, "cursor")
}

func GrokBotHooksFileRunsSsg(path, home, projectRoot string) bool {
	return HooksFileRunsSsg(path, home, projectRoot, "grok-bot")
}
