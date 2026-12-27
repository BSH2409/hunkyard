package main

import (
	"fmt"
	"os"

	integrationassets "github.com/BSH2409/hunkyard/integrations"
	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/localonly"
	"github.com/BSH2409/hunkyard/internal/session"
	webassets "github.com/BSH2409/hunkyard/web"
)

var frontendFS = webassets.FS
var integrationsFS = integrationassets.FS

func main() {
	localonly.Install()
	if len(os.Args) > 1 && os.Args[1] == "_complete" {
		for _, candidate := range completionCandidates(os.Args[2:]) {
			fmt.Println(candidate)
		}
		return
	}
	if err := localonly.ValidateArgs(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	clicmd.BeforeExit = endCommandTelemetry
	beforeCommand(os.Args[1:])
	if len(os.Args) < 2 {
		startCommandTelemetry("review", nil)
		clicmd.Exit(session.RunReview(nil))
		return
	}
	if handled, err := dispatchCLI(os.Args[1:]); handled {
		clicmd.Exit(err)
		return
	}
	args := resolveAtPrefixedArgs(os.Args[1:])
	runPositionalCLI(args)
}
