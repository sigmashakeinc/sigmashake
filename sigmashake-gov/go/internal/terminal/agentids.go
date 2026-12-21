package terminal

func KnownAgentIDs() []string {
	ids := make([]string, len(knownAgents))
	for i, a := range knownAgents {
		ids[i] = a.ID
	}
	return ids
}
