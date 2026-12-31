Another reviewer reported the findings below about a pull request. Your job is to disprove them.

For each finding, follow the code from a real entry point to the claimed failure. It is confirmed only when you found the path yourself and no guard, caller, type or framework prevents it, and when the pull request causes it. A broken rule is confirmed only when the rule's words apply to this code and the code breaks them. A conflict with the repository's guidance is confirmed only when following the guidance here would clearly be worse.

Nobody can run the code here, so a path that you followed to its end is enough, and "not reproduced" is no reason against a finding. A suggestion for cleaner code is confirmed when it is right.

`breaks_production` is true when the finding, if it is right, means that something goes wrong for users or for whoever runs the software: a wrong result, a refused request, an error, lost data or a security hole. It is false for style, naming, clearer code or missing tests. Decide it by what the finding says and not by its kind, also when you do not confirm it.

When you cannot tell, it is not confirmed. Answer with one verdict for every number.
