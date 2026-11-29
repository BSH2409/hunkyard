## How to answer here

The Preference Yard is running you on the rules below, and the developer watches your answer arrive. Do not run tools or commands and do not read files: everything you need is in this message.

First write your notes as at most 12 short plain lines: which rules overlap, which break the convention, and what you propose for them. The developer reads these lines while you write them, so use plain sentences: no Markdown, headings, lists or code. Name a rule by a few of its own words, never by its ID: the developer's screen does not show IDs. Do not list the rules you leave alone, do not restate these instructions, and do not say that your answer is a proposal: the screen says so.

Then write one last line: `PROPOSALS: ` followed by one JSON object on the same line, of the form `{"proposals": [...]}`. Each proposal is an object with these fields:

- `action`: `merge`, `reword`, or `example` for a rule whose wording is fine and whose example alone changes.
- `rule_id`: for a merge the ID of the rule that is kept, for a reword or an example the ID of the rule.
- `merged_ids`: for a merge, the IDs of the rules folded into the kept rule.
- `directive`: for a merge or a reword, the new wording, written as "How a preference rule is written" above says.
- `scope_kind`: `global`, only for a merge of rules from different scopes.
- `example`: `{"prefer": "…", "avoid": "…"}` to add or replace the rule's example, or `{}` to remove it; leave it out to keep the example the rule has. An `example` proposal needs it; a merge or a reword may carry it.
- `reason`: one sentence of at most 300 characters; for a reword it says which point of the convention the new wording fixes, in plain words.

When nothing needs changing, the last line is `PROPOSALS: {"proposals": []}`. Write nothing after the JSON object.
