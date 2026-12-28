package preferences

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
)

const ruleLearningSetting = "preferences_rule_learning"

func ruleLearningOn() bool {
	global, _, _ := config.LoadConfigFile(config.GlobalConfigPath())
	return global.PreferencesRuleLearning
}

const (
	learningOff        = "off"
	learningCollecting = "collecting"
	learningTooFew     = "too_few"
	learningActive     = "active"
	learningStopped    = "stopped"
)

// learningStatus is what `preferences learning status` reports.
type learningStatus struct {
	State         string `json:"state"`
	JudgedPrompts int    `json:"judged_prompts"`
	Needed        int    `json:"needed"`
	StandingRules int    `json:"standing_rules"`
	Delivery      string `json:"delivery"`
	CallsToday    int    `json:"calls_today"`
	CallsPerDay   int    `json:"calls_per_day"`
	ErrorClass    string `json:"error_class,omitempty"`
	Next          string `json:"next,omitempty"`
}

func (s *Store) learningStatus(global config.Config) learningStatus {
	run := s.lastIntentModelRun()
	status := learningStatus{
		State: learningOff, Needed: pastPromptsMinimum, StandingRules: global.StandingRules(), Delivery: packPromptDelivery(),
		CallsToday: run.callsOn(s.config.Clock()), CallsPerDay: modelCallsPerDay,
	}
	if rates := s.loadRerankModel(); rates != nil {
		status.JudgedPrompts = rates.Prompts
	}
	if !global.PreferencesRuleLearning {
		return status
	}
	status.Next = s.intentModelTiming().Next
	switch {
	case (run.Outcome == "failed" || run.ErrorClass == "no_labeller") && !retryableFailure(run.ErrorClass):
		status.State, status.ErrorClass = learningStopped, run.ErrorClass
	case s.loadPastPrompts() != nil:
		status.State = learningActive
	case s.loggedForMostOfRetention():
		status.State = learningTooFew
	default:
		status.State = learningCollecting
	}
	return status
}

// loggedForMostOfRetention reports whether prompts have been kept for so
// long that the oldest are about to be deleted.
func (s *Store) loggedForMostOfRetention() bool {
	cutoff := s.config.Clock().Add(-intentPromptRetention + 48*time.Hour)
	return slices.ContainsFunc(s.intentProjectKeys(), func(key string) bool {
		at, ok := firstEntryAt(s.intentProjectPath(key, "prompts.jsonl"))
		return ok && at.Before(cutoff)
	})
}

func (status learningStatus) line() string {
	progress := fmt.Sprintf("%d of %d prompts judged", status.JudgedPrompts, status.Needed)
	switch status.State {
	case learningOff:
		return "Rule learning is off."
	case learningCollecting:
		return "Rule learning: " + progress + "; rules are matched by keyword until then."
	case learningTooFew:
		return "Rule learning: " + progress + " in 30 days, too few to choose by similar prompts; the standing rules still apply."
	case learningStopped:
		return "Rule learning: judging failed (" + status.ErrorClass + "); it goes on with what it has learned, which expires after 30 days."
	}
	return fmt.Sprintf("Rule learning is on: %d prompts judged, %d standing rules.", status.JudgedPrompts, status.StandingRules)
}

// learningTerms is what the user agrees to.
func learningTerms(hosts []string) string {
	var names []string
	for _, host := range hosts {
		names = append(names, map[string]string{"claude": "Claude", "codex": "Codex"}[host])
	}
	return fmt.Sprintf(`Rule learning sends the agent the rules you needed on similar prompts.

Kept on this machine for 30 days: your prompts and the end of the agent's
previous reply. A prompt that looks like it holds a secret is left out.

Sent to %s, under your own account: those prompts and replies, with your
rules, twice a day, to judge which rules each prompt needed. A prompt goes to
the tool you typed it in.

Cost: about 3 model calls for every 10 prompts, at most %d a day.

It starts choosing after %d judged prompts. Until then your rules are matched
by keyword, as now.
`, strings.Join(names, " or "), modelCallsPerDay, pastPromptsMinimum)
}

func runLearningCLI(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	emit := func(value any) { _ = json.NewEncoder(stdout).Encode(value) }
	usage := func() int {
		emit(map[string]any{"status": "usage", "error_class": "LearnPreferences::CLIUsageError", "usage": "hunkyard preferences learning on [--yes] | off [--forget] | status [--json] [--root DIR]"})
		return 2
	}
	if len(args) == 0 || !slices.Contains([]string{"on", "off", "status"}, args[0]) {
		return usage()
	}
	parser := flag.NewFlagSet("learning", flag.ContinueOnError)
	parser.SetOutput(io.Discard)
	root := parser.String("root", "", "Canonical preference root")
	asJSON := parser.Bool("json", false, "JSON output")
	yes := parser.Bool("yes", false, "Agree without being asked")
	forget := parser.Bool("forget", false, "Delete what was kept and learned")
	if parser.Parse(args[1:]) != nil || parser.NArg() != 0 || *yes && args[0] != "on" || *forget && args[0] != "off" {
		return usage()
	}
	s, err := Open(Config{Root: *root})
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 3
	}
	if args[0] == "on" && !agreesToLearning(*yes, stdin, stderr) {
		return 3
	}
	if err := s.switchLearning(args[0], *forget, stderr); err != nil {
		fmt.Fprintln(stderr, err)
		return 4
	}
	global, _, _ := config.LoadConfigFile(config.GlobalConfigPath())
	status := s.learningStatus(global)
	if *asJSON {
		emit(status)
	} else {
		fmt.Fprintln(stdout, status.line())
	}
	return 0
}

func (s *Store) switchLearning(command string, forget bool, stderr io.Writer) error {
	switch command {
	case "on":
		return config.SaveSetting(ruleLearningSetting, "on")
	case "off":
		if err := config.ResetSetting(ruleLearningSetting); err != nil || !forget {
			return err
		}
		if s.jobRunning(JobIntentModel) {
			fmt.Fprintln(stderr, "Prompts are being judged; deleting once the current model call ends, 10 minutes at most.")
		}
		return s.forgetLearned()
	}
	return nil
}

func agreesToLearning(alreadyAgreed bool, stdin io.Reader, stderr io.Writer) bool {
	var hosts []string
	for _, host := range intentLabelHosts {
		if _, err := maintenanceAdviserLookPath(host); err == nil {
			hosts = append(hosts, host)
		}
	}
	if len(hosts) == 0 {
		fmt.Fprintln(stderr, "Rule learning needs the claude or codex command to judge your prompts; neither is installed.")
		return false
	}
	fmt.Fprintln(stderr, learningTerms(hosts))
	if alreadyAgreed {
		return true
	}
	fmt.Fprint(stderr, "Turn it on? [y/N] ")
	answer, _ := bufio.NewReader(stdin).ReadString('\n')
	if slices.Contains([]string{"y", "yes"}, strings.ToLower(strings.TrimSpace(answer))) {
		return true
	}
	fmt.Fprintln(stderr, "Rule learning stays off.")
	return false
}

// forgetLearned deletes the kept prompts, their verdicts and every model
// trained on them, after the run that is using them ends.
func (s *Store) forgetLearned() error {
	forget := func() error { return os.RemoveAll(s.dataPath("intent-model")) }
	for {
		if err := s.withAutoLock(JobIntentModel, forget); !lockBusy(err) {
			return err
		}
		time.Sleep(200 * time.Millisecond)
	}
}
