package prompt

import "strings"

const (
	HookFinishUnresolved = "on_finish_unresolved"
	HookFinishApproved   = "on_finish_approved"
)

func PromptMode(reviewType, sessionMode string) string {
	switch reviewType {
	case "live":
		return "live"
	case "preview":
		return "preview"
	}
	if sessionMode == "git" {
		return "diff"
	}
	return "files"
}

func HookForFinish(approved bool) string {
	if approved {
		return HookFinishApproved
	}
	return HookFinishUnresolved
}

func ResolveHookKey(hook, mode string) (specific, generic string) {
	if mode == "" {
		return hook, hook
	}
	return hook + ":" + mode, hook
}

func LookupPrompt(prompts map[string]string, hook, mode string) (value, resolvedKey string) {
	if prompts == nil {
		return "", ""
	}
	specific, generic := ResolveHookKey(hook, mode)
	if v, ok := prompts[specific]; ok && strings.TrimSpace(v) != "" {
		return v, specific
	}
	if v, ok := prompts[generic]; ok && strings.TrimSpace(v) != "" {
		return v, generic
	}
	return "", ""
}
