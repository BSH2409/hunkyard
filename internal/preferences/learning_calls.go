package preferences

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
)

// Each prompt is labelled by its own host's model family; prompts from other
// hosts wait. Two runs a day let the rule judge keep up with a busy day.
var learningHosts = []string{"claude", "codex"}

const learningCallTimeout = 10 * time.Minute

// Claude keeps user settings loaded, as maintenance does: a profile that
// signs in with a token set there cannot authenticate without them.
func learningArgv(host string) []string {
	model := config.AdviserDefault(config.AdviserResolve, host)
	global, _, _ := config.LoadConfigFile(config.GlobalConfigPath())
	model.Model = global.AgentModels.RuleLearningOn(host)
	if host == "codex" {
		argv := maintenanceArgv(config.PreferencesMaintenance{Host: host, Model: model.Model, Effort: model.Effort})
		return slices.Insert(argv, len(argv)-1, "--ephemeral")
	}
	return []string{"claude", "-p", "--model", model.Model, "--effort", model.Effort, "--output-format", "text", "--tools", "", "--no-session-persistence"}
}

// ask sends one input to the host's model, away from the user's session and
// files.
func (pass *learningPass) ask(ctx context.Context, host string, input []byte) (output []byte, errorClass string) {
	ctx, cancel := context.WithTimeout(ctx, learningCallTimeout)
	defer cancel()
	output, err := pass.runner(ctx, learningArgv(host), isolatedModelEnv(os.Environ()), pass.emptyDir, input)
	return output, modelCallFailure(errors.Is(ctx.Err(), context.DeadlineExceeded), err, output)
}

var answerObject = regexp.MustCompile(`\{[^{}]*\}`)

// answerItemIndex finds the item an answer names: P001 is the first.
func answerItemIndex(id string, items int) (int, bool) {
	for i := range items {
		if id == fmt.Sprintf("P%03d", i+1) {
			return i, true
		}
	}
	return 0, false
}
