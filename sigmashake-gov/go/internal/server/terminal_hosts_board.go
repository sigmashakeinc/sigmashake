package server

type terminalHostsBoardJSON struct {
	Reachable bool   `json:"reachable"`
	URL       string `json:"url"`
	Error     string `json:"error"`
}

type terminalHostsWorkJSON struct {
	Host      string `json:"host"`
	Agent     string `json:"agent"`
	Subject   string `json:"subject"`
	WorkID    string `json:"work_id"`
	PathCount int    `json:"path_count"`
	TS        int64  `json:"ts"`
	ExpiresAt int64  `json:"expires_at"`
}

type termBoardResult struct {
	board terminalHostsBoardJSON
	work  []terminalHostsWorkJSON
}
