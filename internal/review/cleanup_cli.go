package review

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/daemon"
	"github.com/BSH2409/hunkyard/internal/session"
)

func RunCleanup(args []string) error {
	days := 7
	force := false
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--days":
			if i+1 >= len(args) {
				fmt.Fprintf(os.Stderr, "Usage: hunkyard cleanup [--days N] [--force]\n")
				return clicmd.ExitError{Code: 1, Err: clicmd.ErrReported}
			}
			i++
			d, err := strconv.Atoi(args[i])
			if err != nil || d < 0 {
				fmt.Fprintf(os.Stderr, "Error: invalid --days value\n")
				return clicmd.ExitError{Code: 1, Err: clicmd.ErrReported}
			}
			days = d
		case "--force":
			force = true
		default:
			fmt.Fprintf(os.Stderr, "Usage: hunkyard cleanup [--days N] [--force]\n")
			return clicmd.ExitError{Code: 1, Err: clicmd.ErrReported}
		}
	}

	revDir, err := daemon.ReviewsDir()
	if err != nil {
		return err
	}

	stale := session.FindStaleReviews(revDir, days)
	if len(stale) == 0 {
		fmt.Println("No stale review files found.")
		return nil
	}

	fmt.Printf("Found %d stale review file%s:\n", len(stale), clicmd.Plural(len(stale)))
	for _, s := range stale {
		fmt.Printf("  %s  (%s%d days old, %d comment%s)\n", s.Path, staleReviewLabel(s), int(s.Age.Hours()/24), s.Comments, clicmd.Plural(s.Comments))
	}

	if !force {
		fmt.Print("Delete all? [y/N] ")
		var answer string
		fmt.Scanln(&answer)
		answer = strings.ToLower(strings.TrimSpace(answer))
		if answer != "y" && answer != "yes" {
			fmt.Println("Aborted.")
			return nil
		}
	}

	deleted := deleteStaleReviews(stale)
	fmt.Printf("Deleted %d review file%s.\n", deleted, clicmd.Plural(deleted))
	return nil
}

func staleReviewLabel(s session.StaleReview) string {
	if s.ReviewType == "live" {
		if s.Origin != "" {
			return "live: " + s.Origin + ", "
		}
		return "live, "
	}
	if s.Branch != "" {
		return s.Branch + ", "
	}
	return ""
}

func deleteStaleReviews(stale []session.StaleReview) int {
	sessDir, _ := daemon.SessionsDir()
	deleted := 0
	for _, s := range stale {
		if !session.RemoveStaleReviewPath(s.Path) {
			fmt.Fprintf(os.Stderr, "Error deleting %s: directory not empty or path missing\n", s.Path)
			continue
		}
		deleted++
		if sessDir != "" {
			os.Remove(filepath.Join(sessDir, s.Key+".json"))
			os.Remove(filepath.Join(sessDir, s.Key+".lock"))
			os.Remove(filepath.Join(sessDir, s.Key+".log"))
		}
	}
	return deleted
}
