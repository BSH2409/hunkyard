This pull request is too large to show here. Its diff is in the folder `{folder}` as {count} files, 0001.patch to {last}. `{folder}/index.txt` says which changed files each one has.

Other reviewers read every part closely. You look at the pull request as a whole:

1. Read the index and find what the pull request is for and how its files belong together.
2. Read the patches with the main entry points, the shared code and the risky parts completely.
3. Look for problems between the areas, such as a changed function whose callers are in another patch, or a value that one area writes and another reads.
