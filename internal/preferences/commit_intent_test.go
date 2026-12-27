package preferences

import "testing"

func TestRequestsCommit(t *testing.T) {
	tests := []struct {
		prompt string
		want   bool
	}{
		{"commit this", true},
		{"push the branch", true},
		{"make a commit", true},
		{"create a commit for the fix", true},
		{"don't forget to commit", true},
		{"No, just commit it", true},
		{"open a PR and merge then lets create a new branch from main", true},
		{"create a pull request", true},
		{"merge it into main", true},
		{"don't commit yet", false},
		{"do not push", false},
		{"never commit plan files", false},
		{"the last commit broke tests", false},
		{"what does this commit change?", false},
		{"don't open a PR", false},
		{"do not create a PR", false},
		{"never submit a pull request", false},
		{"please don't raise a pull request yet", false},
		{"no need to merge it", false},
		{"explain the merge conflict", false},
	}
	for _, tt := range tests {
		if got := requestsCommit(tt.prompt); got != tt.want {
			t.Errorf("requestsCommit(%q) = %v, want %v", tt.prompt, got, tt.want)
		}
	}
}

func TestNegatedCommitIntentNotRecorded(t *testing.T) {
	for _, prompt := range []string{"don't commit yet, just fix the test", "never push to main directly please", "the last commit broke the tests, look"} {
		s := testStore(t)
		promptContext(t, s, "s1", prompt)
		if s.loadSession("s1").CommitRequested {
			t.Errorf("%q granted commit intent", prompt)
		}
	}
	for _, prompt := range []string{"commit and push this", "please commit the fix", "now push it to the branch"} {
		s := testStore(t)
		promptContext(t, s, "s1", prompt)
		if !s.loadSession("s1").CommitRequested {
			t.Errorf("%q did not grant commit intent", prompt)
		}
	}
}
