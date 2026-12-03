package preferences

import "testing"

func TestRuleWritingProblems(t *testing.T) {
	cases := []struct {
		directive string
		problems  int
	}{
		{"In controllers, use a query object instead of raw SQL.", 0},
		{"Comment only decisions the code cannot show.", 0},
		{"Do not reopen core classes; use a refinement or a wrapper.", 0},
		{"Avoid Redis Lua scripts.", 1},
		{"ALWAYS use a query object.", 1},
		{"Never rescue Exception.", 1},
		{"Try to keep methods short.", 1},
		{"use tabs.", 1},
		{"Validate inputs. Fail with a message.", 1},
		{"don't do it. You must stop.", 4},
	}
	for _, c := range cases {
		if got := ruleWritingProblems(c.directive); len(got) != c.problems {
			t.Errorf("%q: problems = %v, want %d", c.directive, got, c.problems)
		}
	}
}
