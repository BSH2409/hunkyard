//go:build ignore

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

func main() {
	_, self, _, ok := runtime.Caller(0)
	if !ok {
		fmt.Fprintln(os.Stderr, "Error locating gen_skill_references.go")
		os.Exit(1)
	}
	repoRoot := filepath.Join(filepath.Dir(self), "..", "..")
	integrationsDir := filepath.Join(repoRoot, "integrations")

	// Every packaged copy of the skill carries the same references. The
	// engine embeds three of them for the Yard and automatic maintenance; it
	// owns the schema and the rule-writing convention, the skill the rest.
	references := filepath.Join(integrationsDir, "shared", "references")
	engineAssets := filepath.Join(repoRoot, "internal", "preferences", "assets")
	copyAsset(filepath.Join(engineAssets, "maintenance-proposal.json"), filepath.Join(references, "maintenance-proposal.json"))
	copyAsset(filepath.Join(engineAssets, "rule-writing.md"), filepath.Join(references, "rule-writing.md"))
	copyAsset(filepath.Join(references, "maintenance.md"), filepath.Join(engineAssets, "maintenance-instructions.md"))
	copyAsset(filepath.Join(references, "polish.md"), filepath.Join(engineAssets, "polish-method.md"))
	pluginSkill := filepath.Join(integrationsDir, "codex", "plugin", "hunkyard", "skills", "hunkyard")
	codexSkill := filepath.Join(integrationsDir, "codex", "skills", "hunkyard")
	copyAsset(filepath.Join(codexSkill, "SKILL.md"), filepath.Join(pluginSkill, "SKILL.md"))
	shared, err := os.ReadDir(references)
	if err != nil {
		panic(err)
	}
	for _, skill := range []string{codexSkill, pluginSkill, filepath.Join(integrationsDir, "claude-code", "skills", "hunkyard")} {
		for _, reference := range shared {
			copyAsset(filepath.Join(references, reference.Name()), filepath.Join(skill, "references", reference.Name()))
		}
	}
}

func copyAsset(source, dest string) {
	data, err := os.ReadFile(source)
	if err != nil {
		panic(err)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		panic(err)
	}
	if err := os.WriteFile(dest, data, 0644); err != nil {
		panic(err)
	}
}
