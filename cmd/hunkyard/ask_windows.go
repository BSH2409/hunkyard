package main

// askInForeground asks nobody: the updater runs `_post-update` away from the
// console's input.
func askInForeground(string) (yes, answered bool) { return false, false }
