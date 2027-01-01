# Frontend Architecture

## Two-Paradigm Page Fork

`index.html` serves both modes from a single HTML shell. A script block at load time checks `window.location.pathname`:
- `/live` and `/preview` → live mode (iframe-based pin review)
- Everything else → code-review mode (file tree + diff/document views)

Each mode dynamically loads its own script set. They share: theme pill, settings overlay, and extracted modules.

## Module Pattern

All custom JS uses the IIFE + dual-export pattern:

```javascript
(function () {
  'use strict';
  // ... implementation ...
  var api = { publicFn1, publicFn2 };
  if (typeof window !== 'undefined') {
    window.hunkyard = window.hunkyard || {};
    window.hunkyard.<namespace> = api;
  }
  if (typeof module === 'object' && module.exports) {
    module.exports = api;
  }
})();
```

- Runtime: accessed via `window.hunkyard.<namespace>`
- Tests: required via `module.exports` (Node.js `--test`)
- Never use ES modules (`import`/`export`) — no build step exists

## Shared Modules (used by both modes)

| Module | Namespace | Purpose |
|--------|-----------|---------|
| `hunkyard-shared.js` | `window.hunkyard.shared` | Cookie helpers, theme, tip rotation, image upload |
| `hunkyard-sse.js` | `window.hunkyard.sse` | SSE client factory (createSSE) |
| `hunkyard-draft.js` | `window.hunkyard.draft` | Autosave drafts to localStorage |
| `hunkyard-comment-templates.js` | `window.hunkyard.commentTemplates` | Template bar + saved-snippet CRUD |
| `hunkyard-comment-form.js` | `window.hunkyard.commentForm` | Shared comment form creation |
| `hunkyard-comment-card.js` | `window.hunkyard.commentCard` | Comment card rendering + reply threading |
| `hunkyard-comment-card-helpers.js` | `window.hunkyard.commentCardHelpers` | Author colors, timestamps, markdown rendering |
| `hunkyard-settings-overlay.js` | `window.hunkyard.settingsOverlay` | Settings dialog lifecycle |
| `hunkyard-settings-panes.js` | `window.hunkyard.settingsPanes` | Settings tab content |
| `comment-html.js` | `window.hunkyard.commentHtml` | DOMPurify allowlist for comment HTML (GitHub-compatible) |
| `hunkyard-shortcuts.js` | `window.hunkyard.shortcuts` | Keyboard shortcut registry and persistence |
| `hunkyard-activity.js` | `window.hunkyard.activity` | Reports reviewer activity so an attended tab postpones the idle pause |
| `hunkyard-decisions.js` | `window.hunkyard.decisions` | Questions from `hunkyard ask` in the bottom-right dock: loads them, sends the answers, counts the blocking ones |
| `hunkyard-review.js` | `window.hunkyardReview` | The publish dialog: verdict, summary, skills, open checklist items, and what blocks an approval |
| `hunkyard-reload.js` | `window.hunkyard.reload` | One page reload at a time; a new reload aborts the one in flight |
| `hunkyard-tab-ready.js` | `window.hunkyard.createTabReady` | Tab title badge when a round becomes ready while the page is hidden |
| `hunkyard-glob-match.js` | `window.hunkyard.globMatch` | Gitignore-style glob matcher for auto-viewed patterns |

## Code-Review Modules (used only by code-review mode)

| Module | Namespace | Purpose |
|--------|-----------|---------|
| `hunkyard-icons.js` | `window.hunkyard.icons` | SVG icon constants (ICON_CHEVRON, ICON_EDIT, etc.) |
| `hunkyard-line-blocks.js` | `window.hunkyard.lineBlocks` | buildLineBlocks (markdown → commentable line blocks) |
| `hunkyard-gfm.js` | `window.hunkyard.gfm` | GitHub Flavored Markdown extensions for documents and comments (task lists, alerts, footnotes, math, emoji, `~` strikethrough, `www.` autolinks, tagfilter). See `docs/markdown.md` |
| `hunkyard-math.js` | `window.hunkyard.math` | KaTeX math: lazy load, inline HTML, placeholder upgrade, ```` ```math ```` fence renderer |
| `hunkyard-renderers.js` | `window.hunkyard.renderers` | Pluggable renderer registry (fence + file renderers, render targets, anchorFor clicks). See `docs/renderers.md` |
| `hunkyard-diagram-overlay.js` | `window.hunkyard.diagramOverlay` | Fullscreen pan/zoom view for rendered SVG output |
| `hunkyard-find.js` | `window.hunkyard.find` | Find bar for the review list (Cmd/Ctrl+F): searches the file model, highlights matches in Pierre's shadow roots |
| `hunkyard-annotations.js` | `window.hunkyard.annotations` | Tool marks from `hunkyard annotate`: coverage line for the file header, uncovered ranges for line tints |
| `hunkyard-image-diff.js` | `window.hunkyard.imageDiff` | Image diff for changed PNG/JPEG/GIF/WebP: side by side, slider, onion skin |
| `hunkyard-impact.js` | `window.hunkyard.impact` | Impact pill and panel: callers and tests of what a file's diff changes |
| `hunkyard-risk.js` | `window.hunkyard.risk` | Explainable risk score per file for the overview's "By risk" order |
| `hunkyard-renderer-mermaid.js` | (registers `mermaid` twice) | Built-in Mermaid renderer: a fence registration for ```` ```mermaid ````, a file registration for `*.mermaid` / `*.mmd` |
| `hunkyard-code-highlight.js` | `window.hunkyard.codeHighlight` | Shiki highlighting for fenced code (comments, documents) via Pierre's worker pool |
| `hunkyard-diff-renderer.js` | `window.hunkyard.diffRenderer` | Word-level diff for the rendered markdown diff (files mode rounds) |
| `hunkyard-pierre-adapter.js` | `window.hunkyard.pierreAdapter` | Pure mapping: Hunkyard hunks/comments/forms → Pierre diffs, annotations, themes |
| `hunkyard-pierre-dom.js` | `window.hunkyard.pierreDOM` | Every selector into Pierre's own DOM, and the styles injected into its shadow roots |
| `hunkyard-pierre-runtime.js` | `window.hunkyard.pierreRuntime` | Async loading of review data and the highlight worker pool |
| `hunkyard-review-chat.js` | `window.hunkyard.reviewChat` | Transcript and recipients of the review chat |
| `hunkyard-pierre-view.js` | `window.hunkyard.pierreView` | The review list on Pierre CodeView (items, lazy hydration, annotation cache, jumps) |

## Injected Frame Scripts (live and preview)

Served from the API port and injected by the proxy (live) or the preview server, in `AgentScriptFiles` order (`internal/server/server.go`, mirrored in `internal/live/proxy.go`):

| File | Namespace | Purpose |
|------|-----------|---------|
| `agent-protocol.js` | `window.hunkyard.agentProtocol` | Message types and `validateMessage`, shared with the review page |
| `agent-anchor-utils.js` | `window.hunkyard.agent.anchorUtils` | Anchors, selector escaping, resolution, element fingerprint and `comparePin` |
| `agent-scroll-utils.js` | `window.hunkyard.agent.scrollUtils` | Scroll helpers for pinned elements |
| `agent-marker-overlay.js` | `window.hunkyard.agent.markers` | Marker boxes drawn over pinned elements |
| `agent-mutation-batcher.js` | `window.hunkyard.agent.batcher` | Batches DOM mutations before markers are re-resolved |
| `agent-resolution.js` | `window.hunkyard.agent.resolution` | Locates every pin and reports its status |
| `agent-reanchor-state.js` | `window.hunkyard.agent.reanchorState` | State of a pin being re-anchored |
| `snapdom.min.js` | `window.snapdom` | Vendored SnapDOM: DOM to canvas capture |
| `agent-pin-marker.js` | `window.hunkyard.agent.pinMarker` | `MARKER_STYLE` (mirrored by `feedback.PinMarker`) and drawing the box |
| `agent-capture.js` | `window.hunkyard.agent.capture` | Full-page capture around a pinned element, band crop, size cap |
| `agent-area.js` | `window.hunkyard.agent.area` | Area selection |
| `hunkyard-agent.js` | (none) | The entry point: wires the modules above to the parent page |

## Script Loading

No bundler. Scripts are loaded dynamically with `async=false` (preserves execution order while loading in parallel). A Promise-based boot gate waits for all dependencies before loading the mode's main entry point:

1. `liveDeps` lists every live and preview script in execution order, shared helpers first
2. `Promise.all(bootGate)` waits for all of them and for `style-live.css`
3. Only then loads `live-mode.js`

The code-review branch inserts its scripts in order, with `app.js` last.

When adding a new shared module:
- Add to `liveDeps` array in `index.html` if live-mode needs it
- Add to the code-review script chain if code-review needs it
- Both modes must load shared modules BEFORE their main entry point

## Live-Mode Sub-Modules

Live-mode splits into focused files under `window.hunkyard.live.<name>`:

| File | Namespace | Concern |
|------|-----------|---------|
| `live-mode.dispatch.js` | `.live.dispatch` | Message dispatch table |
| `live-mode.composer.js` | `.live.composer` | Comment composition UI |
| `live-mode.panel-render.js` | `.live.panelRender` | Panel card rendering |
| `live-mode.sse.js` | `.live.sse` | Live-mode SSE handlers |
| `live-mode.size.js` | `.live.size` | Size limit of a picked element's anchor |
| `live-mode.queue.js` | `.live.queue` | Batched pin push queue |
| `live-mode.origin.js` | `.live.origin` | Origin/proxy URL resolution |
| `live-mode.row.js` | `.live.row` | Per-route section rendering |
| `live-mode-pin-shot.js` | `.live.pinShot` | Holds the frame's screenshot for the pin being composed, uploads it, builds the pin's screenshot fields |

## Adding a New Module

1. Create the IIFE file with the dual-export pattern
2. Add it to `liveDeps` or code-review script chain in `index.html`
3. Create a matching `web/__tests__/<name>.test.js` using Node's `--test`
4. Document dependencies in a header comment (which `window.hunkyard.*` namespaces it reads)
