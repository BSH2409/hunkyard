# Live mode

Live mode (`hunkyard live <url>` or `hunkyard <url>`) proxies a running local app into
Hunkyard’s review UI so you can pin comments on the live DOM.

Hunkyard does **not** magically share your normal browser tab with the app. It
loads the app inside an iframe on Hunkyard’s proxy port, injects a small agent
bundle into HTML responses, and talks to that agent over `postMessage`. When
injection or the agent handshake fails, Browse/Navigate still works, but
Comment/Pin stays unavailable (navbar chip + Flash: **Commenting unavailable -
Hunkyard could not connect to this page**, with a link to this guide).

This guide covers how that works, what Hunkyard already rewrites for you, common
failure modes, and framework-specific setup for local apps.

## How injection works

1. Hunkyard starts an API server (review chrome) and a **proxy** port.
2. The chrome iframe loads `http://<host>:<proxy>/…`, which reverse-proxies
   your upstream origin. The proxy listens on the review port plus one, on the
   same host as the review, so a review in Docker needs both ports published.
   It answers only the review's own host names (loopback, or IP addresses and
   the listen host on a network bind). A request another site sends through it
   reaches your app as the browser sent it, without the configured session
   cookies, so the app's own CSRF checks decide. Over plain HTTP on a network
   address, a form on a page that sets its own `no-referrer` policy looks like
   another site's; open the review on `localhost` to submit it with the
   configured cookies.
3. For `text/html` responses, the proxy:
   - strips `Content-Security-Policy` and `X-Frame-Options` **response headers**
   - rewrites `Set-Cookie` so cookies work on the proxy host
   - injects a service-worker shim + route announcer into `<head>`
   - injects the agent script bundle just before the last `</body>`
4. The agent loads scripts from Hunkyard’s API origin (e.g.
   `http://localhost:3195/hunkyard-agent.js`), then posts `agent-ready` to the
   parent chrome.
5. Only after `agent-ready` does Hunkyard enable Comment/Pin. Live mode launches
   in Comment mode by default; until the agent is ready the Comment button
   stays disabled.

If step 3 or 4 fails, you get the connection-unavailable Flash (Browse still
works). Fix the upstream issue and reload Hunkyard - see the checklist below.

## What Hunkyard already handles

You usually do **not** need to change these yourself - the proxy does them:

| Concern | Behavior |
| ------- | -------- |
| `Content-Security-Policy` header | Stripped on proxied HTML |
| `X-Frame-Options` | Stripped on proxied HTML |
| Vite HMR WebSockets | Proxied with the reverse proxy |
| Service workers | Register is blocked; existing SWs for the loopback origin are unregistered (avoids a prior direct visit “stealing” requests) |
| Upstream `Set-Cookie` | `Domain` stripped; `Secure` stripped on loopback; `SameSite=None` downgraded to `Lax` |

Startup may print notes when it detects Phoenix, Vite, or Next.js, or when
upstream had `frame-ancestors` CSP (still stripped by the proxy).

## Common problems

### Commenting unavailable / agent never connects

Typical causes:

1. **Upstream not reachable from the proxy** - connection refused, wrong host
   (`localhost` vs `127.0.0.1` / IPv6), or the app died. The iframe may show a
   502 (`upstream unreachable`).
2. **Non-HTML response** - API JSON, empty body, or a redirect chain that never
   returns HTML with a `</body>`. Hunkyard needs a real HTML document to inject
   into.
3. **Missing `</body>`** - some minimal or streaming responses never emit a
   body close tag; injection is skipped (`X-Hunkyard-Agent-Injection: failed`).
4. **Oversized HTML** - responses larger than the proxy buffer are passed
   through without injection (`skipped-oversized`).
5. **Meta-tag CSP** - Hunkyard strips the **header**, not `<meta
   http-equiv="Content-Security-Policy">` in the document. A strict meta CSP
   can still block the injected scripts.
6. **`localhost` vs `127.0.0.1` mismatch in the Hunkyard tab** - open Hunkyard via
   `http://localhost:<port>/live` (not `http://127.0.0.1:…`). The proxy injects
   agent `<script src="http://localhost:…">` tags; if the chrome tab is on
   `127.0.0.1`, `postMessage` target origins do not match and `agent-ready` is
   dropped. Point `hunkyard live` at whatever host your app actually
   binds (often `127.0.0.1`), but keep the Hunkyard UI on `localhost`.

**Quick checks**

- Direct URL works in a normal tab?
- Hunkyard stderr smoke notes / warnings?
- DevTools → iframe document → Network: do `agent-protocol.js` / `hunkyard-agent.js`
  load from the Hunkyard API origin?
- Console errors about CSP / blocked script?

### App loads but shows login / wrong session

The iframe origin is Hunkyard’s proxy, not your app’s host, so **host-scoped
session cookies are not shared** with a tab where you already logged in.

Forward cookies with `--cookie`, `--cookie-file`, or `--cdp-url` (see the
[guide live mode section](guide.md#live-mode-and-html-preview)).

### Hydration / LiveView / HMR oddities

- Prefer reviewing the same URL path you use day-to-day (not a bare API
  prefix).
- After changing cookie forwarding, hard-refresh the Hunkyard live tab.
- If the app depends on a service worker for assets, remember Hunkyard disables
  SW registration inside the proxied iframe by design.

## Framework setups (local / dev)

Recipes below are for **local development** only. Do not weaken CSP or framing
controls in production to satisfy Hunkyard.

### Phoenix (LiveView)

Hunkyard detects LiveView markers (`phx-hook`, `phx-main`, `phx-track-static`) and
reminds you that the dev endpoint must allow iframing.

**Usually enough:** run Hunkyard against the endpoint URL; the proxy strips CSP /
`X-Frame-Options` headers.

**If the agent still cannot connect**, check for a **meta CSP** or a custom
plug that re-adds framing restrictions after the proxy’s view of the world.
For local-only debugging you can relax secure headers in `endpoint.ex` (dev):

```elixir
# config/dev.exs - example: do not ship this to prod
config :my_app, MyAppWeb.Endpoint,
  # existing config...
  # Prefer fixing meta CSP / plugs over disabling all security plugs.
```

And in the browser pipeline / `put_secure_browser_headers`, ensure you are not
setting a document meta CSP that blocks scripts from Hunkyard’s API origin.

LiveView WebSockets go through the same reverse proxy as HTTP. If the socket
URL is hard-coded to an absolute `ws://127.0.0.1:4000/…` that bypasses the
proxy, prefer relative `/live/websocket` (Phoenix default) so it stays on the
proxy host.

**Cookies:** Phoenix session cookies (`_my_app_key`, etc.) need `--cookie` /
`--cookie-file` / `--cdp-url` like any other app.

### Vite (Vue, React, Svelte, …)

Hunkyard detects `/@vite/client` and proxies HMR WebSockets automatically.

```bash
hunkyard live http://localhost:5173
```

Tips:

- Use the Vite **dev** server URL, not a `file://` open or a preview that
  omits HTML shell tags.
- If you set a custom `server.origin` / absolute asset URLs, keep them
  relative or pointed at the proxied host so scripts still load through Hunkyard.
- Strict meta CSP in `index.html` will block injection even though response
  CSP headers are stripped.

### Next.js

Hunkyard detects `id="__next"` and supports client navigations that use
`history.pushState` (the injected route announcer keeps Hunkyard’s chrome in sync).

```bash
hunkyard live http://localhost:3000
```

Tips:

- App Router and Pages Router both work when the response is HTML with a
  `</body>`.
- Middleware that returns non-HTML (JSON, opaque redirects to an IdP) will
  prevent injection on that URL - start Hunkyard on a path that already renders
  the app shell while authenticated (and forward cookies).
- `next start` / production builds may send stricter headers; prefer `next
  dev` for live review.

### Generic Node / Express / Rails / Django / static servers

As long as the URL returns HTML with a `</body>`, Hunkyard can inject. Checklist:

1. Dev server bound and reachable (`curl -I` the same URL you pass to Hunkyard).
2. No meta CSP blocking external scripts.
3. Session cookies forwarded if the page requires auth.
4. Open Hunkyard’s UI at `http://localhost:<hunkyard-port>/live`.

## Review checklist

An agent can provide an ordered checklist for the reviewer with
`hunkyard checklist --session ID --file PATH`. The file (or stdin when
`--file -` is used) is a JSON array. Each item needs a stable `id`, a `title`,
and an origin-relative `route`, including any query or hash. `note` is
optional.

```json
[
  {
    "id": "declined-payment",
    "title": "Check declined payment",
    "note": "Confirm the error message and retry action.",
    "route": "/?state=declined#payment-form"
  }
]
```

The list appears above the comments. An item's title opens its page, and its
button marks the item reviewed or reopens it. Every round starts with all items
open. Progress stays in the reviewer's browser until the review is submitted.

Replacing the list is safe to repeat, and `[]` clears it. Clearing the review's
comments keeps it. HTML previews have no checklist.

To compare design options, the agent gives each one its own route or state,
lists them here, and asks which to keep with
`hunkyard ask --session ID --option A --option B 'Question?'`. The question opens
in the bottom-right corner, and a `--blocking` one holds back approval until it
is answered. Questions work in HTML previews too.

## Submitting a live review

The submission dialog lists the checklist items not reviewed. Select one to
open its page; the summary you typed is kept. You can submit
with items open. The feedback batch returned by `hunkyard feedback await`
includes every item for that round under `review_checklist`. Each entry has
the original title and route and a `reviewed` status, even if there are no
comments. If the agent changes the checklist while the dialog is open, close
it and review the updated list before submitting.

If the project has its own prompts or command hooks, Hunkyard asks you to trust them
before you can submit. See [Project hook trust](agent-hooks.md#project-hook-trust).

If you try to finish with an open draft, Hunkyard returns you to its editor.
Save or cancel the draft, then submit the review. If feedback is still saving,
wait for it to finish before submitting again. A failed save leaves the draft
available to retry.

Moving a published pin to another element sends its updated location with the
next review. The pin keeps its thread and learning revision.

## Changing the viewport

Choose Mobile, Tablet, Desktop, or Fit in the **Viewport size** control.
Select **Custom** to turn that segment into a width field for 320 to 8192
pixels. Valid widths apply as you type and keep the current height.
Reloading restores the preset you last chose. Until you choose one, the review
opens in Desktop when the page's pane is wide enough for it and in Fit when it
isn't. Resizing the window or the Comments panel afterwards doesn't switch
between them.

## Selecting a target

The composer offers the same labels, **blocking** toggle and saved templates as
a comment on a diff. Labels and blocking apply to new threads, so clear them to
reply to an existing one.

In Comment mode, click or tap an element, or focus a button, link, or disclosure
and press Enter or Space. Cancelling a keyboard selection returns focus to the
original control. **Select parent** moves the draft to the enclosing element and
keeps the comment text. You can also right-click to choose from the ancestor
chain.

Use **Add target** to pick another element and keep writing in the same draft.
To pick on another page, switch to **Browse**, navigate within the app, then
choose **Add target** on the destination page. Select an added chip to remove
that element from the draft. A thread can reference up to eight elements.

After saving, each numbered marker sits above its element (beside it at the top
of the page) and opens the shared thread. The target links
in the thread open the saved page and highlight that element. Copy a target
link to reopen that location in the same review. Published feedback includes
each target's location and available screenshot.

Select the pencil beside a saved thread’s targets to edit them in the card.
Use **Add target** to pick another element or **×** to remove a secondary
target. To move a secondary target, select its chip and pick a replacement.
Choose **Save targets** below the comment text. The thread keeps its text,
replies, and resolution state, and links to moved targets open their replacements.

When a single selected element already has an open thread, choose **Reply to
thread** or **Start new thread** in the same composer. If several threads match,
choose which one should receive the reply. A draft with multiple selected
elements starts a new thread with all its targets.

On narrow screens, **Add target** collapses the Comments sheet to make room
for the page. Pick another element, choose **Cancel picking**, or press
Escape to return to your draft. You can also reopen the sheet with the
Comments button in the toolbar.

When a control inside an open shadow root is picked, the composer identifies
the shadow host as the saved target and includes the inner control's label.

## Finding saved pins

In Comments, use **Search threads** to find a pin by number (for example,
`#12`), target label, comment text, or reply. **Current page** limits results
to threads with a target on the page you're viewing. If a thread started on
another page, opening its card focuses the target on the current page.

Markers are visible by default in each review. **Hide markers** clears them
from the page while keeping thread links and commenting available. The
browser remembers that choice for the current review. Use the tab along the
edge of the Comments panel to collapse or reopen it. The tab shows the thread
count while the panel is closed.

In **Browse**, overlapping markers display a count. Open the count to choose
a thread or target by its number and the start of its comment. Use Tab and Enter to select it, or Escape to return focus
to the count.

New agent replies are marked **Unread replies**. Check **Unread replies** next
to the thread status filters to narrow the list. Use **Previous unread** or
**Next unread** to open an unread thread that matches your filters. The open
thread stays visible while you read its replies. Hunkyard remembers which
replies you’ve opened when you reload the review at the same address.

Use **Copy link** on a thread to copy a link that opens it in the same review.
Choose **Link thread** while drafting a new comment to reference up to eight
existing discussions, including ones on other pages. The new comment and
published feedback carry the linked threads' IDs.

When the app URL has a query or fragment, select **Save URL query and fragment
with feedback** to include that state in the pin. Opening its thread restores
the saved view. For a thread with multiple targets, the option applies to all
of them. It starts unchecked for each new draft. Targets saved without this
option apply to their page paths across URL variants.

When a positional selector points to an element with a different name, role,
or landmark, Hunkyard looks for a unique semantic match. If it cannot find one,
the pin has no marker on the page. Its thread stays available in Comments.

Choose **Re-anchor** on an outdated open pin to return to its saved view and
pick a replacement for its first target. The other targets, thread, and replies
stay together. **Cancel** or Escape leaves the saved target in place.

Published feedback includes a breadcrumb such as `Billing › button “Save”`
when the page provides the names. It also includes the target's accessible
name, role, landmark, and selection viewport when available. The breadcrumb
and these details travel with the pin even if its screenshot failed.

### Mapping a component to source

Add `data-hunkyard-component="TrialButton"` to the component's rendered
element. Hunkyard looks for the nearest hook on the selected element or its
ancestors. Use a stable key of up to 128 letters, digits, dots, underscores,
or hyphens, starting with a letter or digit.

In the directory where you run `hunkyard live` or `hunkyard preview`, create
`.hunkyard/component-sources.json` with the matching key and source location.

```json
{
  "TrialButton": { "path": "src/components/TrialButton.tsx", "line": 12 }
}
```

Use a slash-separated path to an existing file within that directory and a
positive, one-based line number. In an agent-owned session, pin the element
and publish the review to include `component_source` in feedback. Hunkyard reads
the manifest again on each publication. If the manifest, entry, or file is
unavailable, the pin still publishes with its DOM context.

Choose **View source** on a mapped pin to read the surrounding lines in
Hunkyard, with the mapped line highlighted. The viewer supports UTF-8 text
files up to 1 MiB. Close the viewer to return to the thread.

## Commenting on an area

Choose **Area** to review spacing, overlap or empty space. Drag a rectangle,
or pick two corners with a mouse or touch. From the keyboard, use the arrow
keys to move the cursor and Enter to mark each corner. Hold Shift for larger
steps. Escape cancels and restores the previous interaction mode.

An area comment records the rectangle, viewport and scroll position. The eye
button on its attachment opens the boxed viewport screenshot and its original
CSS-pixel bounds. Click outside the viewer or press Escape to close it.
If the screenshot failed, the bounds remain available. The evidence stays
tied to the captured layout when the review viewport changes.

## Recording steps

In Browse mode, choose **Record** in the review toolbar and reproduce the
issue. Choose **Stop** in the same place when you finish. Capture also stops
after 30 seconds, after 50 steps, or when you leave Browse.

A recording with steps opens a comment draft. Expand the recording to
review its clicks, focus changes, Tab, Enter, Escape, and page changes.
The list includes short labels for links and buttons when available. Form
fields and other targets use generic descriptions. Recordings omit typed
values, URL destinations, URL-like labels, and network traffic.

Write your comment and choose **Choose element** or **Draw area** to pin it.
Use **Record more** to add up to four recordings to one comment. Remove a
recording independently before saving. Unsaved recordings stay in the tab
and are cleared when you cancel the draft or reload. Saving keeps the
recordings with the pin, and publishing includes them in agent feedback.

## Keyboard shortcuts

Press **R** to start or stop recording, **A** for Area and **P** for Comment
mode. **Shift+C** toggles Comments and **/** focuses thread search. Press **U**
for the next unread thread or **Shift+U** for the previous one. **M** toggles
markers. Press **?** to view, change, or disable bindings in Settings.

## Comparing visual evidence

Choose **Review changes** beside **Resolve** on a thread with a saved
screenshot. Hunkyard loads the saved route at the screenshot’s viewport and
shows the fresh image beside the saved evidence. For a thread with multiple captured targets, use
**Target** to choose which one to compare. On narrow screens, switch between
**Original** and **Current**.

The capture loads a fresh instance of the saved page. It reflects the current
app at that URL, including an opted-in query and fragment. State that exists
only in the open page, such as an unsaved form or an expanded menu, may differ.
An unavailable target or capture leaves the saved evidence visible.

Choose **Save round capture** to retain the image pair for that target and
review round. Use **Capture** to switch between saved rounds and the current
page. Each saved round has a copyable link that reopens the recorded images,
including after the target is re-anchored. Publishing sends links to the
retained evidence with the thread.

## Pinning from the CLI

`hunkyard comment <file>:<line>` targets code and document reviews. A live review,
and an HTML file opened with `hunkyard preview` (preview mode), pins a DOM element
instead:

```bash
hunkyard comment --selector 'h1' 'Heading is vague'
hunkyard comment --selector '#save' --route /settings 'Save stays disabled'
```

`--route` is the page path. It defaults to `/` for a live review, or to the
path of the URL you passed to `hunkyard live` when that URL has one. HTML preview
defaults to `/preview-content`. A preview is served the same way as a live app,
from its own port (the review port plus one), so the previewed page cannot act
as the review page; the file's folder is served beside it, and a symlink that
leads outside that folder is refused. On a multi-page preview, pass the page under
that prefix (`--route /preview-content/chapter.html` or `--route /chapter.html`).

Preview resolves the selector against the HTML file and refuses a selector
that matches nothing. Live reviews still save the pin when the element is
created by JavaScript; include the tag (`button#save`, not only `#save`) so
the pin can attach to that element. The pin shows up in the open review.

The same fields work in `--json` as `selector` and `route` (`css_selector`
and `pathname` are accepted aliases). Replies are unchanged:
`hunkyard comment --reply-to <id> <body>`.

## Debugging checklist

```text
[ ] App URL returns 200 text/html with </body>
[ ] hunkyard live stderr: no fatal smoke errors
[ ] Hunkyard tab is http://localhost:<port>/live (not 127.0.0.1)
[ ] Iframe Network: agent-*.js / hunkyard-agent.js load (200)
[ ] No CSP / blocked-script errors in the iframe console
[ ] After login walls: cookies forwarded (--cookie / --cookie-file / --cdp-url)
[ ] Reload Hunkyard after fixing upstream (no Retry button - structural failures need a real fix)
```

## Related

- [Guide - Live mode](guide.md#live-mode-and-html-preview) (cookies, config keys)
