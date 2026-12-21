package ruleinbox

import "time"

const maxRead = 4096

type ReadResult struct {
	ID     string `json:"id"`
	Read   bool   `json:"read"`
	Unread int    `json:"unread"`
}

type BatchReadResult struct {
	Marked  []string `json:"marked"`
	Unknown []string `json:"unknown"`
	Unread  int      `json:"unread"`
}

func markRead(all []Proposal, read map[string]int64) {
	for i := range all {
		at, ok := read[all[i].ID]
		all[i].Read = ok
		all[i].ReadAt = ""
		if ok {
			all[i].ReadAt = time.UnixMilli(at).UTC().Format(time.RFC3339)
		}
	}
}

func countUnread(rows []Proposal) int {
	n := 0
	for _, p := range rows {
		if p.Status == StatusPending && !p.Read {
			n++
		}
	}
	return n
}

func threadAuthor(t Thread) string {
	for _, m := range t.Messages {
		if m.Role == RoleAgent && m.Author != "" && m.Author != defaultActor {
			return m.Author
		}
	}
	return ""
}

func listedIDs(all []Proposal) map[string]bool {
	ids := make(map[string]bool, len(all))
	for i := range all {
		ids[all[i].ID] = true
	}
	return ids
}

func SetRead(cfg Config, id string, read bool) (ReadResult, error) {
	mu.Lock()
	defer mu.Unlock()
	all, err := scanLocked(cfg)
	if err != nil {
		return ReadResult{}, errf(CodeIO, "%v", err)
	}
	if !listedIDs(all)[id] {
		return ReadResult{}, errf(CodeNotFound, "unknown proposal %s", id)
	}
	st, le := loadStateForWrite(cfg.StateDir)
	if le != nil {
		return ReadResult{}, le
	}
	if _, have := st.Read[id]; have != read {
		if read {
			st.Read[id] = time.Now().UnixMilli()
		} else {
			delete(st.Read, id)
		}
		if serr := saveReadState(cfg, st); serr != nil {
			return ReadResult{}, serr
		}
		if _, err := scanLocked(cfg); err != nil {
			return ReadResult{}, errf(CodeIO, "%v", err)
		}
	}
	return ReadResult{ID: id, Read: read, Unread: cache.list.Unread}, nil
}

func checkBatchIDs(ids []string) error {
	switch {
	case ids == nil:
		return errf(CodeBadBody, "send the ids to mark read")
	case len(ids) > maxRead:
		return errf(CodeBatchCap, "a batch holds at most %d ids, got %d", maxRead, len(ids))
	}
	for _, id := range ids {
		if id == "" {
			return errf(CodeBadBody, "an id must not be empty")
		}
	}
	return nil
}

func markBatch(st stateDoc, listed map[string]bool, ids []string) BatchReadResult {
	res := BatchReadResult{Marked: []string{}, Unknown: []string{}}
	seen := make(map[string]bool, len(ids))
	now := time.Now().UnixMilli()
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if !listed[id] {
			res.Unknown = append(res.Unknown, id)
			continue
		}
		if _, have := st.Read[id]; !have {
			st.Read[id] = now
			res.Marked = append(res.Marked, id)
		}
	}
	return res
}

func BatchRead(cfg Config, ids []string) (BatchReadResult, error) {
	if err := checkBatchIDs(ids); err != nil {
		return BatchReadResult{}, err
	}
	mu.Lock()
	defer mu.Unlock()
	all, err := scanLocked(cfg)
	if err != nil {
		return BatchReadResult{}, errf(CodeIO, "%v", err)
	}
	st, le := loadStateForWrite(cfg.StateDir)
	if le != nil {
		return BatchReadResult{}, le
	}
	res := markBatch(st, listedIDs(all), ids)
	if len(res.Marked) > 0 {
		if serr := saveReadState(cfg, st); serr != nil {
			return BatchReadResult{}, serr
		}
		if _, err := scanLocked(cfg); err != nil {
			return BatchReadResult{}, errf(CodeIO, "%v", err)
		}
	}
	res.Unread = cache.list.Unread
	return res, nil
}

func saveReadState(cfg Config, st stateDoc) error {
	defer invalidate()
	if err := saveState(cfg.StateDir, st); err != nil {
		return errf(CodeIO, "cannot write state.json: %v", err)
	}
	return nil
}
