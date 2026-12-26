package yardtui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

var fixtureNow = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

func fixtureReviews() []Review {
	return []Review{
		{Key: "aaaaaaaaaaaa", Title: "feat/login", Repository: "shop", Branch: "feat/login", Folder: "/work/shop", State: ReviewPaused, Round: 1, OpenComments: 2, LastActivity: fixtureNow.Add(-72 * time.Hour)},
		{Key: "bbbbbbbbbbbb", Title: "plan checkout", Repository: "shop", State: ReviewAgentWorking, Round: 1, URL: "http://localhost:3001"},
		{Key: "cccccccccccc", Title: "main", Repository: "api", State: ReviewWaiting, Round: 2, OpenComments: 3, URL: "http://localhost:3002", LastActivity: fixtureNow.Add(-5 * time.Minute)},
		{Key: "dddddddddddd", Title: "docs", Repository: "web", State: ReviewUnreachable, URL: "http://localhost:3003"},
	}
}

func todayInventory() preferences.Inventory {
	inventory := suggestionsFixture()
	for i := range inventory.Rules {
		inventory.Rules[i].CreatedAt = fixtureNow.AddDate(0, 0, -30).Format(time.RFC3339)
	}
	inventory.Rules[0].CreatedAt = fixtureNow.AddDate(0, 0, -2).Format(time.RFC3339)
	return inventory
}

func todayModel(inventory preferences.Inventory, reviews []Review) Model {
	m := NewModel(inventory)
	m.tab = tabToday
	return m.ReviewsListed(reviews, nil, fixtureNow)
}

func screenOf(m Model, width, height int) string {
	return strings.Join(plainScreen(m.View(width, height)), "\n")
}

func assertInOrder(t *testing.T, screen string, texts ...string) {
	t.Helper()
	rest := screen
	for _, text := range texts {
		_, after, found := strings.Cut(rest, text)
		if !found {
			t.Fatalf("%q is missing or out of order:\n%s", text, screen)
		}
		rest = after
	}
}

func TestTodayPutsWhatNeedsTheUserFirst(t *testing.T) {
	assertInOrder(t, screenOf(todayModel(todayInventory(), fixtureReviews()), 80, 40),
		"Waiting for you", "❯", "api", "main", "Suggestions", "3 to decide",
		"Agent working", "plan checkout",
		"Not answering", "docs",
		"Paused", "feat/login",
		"Learned in 7 days", "1 rule")
}

func TestTodaySaysWhenNothingIsWaiting(t *testing.T) {
	for name, tc := range map[string]struct {
		model Model
		want  string
	}{
		"no reviews or suggestions": {todayModel(preferences.Inventory{}, nil), "Nothing is waiting for you."},
		"only a paused review":      {todayModel(preferences.Inventory{}, fixtureReviews()[:1]), "Nothing is waiting for you."},
		"reviews not listed yet":    {Model{tab: tabToday}, "Looking for reviews…"},
		"listing failed":            {Model{tab: tabToday}.ReviewsListed(nil, errors.New("permission denied"), fixtureNow), "permission denied"},
	} {
		t.Run(name, func(t *testing.T) {
			if screen := screenOf(tc.model, 80, 24); !strings.Contains(screen, tc.want) {
				t.Fatalf("screen lacks %q:\n%s", tc.want, screen)
			}
		})
	}
}

func TestTodayEnterDoesWhatTheRowIsFor(t *testing.T) {
	m := todayModel(todayInventory(), fixtureReviews())
	for _, tc := range []struct {
		row        string
		wantReview string
		wantTab    tab
		wantHint   string
	}{
		{"cccccccccccc", "cccccccccccc", tabToday, "enter open"},
		{todaySuggestions, "", tabSuggestions, "enter decide"},
		{"bbbbbbbbbbbb", "bbbbbbbbbbbb", tabToday, "enter open"},
		{"aaaaaaaaaaaa", "aaaaaaaaaaaa", tabToday, "enter resume"},
		{todayLearned, "", tabRules, "enter show"},
	} {
		t.Run(tc.row, func(t *testing.T) {
			selected := m.withCursor(slices.Index(m.rowIDs(), tc.row))
			if footer := selected.View(100, 30)[29]; !strings.Contains(stripANSI(footer), tc.wantHint) {
				t.Fatalf("footer = %q, want %q", stripANSI(footer), tc.wantHint)
			}
			after, effect := press(selected, keys("enter"))
			if after.tab != tc.wantTab {
				t.Fatalf("tab = %v, want %v", after.tab, tc.wantTab)
			}
			switch {
			case tc.wantReview == "" && effect != nil:
				t.Fatalf("effect = %+v, want none", effect)
			case tc.wantReview != "" && (effect == nil || effect.Kind != effectOpenReview || effect.Review.Key != tc.wantReview):
				t.Fatalf("effect = %+v, want review %s opened", effect, tc.wantReview)
			}
		})
	}
}

func TestTodayOpensOneReviewAtATime(t *testing.T) {
	m := todayModel(todayInventory(), fixtureReviews())
	m, _ = press(m, keys("enter"))
	m, effect := press(m, keys("enter"))
	if effect != nil {
		t.Fatalf("a second open started: %+v", effect)
	}
	if footer := stripANSI(m.View(100, 30)[29]); !strings.Contains(footer, "Opening main…") {
		t.Fatalf("footer = %q, want it to say what opens", footer)
	}
	m = m.ReviewOpened("http://localhost:3002", nil)
	if _, effect = press(m, keys("enter")); effect == nil {
		t.Fatal("no review opens after the first one did")
	}
}

func TestLearnedRowShowsOnlyTheNewRules(t *testing.T) {
	m := todayModel(todayInventory(), nil)
	m.search, m.scopeFilter = "nothing matches this", "global"
	m, _ = press(m.withCursor(slices.Index(m.rowIDs(), todayLearned)), keys("enter"))
	if got := m.rowIDs(); !slices.Equal(got, []string{"r-commit"}) {
		t.Fatalf("rules shown = %v, want the one learned this week", got)
	}
}

func TestPackRulesAreNotLearned(t *testing.T) {
	inventory := todayInventory()
	inventory.Rules[0].IsEditable = false
	if ids := todayModel(inventory, nil).rowIDs(); slices.Contains(ids, todayLearned) {
		t.Fatalf("rows = %v, an installed pack rule counts as learned", ids)
	}
}

func TestRefreshKeepsTheSelectedReview(t *testing.T) {
	m := todayModel(todayInventory(), fixtureReviews())
	m = m.withCursor(slices.Index(m.rowIDs(), "aaaaaaaaaaaa"))
	added := append([]Review{{Key: "eeeeeeeeeeee", Title: "new", State: ReviewWaiting}}, fixtureReviews()...)
	if id, _ := m.ReviewsListed(added, nil, fixtureNow).selectedID(); id != "aaaaaaaaaaaa" {
		t.Fatalf("selected %q after a review was added", id)
	}
	if id, ok := m.ReviewsListed(nil, nil, fixtureNow).selectedID(); !ok || id == "aaaaaaaaaaaa" {
		t.Fatalf("selected %q (%v) after the review closed", id, ok)
	}
}

func TestRefreshLeavesAnOpenFormAlone(t *testing.T) {
	m, _ := press(NewModel(fixtureInventory()), keys("2 e"))
	if after := m.ReviewsListed(fixtureReviews(), nil, fixtureNow); after.form.kind != formEdit || after.tab != tabRules {
		t.Fatalf("form = %q on tab %v after a refresh", after.form.kind, after.tab)
	}
}

func TestReviewDetail(t *testing.T) {
	m := todayModel(todayInventory(), fixtureReviews())
	assertInOrder(t, screenOf(m, 140, 30), "main", "http://localhost:3002")
	paused := m.withCursor(slices.Index(m.rowIDs(), "aaaaaaaaaaaa"))
	assertInOrder(t, screenOf(paused, 140, 30), "feat/login", "3 days ago", "/work/shop")
}

func TestTodayKeysReachEveryTab(t *testing.T) {
	m := todayModel(todayInventory(), fixtureReviews())
	for key, want := range map[string]tab{"0": tabToday, "1": tabSuggestions, "2": tabRules, "3": tabPacks} {
		if after, _ := press(m, keys(key)); after.tab != want {
			t.Fatalf("%s opened tab %v, want %v", key, after.tab, want)
		}
	}
	if after, _ := press(m, keys("right right right left")); after.tab != tabRules {
		t.Fatalf("arrows ended on tab %v, want Rules", after.tab)
	}
}

func TestTodayRowsAreNotMarked(t *testing.T) {
	m := todayModel(todayInventory(), fixtureReviews())
	for _, sequence := range []string{"space", "shift+down", "J"} {
		if after, _ := press(m, keys(sequence)); len(after.marks()) != 0 {
			t.Fatalf("%s marked %v", sequence, after.marks())
		}
	}
}

func TestTodayFitsAnyTerminal(t *testing.T) {
	long := Review{Key: "ffffffffffff", Title: strings.Repeat("レビュー/", 40), Repository: strings.Repeat("repository", 9), Branch: strings.Repeat("b", 300), State: ReviewWaiting, URL: "http://localhost:3004"}
	many := []Review{long}
	for range 60 {
		many = append(many, fixtureReviews()...)
	}
	for _, reviews := range [][]Review{nil, {long}, many} {
		m := todayModel(todayInventory(), reviews)
		for width := 1; width <= 200; width += 13 {
			for _, height := range []int{1, 2, 3, 5, 24, 50} {
				lines := m.View(width, height)
				if len(lines) != height {
					t.Fatalf("%dx%d drew %d lines", width, height, len(lines))
				}
				for _, ln := range lines {
					if got := termui.TextWidth(stripANSI(ln)); got > width {
						t.Fatalf("%dx%d drew a line of %d cells: %q", width, height, got, stripANSI(ln))
					}
				}
			}
		}
	}
}

func TestEveryTabIsNamedInANarrowTerminal(t *testing.T) {
	header := plainScreen(todayModel(todayInventory(), fixtureReviews()).View(52, 24))[0]
	for _, name := range []string{"Today", "Suggestions", "Rules", "Packs"} {
		if !strings.Contains(header, name) {
			t.Fatalf("header %q lacks %s", header, name)
		}
	}
}

// listedReviews answers List with reviews and records what Open opened.
type listedReviews struct {
	mu      sync.Mutex
	reviews []Review
	lists   int
	opened  []string
	url     string
	openErr error
	release chan struct{} // List waits for it when set
}

func (r *listedReviews) List(ctx context.Context) ([]Review, error) {
	if r.release != nil {
		select {
		case <-r.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lists++
	return r.reviews, nil
}

func (r *listedReviews) listed() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lists
}

func (r *listedReviews) Open(review Review) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.opened = append(r.opened, review.Key)
	return r.url, r.openErr
}

func TestLoopOpensAReview(t *testing.T) {
	for name, tc := range map[string]struct {
		url     string
		openErr error
		want    string
	}{
		"in the browser": {"http://localhost:3002", nil, "Opened http://localhost:3002"},
		"no browser":     {"http://localhost:3002", errors.New("no opener"), "Open http://localhost:3002 in your browser."},
		"cannot resume":  {"", errors.New("review is not paused"), "review is not paused"},
	} {
		t.Run(name, func(t *testing.T) {
			reviews := &listedReviews{reviews: fixtureReviews(), url: tc.url, openErr: tc.openErr}
			out, stop := &screenLog{}, make(chan struct{})
			keyboard, result := runningOnToday(&loopCurator{inventories: []preferences.Inventory{{}}}, reviews, stop, out)
			out.waitFor(t, "feat/login")
			keyboard <- termui.Key{Name: "enter"}
			out.waitFor(t, tc.want)
			close(stop)
			finishedLoop(t, result)
			if !slices.Equal(reviews.opened, []string{"cccccccccccc"}) {
				t.Fatalf("opened %v", reviews.opened)
			}
		})
	}
}

func TestLoopTakesKeysWhileReviewsAreListed(t *testing.T) {
	reviews := &listedReviews{release: make(chan struct{})}
	out, stop := &screenLog{}, make(chan struct{})
	keyboard, result := runningOnToday(&loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}, reviews, stop, out)
	out.waitFor(t, "Looking for reviews…")
	keyboard <- termui.Key{Rune: 'q'}
	finishedLoop(t, result)
}

// A redraw clears the text selected in the terminal, an address say.
func TestARefreshThatChangesNothingDrawsNothing(t *testing.T) {
	reviews := &listedReviews{reviews: fixtureReviews()}
	out, stop := &screenLog{}, make(chan struct{})
	keyboard, result := runningOnToday(&loopCurator{inventories: []preferences.Inventory{{}}}, reviews, stop, out)
	out.waitFor(t, "feat/login")
	keyboard <- termui.Key{Rune: 'r'}
	for reviews.listed() < 2 {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	// Looking for reviews, the list, Reloading, and the frame r asked for.
	if drawn := len(frames(out.String())); drawn != 4 {
		t.Fatalf("%d frames drawn, want 4", drawn)
	}
	close(stop)
	finishedLoop(t, result)
}

func TestTodayShowsWholeRepositoryNamesWhenThereIsRoom(t *testing.T) {
	reviews := []Review{{Key: "aaaaaaaaaaaa", Title: "main", Repository: "storefront-checkout", State: ReviewPaused}}
	m := todayModel(todayInventory(), reviews)
	assertInOrder(t, screenOf(m, 200, 40), "storefront-checkout", "main")
	assertInOrder(t, screenOf(m, 60, 40), "storefront", "…", "main")
}
