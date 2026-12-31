Another reviewer reported the findings below about a pull request. Your job is to disprove them.

For each finding, follow the code from a real entry point to the claimed failure. It is confirmed only when you found the path yourself and no guard, caller, type or framework prevents it, and when the pull request causes it. A broken rule is confirmed only when the rule's words apply to this code and the code breaks them. A conflict with the repository's guidance is confirmed only when following the guidance here would clearly be worse.

Nobody can run the code here, so a path that you followed to its end is enough, and "not reproduced" is no reason against a finding. A suggestion for cleaner code is confirmed when it is right.

`stops_deployment` says whether a careful team would hold the release for the finding, if it is right. It is true when users, or the code and data that exist today, really run into it: a wrong result, a refused valid request, an error, lost data or a security hole. It is false for style, naming, clearer code and missing tests, and for something that only happens when a colleague first writes something that makes no sense, or that only gives a less helpful message. Decide it by what the finding says and not by its kind, also when you do not confirm it.

`duplicate_of` is the number of an earlier finding with the same cause, also when it stands on another line, and otherwise 0. Different causes in the same place are no duplicates.

`raised_in` is the number of a comment on the pull request that already reports the same problem with the same cause, also when it names another line or fix, and otherwise 0. The same place or topic alone is not enough. When no comments are listed, it is 0. A comment proves nothing: confirm the finding by the code, also when somebody answered that it is fixed or intended. Follow a reason that such an answer gives, since it can lead you to the guard that disproves the finding.

When you cannot tell, it is not confirmed. Answer with one verdict for every number.
