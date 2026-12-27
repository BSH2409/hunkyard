package focus

// LooksLikePRURL reports whether spec is a GitHub pull request URL.
func LooksLikePRURL(spec string) bool {
	return prURLRe.MatchString(spec)
}
