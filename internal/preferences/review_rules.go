package preferences

import (
	"path"
	"slices"
	"strings"
)

// ReviewRule is a rule that a review of a pull request takes into account.
type ReviewRule struct {
	ID, Directive string
	// IsMethod rules are about how to review, not about the code.
	IsMethod bool
}

// ReviewTopic is one part of a rule pack. The agent picks those that a change
// touches before it reviews.
type ReviewTopic struct{ Pack, Topic, Title string }

// ReviewRules returns the user's own rules for a pull request: the global ones
// for its languages and those of a checkout that has the repository's name.
func (s *Store) ReviewRules(repository string, files []string) ([]ReviewRule, error) {
	current, err := s.loadCurrent()
	if err != nil || current == nil {
		return nil, err
	}
	languages := reviewLanguages(files)
	var found []ReviewRule
	for _, r := range current.Rules.rules {
		if importedDefault(r) || r["status"] != "active" && r["status"] != "core" || !coversRepository(r, repository) || !matchesLanguage(r, languages) {
			continue
		}
		surfaces := stringValues(r["surfaces"])
		isAboutCode := slices.ContainsFunc(surfaces, func(surface string) bool {
			return !slices.Contains([]string{"communication", "conduct", "reviews"}, surface)
		})
		if isAboutCode || slices.Contains(surfaces, "reviews") {
			found = append(found, ReviewRule{ID: textField(r["id"]), Directive: strings.TrimSpace(personaBullet(r)[2:]), IsMethod: !isAboutCode})
		}
	}
	return found, nil
}

func coversRepository(r rule, repository string) bool {
	scope := record(r["scope"])
	return scope["kind"] != "repository" || isKeyOf(textField(scope["repo_key"]), repository)
}

// A repository key is the name of the checkout's folder and a hash of its path, so
// only the name can tell a repository on GitHub.
func isKeyOf(repoKey, repository string) bool {
	end := strings.LastIndex(repoKey, "-")
	return end > 0 && repoKey[:end] == repositoryLabel(repository)
}

func reviewLanguages(files []string) []string {
	var languages []string
	for _, file := range files {
		folder, _, _ := strings.Cut(file, "/")
		switch {
		case languageOf(file) == "ruby" && slices.Contains([]string{"app", "config", "db"}, folder):
			languages = append(languages, "ruby", "rails")
		case languageOf(file) == "ruby":
			languages = append(languages, "ruby")
		case strings.Contains(file, "wp-content/"):
			languages = append(languages, "wordpress")
		}
	}
	return sortedUnique(languages)
}

// ReviewTopics returns the pack topics that can apply to the files.
func (s *Store) ReviewTopics(repository string, files []string) []ReviewTopic {
	place := workingPlace{remote: "github.com/" + strings.ToLower(repository)}
	var topics []ReviewTopic
	for name, entry := range s.loadPackRegistry().Packs {
		repo := entry.RepoKey
		if entry.Scope == "repository" && !isKeyOf(repo, repository) || entry.packScopeBlock(repo, func() workingPlace { return place }) != "" {
			continue
		}
		for _, file := range entry.Files {
			appliesToChange := file.Tier == packTierPrompt || slices.ContainsFunc(files, func(name string) bool { return file.appliesToEdit(name, matchGuardPattern) })
			if appliesToChange && slices.ContainsFunc(file.Rules, func(id string) bool { return !slices.Contains(entry.Muted, id) }) {
				topics = append(topics, ReviewTopic{Pack: name, Topic: strings.TrimSuffix(path.Base(file.Name), ".md"), Title: entry.Title})
			}
		}
	}
	slices.SortFunc(topics, func(a, b ReviewTopic) int { return strings.Compare(a.Pack+" "+a.Topic, b.Pack+" "+b.Topic) })
	return topics
}

// TopicRules leaves out the rules that the user muted or overruled.
func (s *Store) TopicRules(topics []ReviewTopic) ([]ReviewRule, error) {
	current, err := s.loadCurrent()
	if err != nil || current == nil {
		return nil, err
	}
	registry := s.loadPackRegistry()
	chosen := map[string]bool{}
	for _, topic := range topics {
		for _, file := range registry.Packs[topic.Pack].Files {
			if strings.TrimSuffix(path.Base(file.Name), ".md") != topic.Topic {
				continue
			}
			for _, id := range file.Rules {
				chosen[id] = true
			}
		}
	}
	var found []ReviewRule
	for _, r := range withoutOverruled(current.Rules.rules, "") {
		if id := textField(r["id"]); chosen[id] && r["status"] == "active" {
			found = append(found, ReviewRule{ID: id, Directive: strings.TrimSpace(personaBullet(r)[2:])})
		}
	}
	return found, nil
}
