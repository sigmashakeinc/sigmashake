package server

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/operators"
)

const (
	operatorAuditDefaultLimit = 100
	operatorAuditMaxLimit     = 500
	operatorAuditReadWait     = 5 * time.Second
)

type operatorView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Role      string `json:"role"`
	Source    string `json:"source"`
	CreatedAt int64  `json:"created_at"`
	ExpiresAt int64  `json:"expires_at"`
	RevokedAt *int64 `json:"revoked_at"`
}

func (r *Router) registerOperatorsAdmin() {
	r.mux.HandleFunc("GET /api/json/operators", r.handleOperatorsList)
	r.mux.HandleFunc("GET /api/json/operators/audit", r.handleOperatorsAudit)
}

func (r *Router) handleOperatorsList(w http.ResponseWriter, _ *http.Request) {
	list := []operators.Operator{}
	if r.opStore != nil {
		var err error
		if list, err = r.opStore.List(); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "operators_unreadable"})
			return
		}
	}
	out := make([]operatorView, 0, len(list))
	for _, op := range list {
		out = append(out, operatorView{
			ID: op.ID, Name: op.Name, Role: string(op.Role), Source: op.Source,
			CreatedAt: op.CreatedAt, ExpiresAt: op.ExpiresAt, RevokedAt: op.RevokedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "operators": out})
}

func operatorAuditLimit(req *http.Request) int {
	n, err := strconv.Atoi(req.URL.Query().Get("limit"))
	switch {
	case err != nil || n < 1:
		return operatorAuditDefaultLimit
	case n > operatorAuditMaxLimit:
		return operatorAuditMaxLimit
	}
	return n
}

func (r *Router) handleOperatorsAudit(w http.ResponseWriter, req *http.Request) {
	if r.db == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "audit_unavailable"})
		return
	}
	ctx, cancel := context.WithTimeout(req.Context(), operatorAuditReadWait)
	defer cancel()
	rows, counts, err := readOperatorAudit(ctx, r.db, operatorAuditLimit(req))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "audit_unreadable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "rows": rows, "counts": counts})
}

func readOperatorAudit(ctx context.Context, d *db.DB, limit int) ([]db.OperatorAccess, map[string]int64, error) {
	rows, err := d.RecentOperatorAccess(ctx, limit)
	if err != nil {
		return nil, nil, err
	}
	counts, err := d.CountOperatorAccess(ctx)
	if err != nil {
		return nil, nil, err
	}
	return rows, counts, nil
}
