package cli

import (
	"fmt"
	"os"
	"path/filepath"
)

func initInstallAider(projectDir string) error {
	wrapperPath, nodeHookPath, pythonHookPath, hErr := installMultiClientRuntimeHooks("aider")
	if hErr != nil {
		return fmt.Errorf("aider: install runtime hooks: %w", hErr)
	}
	rulesDir := filepath.Join(projectDir, ".sigmashake", "rules")
	if mkErr := os.MkdirAll(rulesDir, 0o755); mkErr != nil {
		return fmt.Errorf("aider: %w", mkErr)
	}

	aiderConfPath := filepath.Join(projectDir, ".aider.conf.yml")
	if _, statErr := os.Stat(aiderConfPath); statErr != nil {
		yml := "lint-cmd:\n" +
			"  - \"ssg check .\"\n" +
			"auto-lint: true\n"
		if wErr := atomicWrite(aiderConfPath, yml); wErr != nil {
			return fmt.Errorf("aider: %w", wErr)
		}
		fmt.Fprintf(os.Stderr, "[ssg] ✓ %s\n", aiderConfPath)
	} else {
		fmt.Fprintf(os.Stderr, "[ssg] %s already exists — leaving it unchanged.\n", aiderConfPath)
	}

	fmt.Fprintf(os.Stderr, "[ssg] Created shell wrapper at %s\n", wrapperPath)
	fmt.Fprintf(os.Stderr, "[ssg] Created Node runtime hook at %s\n", nodeHookPath)
	fmt.Fprintf(os.Stderr, "[ssg] Created Python runtime hook at %s\n", pythonHookPath)
	fmt.Fprintln(os.Stderr, "[ssg] Aider adapter installed.")
	fmt.Fprintln(os.Stderr, "[ssg] START AIDER WITH:")
	fmt.Fprintf(os.Stderr,
		"[ssg]   SSG_CLIENT=aider \\\n"+
			"[ssg]   NODE_OPTIONS=\"--require %s\" \\\n"+
			"[ssg]   PYTHONPATH=\"%s:${PYTHONPATH}\" \\\n"+
			"[ssg]   SHELL=%s \\\n"+
			"[ssg]   aider\n",
		nodeHookPath, filepath.Dir(pythonHookPath), wrapperPath)
	return nil
}

func initUninstallAider(projectDir string) error {
	removeMultiClientRuntimeHooks(projectDir)
	return nil
}
