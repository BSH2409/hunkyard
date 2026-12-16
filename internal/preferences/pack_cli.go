package preferences

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/BSH2409/hunkyard/internal/clicmd"
)

// runExportCLI handles `export --scope repository [--cwd DIR] --to FILE`:
// this repository's own rules as one markdown document to commit.
func runExportCLI(args []string, stdout io.Writer) int {
	emit := func(value any) { _ = json.NewEncoder(stdout).Encode(value) }
	parser := flag.NewFlagSet("export", flag.ContinueOnError)
	parser.SetOutput(io.Discard)
	root := parser.String("root", "", "Canonical preference root")
	parser.Bool("json", false, "JSON output")
	scope := parser.String("scope", "", "repository")
	cwd := parser.String("cwd", ".", "Repository directory")
	to := parser.String("to", "", "Markdown file to write")
	if parser.Parse(clicmd.ReorderFlagsFirst(args[1:], map[string]bool{"json": true})) != nil || parser.NArg() != 0 || *scope != "repository" || *to == "" {
		emit(map[string]any{"status": "usage", "error_class": "LearnPreferences::CLIUsageError"})
		return 2
	}
	s, err := Open(Config{Root: *root})
	if err == nil {
		var repoKey string
		if repoKey, err = RepositoryKey(*cwd); err == nil && repoKey == "" {
			err = fmt.Errorf("not inside a git repository")
		}
		if err == nil {
			err = os.WriteFile(*to, []byte(s.repositoryMarkdown(repoKey)), 0o644)
		}
	}
	if err != nil {
		emit(map[string]any{"status": "rejected", "error_class": "LearnPreferences::ValidationError", "error": err.Error()})
		return 3
	}
	emit(map[string]any{"status": "success", "to": *to})
	return 0
}

// runPackCLI handles `pack import|install|update|list|remove|enable|disable|
// export|seal|mute|unmute|reach` and `kit install|list|remove`.
//
//nolint:gocyclo // One case per pack subcommand keeps each beside its flags.
func runPackCLI(args []string, stdout io.Writer) int {
	emit := func(value any) { _ = json.NewEncoder(stdout).Encode(value) }
	usage := func() int {
		emit(map[string]any{"status": "usage", "error_class": "LearnPreferences::CLIUsageError"})
		return 2
	}
	if len(args) < 2 {
		return usage()
	}
	command := args[0] + " " + args[1]
	parser := flag.NewFlagSet(command, flag.ContinueOnError)
	parser.SetOutput(io.Discard)
	root := parser.String("root", "", "Canonical preference root")
	asJSON := parser.Bool("json", false, "JSON output")
	scope := parser.String("scope", "global", "global or repository")
	cwd := parser.String("cwd", "", "Repository directory for repository scope")
	repo := parser.Bool("repo", false, "Import the repository's own pack (.hunkyard/preferences-pack)")
	dryRun := parser.Bool("dry-run", false, "Report what would change without writing")
	name := parser.String("name", "", "Pack name (export, seal)")
	version := parser.String("version", "", "Pack version (export, seal)")
	author := parser.String("author", "", "Pack author (export, seal)")
	out := parser.String("out", "", "Output folder (export)")
	everywhere := parser.Bool("everywhere", false, "Apply the pack in every repository (reach)")
	yes := parser.Bool("yes", false, "Apply instead of previewing (install, update, kit install)")
	kitFile := parser.String("kit", "", "Kit file inside the source (kit install)")
	gradeLimit := parser.Int("limit", 10, "Most queued edits to grade (grade)")
	topic := parser.String("topic", "", "One topic of the pack (show)")
	session := parser.String("session", "", "Session the rules are shown to, for the wording trial (show)")
	var with []string
	parser.Func("with", "Optional pack of the kit to install too; * for all (kit install)", func(value string) error {
		with = append(with, value)
		return nil
	})
	var reach []packReach
	parser.Func("path", "Apply the pack only to repositories under this directory (import, reach)", func(value string) error {
		absolute, err := filepath.Abs(value)
		reach = append(reach, packReach{PathPrefix: absolute})
		return err
	})
	parser.Func("remote", "Apply the pack only to repositories whose origin matches host/owner/name (import, reach)", func(value string) error {
		reach = append(reach, packReach{Remote: value})
		return nil
	})
	if parser.Parse(clicmd.ReorderFlagsFirst(args[2:], map[string]bool{"json": true, "repo": true, "dry-run": true, "everywhere": true, "yes": true})) != nil {
		return usage()
	}
	if *scope != "global" && *scope != "repository" {
		return usage()
	}
	s, err := Open(Config{Root: *root})
	if err != nil {
		emit(map[string]any{"status": "rejected", "error_class": "LearnPreferences::ValidationError"})
		return 3
	}
	repoKeyFor := func() (string, error) {
		dir := *cwd
		if dir == "" {
			dir = "."
		}
		return RepositoryKey(dir)
	}
	var result any
	switch {
	case command == "pack import" && (parser.NArg() == 1 || *repo && parser.NArg() == 0):
		target := packTarget{scope: *scope}
		dir := parser.Arg(0)
		if *repo || *scope == "repository" {
			target.repoKey, err = repoKeyFor()
		}
		if err == nil && *repo {
			target.repository, target.scope = true, "repository"
			dir, err = repositoryPackDir(*cwd)
		}
		var imported packResult
		if err == nil {
			imported, err = s.importPack(dir, target, *dryRun)
			result = imported
		}
		if err == nil && len(reach) > 0 && !*dryRun {
			_, err = s.setPackReach(imported.Pack, reach)
		}
	case command == "pack list" && parser.NArg() == 0:
		result = map[string]any{"status": "success", "packs": s.listPacks()}
	case command == "pack remove" && parser.NArg() == 1:
		result, err = s.removePack(parser.Arg(0))
	case command == "pack export" && parser.NArg() == 0 && *name != "" && *version != "" && *out != "":
		repoKey := ""
		if *scope == "repository" {
			repoKey, err = repoKeyFor()
		}
		if err == nil {
			result, err = s.exportPack(packExport{name: *name, version: *version, author: *author, scope: *scope, repoKey: repoKey, out: *out})
		}
	case command == "pack install" && parser.NArg() == 1:
		var source packSource
		if source, err = parsePackSource(parser.Arg(0)); err == nil {
			result, err = s.installPack(source, reach, *yes)
		}
	case command == "pack update":
		var updated []map[string]any
		updated, err = s.updatePacks(parser.Args(), *yes)
		result = map[string]any{"status": map[bool]string{true: "updated", false: "preview"}[*yes], "packs": updated}
	case (command == "pack enable" || command == "pack disable") && parser.NArg() == 1:
		result, err = s.SetPackEnabled(parser.Arg(0), command == "pack enable")
	case command == "kit install" && parser.NArg() == 1 && *kitFile != "":
		var source packSource
		if source, err = parsePackSource(parser.Arg(0)); err == nil {
			result, err = s.installKit(source, *kitFile, with, reach, *yes)
		}
	case command == "pack show" && parser.NArg() == 1:
		var text string
		s.joinWordingTrial(*session)
		if text, err = s.showPack(parser.Arg(0), *topic); err != nil {
			recordError("preferences.showPack", err)
		} else {
			if *asJSON {
				result = map[string]any{"status": "success", "rules": text}
			} else {
				_, _ = io.WriteString(stdout, text)
				return 0
			}
		}
	case command == "pack grade" && parser.NArg() == 0:
		result, err = s.Grade(context.Background(), *gradeLimit)
	case command == "pack scores" && parser.NArg() == 0:
		result = map[string]any{"status": "success", "waiting": len(s.loadGradingQueue()), "scores": s.loadRuleScores()}
	case command == "kit list" && parser.NArg() == 0:
		result = map[string]any{"status": "success", "kits": s.listKits()}
	case command == "kit remove" && parser.NArg() == 1:
		result, err = s.removeKit(parser.Arg(0))
	case command == "pack reach" && parser.NArg() == 1 && (len(reach) > 0) != *everywhere:
		result, err = s.setPackReach(parser.Arg(0), reach)
	case (command == "pack mute" || command == "pack unmute") && parser.NArg() == 2:
		result, err = s.MutePackRule(parser.Arg(0), parser.Arg(1), command == "pack mute")
	case command == "pack seal" && parser.NArg() == 1 && *name != "" && *version != "":
		var content packContent
		if content, err = s.sealPack(parser.Arg(0), *name, *version, *author); err == nil {
			wording := []map[string]any{}
			for _, d := range content.directives {
				if problems := ruleWritingProblems(d.directive); len(problems) > 0 {
					wording = append(wording, map[string]any{"surface": d.surface, "key": d.key, "directive": d.directive, "problems": problems})
				}
			}
			files := slices.Clone(content.files)
			counts, signalled := make([]int, len(files)), make([]int, len(files))
			for _, d := range content.directives {
				counts[d.file]++
				if len(d.signals) > 0 {
					signalled[d.file]++
				}
			}
			layout := []map[string]any{}
			for i, f := range files {
				layout = append(layout, map[string]any{"file": f.Name, "surface": f.Surface, "tier": f.Tier, "languages": f.Languages, "paths": f.Paths, "rules": counts[i], "with_signals": signalled[i], "over_guide": counts[i] > packFileRuleGuide})
			}
			result = map[string]any{"status": "success", "pack": "shared-" + *name, "version": *version, "rules": len(content.directives), "skipped_invalid": content.invalid, "wording": wording, "files": layout, "digest": content.digest}
		}
	default:
		return usage()
	}
	if err != nil {
		emit(map[string]any{"status": "rejected", "error_class": "LearnPreferences::ValidationError", "error": err.Error()})
		return 3
	}
	emit(result)
	return 0
}
