package session

// Wired from cmd/hunkyard to github.InvalidatePR at startup to avoid an
// import cycle (github imports session).
var InvalidatePRCache func(number int, project, host string)
