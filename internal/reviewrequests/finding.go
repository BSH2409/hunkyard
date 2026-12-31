package reviewrequests

// Finding is one problem that the agent reports.
type Finding struct {
	Path        string `json:"path"`
	Line        int    `json:"line"`
	Kind        string `json:"kind"`
	Title       string `json:"title"`
	Explanation string `json:"explanation"`
	Suggestion  string `json:"suggestion"`
	Rule        string `json:"rule"`
	Source      string `json:"source"`
	IsConfirmed bool   `json:"is_confirmed"`
}
