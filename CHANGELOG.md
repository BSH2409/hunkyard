# Changelog

## v2.6.2 — 2027-01-02

### Hunkyard tools

- The status line is yours to arrange: **Status line** in `hunkyard tools` has 30 items to pick and order, such as model, folder, Git branch and changes, pull request, context, limits with the time to their reset, cost, a clock, a text and a command of your own, on up to three lines. There are presets, themes, a colour for each item, bars, icons, blocks and Powerline arrows, and a preview that follows your cursor and plays the animation. Until you change something, the line stays as it was.
- The animation of the status line can be turned off, and has a speed and three colours of its own.
- The options in `hunkyard tools` are easier to use: they are grouped under headings, those without an effect are hidden, colours are picked from a list, `+` and `-` change a number, and `enter` opens the options of a tool that is always on.
- The copy tool has more buttons, all off at first: for a reply, a shell command, its output, a file's path, and a code block with its fence. It can leave the prompts out of a shell block and skip short blocks, and its buttons can be icons.
- Usage figures leaves out what your status line already shows, and both turn amber and red where you say.
- `hunkyard tools` no longer crashes when a list is open in a terminal only a few columns wide.

## v2.6.1 — 2026-12-31

- A review of a requested pull request that loses its connection halfway is tried again without using up one of its three tries, as it already was when there was no network at all. Automatic polish and rule learning also try again after 30 minutes when that happens.

## v2.6.0 — 2026-12-31

### Before you update

- Grill me has a new name, Dev-il's Advocate, and its switch and options are not carried over. If you use it, turn it on again with `hunkyard tools on devils-advocate`.

### Hunkyard tools

- `hunkyard tools on review-requests` reviews a pull request when someone asks for your review on GitHub, for one or several accounts, and sends your chat one message with the result. It is off until you turn it on. It starts as a trial that writes nothing to GitHub; with `review-requests.post` on, it requests changes when something should stop the branch from being deployed. It never approves. Pull requests of up to 100,000 changed lines are reviewed, and your agent can divide a large one among subagents. It can open only the files of the pull request, and searches the web only with `review-requests.web-search` on.
- Turning on a tool that needs several options asks for them one after the other, and an option with a few fixed values shows them all. The accounts and repositories of Review requests are picked from a list that comes from GitHub.
- Grill me is now called Dev-il's Advocate, `devils-advocate` in commands. Besides "grill me", it now starts on "interview me", "question me", "pick my brain", "ask me questions first", "ask clarifying questions", "let's brainstorm" and "let's discuss this".

### Models

- `hunkyard tools`, `hunkyard doctor` and `M` in the Yard list the models your installed Codex offers, with what each is for, and the list for Claude has Opus 5.6 and Sonnet 5.6.
- `hunkyard doctor` chooses the models for the review chat and for rule learning, which were fixed before. They are under `agent_models` in your own config file.

### Preferences

- `hunkyard preferences doctor` no longer reports a failed store on a new installation, where there are no rules yet.

### Reviews

- The `hunkyard` skill has a review method for when you ask your agent to review code: what to check, whose rule wins, and how to prove a finding.

## v2.5.0 — 2026-12-31

### Before you update

- `preferences_pack_delivery` and `HUNKYARD_PACK_PROMPT_DELIVERY` are gone, and an old value is ignored. The agent reads pack rules from an index when its work turns to their area, as it already did by default.
- The binary is about 8 MB larger, for the word vectors that rule learning uses on your machine.

### Rule learning

- `hunkyard preferences learning on` sends the agent the rules you needed on similar earlier prompts, up to 8 with a prompt, and starts every context with the 25 needed most often. It is off until you turn it on; `hunkyard preferences install-hook` asks once in a terminal, and `hunkyard doctor` has it under Preferences.
- While it is on, your prompts and the end of the agent's previous reply stay on your machine for 30 days, without those that look like they hold a secret. Twice a day your own `claude` or `codex` judges which rules each prompt needed, with at most 200 model calls a day. It starts choosing rules after 60 judged prompts. `hunkyard preferences learning off --forget` deletes what was kept.

### Hunkyard tools

- `hunkyard tools` says what each tool does, shows **needs setup** on one that lacks something, and marks the agent that enter switches. The first click selects a tool and the second switches it.
- Tools have options, which `e` edits on the screen: how long and how much undo keeps, the losses the command guard blocks, files the secret guard protects or allows, the test command and its time limit, when Notify counts you as away, and the usage figures shown. `hunkyard tools set` does the same without the screen. An agent cannot change them.
- `hunkyard tools on grill-me` has the agent interview you before it builds, in Claude Code and Codex: it reads the code first, then asks for the decisions only you can make, one at a time with a recommended answer. It starts when you type "grill me", and once in a session on a long message that asks for a change. `go` skips the rest.
- In Claude Code, the command guard and the secret guard ask you about a call for up to two minutes before they block it. **Allow once** runs it in the same turn.

### The Yard

- On terminals that give some emoji one cell, such as macOS Terminal, pack names keep the space after their emoji and the columns stay straight. In the `/yard` sidebar of Claude Code, a row with an emoji is no longer a cell too wide.

### Rules and guards

- A global rule about Ruby, Rails or WordPress is sent only when the prompt mentions the language or the repository is written in it.
- Auto polish that failed because the agent's login had expired tries again after 30 minutes, so signing in is enough.

## v2.4.3 — 2026-12-29

### Before you update

- To review a folder named `notify`, write `hunkyard ./notify`.

### Hunkyard tools

- `hunkyard tools on notify` lets Claude message your chat when you are away and it needs your answer, or long work has finished or failed. Nothing is sent within 3 minutes of your last typing in the session. `hunkyard tools` shows how to get a Google Chat webhook and asks for its URL. Each message is a compact card, and one session's messages share a thread. Messages are sent in the background. Other webhooks get plain text.

## v2.4.2 — 2026-12-29

### Before you update

- After this update, a release install installs later releases by itself. `"auto_update": false` in the global config keeps the notice only.
- The update adds the `hunkyard-tools` plugin to every Claude Code profile that has Hunkyard's hooks. Its new tools are off until you switch them on.
- To review a folder named `tools`, `undo` or `handoff`, write `hunkyard ./tools`, `hunkyard ./undo` or `hunkyard ./handoff`.

### Automatic updates

- Release installs update themselves: when the daily check finds a newer release, Hunkyard installs it in the background without asking. `"auto_update": false` in the global config, the **Install updates automatically** setting in `hunkyard doctor`, or `HUNKYARD_AUTO_UPDATE=0` turns it off.

### Hunkyard tools

- Hunkyard's hooks for Claude Code now come with one plugin, `hunkyard-tools`: the Yard in a sidebar (`/hunkyard yard` or `/yard`) and the animated status line, both always on, and an optional copy button under code blocks. `hunkyard preferences install-hook --host claude`, `hunkyard doctor` and `hunkyard update` install it without asking.
- `hunkyard tools`, and `/hunkyard tools` in Claude Code, list the tools and switch the optional ones.
- The status line says when new rules for your installed packs, or a Hunkyard release that did not install itself, are available, and a button in `/hunkyard tools` installs them.
- `hunkyard update` replaces the `hunkyard-statusline` plugin with `hunkyard-tools`. Where you had turned the old one off, it adds nothing; `hunkyard install claude-tools` does.
- `hunkyard tools on usage` adds the context used, the five-hour and weekly limits and the estimated cost to the end of your Claude Code status line.
- `hunkyard tools on undo` records what each shell command changed in the repository. `[undo]` under the command in Claude Code, or `hunkyard undo` in a terminal, puts the files back unless they changed since.
- Two optional guards: `command-guard` blocks commands that would discard uncommitted, unpushed or stashed work, and `secret-guard` blocks reading `.env` files, private keys and credentials. **allow once** or `! hunkyard tools allow ID` lets a blocked call through.
- `hunkyard handoff`, and the optional `/hunkyard handoff` in Claude Code, continue a session in the other agent: they write your requests, the latest answers, the branch and the changed files to a private file and give the command to run.
- `hunkyard tools on tests` runs your tests after a turn that edited files, and sends a failure back to the agent once: `hunkyard tools tests 'COMMAND'` sets the command of a repository.
- Undo, the two guards and tests after edits can be switched on for Codex: `hunkyard tools on undo --host codex`, or the Codex column of `hunkyard tools` and `/hunkyard tools`. The first one installs a Codex plugin whose hooks Codex asks you to trust once.

### Rules and guards

- `hunkyard preferences pack update` fetches a repository once instead of once for each of its packs.

## v2.4.1 — 2026-12-28

### Before you update

- The first review you start after updating deletes the copies of reviewed files that published reviews older than 14 days had kept. The feedback you published stays.
- Viewed marks in reviews that are open during the update start empty once.

### Security and privacy

- A syntax error in `~/.hunkyard.config.json` no longer opens the review to the network. Until the file is fixed, Hunkyard listens on this machine only.
- Published reviews are deleted when `PRIVACY.md` says so: on approval, after 14 days or with `hunkyard cleanup`. Only the published feedback and a note of its folder stay. An approval the agent has not handled yet keeps its review until it has.

### Reviews

- Comments move with their code after Refresh, after a change of base and when a stopped review is resumed, not only at the end of a round. A comment whose code is gone is marked as drifted.
- Refresh keeps the review of uncommitted work after the agent commits it on the default branch.
- Viewed marks stay when a round adds or removes files, and a changed file past the 25th comes back un-viewed. `auto_viewed_patterns` apply once to each file, also to files added later.
- A new file with binary content is listed as binary whatever its extension, instead of as thousands of added lines.
- One unreadable file past the 25th no longer blocks publishing.
- The Unstaged view is complete when Hunkyard starts in a subfolder.
- Selecting from a removed to an added line with the keyboard comments on the lines you selected.
- Running `hunkyard annotate` again keeps a thread you replied to when the tool no longer reports it.
- In a repository that uses Git LFS, the message says that you can name the files or folders to review.

### Rules and guards

- The guard on commits sees files that the same command writes, `git add -f`, `git commit FILE`, braces and loops, commits behind `timeout`, `env` and similar commands, and messages given with `-F`. Deleting a forbidden file is allowed.
- A guard moves with its rule when maintenance merges it, and `hunkyard doctor` reports a guard that is off because its rule is no longer active.
- Checks at the end of a turn include the lines the agent committed in that turn.
- Checks in a review cover every file, not only the first 25.
- Rules and checks work for the whole repository when the agent is in a subfolder.
- A repository pack you declined stays declined after you switch branches.

## v2.4.0 — 2026-12-27

### Before you update

- Your saved rules move from `~/.agents/hunkyard-preferences` to `~/.hunkyard/preferences`. `hunkyard update` moves the folder, keeps a backup in it, and updates Claude Code's hooks and the maintenance cron job. An older Hunkyard does not find the moved rules and shows none.
- If both places are on different file systems, the update stops and prints the `mv` command to run.
- A `CLAUDE.md` or `AGENTS.md` that names the old folder or skill is reported, not edited.

### Setup

- `hunkyard doctor` opens a menu in the terminal that checks the skill, hooks, rule store and settings, fixes what is wrong after you confirm, and holds the global settings. With `--json`, or without a terminal, it prints the checks and exits 1 when something needs attention. A file named `doctor` is now reviewed with `hunkyard ./doctor`.
- Saving a setting keeps `~/.hunkyard.config.json` a link when it is one, and changes the file it points to.

### Rules

- A rule can have a check that reads the lines an agent adds. It runs before a commit, at the end of a turn and in reviews. Add one with `hunkyard preferences guard add`, as a pattern or a script of your own; `guard preview` tries it on recent history first.
- `W` in the Yard drafts a pattern check for the selected rule.
- `hunkyard preferences list --scope global|repository` prints only the rules of that scope that can be polished.
- In the `/yard` sidebar, the Packs tab opens again after an action on marked rows.

### Live reviews

- An agent can add a checklist of screens to look at with `hunkyard checklist`. You mark each one reviewed, and the submit dialog lists those left.
- Questions from `hunkyard ask` appear in live and HTML preview reviews too.
- Leaving Area mode no longer takes the keyboard focus from the review page, and a comment card keeps the focus when its pin is found on the page.

### Reviews

- `hunkyard --range A..B` starts without scanning the working tree. A range that cannot be read stops with the reason instead of showing the working tree changes.
- A renamed file keeps its diff after Refresh or a change of base when the changes include a symlink or a submodule. Entries that cannot be read, such as a submodule, are listed from the start.
- Undo works after the last comment of a review is deleted.
- `hunkyard comment --clear` waits for a save in progress.
- Labels, tooltips and messages that repeated what is next to them are gone or shorter.

### Hunkyard in the terminal

- Tab suggests only the commands with a screen of their own: `doctor`, `yard`, `preferences yard` and `resume`. Elsewhere it completes file names.
- A mistyped command says that no such file exists and starts nothing.
- `resume` and `inbox` show short titles instead of full commit hashes, `stats` fits the terminal width, and `status` says when there is no review yet.

## v2.3.0 — 2026-12-26

### Review page

- A plan, or any other file outside the repository, can be submitted when its review was opened from inside a Git repository. Submit failed with "cannot capture review".
- Comments, replies and edits you are still writing stay open when the agent finishes a round, on the lines they are about even when those lines moved. Two comments whose lines become one share a form with both texts.
- A restored draft survives further reloads, and the notice names its file and can take you to it. A draft written before a round can be sent after it.
- Suggest after typed text puts the block on lines of its own, so it renders as a suggestion.
- Pin screenshots of a page without a background show the browser's page colour instead of transparency.
- On phones and touch screens, the review list scrolls to the end of its last file.
- The chat button hides while you write a comment instead of covering its buttons, and the chat stays below the header when the agent has a question.
- Since last review counts only the lines it shows, and a file without changes says so.
- Images and other binary files no longer get line counts after a round or a change of base.
- Choosing a base that cannot be compared against shows an error.
- Submitting a review with many changed files is several times faster.
- The phone's file picker names the file you scrolled to, and the file tree follows a long jump.
- A review with no changes left says so, on load as well as after a refresh.
- In live reviews, Expand all and Collapse all match what the button does, and the button hides when there are no pins.
- Commenting in a rendered document of thousands of lines is more than twice as fast.
- The comment count on the collapsed live panel is no longer cut off.
- The theme preview shows the buttons and badges the review page uses.
- The loading spinner is round again on the inbox and theme pages.
- A pin that cannot be saved says that the draft is kept instead of showing a raw error.
- The Since last review toggle goes back to All when the full diff is shown instead.
- On a phone, a wide table in a round diff scrolls without moving the text around it.
- Merging marked rules in the Yard says when pack or retired rules are the ones left out.

### Agents

- One `hunkyard` skill covers reviews and preferences for Claude Code and Codex. `hunkyard update` installs it in every Claude Code profile and for Codex wherever Hunkyard skills were installed, and removes the skill files it replaces; files you edited are kept. `hunkyard install` takes `codex`, `claude` or `codex-plugin`.
- Sessions with the preference hooks start with a short note on what Hunkyard is for, and show it again after a compaction, with where each open review stands and the command that continues it.
- When you correct the agent or state a convention, it is reminded how to save it.
- `restate_prompt_words` in `~/.hunkyard.config.json` has the agent open its answer to a long prompt with a numbered list of the requests it understood. Off by default.
- Claude Code's status line shows what Hunkyard just did: for one second, the line turns cyan when rules load or a review arrives, the pending number turns amber when a correction is recorded, and the line turns red when a command is blocked. `hunkyard install claude-statusline` adds a mod that animates these instead; `hunkyard preferences install-hook --host claude` sets up the status line and asks whether to add the mod. `hunkyard update` turns the events on where Hunkyard set up the status line, and asks once about the mod. Codex prints one short line for each. None of them name packs.
- The feedback commands print the next command and what to do before running it.
- A guard on staged files allows a command that unstages the file before committing, `git add -u` when the file is untracked, and `git commit -- <path>` for other files.
- When a guard blocks a command, you can allow the rule for the rest of that agent session, for at most 24 hours, with `hunkyard preferences allow RULE_ID --session SESSION_ID`. The message that blocks the command shows it.
- Claude Code sessions are recognized without setting `HUNKYARD_OWNER_ID`.
- Reviews start on a free port from `~/.hunkyard/available-ports` when that file lists the ports your browser can reach.
- Text with a word such as `skills-and-rules` or `skip_validation_checks` is no longer mistaken for an API key and left out.

### Command hooks

- `on_finish_approved` and `on_finish_unresolved` hooks run when you submit a review. The choice in the submit dialog decides which one: **Approve**, or **Comment** and **Request changes**. If you already trusted a project that has hooks, they run from now on.
- The review page does not wait for a hook. The agent is told after it ends.
- Live and HTML preview reviews ask whether to trust a project's instructions and commands, so they can be submitted in a project that has them. The dialog shows the commands that would run.

### Hunkyard in the terminal

- `hunkyard yard` opens Hunkyard in the terminal on Today: reviews waiting for you, reviews the agent is working on, paused reviews, suggestions to decide and the rules learned in the last 7 days. Enter opens a review in the browser, resumes a paused one, or shows the suggestions or rules. A file named `yard` is now reviewed as `./yard`.
- The Yard's Inbox tab is now called Suggestions, in the terminal and in the Claude Code pane. `hunkyard preferences yard` still opens on it.
- The Rules tab can show only the rules learned in the last 7 days: press `t` until the status is `new`.
- The new Performance tab (`4`) lists the rules worth a look: those you had to say again, those agents ignored, those that cost a lot and rarely help, and rules and packs that were not sent, all with the keys to act on them. A rule's detail shows how many sessions it was sent to in the last 7 days.
- When the header is short of room, the filters you changed stay and the ones at their default go first, then the title and the tab counts.
- Changing a rule takes less than half the time when you have many rules, and the next command no longer checks them all again.
- The Yard opens and reloads faster when you have many rules and sessions.

### Reviews

- Paused reviews of plans, and reviews stored with `--output`, are listed in the inbox and can be resumed from it.
- The inbox opens live and preview reviews on their own page.
- A review that is still starting is no longer listed as not answering.
- `review_suggestions` in `~/.hunkyard.config.json` tells you, after the agent pushes, how many changed code lines you have not opened in Hunkyard and what to type to read them. Off by default.

## v2.2.7 — 2026-12-23

### Reviews opened over a network address

- Over plain HTTP, only the review's own page can change a review from a browser. Requests from other sites are refused, as they already are on `localhost`. The CLI and agents work as before.
- Resuming a review from the inbox, the discussion, answers to an agent's questions and rule verdicts work there too.
- The live review proxy adds your configured session cookies only to requests from the reviewed app. If a page of the app sets its own `no-referrer` policy, open the review on `localhost` to submit its forms with those cookies.
- A plain HTTP reverse proxy in front of Hunkyard must pass on the browser's `Host` header, for example `proxy_set_header Host $http_host;` in Nginx.

## v2.2.6 — 2026-12-22

### Review page

- Buttons, dialogs, focus rings and text sizes follow one set of rules on every page, and the layout fits from 320 px up. Text and controls reach 4.5:1 contrast in all 65 themes, and the Inter font ships with the binary.
- Deleting a comment, reply or pin offers Undo. Chat threads can be resolved in the chat, and edits open where you clicked.
- Files marked `linguist-generated` start folded in every view. In a large review, a file you folded or opened stays that way after a round.
- "This review has updates" appears only for changes made after the review was loaded.
- Escape clears the keyboard focus in a document until you select a block again.
- `class="file-ref"` written by hand in a comment's HTML is removed.
- Long `class` names in a comment's HTML are checked without slowing the page down.

### Live review

- Replies, comment edits and reply edits have separate forms, so one no longer overwrites another. The pin composer has the templates and labels of the review form.
- Open replies and edits stay when a page's comments cannot be loaded. "Resolve all" submits only when every comment was resolved.

### Comments and rounds

- A round starts only after the review has been saved. If saving fails, the comments stay on the page and the reason is shown.
- Changes made on the page and by another program at the same time are merged field by field, and comments deleted by either stay deleted.
- Comments from `hunkyard comment` belong to the current round, refuse a line range that starts below 1 or ends before it starts, and record the commented line of the reviewed file from any folder.
- Several first comments at the same moment are all stored, and a review in the old single-file format is moved by one process at a time.
- Deleting a stored review while its page is open also clears its questions and tool marks.

### Command line

- A review server that is slow to answer stays registered, and `hunkyard stop` reports that it is not answering.
- A default branch with a slash in its name, such as `release/v2`, is recognized.

## v2.2.5 — 2026-12-18

- Automatic maintenance, auto polish and grading wait for a network connection instead of failing while the machine wakes up or the network is down, and run at the next session start or hourly job once it is back.
- A run that cannot reach the model's service fails as `offline`, and one interrupted by the machine sleeping fails as `suspended`. Auto polish tries either again after 30 minutes instead of the next day, and the status line shows `retrying`.

## v2.2.4 — 2026-12-15

- The Preference Yard aligns its divider around emoji and wide text, wraps fields on narrow screens, and keeps action menus visible in short terminals.
- Bash, Zsh, and Fish can complete Hunkyard commands, preference and pack subcommands, and common options with Tab.

## v2.2.3 — 2026-12-12

### Preferences

- Subagents receive applicable core rules and can get a focused pack topic based on their role. Edit rule delivery tracks each subagent's context separately.
- Current preference hooks check the tool outcome before adding a sampled edit to the grading queue. Pack indexes respect repository scope, reach, and muted topics.

### Telemetry

- Opt-in local telemetry reports outcomes for edits and recognized verification commands. Codex model-attempt outcomes and token counts require the separate global `telemetry_model_requests` setting.
- Run `hunkyard preferences install-hook --host codex --json` or use `--host claude` to add the handlers to the corresponding host. Review the updated hooks in the host before trusting them.

## v2.2.2 — 2026-12-12

### Telemetry

- The local telemetry summary counts evaluated pack suggestion decisions, including prompts with no match, and reports why candidates were blocked.

## v2.2.1 — 2026-12-09

### Reviews

- Inline comment composers span their diff pane in split and unified views.
- Following `hunkyard feedback await` waits through daemon startup within its existing wait budget.
- Feedback journal reads validate the stored data without re-encoding it.
- Manual cleanup and background expiry use the same rules to find stale reviews.

### Preferences

- The terminal and Claude sidebar Yards show graded evidence and base ranking scores by language.
- Grading preserves edits queued while the adviser is running.

## v2.2.0 — 2026-12-08

### Telemetry

- Run `hunkyard telemetry summary --days 7` to see local rule delivery, estimated tokens, omitted rules, and pack usage. Exports include the same aggregates in `summary.json`.
- Pack usage distinguishes topic suggestions, whole-pack reads, and topic reads. Reads include a hashed session when the host provides one. Older reads have unknown scope.

### Preferences

- In pull mode, prompts that mention explicit workflows such as issue triage or incident response can suggest up to three topics from your installed packs. Open a suggested topic to load its rules.

## v2.1.1 — 2026-12-07

### Preferences

- The maintenance cron job finds a `claude` or `codex` CLI installed under the home directory. Cron starts jobs with a bare PATH, so auto polish and rule grading skipped with `no_adviser` on every cron run. `hunkyard preferences install-cron` now gives its job a PATH of the directories where those CLIs were found plus the system directories, never the shell's whole PATH. Run `hunkyard preferences install-cron` again after updating, and again after moving or installing either CLI.

### Integrations

- The Claude Code and Codex plugins carry the metadata, privacy policy and terms their plugin directories ask for, and Hunkyard has a new logo and icon.

## v2.1.0 — 2026-12-06

Preference management leaves the review UI for the terminal Yard and `/yard`, team packs become the one pack model, and an opt-in local telemetry mode arrives. The preference store moves to format 3, which 2.0 cannot read. See [Upgrading from 2.0](#upgrading-from-20).

### Review interface

- The **Preferences** tab is gone from a review's Settings, and the review server no longer serves `/api/preferences/*`. Browse and curate rules with `hunkyard preferences yard` in a terminal, `/yard` in Claude Code, or the `hunkyard preferences` commands; `hunkyard stats` shows the review insights. Rule-check comments and their Confirm and Dismiss verdicts stay in the review.

### Preferences

- The `code-like-him` source pack is gone. Team packs (`hunkyard preferences pack install`) are the only way to import shared rules. Maintenance no longer reads `hunkyard-preferences/sources/`, its proposals lose the `refresh_source_pack` action and the source citation fields, and `audit` and `status` stop reporting on the source pack.
- The preference store moves to format 3. The first `preferences` command or `hunkyard update` drops the rules the source pack imported, along with the links other rules held to them, and removes `sources/` and `source-packs.yml`, keeping a backup under `backups/<time>-format-2/`. Until then, hooks read a format 2 store without its source-pack rules, and Hunkyard 2.0 cannot read a store once it is upgraded.
- `hunkyard preferences list --json` judges pack delivery for one repository, the current directory or `--cwd DIR`. Each rule has a `layer` and, for a pack rule that is not delivered there, `not_delivered` (`muted`, `pack_not_active_here` or `displaced_by_personal`). Each pack has `delivered` and `tokens` for the last 7 days, and `displaced`, the rules your own rules hide.
- Hunkyard says when maintenance and auto polish run next, and the session-start summary no longer says `maintenance due` once today's run is done: it reads `4 observations pending; maintenance in 9h.` `status --json` adds `schedule` (`pending`, and per job `state`, `next`, `at`, `failed`); the `preferences statusline` and the terminal Yard's help show the same. `maintain --auto --background` starts maintenance now in the background (`--polish-now`: auto polish) and returns `started`, `disabled` or `already_running` at once. The terminal Yard runs them with `N` and `O`; the `hunkyard-yard` mod ends the status line with a dim `maint in 9h · polish in 5h` and, while observations wait or polish is due or failed, shows a band above the prompt with **maintain now** (`m`) and **polish now** (`p`); in Codex the `hunkyard-preferences` skill runs them when asked.
- The Yard, in a terminal and in `/yard`, has a **Packs** tab (`3`) where `d` disables or enables a pack. On the Rules tab `z` mutes or unmutes a pack rule, `b` and `L` filter by pack and by layer, and a pack rule's detail shows its layer and why it is not sent.

### Telemetry

- An opt-in telemetry mode records how Hunkyard is used into local files, `~/.hunkyard/telemetry/events-YYYY-MM-DD.jsonl`: commands (names and flag names), preference hooks, rule delivery with estimated tokens, maintenance, pack and update runs, review rounds and errors. It is off by default and nothing is uploaded. It never records prompts, code, comments, rule text, paths or branch names; repositories, sessions and private packs appear only as hashes. Turn it on with `hunkyard telemetry on` (global config only) or `HUNKYARD_TELEMETRY=1`, bundle it with `hunkyard telemetry export`, and see `hunkyard telemetry status`. Files are gzipped after 7 days and deleted after 56. Downgrading to an older binary after `install-cron` makes the cron run fail, because older binaries reject `--trigger`; run `install-cron` again with the older binary.
- A crontab installed before this change records maintenance runs as `cli` instead of `cron` until you run `hunkyard preferences install-cron` again.

### Upgrading from 2.0

1. Run `hunkyard update`. The new binary upgrades the preference store to format 3: it drops the rules the `code-like-him` source pack imported and removes `sources/` and `source-packs.yml`, keeping a backup under `backups/<time>-format-2/`.
2. Upgrade every machine, container and agent that shares the store (`~/.agents` by default) before running a `preferences` command with 2.1. A 2.0 binary refuses a format 3 store and its hooks then deliver no rules.
3. If you installed the maintenance cron job, run `hunkyard preferences install-cron` again so its runs are recorded with the `cron` trigger.
4. To go back to 2.0, run `hunkyard update --to v2.0.0`; it offers the format 2 backup, since 2.0 cannot read the upgraded store.

## v2.0.0 — 2026-12-05

Breaking: Story mode is gone, and a store holding a rule pack installed by 2.0 can no longer be read by 1.x. From 2.0 on, `hunkyard update` installs new releases. See [Upgrading from 1.x](#upgrading-from-1x).

### Self-update

- `hunkyard update` installs the latest release in place: it downloads the binary for your platform, verifies it against the release's checksums, checks that it runs, and swaps it in. The previous binary stays beside it as `hunkyard.old` until the next update (on Windows, `hunkyard.old.exe` until the next run). `--check` reports whether a newer release exists, `--to` installs a specific release and `--yes` skips the question before a store change. Release installs only; `go install`, Nix and checkout builds are told their own update command.
- After the swap the new binary upgrades the preference store, keeping a backup under `backups/<time>-format-<N>/`, and refreshes the agent integrations already installed in your home directory. If that fails, the previous binary is put back.
- The preference store now records its format in `hunkyard-preferences/store.json`. A Hunkyard that meets a store written by a newer version says so (`Run "hunkyard update"`) instead of failing on an unknown field; its hooks show that line once and deliver nothing. An update that the version being replaced cannot read afterwards asks first, and `--to` refuses a release that cannot read your store, and gives the installer command for 1.x releases, which it cannot install.
- Interactive commands on a terminal print one line when a newer release exists, checked in the background at most once a day. The Updates pane in Settings shows `hunkyard update` and the newer release. `no_update_check` (now global config only, and in effect again) or `HUNKYARD_NO_UPDATE_CHECK=1` turns both off.
- Each release publishes `release.json` (version, store format, the formats it reads, release notes), listed in `checksums.txt`.

### Rule packs

- Install shared rule packs from a folder or a git repository with `hunkyard preferences pack install`, pinned to a commit, and bring them up to date with `pack update`. A kit installs several packs at once (`hunkyard preferences kit install SOURCE --kit FILE`). Published packs live in [BSH2409/hunkyard-packs](https://github.com/BSH2409/hunkyard-packs).
- A pack can be limited to the repositories under a directory or matching a remote with `pack reach`, for example a work pack that applies only under `~/work`. `pack enable` and `pack disable` turn a whole pack on and off, `pack mute NAME KEY` one of its rules.
- Each pack file declares when its rules load: `core` at session start (at most three per pack), `edit` when the edited file matches the file's languages and paths, or `prompt` for advice about a kind of task.
- Prompt-time pack rules are pulled by default. At session start, and again after a compaction, the agent gets a short index of the installed packs and their topics, and reads a pack's rules with `hunkyard preferences pack show NAME [--topic TOPIC]` when its work turns to that area. In agent runs of 20 tasks per lane, pulled rules were broken about half as often as rules matched and sent with each prompt (Claude 15 against 32, Codex 35 against 66), without making the changes any larger. `preferences_pack_delivery` (`pull` or `push`, global only) or `HUNKYARD_PACK_PROMPT_DELIVERY` chooses.
- An edit receives eight rules: your own first, with three places kept for pack rules. Pack rules are ordered by a score learned from sampled edits that the adviser model grades during maintenance (`pack grade`, `pack scores`).
- A pack bullet written `- [key] directive` keeps its identity when a later version rewords or moves it, and may carry a `prefer` and `avoid` example. `pack seal` writes `pack.json` for a hand-written pack and flags bullets that break the rule-writing convention.
- A pack with a title and emoji announces itself on one status line when it loads rules. The rule inventory and both Yards name each rule's pack.
- New surfaces: `conduct`, `errors` and `formatting`.
- Hooks answer about seven times faster (about 98 ms to 13 ms with 14 packs installed): the checked rule generation is cached until its files change.

### Review interface

- Story mode and the `hunkyard story` command have been removed. Open changes in the standard diff review. Saved reviews retain their comments and round snapshots.
- Search large diffs without loading each file into the viewer. Large offscreen diffs use bounded placeholders, and **Since last review** reuses the published snapshot across file comparisons.
- Refresh deleted-file diffs through the batched Git path and detect Git index changes in checkout paths containing spaces. Failed file and diff loads stay visible and can be retried.
- Review settings share one cookie. If its contents are invalid, the review opens with defaults and saves new settings normally.

### Preferences and tooling

- Reuse filtered rule order across Preference Yard views and validate the rule generation once per guard evaluation.
- Keep each Playwright project's HTML report for troubleshooting.

### Upgrading from 1.x

1. Install 2.0 with the installer, once: 1.x has no `hunkyard update`. Run `curl -fsSL https://raw.githubusercontent.com/BSH2409/hunkyard/main/install.sh | bash`. Later releases install with `hunkyard update`.
2. Refresh the agent integrations so their skills list the new surfaces: `hunkyard install --global claude` and `hunkyard install --global codex`. Hook commands are unchanged. (`hunkyard update` does this by itself from now on.)
3. Upgrade every machine, container and agent that shares the preference store (`~/.agents` by default) before installing a pack with 2.0. A 1.x binary rejects a store that holds such a pack and its hooks then deliver no rules at all. Check with `hunkyard preferences list --json`.
4. Existing preferences and packs imported with 1.x keep working without changes. The first `preferences` command marks the store as format 2 and keeps a backup under `backups/<time>-format-1/`. Install a pack again with 2.0 to give it load tiers and rule keys.
5. In Claude Code, allow `hunkyard preferences pack show` (for example `Bash(hunkyard preferences pack show:*)` under `permissions.allow`), or the agent asks each time it reads a pack. To keep the 1.x behaviour of sending matching pack rules with prompts, set `"preferences_pack_delivery": "push"` in `~/.hunkyard.config.json`.
6. `hunkyard story` is gone. Open the same changes in the standard diff review; saved reviews keep their comments and round snapshots.

To go back to 1.x, remove the packs installed with 2.0 (`hunkyard preferences pack remove NAME`) so that 1.x can read the store, then install it with the installer and `HUNKYARD_VERSION`, for example `HUNKYARD_VERSION=v1.2.0`. To go back after a later `hunkyard update`, move `hunkyard.old` over `hunkyard`; if that update changed the preference store, restore the backup it named first.


## v1.2.0 — 2026-12-02

### Live and HTML review

- Attach several elements to one comment, edit the targets in the thread, and link related threads. Draw area comments over elements or whitespace and reopen their screenshot evidence.
- Use **Review changes** to compare a saved screenshot with a fresh capture at the same viewport. Save comparison captures by review round and share direct links to threads, individual targets, and saved captures.
- Record steps in **Browse** and attach multiple recordings to a single comment. Recordings include visible control labels and omit typed values.
- Search comments and replies, filter to the current page or unread replies, and move between unread threads with **U** and **Shift+U**. Collapse the Comments drawer from its edge and set an exact width from the **Custom** viewport segment.
- Surface semantic component breadcrumbs and open mapped component sources when the app provides source hints. Published feedback includes structured targets, evidence, and recording details for the agent.

## v1.1.1 — 2026-11-30

### Preference delivery

- A preference rule is now sent once per context instead of again with every prompt. A session that had loaded 40 rules sent all 40 with each prompt; it now sends only the rules a prompt adds.
- A rule is sent again when its text changes, or when the context is compacted or cleared: core preferences come back together with the most recently used rules (about 400 tokens). A compaction the host does not announce is found in the transcript on the next prompt or edit.
- `preferences_delivery` chooses the behaviour: `ranked` (the default) or `classic`, which sends every loaded rule with each prompt as earlier versions did. The setting is global only. `HUNKYARD_PREFERENCES_DELIVERY` overrides it for one shell.
- `hunkyard preferences status --json` shows `delivery_mode` and `emitted_tokens` for the last prompt under `hook_health`. In `classic` it also shows `shadow_rule_count` and `shadow_tokens`, what `ranked` would have sent.
- Stored rules are unchanged, so earlier versions read the same store. Upgrading needs no hook reinstall.

## v1.1.0 — 2026-11-29

### Preference Yard

- `hunkyard preferences yard` opens a full-screen terminal Yard for curating learned preference rules. The Inbox lists conflicting rules, likely duplicates, pending observations and candidates untouched for 30 days. The Rules tab groups rules by scope, with filters in the header and search.
- Decide each rule by hand: accept, pin, retire, restore, move to another scope, edit the wording or surfaces, merge, keep one of a conflict, keep duplicates separate, ignore an observation, or add a rule of your own. Each decision is also a `hunkyard preferences` command, and `list --json` prints the inventory.
- Every action is reachable by its key, through an actions menu on Enter, or with the mouse. `--no-mouse` keeps the terminal's own text selection. Mark several rows with space or shift and the arrow keys, then act on all of them at once.
- The `hunkyard-yard` mod shows the same Yard in a Claude Code sidebar with `/yard`.

### Model help

- Auto resolve (`A`, or `*` for every conflict, duplicate and pending observation) asks the Claude or Codex CLI installed on the machine to decide an inbox item and shows its notes as they arrive. Keep separate, ignore and accept apply by themselves. Merge, keep one, retire and new rule wait for your confirmation.
- Polish (`P`) reviews the rules of a scope and proposes merges, clearer wordings and examples, one at a time. Nothing changes until you confirm. The `hunkyard-preferences-polish` skill does the same in an agent session.
- `M` chooses the AI, model and effort for auto resolve and Polish, saved as `preferences_adviser`. When the CLI is not logged in, `l` runs its login in the same terminal.
- Auto polish runs Polish after automatic maintenance on the scopes whose rules changed, and applies rewordings, example changes and merges within one scope. It is off by default. Set `preferences_maintenance.polish.auto` to `true` to turn it on, or run `hunkyard preferences maintain --auto --polish-now`.

### Rules

- Rules follow one writing convention: one imperative sentence for one behaviour, with its condition first. Maintenance, auto resolve and Polish all write to it.
- A rule can carry one example, a `prefer` line and an `avoid` line, which agents read under the directive. Set it with `E` in the Yard or `edit --prefer --avoid`.
- Maintenance leaves pinned rules, rules you kept separate and rule examples as they are.
- **Make global** in the browser Yard moves the rule and keeps its ID.

### Review and feedback

- `hunkyard feedback await` keeps waiting until the reviewer publishes, without `--follow`. An agent that waits with the plain command no longer gets `pending` every 45 seconds and spends a model call to wait again. `--follow` is still accepted and means the same.
- `--once` waits a single request (`--timeout`, at most 45s) and returns `pending`, as `feedback await` without `--follow` did before.
- A wait never ends silently. After 9 minutes (`--max-wait`, just under Claude Code's 10-minute limit for a background command; `0` for no limit), or when Ctrl+C or the host stops it, it prints `pending` with `next_command`, the one command to run next, and an `instruction` to run it once in the background instead of polling. The review command's own `pending` result carries the same two fields.
- The Claude and Codex skills give one rule for waiting: start the await once in the background, wait on that task, and never poll, loop or pass `--once` unless asked.
- An approved review's daemon now ends by itself and frees its port, even with no agent attached: once the agent has acknowledged the approval, or two minutes after the approval when nobody handles it (the approval stays queued and `hunkyard --session ID` delivers it); `feedback await` then reports `"status":"closed"`.

### Upgrade notes

- A store that holds an accepted or pinned rule, or a rule with an example, cannot be read by an older `hunkyard`. Update every installed copy, including the one your hooks and status line run.
- Agents cannot run `merge`, `resolve`, `edit`, `rescope` or `unpin`; the preference hook refuses them, as it does `retire`. Run them yourself or use the Yard.
- Auto resolve uses its own `preferences_adviser` setting and no longer follows `preferences_maintenance`.
- A script that relied on `hunkyard feedback await` returning `pending` after one request should pass `--once`.

## v1.0.7 — 2026-11-19

### Mobile reviews

- Live and preview reviews keep the page and comments accessible on narrow screens. Browse, Comment, viewport selection, Settings, and Approve remain available, and new narrow-screen sessions start with the viewport fitted to the pane.
- Settings tabs and selected font names fit on phones. The review submission buttons align within the dialog, and the live comments empty state no longer gives outdated instructions.

## v1.0.6 — 2026-11-18

### Review room

- Invite Claude, Codex, or both to a review conversation. Use `@Claude` or `@Codex` to address one invited participant. The chat launcher shows unread agent replies, and code references in comments and replies jump to lines in reviewed files.
- Participants answer from a read-only review snapshot and use the authentication profile configured for each installed CLI. Context filtering checks both sides of the diff for sensitive content before sending.

### Review and feedback

- **Refresh** reloads the current working tree, including staged and unstaged changes, without starting a new round. Commit ranges stay pinned until you select **Review working tree**.
- Published feedback wakes the `hunkyard feedback await --follow` command in the session that owns the review. With the Claude wake hook installed, feedback can also wake an idle interactive Claude session.

### Fixes

- Comments added while an external review-file read is in progress survive the merge.

## v1.0.5 — 2026-11-10

### Installation

- A one-line Bash installer downloads the latest prebuilt release for Linux and macOS on Intel or ARM64. It checks prerequisites, verifies the SHA-256 checksum, and checks that the binary runs before replacing an existing installation. Go and a repository clone are no longer needed to install Hunkyard.
- Installs to `~/.local/bin` without sudo and configures Bash or Zsh PATH when needed. Specific versions and custom install directories are supported. Failed downloads and verification preserve an existing binary.

### Fixes

- Untracked directory symlinks no longer block review publication, including approval. File discovery excludes them during initial loading and refreshes while keeping regular file symlinks visible.
- The submit flow displays the server's error message, so blocking comments, unanswered decisions, and snapshot errors no longer all appear as a request to reload.

### Documentation and checks

- The README includes a visual review walkthrough, a workflow diagram, real screenshots, and a shorter quick start. Detailed commands and workflow documentation live in `docs/guide.md`.
- Installer tests cover prerequisite failures, supported platforms, checksums, safe replacement, cleanup, and shell PATH setup. Linux E2E jobs use Ubuntu 24.04 for compatibility with the installed Playwright version.

## v1.0.4 — 2026-11-02

### Agent decisions

- `hunkyard ask --session ID --option A --option B "Which one?"` puts a question to the reviewer. It appears in a **Questions from the agent** dock at the bottom right of the review, one question per page, with your options or a written answer, a review page that lists every question and answer, and **Submit answers**. The answers come back in the next feedback batch as `decisions`; a blocking question keeps Approve disabled until it is answered.

### Tool results in the review

- `hunkyard annotate --format coverprofile|lcov|sarif|go-test-json <file|->` imports test, coverage and static-analysis output into the open review. Failures and findings appear as comments marked as tool output (filter: **Tools**), uncovered lines are tinted in the gutter, and a file header shows its coverage. Running it again replaces that tool's earlier results. Tool output is never counted as your preference evidence.
- Preference rules bound to a diff check (for example "no `console.log`", "every TODO has an owner") run over the diff when a review opens. Each hit is a finding you can **Confirm** or **Dismiss**; the verdicts become evidence for the rule.

### Reading a change

- **Impact.** Each changed file shows the callers and tests of the symbols its diff defines or removes (Git reviews; a textual search of tracked files, capped).
- **Overview and risk order.** A Git review opens with an overview (branch, base to head, commits, file and line totals), and the file list can be ordered by an explainable risk score (auth, secrets, migrations and your own `risk_patterns`).
- **Image diff.** A changed PNG, JPEG, GIF or WebP shows its base and head side by side, with a slider and an onion-skin mode.

### Across reviews

- `hunkyard inbox` and the `/inbox` page list every running and paused review on the machine with its round, open comments and agent state, and resume a paused one.
- `hunkyard stats` and the Preferences tab show how your reviews went over a window: rounds and time to approve, comments per round, how comments ended (resolved, open, claimed fixed but unchanged), and which rules you confirmed or dismissed.
- **Preference packs.** A repository commits conventions in `.hunkyard/preferences-pack/` and every session in it loads them. `hunkyard preferences pack export`, `import`, `list` and `remove` share a pack with a teammate; repository rules can be exported to seed one. A pack installs once per name: importing it for another repository or scope is refused until you remove the first.

### Security

- Live mode no longer trusts the menu options a reviewed page sends. A page could include markup in them and run script in the review page, which could read or wipe the review.
- The live proxy checks the `Host` header like the review server (DNS rebinding). A request another site sends through it reaches your app as the browser sent it, without the configured session cookies, so your app's own CSRF check decides.
- **A preview page now has its own port** (the review port plus one, as a live proxy already does) and cannot reach the review page's API. Docker users must publish that port. Files beside the previewed page are served only if they stay inside its folder, including through symlinks. HTML and SVG served from the repository by the review server are sandboxed.
- A project's prompt files must stay inside the project; before, a repository could name any file.

### Fixes

- **Feedback the agent missed.** After the first round, a comment that was reopened because the agent's reply did not change the code, or whose label or blocking flag you changed, was not sent again. It is now.
- **Comments and replies.** `hunkyard comment --selector`, bulk replies, renames, scope changes and `hunkyard story` no longer overwrite a comment added at the same moment. A comment added during a focus change, or in the last moments before the agent finishes a round, is kept.
- **Rounds.** In files mode, comments follow their lines when the agent edits a file and finishes before the next poll, and a round with no edits no longer moves them.
- **Resume.** The stale-review sweep that runs when you start a review can no longer delete the review you are resuming. Live, preview and range reviews resume as what they were (a range keeps its pinned commits), and live reviews keep their questions and overall comments.
- **Sessions.** Live and preview reviews belong to the Claude, Codex or terminal session that started them, as other reviews do. `feedback await --follow` finds paused plan and `--output` reviews and waits out a resumed daemon's start-up; `hunkyard stop` clears paused reviews.
- **Publishing** works for a file outside the repository and on a plain-HTTP LAN address, a pin screenshot that a published batch points to is kept when the pin moves, and replies you write under a tool finding count as your feedback.
- **Preferences.** A rule you restate replaces an imported or retired copy; maintenance retries on the current batch; a guard no longer lets `git add . && git commit` through, applies by the repository the command runs in, and spends your one-time override only when the command passes; "open a PR and merge" counts as asking to commit, "do not create a PR" does not.
- **Git and diffs.** A file replaced by a symlink, a rename when `diff.renames=false`, copy detection, merge and root commits, and renamed or non-ASCII paths in line counts all show correctly. `go test -json`, coverage and lcov imports no longer mix packages or mark covered lines uncovered.
- **Review page.** A selection that crosses removed and added lines gives the line you end on; Ctrl+Enter cannot post twice or save an unfinished image upload; edits and open replies survive a refresh or scope change; open reply and edit boxes survive a live-mode reload; drafts are kept per review; pins on elements with unusual ids and on SVG resolve; the story view scrolls on phones.
- Smaller: IPv6 addresses in review URLs, disabling two shortcuts, a folder named `constructor` in the file tree, a stuck daemon no longer hangs `hunkyard story`, `hunkyard annotate` works from a subdirectory.

## v1.0.3 — 2026-11-01

### Speed on large repositories

- Opening a review, picking a commit, picking **Working changes** and changing the base share one cached reading of the working tree. It is keyed on HEAD, the index and the base, and concurrent requests wait for one reading instead of each running git.
- Diffs and line counts for many files come from one `git diff` (and one `--numstat`) instead of one call per file.
- Commits and commit ranges are cached by SHA, so returning to a commit reuses its diff.
- Untracked and filtered files are listed in one pass; remote branches are listed without a per-ref ambiguity check.
- File names with spaces, quotes or non-ASCII characters are parsed correctly (`-z` output throughout).
- A base or commit change reloads the review once, without blanking the file list, and a quick second pick wins over the first.
- `hunkyard check` suggests `git config core.untrackedCache true` when `git status` takes more than 500 ms.

### Idle pause

- A review with no activity for 30 minutes pauses: the daemon exits and frees its port, and open tabs show **Review paused**. Page interaction, review API calls and agent turns (through the preference hooks) count as activity.
- `hunkyard --session REVIEW_ID` resumes on the same port when it is free, and the open tab reconnects by itself. Reviews with no comments resume too.
- `feedback await --follow` waits through a pause; a one-shot await reports `{"status":"paused"}`. `hunkyard status` and `hunkyard resume --list` show paused reviews, and `hunkyard stop` clears them.
- Global config `idle_pause_minutes` (or `HUNKYARD_IDLE_PAUSE_MINUTES`) sets the idle time; `0` disables it.

### Refresh banner

- The page no longer redraws when files change underneath it. A **This review has updates** banner offers **Refresh** instead. Base and commit changes always load the latest state, and agent rounds stay automatic.

### Preferences

- The `learn-preferences` skill is now `hunkyard-preferences`. `hunkyard install preferences` removes the old copy when it is unmodified.
- The preference store folder is now `hunkyard-preferences/` (under `${HUNKYARD_PREFERENCES_HOME:-~/.agents}`). The first Hunkyard command moves an existing `learn-preferences/` folder there, keeping every rule, observation and generation. The move also rewrites the generated-file headers, so builds keep working. `LEARN_PREFERENCES_HOME` is no longer read; set `HUNKYARD_PREFERENCES_HOME` instead. `hunkyard preferences doctor` warns if an older Hunkyard still running writes to the old folder after the move.
- Hook notes name Hunkyard as the one doing the work, for example "Hunkyard took the hunk hint…".
- The status line reads `◆ Hunkyard: …` instead of `◆ yard: …`.

### Security

- `commit` query parameters must be a SHA or a SHA range. Before, a value starting with `-` reached git as an option, so a web page could truncate files through `GET /api/session` (for example `commit=--output=<file>`).
- Comment, file and diff endpoints refuse paths outside the repository, including `..` and symlinks that leave it. Before, posting a comment on `../file` read that file into the review.
- The DNS-rebinding check now applies on the default `0.0.0.0` bind too: requests must name `localhost`, an IP address, the listen host or `--public-url`.

### Fixes

- `hunkyard comment` and the open review no longer lose each other's comments, replies or resolves when they write at the same moment (a shared review lock and a three-way merge).
- A finish hook that times out is stopped with its child processes, instead of blocking finish until it ends.
- A second review starts on a free port when the default 5000 is taken; a port you set is kept.
- Markdown round diffs trim unchanged lines first: a small edit to a 10,000-line plan diffs in milliseconds.
- A failed comment delete keeps the comment and says so; "Resolve all" stops and reports any comment it could not resolve instead of finishing.
- CLI errors no longer print a stray `exit` line, and `hunkyard cleanup --days` without a number is an error.
- A request that arrives as a review pauses is refused instead of being lost; a burst of comment updates no longer crowds out the pause or shutdown notice; comment refreshes never overlap, so a slow one cannot show older comments.
- A working-tree change seen while the tree was being read is no longer forgotten; the waiting screen counts the agent's edits every second again.
- The Preferences tab always shows the last view you picked, a one-time guard override that could not be removed is not used, and a paused review with no comments is cleaned up like any other old review.

### Live mode and HTML preview

- `hunkyard live http://localhost:3000` reviews a running app on this machine and `hunkyard preview page.html` a local HTML file; pin comments to elements on the page. Only loopback origins are accepted, and nothing in the reviewed app or repository changes.
- **Pin screenshots.** Each pin captures the whole page in the frame (SnapDOM, bundled) with the element boxed in red with a white halo. Apps that scroll inside a container are captured in full. When capture fails, the pin says why.
- **What the agent gets.** Published pins carry a `pin` block: route, selector, status, the screenshot URL on the review port, the box's exact rectangle, the marker style and the viewport.
- **Outdated pins.** Each pin records a fingerprint of its element. When the element changes or disappears, the pin shows **Outdated** and the agent gets `outdated: true`; a page not opened since the last round is `unchecked`. Re-anchoring a pin takes a new screenshot. Older pins marked `drifted` load as outdated.
- Commenting again on exactly the same element (same route, selector and tag chain) adds a reply to its open pin instead of a second pin.
- An app that redirects to another site shows an **Open in real browser** notice instead of failing.
- A reviewed page loads its own outside resources (web fonts, captcha scripts, images) as it does when opened directly, so it looks the same in the frame and in pin screenshots. Hunkyard itself still connects to nothing outside this machine. `HUNKYARD_BLOCK_EXTERNAL=1` keeps reviewed pages to local resources.
- A review opened by a LAN or container address can show its live page; the frame was allowed only on `localhost`.
- `hunkyard live` starts with a warning when the app answers slowly (for example while it compiles assets) instead of refusing; only a refused connection stops it.
- Pin markers sit on their element on any page layout: the marker layer is fixed to the viewport and follows the element through window, body and panel scrolling, resizes and re-renders. A marker hides while its element is scrolled out of its panel, covered by a panel, menu or modal, or not rendered yet, and comes back when the element is visible.
- In Comment mode markers are dimmed and clicks pass through them to the element underneath; in Browse they open their comment.
- A pin whose selector no longer matches is found again only when exactly one element has its role and name; it is never moved onto a lookalike.
- Screenshots of panels that scroll sideways capture their full width with the box on the element; captures on 2x screens are taken at 1x with the box in place.
- The composer names the picked element with spaces between its parts (table cells, lines).
- The page proxy (review port + 1) listens on the same host as the review, so in Docker the published proxy port reaches it; `--host 127.0.0.1` keeps both on loopback.
- Attachments (pin screenshots and pasted images) are never served to another site, including the reviewed app's own port, and are sent `private, no-store`. Pin screenshots are deleted with their pin, and on approval even when `cleanup_on_approve` is off.

### Removed

- Sapling and Jujutsu support. Git is the only backend; a `vcs` config value other than `git` prints a warning and is ignored.

### Preferences tab

- The Yard is now the **Preferences** tab in a review's Settings. The standalone `hunkyard yard` command and its `/yard` page are removed, and its API moved from `/api/yard/*` to `/api/preferences/*`.
- **Pipeline** lists the candidate, active and retired rules in their columns, trims long captured text (full text on hover), and carries **Run maintenance** while observations or candidates are waiting.
- **Persona** files render as markdown with distinct heading sizes, and the file list stays in view while a file scrolls; **Activity** is a timeline with a marker per event.
- Settings widens for this tab. Its views are real tabs (arrow keys, Home and End) in a bar pinned above the content, together with the view's tools.
- A view that takes a moment keeps the previous one dimmed and inert instead of showing it under the new tab; views already loaded switch instantly.
- **Rules** shows how many rules match, with search and status, scope and surface filters, loads 50 at a time, and asks before it retires a rule (Escape backs out).
- **Run maintenance** sits at the right of the Pipeline bar as "Consolidate N captured · M candidates", says when there is nothing to do, and reports that it started.
- Load failures are announced with a Retry button. Health counts warnings in the tab badge, and a guard with no examples shows as unproven instead of passing.
- "Make it a rule" can add a rule for this repository as well as for every repository, and asks for its surfaces instead of assuming one.

## v1.0.2 — 2026-10-31

### Preference Yard

- `hunkyard yard` opens the Preference Yard. It listens on `127.0.0.1` unless `--host`, `HUNKYARD_HOST` or the global config `host` says otherwise. The same Yard is also a tab in a review's Settings. It shows:
  - **Rules**, with evidence and violation counts. You can retire a rule, promote a repository rule to global, or add a rule.
  - **Pipeline**: captured observations waiting for maintenance.
  - **Persona**: the generated persona files.
  - **Loads**: which rules each recent session received, and why.
  - **Activity** and **Health**, with a button to run maintenance.

### Review UI

- Settings and keyboard shortcuts are split into General and Review sections.
- Comment labels: nit, issue, suggestion, praise and question, with a **blocking** flag. Approve is refused while any blocking comment is unresolved, both in the dialog and on the server.
- **Claimed fixed, code unchanged.** If the agent says it fixed a comment but the commented lines are identical, the comment reopens next round with a badge, and the published batch sets `claim_unchanged`.
- **Since last review.** In Git mode, a toggle shows only what changed after your last published review.
- **Changed since you viewed.** A viewed file that changes comes back un-viewed, with a badge. This includes files loaded on demand in large reviews.
- **Reviewer edits.** Lines you edit on disk during a review are published as `edit` comments, so the agent keeps them and can learn from them. This is skipped under range focus and in rounds with agent activity.
- The file count shows as a badge beside the Files title.

### Learned preferences

- The preference store moved to `${LEARN_PREFERENCES_HOME:-~/.agents}` and is shared with the `learn-preferences` skill.
- Hooks deliver published review feedback without polling. On Claude, a background `asyncRewake` handler wakes the session when you publish.
- **Guards:**
  - Each guard carries `--match` and `--not-match` examples, which are checked when it is added.
  - `guard test` re-runs every guard's examples.
  - `preferences check -- CMD` reports whether a command would be blocked, without side effects.
- Editing a file loads the rules for its area once per session. The first prompt after an interrupt is captured as a correction.
- Automatic maintenance uses a configurable host, model and effort: Claude Opus 5.5 high or Codex 6.1 Sol high by default. Every outcome is recorded in an activity log and shown by `doctor`.

### Fixes

- The update notice handles versions correctly, and the Nix vendor hash is fixed.
- Owner records and reviews of deleted paths work on Windows.
- Untracked new files are checked at Stop.

### Known limitations

- Learned preferences and the Preference Yard are not supported on native Windows yet; use WSL (#11). Reviews work on Windows. There, `feedback learn` records decisions as `unsupported`, installed hooks stay silent, and the Yard explains why it is unavailable.
- Four quote-highlight E2E tests fail on Windows Chromium (#12).
