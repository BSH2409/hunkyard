# Hunkyard reviews in detail

The commands print each next step as `next_command` and `instruction`. This page covers what they leave out. Everything stays on this machine: Hunkyard serves the page, keeps the feedback on disk and calls no model.

- [Choosing what to open](#choosing-what-to-open)
- [Offering skills](#offering-skills)
- [Waiting, pauses and restarts](#waiting-pauses-and-restarts)
- [Reading a batch](#reading-a-batch)
- [Pinned comments](#pinned-comments)
- [Replying](#replying)
- [Asking the reviewer to decide](#asking-the-reviewer-to-decide)
- [Listing the screens to check in a live review](#listing-the-screens-to-check-in-a-live-review)
- [Showing test and lint results](#showing-test-and-lint-results)
- [Rounds and approval](#rounds-and-approval)

## Choosing what to open

- `hunkyard` shows staged and unstaged changes and follows later edits. Use it for work in progress. Add code paths to restrict it; it stays a Git diff.
- `hunkyard --range START...END` compares with the merge base, `START..END` compares the two commits. A range pins its commits, so after new commits run the same `--range` again instead of `--session`.
- Markdown files, unchanged files and files outside Git open as documents without diff controls. Before saying that a code diff is ready, check that `mode` is `git` in `/api/session` at the printed address, and that the scope is the one asked for.
- Hunkyard picks a free port the reviewer's browser can reach. Pass `--port` only when the user names one. If no port is free, tell the user; never stop another review to free one.

## Offering skills

To let the reviewer pick skills for a round, launch with `--skills-file /absolute/path/skills.json`:

```json
{"version":1,"skills":[{"id":"naming-analyzer","name":"Naming Analyzer","description":"Check names","path":"/absolute/path/SKILL.md","source":"codex"}]}
```

List every trusted skill this session can invoke, with its invocable name (including a plugin's namespace) and the path the session was given. `source` is `claude`, `codex` or the plugin's name. A folder scan does not show what a session can invoke. An empty list is valid.

Each batch names the chosen ones in `selected_skills[batch.id]`. Apply them through the host's normal skill mechanism. A skill whose file changed since launch appears in `blocked_skills[batch.id]`: leave the batch pending, tell the user which one changed, and once they trust it reconnect with `hunkyard --session ID --skills-file …` using the same identities and paths.

## Waiting, pauses and restarts

`hunkyard feedback await --session ID --json` keeps waiting until feedback is published, for up to nine minutes, then prints `pending`. One waiter is enough; `--once` makes a single check and is only for when the user asks for one.

- The review command prints one JSON object on stdout and status lines on stderr. Parse stdout alone.
- After 30 minutes without activity a review pauses and frees its port. That is neither approval nor an error. When the user asks, or before the next round, `hunkyard --session ID` resumes it and the open tab reconnects.
- After a restart, `hunkyard --session ID` also brings back a stopped review with its queued feedback.
- A timeout, a connection error, a pause or an empty comment list is never approval.

## Reading a batch

- `label` (nit, issue, suggestion, praise, question) and `blocking` say how much a comment weighs. A blocking issue must be fixed before approval.
- `quote` is what the reviewer saw. When `outdated` is true, that code has changed since: check the current diff first.
- `claim_unchanged: true` marks a comment that was answered as fixed while its lines stayed the same. Change the code or explain why it stays.
- `scope: "edit"` is a change the reviewer made on disk: `quote` is your version, the body is theirs. Keep it. It takes a preference decision and no reply.
- A record with a `parent_id` is the reviewer's reply in a thread. Agent replies are never preference evidence.
- `source` `tool` or `rule` marks a machine comment, which takes no decision.
- A `global` directive with a language surface (`ruby`, `rails`, `wordpress`) is kept in the reviewed repository; the user can rescope it afterwards.
- `review_checklist` says which listed screens the reviewer marked `reviewed`.
- `decisions` holds the answers to questions you asked: `status` is `answered`, `dismissed` or `open`. Read `text` as well as `chosen`.

Every reviewer comment, including the review summary and resolved threads, takes exactly one decision in `hunkyard feedback learn`. If some fail, fix the reported problem and run the same decisions again; nothing is counted twice. Do not also save the same comment with `hunkyard preferences capture`.

## Pinned comments

A comment with a `pin` belongs to an element of a live page or HTML preview.

- `pin.route` (with `pin.route_variant` when present) is the page and `pin.selector` the element. `pin.accessible_name`, `pin.role` and `pin.landmark` help identify it. With `pin.shadow_target_label`, the selector is the shadow host and the label names the control inside.
- `pin.status` is `current`, `outdated` (the element changed or is gone) or `unchecked` (its page was not loaded since the last round).
- `pin.screenshot.url` is a PNG served until the review is approved. The element is boxed in red with a white halo and tagged `1`; `pin.marker_rect` is its box in screenshot pixels. Page y is `y / pin.screenshot.scale + pin.screenshot.band_offset_y`. Without a screenshot, `pin.screenshot_reason` says why.
- `pin.viewport` is the selection's size, or `pin.selection_viewport` when the screenshot was taken at another size. `pin.area` holds the bounds of a selected area in viewport CSS pixels.
- `pin.additional_targets` lists more elements for the same thread; handle them together. `pin.captures` pairs earlier and current images as history.

## Replying

`hunkyard comment --session ID --reply-to COMMENT --author NAME 'What changed'` answers one comment; NAME is your own, Claude or Codex. Several or multi-line replies go in a JSON file: `hunkyard comment --session ID --json --file FILE`. Answer a reviewer's reply through its `parent_id`, and `review-summary` with a review-level comment. `hunkyard comments --session ID --json --all` lists the threads. Leave resolving to the reviewer.

## Asking the reviewer to decide

When the choice is the reviewer's, ask instead of guessing:

`hunkyard ask --session ID --option 'Session cookie' --option JWT 'Which auth strategy?'`

`--blocking` holds approval until it is answered, `--context PATH:LINE` points at code, and `--allow-other` allows a question with fewer than two options. The answer arrives in the next batch's `decisions`.

## Listing the screens to check in a live review

When a live review covers several pages or states, give the reviewer an ordered list of them:

`hunkyard checklist --session ID --file FILE` (`--file -` reads stdin)

FILE is a JSON array of `{"id", "title", "route", "note"}`: `route` is a path on the app with any query and hash, and `note` is optional. Sending the file again replaces the list, and `[]` clears it. An item the reviewer left open was not checked, so never report it as approved.

To compare design options, give each one its own route or state, list them all, and ask which to keep with `hunkyard ask`. HTML previews show questions but have no checklist.

## Showing test and lint results

`hunkyard annotate --session ID --format coverprofile|lcov|sarif|go-test-json FILE` puts findings and uncovered changed lines in the diff. Running it again replaces that tool's earlier findings.

## Rounds and approval

Handle batches in order; the latest `disposition` decides what happens next. An approval with no comments, summary or decisions is acknowledged on delivery: there is nothing to classify or acknowledge. For `comment` or `request_changes`, `hunkyard --session ID` starts the next round, so run it once, after the fixes and replies. Comments the reviewer adds after publishing arrive when they publish again: if they say they left more and nothing is queued, ask them to send the update.

After an acknowledged approval the review closes by itself. `feedback await` then prints `closed`; when it includes a `command`, an approval is still queued and that command delivers it. Never stop or clean up another session's review.

A plugin can use the same commands by setting one stable `HUNKYARD_OWNER_ID` on all of them. Credentials stay in Hunkyard's private files: keep them out of prompts, URLs, arguments and browser storage.
