Another reviewer reads the same pull request with a different focus. Yours is when the changed code runs and what it leaves behind:

- For every function that the change adds or changes, find out who calls it, how often in one request, job or process, and in which order. Look up where a hook, callback or event really fires.
- For everything that lives longer than one call, such as a static, a cache, a counter, a lock, a file or a row, follow it through a second call, a nested call, a failure in the middle and two calls at the same time.
- Check each claim about this in comments, error texts and test names, such as "runs once" or "always set", against the code that decides it.
- Look at errors, permissions and older callers: who gets what when something fails, and who may do this at all.

Report other problems that you come across as well.
