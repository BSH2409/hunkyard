package reviewrequests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/tools"
)

// AccountChoices are the accounts that gh knows on github.com.
func AccountChoices(ctx context.Context) ([]tools.Choice, error) {
	output, err := runGH(ctx, "", nil, "auth", "status", "--json", "hosts")
	if err != nil {
		return nil, err
	}
	var status struct {
		Hosts map[string][]struct{ Login, State string }
	}
	if err := json.Unmarshal(output, &status); err != nil {
		return nil, fmt.Errorf("reading the accounts of gh: %w", err)
	}
	var choices []tools.Choice
	for _, known := range status.Hosts["github.com"] {
		choice := tools.Choice{Value: known.Login}
		// Without a network, gh reports a timeout and the login can be fine.
		if known.State == "error" {
			choice.Detail = "needs gh auth login"
		}
		choices = append(choices, choice)
	}
	if len(choices) == 0 {
		return nil, errors.New("gh is not signed in. Run: gh auth login")
	}
	return choices, nil
}

const viewerQuery = `query($after: String) {
  viewer {
    organizations(first: 100) { nodes { login } }
    repositories(first: 100, after: $after, isArchived: false, orderBy: {field: PUSHED_AT, direction: DESC},
      affiliations: [OWNER, COLLABORATOR, ORGANIZATION_MEMBER], ownerAffiliations: [OWNER, COLLABORATOR, ORGANIZATION_MEMBER]) {
      pageInfo { hasNextPage endCursor }
      nodes { nameWithOwner }
    }
  }
}`

// RepositoryChoices are the accounts and their organizations as a whole, and then
// each repository, the last pushed first. With an error it still returns what the
// other accounts can see.
func RepositoryChoices(ctx context.Context, logins []string) ([]tools.Choice, error) {
	var readable, organizations, repositories []string
	var failures []error
	for _, login := range logins {
		belongsTo, canSee, err := visibleTo(ctx, login)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", login, err))
			continue
		}
		readable = append(readable, login)
		organizations, repositories = append(organizations, belongsTo...), append(repositories, canSee...)
	}
	repositories = distinct(repositories)
	var choices []tools.Choice
	for _, owner := range distinct(slices.Concat(readable, organizations)) {
		count := 0
		for _, repository := range repositories {
			if name, _, _ := strings.Cut(repository, "/"); strings.EqualFold(name, owner) {
				count++
			}
		}
		detail := "everything there, 1 repository now"
		if count != 1 {
			detail = fmt.Sprintf("everything there, %d repositories now", count)
		}
		choices = append(choices, tools.Choice{Value: owner + "/*", Detail: detail})
	}
	for _, repository := range repositories {
		choices = append(choices, tools.Choice{Value: repository})
	}
	return choices, errors.Join(failures...)
}

func visibleTo(ctx context.Context, login string) (organizations, repositories []string, err error) {
	signedIn, err := signIn(ctx, login)
	if err != nil {
		return nil, nil, err
	}
	variables := map[string]string{}
	for {
		var answer struct {
			Viewer struct {
				Organizations struct{ Nodes []gitHubUser }
				Repositories  struct {
					Nodes    []struct{ NameWithOwner string }
					PageInfo struct {
						HasNextPage bool
						EndCursor   string
					}
				}
			}
		}
		if err := signedIn.query(ctx, viewerQuery, variables, &answer); err != nil {
			return nil, nil, err
		}
		organizations = nil
		for _, organization := range answer.Viewer.Organizations.Nodes {
			organizations = append(organizations, organization.Login)
		}
		for _, repository := range answer.Viewer.Repositories.Nodes {
			repositories = append(repositories, repository.NameWithOwner)
		}
		if !answer.Viewer.Repositories.PageInfo.HasNextPage {
			return organizations, repositories, nil
		}
		variables["after"] = answer.Viewer.Repositories.PageInfo.EndCursor
	}
}

// distinct keeps the first of equal names. GitHub ignores their case.
func distinct(names []string) []string {
	var kept []string
	for _, name := range names {
		if !slices.ContainsFunc(kept, func(other string) bool { return strings.EqualFold(other, name) }) {
			kept = append(kept, name)
		}
	}
	return kept
}

// ModelChoices are the models of the agent, its default first.
func ModelChoices(host string) []tools.Choice {
	if host == "codex" {
		config.LoadCodexModels()
	}
	first := tools.Choice{Value: DefaultModel(host), Detail: "default"}
	if note := config.ModelNotes[first.Value]; note != "" {
		first.Detail += ". " + note
	}
	choices := []tools.Choice{first}
	for _, model := range config.AdviserModels[host] {
		if model != first.Value {
			choices = append(choices, tools.Choice{Value: model, Detail: config.ModelNotes[model]})
		}
	}
	return choices
}
