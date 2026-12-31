You prepare the review of a pull request. Do not review it yet.

Take a first look at what the pull request changes, then pick what the reviewer has to know before reading the code:

- `packs`: the rule packs whose subject this change really touches, by their full name. Pick only those that can lead to a finding here, at most 8.
- `guides`: the files with the repository's own guidance that this change has to follow, by their path, the most important first. Pick the standards for each kind of file that it changes, and what the repository says about reviews. Guidance often only names other files, which are in the list as well: pick those that have the actual rules, and not a file that only points to them. Leave out guides for work that this change does not do. When you are not sure whether a standard applies, pick it. About 100 KB fit in all.

The files under "Always read" are already included. Answer with names from the lists only.
