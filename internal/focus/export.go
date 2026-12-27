package focus

func LooksLikePRURL(spec string) bool {
	return prURLRe.MatchString(spec)
}
