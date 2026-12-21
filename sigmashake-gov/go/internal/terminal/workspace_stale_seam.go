package terminal

func (h *Hub) SetWorkspaceSessionIDsForTest(id string, ids []string) bool {
	h.wsMu.Lock()
	defer h.wsMu.Unlock()
	ws, ok := h.workspaces[id]
	if !ok {
		return false
	}
	ws.sessionIDs = append([]string(nil), ids...)
	return true
}
