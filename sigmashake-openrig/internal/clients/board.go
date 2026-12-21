package clients

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

type Board struct {
	Base string
	HTTP *http.Client
}

func NewBoard(base string) *Board {
	return &Board{Base: base, HTTP: &http.Client{Timeout: callTimeout, CheckRedirect: NoRedirect}}
}

const ClaimTTLSeconds = 86400

func (b *Board) Post(ctx context.Context, kind, subject, workID string, paths []string) error {
	host, _ := os.Hostname()
	if paths == nil {
		paths = []string{}
	}
	post := map[string]any{
		"kind": kind, "subject": subject, "work_id": workID, "paths": paths,
		"agent": "openrig", "harness": "openrig", "host": host,
	}
	if kind == "claim" {
		post["ttl_s"] = ClaimTTLSeconds
	}
	body, err := json.Marshal(post)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout+time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.Base+"/api/post", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("board: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBody))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("board: post failed (HTTP %d)", resp.StatusCode)
	}
	return nil
}
