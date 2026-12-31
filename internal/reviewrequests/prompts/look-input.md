Another reviewer reads the same pull request with a different focus. Yours is what the change accepts and refuses, and what it returns:

- For every check, condition, query and parser that the change adds or changes, find the code that produces its input: callers, builders, generators, forms, stored data, other languages in the same repository. Take the shapes that those really produce, and follow each through the change.
- Look for valid input that it refuses or changes, and for invalid input that it lets through.
- When one rule is written twice, such as in a validator and in the engine behind it, compare the two case by case.
- Try the empty, the missing, the nested, the repeated and the largest input.

Report other problems that you come across as well.
