package monorepo

import (
	"fmt"
	"strings"
)

type Kind struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Workspace   bool     `json:"workspace"`
	GoWork      bool     `json:"goWork"`
	Tools       []string `json:"tools"`
}

var kindTable = []Kind{
	{
		ID:          "bun-service",
		Title:       "Bun HTTP service",
		Description: "HTTP service on Bun with a health route and tests. It gets its own dev port.",
		Workspace:   true,
		Tools:       []string{"bun"},
	},
	{
		ID:          "go-cli",
		Title:       "Go CLI",
		Description: "Command-line program in Go. It joins the repo go.work file.",
		GoWork:      true,
		Tools:       []string{"go"},
	},
	{
		ID:          "cf-worker",
		Title:       "Cloudflare Worker",
		Description: "Cloudflare Worker in TypeScript with a wrangler config and tests.",
		Workspace:   true,
		Tools:       []string{"bun", "node"},
	},
	{
		ID:          "ssg-plugin",
		Title:       "SSG plugin",
		Description: "Dashboard plugin for ssg. It starts from the `ssg plugins init` scaffold.",
		Workspace:   true,
		Tools:       []string{"bun", "ssg"},
	},
}

func Kinds() []Kind {
	out := make([]Kind, len(kindTable))
	for i, k := range kindTable {
		k.Tools = append([]string(nil), k.Tools...)
		out[i] = k
	}
	return out
}

func kindByID(id string) (Kind, error) {
	for _, k := range kindTable {
		if k.ID == id {
			return k, nil
		}
	}
	ids := make([]string, len(kindTable))
	for i, k := range kindTable {
		ids[i] = k.ID
	}
	return Kind{}, fmt.Errorf("unknown kind %q. Valid kinds: %s. Run `ssg mono kinds` for details", id, strings.Join(ids, ", "))
}

type devDep struct{ name, version string }

var rootDevDeps = map[string][]devDep{
	"cf-worker": {
		{"@cloudflare/workers-types", "5.20261019.1"},
		{"wrangler", "4.151.2"},
	},
}

var rootTrusted = map[string][]string{
	"cf-worker": {"esbuild", "workerd"},
}
