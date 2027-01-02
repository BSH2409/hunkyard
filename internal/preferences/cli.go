package preferences

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/statusline"
	"github.com/BSH2409/hunkyard/internal/termui"
	"github.com/BSH2409/hunkyard/internal/tools"
	"golang.org/x/term"
)

//nolint:gocyclo // The flat command dispatcher keeps each supported flag beside its operation.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	emit := func(value any) { _ = json.NewEncoder(stdout).Encode(value) }
	usage := func(class string) int { emit(map[string]any{"status": "usage", "error_class": class}); return 2 }
	if !SupportedPlatform {
		// Installed hooks and status lines stay silent instead of failing every turn.
		if len(args) > 0 && (args[0] == "hook" || args[0] == "statusline") {
			return 0
		}
		emit(map[string]any{"status": "unsupported", "error": ErrUnsupportedPlatform.Error()})
		return 3
	}
	if code, stop := upgradeBeforeCommand(args, stderr); stop {
		return code
	}
	if len(args) > 0 && (args[0] == "guard" || args[0] == "allow") {
		return runGuardCLI(args, stdout)
	}
	if len(args) > 0 && slices.Contains(curationCommands, args[0]) {
		return runCurationCLI(args, stdout)
	}
	if len(args) > 0 && (args[0] == "pack" || args[0] == "kit") {
		return runPackCLI(args, stdout)
	}
	if len(args) > 0 && args[0] == "export" {
		return runExportCLI(args, stdout)
	}
	if len(args) > 0 && args[0] == "check" {
		return runGuardCheck(args[1:], stdout)
	}
	if len(args) > 0 && args[0] == "learning" {
		return runLearningCLI(args[1:], stdin, stdout, stderr)
	}
	if len(args) > 0 && args[0] == "statusline" {
		return runStatusline(args[1:], stdin, stdout)
	}
	if len(args) > 0 && args[0] == "doctor" {
		parser := flag.NewFlagSet("doctor", flag.ContinueOnError)
		parser.SetOutput(io.Discard)
		root := parser.String("root", "", "Canonical preference root")
		parser.Bool("json", false, "JSON output")
		if parser.Parse(args[1:]) != nil {
			return usage("LearnPreferences::CLIUsageError")
		}
		checks, err := Diagnose(*root)
		if err != nil {
			emit(map[string]any{"status": "rejected", "error_class": "LearnPreferences::ValidationError"})
			return 3
		}
		emit(map[string]any{"status": doctorOverall(checks), "checks": checks})
		return 0
	}
	if len(args) == 0 || !slices.Contains(strings.Fields("capture search build audit retire maintain migrate install-hook install-cron status hook select"), args[0]) {
		return usage("LearnPreferences::CLIUsageError")
	}
	command := args[0]
	parser := flag.NewFlagSet(command, flag.ContinueOnError)
	parser.SetOutput(io.Discard)
	root := parser.String("root", "", "Canonical preference root")
	asJSON := parser.Bool("json", false, "JSON output")
	var feedback, directive, scope, repo, cwd, previous, response, query, proposalPath, projectRoot, host, event string
	var explicit, duplicates, dry, due, force, auto, polishNow, polishAll, background bool
	var trigger, onlyJob string
	var confirmEdits bool
	modeCount := 0
	modeFlag := func(name, help string, target *bool) {
		parser.BoolFunc(name, help, func(value string) error {
			if value != "true" {
				return fmt.Errorf("maintenance modes do not take values")
			}
			modeCount++
			*target = true
			return nil
		})
	}
	var selected []string
	surfaceFlag := func(value string) error { selected = append(selected, value); return nil }
	switch command {
	case "capture":
		parser.StringVar(&feedback, "feedback", "", "Feedback text")
		parser.StringVar(&directive, "directive", "", "Normalized directive")
		parser.StringVar(&scope, "scope", "", "global or repository")
		parser.StringVar(&repo, "repo-key", "", "Repository identity")
		parser.StringVar(&cwd, "cwd", "", "Repository directory")
		parser.StringVar(&previous, "previous-user-request", "", "Previous request")
		parser.StringVar(&response, "agent-response", "", "Corrected agent action")
		parser.BoolVar(&explicit, "explicit", false, "Explicit durable directive")
		parser.Func("surface", "Canonical surface", surfaceFlag)
	case "search", "select":
		parser.StringVar(&query, "query", "", "Search or routing text")
		parser.Func("surface", "Canonical surface", surfaceFlag)
		if command == "select" {
			parser.StringVar(&repo, "repo-key", "", "Repository identity")
			parser.StringVar(&cwd, "cwd", "", "Repository directory")
		}
	case "audit":
		parser.BoolVar(&duplicates, "duplicates", false, "Find duplicate rules")
	case "maintain":
		modeFlag("dry-run", "Validate without writes", &dry)
		modeFlag("due", "Run once per local date", &due)
		modeFlag("force", "Run regardless of daily stamp", &force)
		parser.BoolVar(&auto, "auto", false, "Consolidate with the configured model CLI")
		parser.BoolVar(&polishNow, "polish-now", false, "With --auto, run auto polish whatever its interval")
		parser.BoolVar(&polishAll, "polish-all", false, "With --auto, auto polish every scope now, changed or not")
		parser.StringVar(&onlyJob, "job", "", "With --auto, run this job alone now: maintenance, polish or rule-learning")
		parser.BoolVar(&background, "background", false, "With --auto, start maintenance now (or polish, with --polish-now) in the background and return")
		parser.StringVar(&proposalPath, "proposal", "", "Local proposal JSON")
		parser.StringVar(&trigger, "trigger", "", "Internal: what started this run (session_start, background or cron)")
	case "migrate":
		parser.BoolVar(&dry, "dry-run", false, "Inspect legacy inputs")
		parser.StringVar(&projectRoot, "project-root", "", "Project preference root")
		parser.StringVar(&repo, "repo-key", "", "Repository identity")
		parser.StringVar(&proposalPath, "proposal", "", "Local proposal JSON")
	case "hook":
		parser.StringVar(&event, "event", "UserPromptSubmit", "Host hook event")
		parser.BoolVar(&confirmEdits, "confirm-edits", false, "Pair grading samples with the post-tool result")
		parser.StringVar(&host, "host", "", "claude or codex")
	case "install-hook":
		parser.StringVar(&host, "host", "codex", "codex or claude")
	}
	remaining := clicmd.ReorderFlagsFirst(args[1:], map[string]bool{"json": true, "explicit": true, "duplicates": true, "dry-run": true, "due": true, "force": true, "auto": true, "polish-now": true, "polish-all": true, "background": true, "confirm-edits": true})
	var ruleID string
	if err := parser.Parse(remaining); err != nil {
		class := "OptionParser::InvalidOption"
		if strings.Contains(err.Error(), "needs an argument") {
			class = "OptionParser::MissingArgument"
		}
		return usage(class)
	}
	if command == "retire" && ruleID == "" && len(parser.Args()) == 1 {
		ruleID = parser.Args()[0]
	} else if len(parser.Args()) != 0 {
		return usage("LearnPreferences::CLIUsageError")
	}
	if command == "retire" && ruleID == "" {
		return usage("LearnPreferences::CLIUsageError")
	}
	if command == "maintain" && (auto && (dry || modeCount > 1) || !auto && (modeCount != 1 || polishNow || polishAll || background) || background && (due || polishAll || proposalPath != "")) {
		return usage("LearnPreferences::CLIUsageError")
	}
	if command == "maintain" && onlyJob != "" && (!auto || background || !slices.Contains(jobsRunnableAlone(), onlyJob)) {
		return usage("LearnPreferences::CLIUsageError")
	}
	if command == "capture" {
		provided := false
		parser.Visit(func(f *flag.Flag) {
			if f.Name == "feedback" {
				provided = true
			}
		})
		if !provided {
			data, err := io.ReadAll(io.LimitReader(stdin, 1024*1024+1))
			if err != nil || len(data) > 1024*1024 {
				return usage("LearnPreferences::CLIUsageError")
			}
			feedback = string(data)
		}
		if strings.TrimSpace(feedback) == "" || explicit && (directive == "" || !slices.Contains([]string{"global", "repository"}, scope) || len(selected) == 0 || scope == "global" && repo != "") {
			return usage("LearnPreferences::CLIUsageError")
		}
	}
	if command == "search" || explicit {
		for _, surface := range selected {
			if !slices.Contains(surfaces, surface) {
				return usage("LearnPreferences::CLIUsageError")
			}
		}
	}
	invalidRoot := false
	parser.Visit(func(option *flag.Flag) {
		if option.Name == "root" && strings.TrimSpace(*root) == "" {
			invalidRoot = true
		}
	})
	var s *Store
	var err error
	if invalidRoot {
		err = fmt.Errorf("preference root cannot be empty")
	} else {
		s, err = Open(Config{Root: *root})
	}
	if err != nil {
		if command == "hook" {
			emit(map[string]any{"continue": true})
			return 0
		}
		emit(map[string]any{"status": "rejected", "error_class": "LearnPreferences::ValidationError"})
		return 3
	}
	if command == "hook" {
		s.hostKind = host
		s.confirmEdits = confirmEdits
		return s.hook(event, stdin, stdout, stderr)
	}
	var result any
	exit := 0
	switch command {
	case "capture":
		if cwd == "" {
			cwd, _ = os.Getwd()
		}
		if explicit && scope == "repository" && repo == "" {
			repo, err = RepositoryKey(cwd)
			if err != nil || repo == "" {
				return usage("LearnPreferences::CLIUsageError")
			}
		}
		var value CaptureResult
		value, err = s.Capture(CaptureInput{Feedback: feedback, Directive: directive, Scope: scope, RepoKey: repo, CWD: cwd, Surfaces: selected, Explicit: explicit, Source: "cli", SessionID: "cli-" + randomID(), TurnID: s.config.Clock().UTC().Format("2006-01-02T15:04:05.999999999Z07:00"), Context: NeighboringContext{Source: "provided", PreviousUserRequest: previous, AgentResponse: response}})
		if err == nil && value.Action == "ignored" && value.Reason != "not_capturable" {
			err = fmt.Errorf("capture rejected")
		}
		status := "success"
		if value.Action == "ignored" {
			status = "no_work"
		}
		saved := map[string]any{"status": status, "action": value.Action, "id": nullableString(value.ID)}
		if value.Action != "ignored" {
			saved["instruction"] = "Saved. Tell the user in a few words and continue the task."
		}
		result = saved
	case "search":
		var rules []map[string]any
		rules, err = s.search(query, selected)
		result = map[string]any{"status": "success", "rules": rules}
	case "select":
		result, err = s.SelectPersona(query, cwd, repo)
	case "build":
		result, err = s.build()
	case "retire":
		result, err = s.retire(ruleID)
	case "audit":
		value := s.audit(duplicates)
		result = value
		if value.Status != "success" {
			exit = 5
		}
	case "status":
		result, err = s.status()
	case "install-hook":
		result, err = s.installHook(host)
	case "install-cron":
		result, err = s.installCron(readCrontab, writeCrontab)
	case "maintain":
		var proposal []byte
		if proposalPath != "" {
			proposal, err = readProposal(proposalPath)
		}
		global := config.Config{}
		if auto && proposal == nil {
			global, _, _ = config.LoadConfigFile(config.GlobalConfigPath())
		}
		s.trigger = triggerOf(trigger)
		switch {
		case background:
			job := JobMaintenance
			if polishNow {
				job = JobPolish
			}
			value := s.StartAutoRun(global.PreferencesMaintenance, job)
			result = value
			if value["status"] == "failed" {
				exit = 4
			}
		case err == nil && (global.PreferencesMaintenance.Host != "" || onlyJob != ""):
			var value map[string]any
			value, err = s.runAutoJobs(context.Background(), autoJobRequest{global: global, force: force, polish: autoPolishRequest{now: polishNow, all: polishAll}, only: onlyJob, runner: execMaintenanceRunner})
			result = value
			if value["status"] == "failed" {
				exit = 4
			}
		case err == nil:
			mode := "due"
			if dry {
				mode = "dry_run"
			}
			if force {
				mode = "force"
			}
			var value map[string]any
			value, err = s.maintain(mode, proposal)
			if value != nil && (polishNow || polishAll) {
				value["polish"] = map[string]any{"status": "skipped", "reason": "maintenance_off"}
			}
			if err == nil && auto && proposal == nil {
				if learning := s.runLearningJob(context.Background(), global, false, execMaintenanceRunner); learning != nil {
					value["rule_learning"] = learning
				}
			}
			result = value
		}
		if err != nil {
			exit = 4
		}
	case "migrate":
		cwd, _ := os.Getwd()
		if projectRoot == "" {
			projectRoot = filepath.Join(cwd, ".codex")
		}
		if repo == "" {
			repo, err = RepositoryKey(cwd)
		}
		if err != nil || repo == "" {
			return usage("LearnPreferences::CLIUsageError")
		}
		var proposal []byte
		if proposalPath != "" {
			proposal, err = readProposal(proposalPath)
		}
		if err == nil {
			result, err = s.migrate(projectRoot, repo, dry, proposal)
		}
		if err != nil {
			exit = 4
		}
	default:
		err = fmt.Errorf("command is not available")
	}
	if err != nil {
		if exit == 4 {
			payload, _ := result.(map[string]any)
			if payload == nil {
				payload = map[string]any{"generation_id": nil, "input_digest": nil}
			}
			payload["status"] = "failed"
			payload["error_class"] = "LearnPreferences::ValidationError"
			if errors.Is(err, errStaleProposal) {
				payload["error_class"] = "LearnPreferences::StaleProposalError"
			}
			payload["error_fingerprint"] = digest(err.Error())
			emit(payload)
			return exit
		}
		emit(map[string]any{"status": "rejected", "error_class": "LearnPreferences::ValidationError"})
		if exit == 0 {
			exit = 3
		}
		return exit
	}
	if !*asJSON {
		data, err := json.Marshal(result)
		if err != nil {
			return 3
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(data, &fields) != nil {
			return 3
		}
		keys := make([]string, 0, len(fields))
		for key := range fields {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for i, key := range keys {
			if i > 0 {
				fmt.Fprint(stdout, " ")
			}
			fmt.Fprintf(stdout, "%s=%s", key, fields[key])
		}
		fmt.Fprintln(stdout)
		return exit
	}
	emit(result)
	return exit
}

func readProposal(name string) ([]byte, error) {
	info, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 16*1024*1024 {
		return nil, fmt.Errorf("proposal must be a regular file of at most 16 MiB")
	}
	return regularFile(name)
}

//nolint:gocyclo // One case per guard subcommand keeps each beside its flags.
func runGuardCLI(args []string, stdout io.Writer) int {
	emit := func(value any) { _ = json.NewEncoder(stdout).Encode(value) }
	usage := func() int {
		emit(map[string]any{"status": "usage", "error_class": "LearnPreferences::CLIUsageError"})
		return 2
	}
	command := args[0]
	rest := args[1:]
	if command == "guard" {
		if len(rest) == 0 {
			return usage()
		}
		command, rest = "guard "+rest[0], rest[1:]
	}
	parser := flag.NewFlagSet(command, flag.ContinueOnError)
	parser.SetOutput(io.Discard)
	root := parser.String("root", "", "Canonical preference root")
	parser.Bool("json", false, "JSON output")
	kind := parser.String("kind", "", "Guard kind")
	ruleID := parser.String("rule", "", "Rule identity")
	once := parser.Bool("once", false, "Allow the next blocked action only")
	session := parser.String("session", "", "Allow blocked actions in this agent session")
	regex := parser.String("regex", "", "diff_check: pattern of a check of your own, tested on each added line")
	script := parser.String("script", "", "diff_check: script of a check of your own")
	message := parser.String("message", "", "diff_check: what a finding says")
	cwd := parser.String("cwd", ".", "Repository whose history a preview reads")
	var patterns, match, notMatch, files []string
	parser.Func("file", "diff_check: glob of the files to check", func(value string) error { files = append(files, value); return nil })
	parser.Func("pattern", "Guard pattern", func(value string) error { patterns = append(patterns, value); return nil })
	parser.Func("match", "Example the guard must trigger on", func(value string) error { match = append(match, value); return nil })
	parser.Func("not-match", "Example the guard must allow", func(value string) error { notMatch = append(notMatch, value); return nil })
	if parser.Parse(clicmd.ReorderFlagsFirst(rest, map[string]bool{"json": true, "once": true})) != nil {
		return usage()
	}
	s, err := Open(Config{Root: *root})
	if err != nil {
		emit(map[string]any{"status": "rejected", "error_class": "LearnPreferences::ValidationError"})
		return 3
	}
	isOwnCheck := *regex != "" || *script != ""
	ownCheck := CheckProposal{DiffCheck: DiffCheck{Files: files, Message: *message, Pattern: *regex}, Match: match, NotMatch: notMatch}
	if isOwnCheck && len(patterns) == 1 {
		ownCheck.Name = patterns[0]
	}
	var result map[string]any
	switch {
	case command == "guard add" && parser.NArg() == 0 && isOwnCheck:
		if *kind != "diff_check" || len(patterns) != 1 {
			return usage()
		}
		var id string
		err = s.withCheckScript(&ownCheck, *script, func() (err error) { id, err = s.AddCheck(*ruleID, ownCheck); return err })
		result = map[string]any{"status": "success", "guard_id": id, "check": ownCheck}
	case command == "guard preview" && parser.NArg() == 0 && isOwnCheck:
		err = s.withCheckScript(&ownCheck, *script, func() (err error) {
			if err = s.tested(ownCheck); err == nil {
				ownCheck.Preview, err = s.previewCheck(ownCheck.DiffCheck, *cwd)
			}
			return err
		})
		result = map[string]any{"status": "success", "check": ownCheck}
	case command == "guard preview" && parser.NArg() == 1 && !isOwnCheck:
		var preview *CheckPreview
		preview, err = s.previewGuard(parser.Arg(0), *cwd)
		result = map[string]any{"status": "success", "preview": preview}
	case command == "guard add" && parser.NArg() == 0:
		var added guard
		added, err = s.addGuard(*kind, *ruleID, patterns, match, notMatch)
		result = map[string]any{"status": "success", "guard": added}
	case command == "guard test" && parser.NArg() == 0:
		results := s.testGuards()
		status := "success"
		for _, result := range results {
			if result["status"] == "fail" {
				status = "failed"
			}
		}
		result = map[string]any{"status": status, "guards": results}
	case command == "guard list" && parser.NArg() == 0:
		result = map[string]any{"status": "success", "guards": s.loadGuards()}
	case command == "guard remove" && parser.NArg() == 1:
		err = s.removeGuard(parser.Arg(0))
		result = map[string]any{"status": "success"}
	case command == "allow" && parser.NArg() == 1 && *once && *session == "":
		result, err = s.allowOnce(parser.Arg(0))
	case command == "allow" && parser.NArg() == 1 && !*once && *session != "":
		result, err = s.allowForSession(parser.Arg(0), *session)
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

// Set by the hunkyard-tools plugin while its animation is on, which draws the events itself.
const statuslineAnimatedEnv = "HUNKYARD_STATUSLINE_ANIMATED"

func runStatusline(args []string, stdin io.Reader, stdout io.Writer) int {
	parser := flag.NewFlagSet("statusline", flag.ContinueOnError)
	parser.SetOutput(io.Discard)
	root := parser.String("root", "", "Canonical preference root")
	events := parser.Bool("events", false, "Mark what Hunkyard just did in the session described on stdin")
	refreshed := parser.String("refresh", "", "Internal: read git or command anew for the current folder")
	if parser.Parse(args) != nil {
		return 0
	}
	home, _ := os.UserHomeDir()
	settings, _ := tools.Read(tools.File(home))
	readings := statusline.NewReadings(home, settings)
	if *refreshed != "" {
		if dir, err := os.Getwd(); err == nil {
			_ = readings.Refresh(statusline.Source(*refreshed), dir)
		}
		return 0
	}
	var session statusline.Session
	// Typed by hand, it has no input to wait for.
	if file, isFile := stdin.(*os.File); !isFile || !term.IsTerminal(int(file.Fd())) {
		if data, err := io.ReadAll(io.LimitReader(stdin, 1024*1024)); err == nil {
			session = statusline.ReadSession(data)
		}
	}
	around := readings.Around(session.Workspace.Dir, func(source statusline.Source) error {
		return statusline.StartRefresh(source, session.Workspace.Dir)
	})
	around.Now, around.Home = time.Now(), home
	s, err := Open(Config{Root: *root})
	if err == nil {
		motion := ""
		if *events && os.Getenv(statuslineAnimatedEnv) == "" {
			motion = s.currentMotion(session.ID)
		}
		around.Hunkyard = s.statuslinePart(motion, settings.Option(tools.StatuslineHunkyard) == "full")
	}
	for _, line := range statusline.Draw(settings, session, around, statusline.TerminalOf(os.LookupEnv)) {
		fmt.Fprintln(stdout, statusline.Printed(line))
	}
	return 0
}

// statuslinePart is empty when the store cannot be read.
func (s *Store) statuslinePart(motion string, hasSchedule bool) termui.Line {
	current, err := s.loadCurrent()
	var tooNew *StoreTooNewError
	if errors.As(err, &tooNew) {
		return termui.Plain(tooNew.Error())
	}
	if err != nil {
		return nil
	}
	rules := 0
	if current != nil {
		for _, r := range current.Rules.rules {
			if isActiveRule(r) {
				rules++
			}
		}
	}
	global, _, _ := config.LoadConfigFile(config.GlobalConfigPath())
	schedule, timing := s.runSchedule(current, global.PreferencesMaintenance), ""
	if hasSchedule {
		maintenance, polish := schedule.statuslineParts()
		timing = " · maint " + maintenance + polish
	}
	return statuslineFrame(motion, fmt.Sprintf("%d rules", rules), fmt.Sprintf("%d pending", schedule.Pending), timing)
}

func runGuardCheck(args []string, stdout io.Writer) int {
	emit := func(value any) { _ = json.NewEncoder(stdout).Encode(value) }
	separator := slices.Index(args, "--")
	found := separator >= 0
	flags, command := args, []string(nil)
	if found {
		flags, command = args[:separator], args[separator+1:]
	}
	parser := flag.NewFlagSet("check", flag.ContinueOnError)
	parser.SetOutput(io.Discard)
	root := parser.String("root", "", "Canonical preference root")
	cwd := parser.String("cwd", "", "Directory the command runs in")
	parser.Bool("json", false, "JSON output")
	if !found || len(command) == 0 || parser.Parse(flags) != nil {
		emit(map[string]any{"status": "usage", "error_class": "LearnPreferences::CLIUsageError"})
		return 2
	}
	s, err := Open(Config{Root: *root})
	if err != nil {
		emit(map[string]any{"status": "rejected", "error_class": "LearnPreferences::ValidationError"})
		return 3
	}
	if *cwd == "" {
		*cwd, _ = os.Getwd()
	}
	text := command[0]
	if len(command) > 1 {
		quoted := make([]string, len(command))
		for i, word := range command {
			quoted[i] = shellQuote(word)
		}
		text = strings.Join(quoted, " ")
	}
	result := map[string]any{"status": "success", "blocked": false}
	if runsUserOnlyCommand(text) {
		result["blocked"], result["reason"] = true, "only the user can grant preference overrides"
	} else if actions := gitActions(text); len(actions) > 0 {
		if verdict := s.evaluateCommand(s.loadGuards(), actions, text, *cwd, sessionState{}, "", false); verdict.blocked {
			result["blocked"], result["rule_id"], result["guard_id"], result["reason"] = true, verdict.ruleID, verdict.guardID, verdict.message("")
		}
	}
	emit(result)
	return 0
}
