# Audit pack delivery

Use this workflow to measure which pack guidance Hunkyard delivers, whether it fits the task, and whether the agent follows it. Run the same audit for a local date range or for an opt-in user submission.

## 1. Establish coverage

- For local runs, record the UTC analysis window and the local calendar dates represented by the files. Run `HUNKYARD_TELEMETRY=0 hunkyard telemetry summary --days 7` for a cross-check. Read event files from `${HUNKYARD_TELEMETRY_DIR:-$HOME/.hunkyard/telemetry}` for event-level analysis.
- For user submissions, start with the summary. The current `hunkyard telemetry export --days 7 --out FILE` includes raw event files alongside `summary.json`. Ask users to preview what they share. If an archive is supplied, stream only the expected regular files from it, with size limits, and reject duplicate members, links, unexpected paths, and invalid records. Record the agreed retention period and who may access the submission.
- Group events by schema version, Hunkyard build, host, and effective delivery mode where recorded. Report missing days, fields, and attribution. Use versions recorded on individual events when an install upgraded during the window.
- Count session-start, prompt, and edit deliveries separately from workflow suggestions and explicit `pack show` reads. Distinguish topic, whole-pack, and unknown-scope reads. Derive command success and latency from command end events. Report counts, denominators, median and p95 latency, and estimated payload tokens.

## 2. Join evidence on the user's machine

- For Claude, look under the active profiles' `projects/` directories. Join a transcript session ID to its telemetry session key using the first 12 hex characters of SHA-256, as specified by `HashSession`. Check the session ID inside the transcript and include subagent transcripts when available.
- Prefer exact event and turn IDs where available. For historical events, define a timestamp window in advance, record duplicate and ambiguous matches, and inspect nearby hook attachments and tool calls. A session match alone establishes no turn or actor attribution.
- Recover the text the host actually received from hook attachments for automatic deliveries and tool results for reads. Capture the latest user request, relevant preceding work, and whether the actor is the parent or a subagent. Use the pack revision active at the time where available.
- Replay the release's authored-text filtering and detector against joined prompts. Check mode, installed topics, reach, mute state, and the hint limit where historical settings support them. Keep lexical non-matches, missing catalog topics, gate suppressions, and insufficient evidence distinct.

## 3. Grade accuracy and behavior

Audit every rare automatic injection and suggestion if practical. For higher-volume channels, sample across builds, hosts, repositories, pack tiers, and trigger types. Include prompts with no suggestion. Record the sampling method so the audit can be repeated.

| Metric | Evidence and denominator |
| --- | --- |
| Delivery precision | Relevant delivered rules or topics divided by judged deliveries at the same granularity. Record conditional and unscorable cases separately. |
| Suggestion recall | Relevant suggestions emitted divided by independently labelled eligible prompt-topic pairs. Establish eligibility from task context and pack availability. Track catalog gaps separately from misses within the supported catalog. |
| Read efficiency | Scope, payload size, and whether a narrower topic would cover the task. Count repeat reads within the same actor and context epoch where that is observable. |
| Adherence | Observable decisions that follow an applicable, available rule divided by decisions with enough evidence to judge it. Use a response, tool action, or diff to support each label. |
| Impact | Compare matched contexts with and without guidance using a blinded offline replay or a separately consented holdout. Report the sample and workload for each arm. |

Use case records with a local case ID, build, channel, task category, actor, pack or topic reference, expected behavior, observed behavior, relevance verdict, and evidence quality. Mark unknown cases explicitly. Document reviewer disagreements and how they were resolved. A count of zero emitted suggestions leaves precision undefined.

## 4. Review and report

For a second opinion, prepare evidence cards with synthetic case IDs, task paraphrases, relevant public rule descriptions, and the observed actions. Keep transcripts, verbatim private text, credentials, repository details, and private pack names on the user's machine. Obtain separate consent before sending user-derived evidence to a model provider. Ask the reviewer to score the cases before showing it the first reviewer's verdicts.

The local review can use the configured `claude-office` alias with Opus 5.5 and medium effort. The command below expects a POSIX shell and a locally prepared `reviewer-input.txt`. Run it in an empty working directory using a profile authorized for that evidence.

```sh
HUNKYARD_TELEMETRY=0 bash -ic '
  claude-office -p --model claude-opus-5-5 --effort medium \
    --tools "" --strict-mcp-config --mcp-config "{\"mcpServers\":{}}" \
    --settings "{\"disableAllHooks\":true}" \
    --no-session-persistence --output-format json
' < reviewer-input.txt
```

Report delivery and read counts, the join rate, the sample size for each accuracy measure, the most actionable cases, and what remains unmeasured. Compare per-install summaries before pooling counts across users so one busy installation cannot dominate the result. With telemetry-only submissions, limit conclusions to observed usage and performance.

## Telemetry improvements in priority order

1. **Decision denominators.** Record the suggestion evaluation outcome for every prompt: evaluation skipped, no lexical match, candidate blocked, or emitted. Include the detector revision, public topic identifiers and bounded gate outcomes for candidates, and counts for hits suppressed by the suggestion limit. Accept only enumerated values from the application. Keep prompt text and match substrings out of telemetry.
2. **Exact joins and delivery identity.** Record a pseudonymous turn key, main/subagent actor key, context epoch, and a correlation key connecting a suggestion to the corresponding read when that provenance is available. Record the trigger and effective pack mode, pack revision, stable public rule or topic IDs, and selection reasons. Keep private IDs local or pseudonymize them with export-scoped keys. Use coarse edit categories where needed to assess relevance.
3. **Payload and outcomes.** Separate index, hint, and rule payload estimates. Record matcher latency separately from hook latency. Add optional local relevance and adherence labels and share aggregate counts only with the user's approval. Treat model-reported token usage as a separate measure.
4. **Shareable export.** Add a previewable aggregate export with an allowlisted schema, coarse timestamps, and export-scoped identifiers when grouping is needed. Exclude text, paths, raw session IDs, repository and branch names, and private pack labels. Keep opt-in labelled examples and experiments separate from routine exports.
