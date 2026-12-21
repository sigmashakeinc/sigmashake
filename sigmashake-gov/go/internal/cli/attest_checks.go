package cli

const (
	attestChecksMaxItems    = 12
	attestChecksMaxFailures = 8
)

type attestCheckFailureIn struct {
	Kind string `json:"kind"`
	Path string `json:"path,omitempty"`
}

type attestCheckItemIn struct {
	Name      string                 `json:"name"`
	Verdict   string                 `json:"verdict"`
	Status    int                    `json:"status"`
	Truncated bool                   `json:"truncated,omitempty"`
	Failures  []attestCheckFailureIn `json:"failures,omitempty"`
}

type attestChecksIn struct {
	RunID        string              `json:"runId"`
	Passed       int                 `json:"passed"`
	Failed       int                 `json:"failed"`
	Errored      int                 `json:"errored"`
	ResultSHA256 string              `json:"resultSha256"`
	Items        []attestCheckItemIn `json:"items"`
}

func attestCleanChecks(in *attestChecksIn) *attestChecksIn {
	if in == nil {
		return nil
	}
	out := &attestChecksIn{
		RunID:        attestClean(in.RunID),
		Passed:       in.Passed,
		Failed:       in.Failed,
		Errored:      in.Errored,
		ResultSHA256: attestClean(in.ResultSHA256),
	}
	for i, item := range in.Items {
		if i == attestChecksMaxItems {
			break
		}
		out.Items = append(out.Items, attestCleanCheckItem(item))
	}
	return out
}

func attestCleanCheckItem(in attestCheckItemIn) attestCheckItemIn {
	out := attestCheckItemIn{
		Name:      attestClean(in.Name),
		Verdict:   attestClean(in.Verdict),
		Status:    in.Status,
		Truncated: in.Truncated || len(in.Failures) > attestChecksMaxFailures,
	}
	for i, f := range in.Failures {
		if i == attestChecksMaxFailures {
			break
		}
		out.Failures = append(out.Failures, attestCheckFailureIn{Kind: attestClean(f.Kind), Path: attestClean(f.Path)})
	}
	return out
}
