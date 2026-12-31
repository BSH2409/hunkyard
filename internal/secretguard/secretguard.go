// Package secretguard blocks an agent from reading files that hold secrets.
package secretguard

import (
	"encoding/json"
	"fmt"

	"github.com/BSH2409/hunkyard/internal/denials"
	"github.com/BSH2409/hunkyard/internal/shellscript"
	"github.com/BSH2409/hunkyard/internal/toolhooks"
	"github.com/BSH2409/hunkyard/internal/tools"
)

func Handle(home string, call toolhooks.Call) (toolhooks.Reply, error) {
	if call.Event != toolhooks.PreToolUse {
		return toolhooks.Reply{}, nil
	}
	switches, err := tools.Read(tools.File(home))
	if err != nil {
		return toolhooks.Reply{}, err
	}
	user := userPatterns{protected: switches.List(tools.SecretGuardProtect), allowed: switches.List(tools.SecretGuardAllow)}
	subject, files := call.Command(), []namedFile(nil)
	if subject != "" {
		commands := shellscript.Read(subject)
		if denials.IsUserOnly(commands) {
			return denials.RefuseUserOnly(), nil
		}
		files = user.filesPrinted(call.Cwd, commands)
	} else {
		subject, files = user.filesOfTool(call)
	}
	for _, file := range files {
		if secret := user.secretOf(file); secret != "" {
			return denials.DenyUnlessAllowed(home, call, subject, fmt.Sprintf("%s holds %s", file.name, secret))
		}
	}
	return toolhooks.Reply{}, nil
}

// filesOfTool reads the input of Claude Code's Read and Grep. A Grep that only
// lists or counts files shows no line of them.
func (u userPatterns) filesOfTool(call toolhooks.Call) (subject string, files []namedFile) {
	var input struct {
		FilePath   string `json:"file_path"`
		Path       string `json:"path"`
		Glob       string `json:"glob"`
		OutputMode string `json:"output_mode"`
	}
	if json.Unmarshal(call.Input, &input) != nil {
		return "", nil
	}
	switch {
	case call.Tool == "Read":
		return input.FilePath, []namedFile{{folder: call.Cwd, name: input.FilePath}}
	case call.Tool == "Grep" && input.OutputMode == "content":
		searched := append(u.globbedFiles(shellscript.Resolve(call.Cwd, input.Path), input.Glob), namedFile{folder: call.Cwd, name: input.Path})
		return input.Path + "\x00" + input.Glob, searched
	}
	return "", nil
}
