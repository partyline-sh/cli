# The local web page's parts

Every page that `ptln` serves on 127.0.0.1 (`ptln usage --web`) is built from `localpage/ui.css` and `localpage/ui.js`. Every page uses these; a new kind of thing is added here and to those two files first, then used.

| File | Holds |
|------|-------|
| `localpage/ui.css` | tokens and every shared component, the gallery's styles included |
| `localpage/ui.js` | `window.PL`: the nav, requests, dialogs and the small builders below |
| `localpage/gallery.js` | `PL.gallery`, after `ui.js` |
| `localpage/<page>.css` | one page's layout only (`usage.css`, `board.css`, `boundaries.css`) |
| `localpage/_demo/gallery.html` | a fixture page showing the gallery and the parts; not embedded, not in the nav: open it from disk |

Rules the page server sets and the parts keep:

- Nothing loads from outside: no web font, no CDN, no `@import`, no `url(`. `TestUsageWebServesOnlyLocally` fails on any.
- The policy (`localPagePolicy`) has no `'unsafe-inline'`: no `style=` or `on…=` attribute, no inline `<style>` or `<script>`. Set a size from a script through `element.style`, which the policy allows.
- Values go on the page as text (`textContent`), never as markup.
- No `alert`, `confirm` or `prompt`: use `PL.confirm` and `PL.toast`.
- The signed-in pages default to light. Dark mode is saved in the browser.

## Review inbox

`ptln web` opens the Inbox. Work groups Sessions, Left running, Loops, Jobs and Previews. Admin groups Machines, Settings and Boundaries. Existing bookmarks still work. The usage chart counts local tokens including cache reads and writes. Output only counts generated tokens.

An optional collector can atomically write a private `cluster/dashboard.json` in the state directory. See `dashboardSnapshot` in `cluster_dashboard.go` for the fields. Use mode 0600 and a fresh UTC timestamp. After 90 seconds the inbox suppresses worker alerts from the snapshot. The web server never starts a collector or signs in to another machine.

## Tokens

| Token | Value | Use |
|-------|-------|-----|
| `--ground` | `#0c1015` | page background |
| `--surface` | `#141a22` | panels, tiles |
| `--raised` | `#1b232d` | something on a panel: a chart, a gallery frame |
| `--line` / `--line-soft` | `#28313c` / `#222b35` | borders / row dividers |
| `--text` | `#edf1f5` | text |
| `--muted` | `#9ba8b8` | secondary text |
| `--dim` | `#8593a6` | labels, ages, notes (4.5:1 or more on every background above) |
| `--green` `--amber` `--blue` `--teal` `--red` `--violet` | | states (ok, warn, work, fail) and chart series |
| `--button` / `--button-line` | `#1c2530` / `#36414f` | a plain button's fill and border |
| `--accent` | `#ff5e8a` | Partyline's pink (`internal/theme` `partylineDark.Focus`): the focus ring, the current tab, the primary button, what needs you |
| `--font` | Inter, then the system's sans-serif | Inter is used only when installed; nothing is embedded |
| `--mono` | SF Mono, then the system's monospace | numbers, ids, repository names |

The card host page (`localpage/card/host.css`) is one inline document with its own policy, and the macOS card viewer's window draws it too (`card_viewer.go`); it cannot load `ui.css`, so it copies these tokens. `TestCardHostSharesTheTokens` fails when a copy differs.

The sign-in page (`web_signin.go`) is what a browser without the sign-in cookie gets on the watcher's page: the shell, a panel and the footer, styled by `ui.css` alone, with no script and nothing secret. It is a Go string rather than a file under `localpage/`, because it has no `ui.js` and no tabs. `/static/ui.css` is the one file served before the cookie, for it; API routes keep the one-line refusal.

## Components

| Component | Markup | When |
|-----------|--------|------|
| Shell | `<main class="shell">` holding the header, `.nav-row`, the page and `footer.page-footer` | every page |
| Page header | `header.page-header` > `div` (`.eyebrow`, `h1` with `span.title-dot`, `p.host-meta`) and `.header-tools` (`.freshness`) | every page; `.host-meta` is one line of figures |
| Nav tabs | `<div class="nav-row"><nav class="tabs" aria-label="Pages"></nav><div class="nav-tools">…</div></div>`, filled by `PL.nav(path)` | every page; add a page to `pages` in `ui.js` |
| Freshness | `div.freshness` > `span.status-dot` + `span`; `const fresh = PL.freshness()`, call `fresh()` after each load and `fresh.pause(text)` while the page holds its refresh (`fresh.pause("")` to resume) | a page that refreshes itself; never stop refreshing without saying so |
| Panel | `section.panel` > `.panel-header` (`.compact` in a side column; `h2`, `p`, a `.count`), `.panel-body`, `.panel-footer` | any group of content |
| Stat tiles | `.stats` > `.stat` (`.stat-label`, `.stat-value` with `.unit`, `.stat-note`); `button.stat` with `aria-pressed` to filter; `.accent`, `.zero` | a row of figures |
| Table | `table.table`; `th.n`/`td.n` for numbers, `.sub` under a cell's text, `tr.group` (`.accent`) for a group heading; wrap in `.scroll` when wide: a shadow at an edge shows there is more to scroll | rows of things |
| Tag | `PL.tag(text, kind)` → `span.tag.<kind>` | a word in a box: a count or a flag |
| Status | `PL.status(text, kind)` → `span.status.<kind>` (a dot and words) | a row's state |
| Chip | `PL.chip(name)` → `span.chip` with a colour swatch and `span.name` (a long name ends in …); `PL.swatches(names)` gives up to six names different colours | a repository |
| Button | `button.button`; `.primary` (pink, the one thing to do), `.danger` (cannot be undone), `.ghost`, `.small` | every action |
| Segmented control | `PL.segmented(box, [{value, label}], value, pick)` into `div.segmented` | one choice of a few |
| Field | `label.field` around a `select` or `.text-input`; `.fields` for a row; `.inline` for a label beside its control | forms and filters |
| Empty state | `PL.empty(title, text)` → `div.empty` | a list with nothing in it; say where things come from |
| Notice | `p#notice.notice` (`role="status"`), `PL.notice(text, kind)`; `""` hides it | something that stays until it is fixed: unreachable server, a refusal |
| Toast | `PL.toast(text, kind)` | a done action; gone after four seconds |
| Confirm dialog | `await PL.confirm({ title, body, ok, cancel, danger })` → `true`/`false`; Escape and the backdrop say no | before an action that is hard to undo |
| Code dialog | `await PL.codeConfirm({ title, body, code, ok, cancel, danger })` → what was typed, or `""` for Cancel, Escape or the backdrop; the code drawn large (`div.code-big`) over a `.text-input.code-input` | a decision the server confirms with a code it issued (a waiting loop, on the Loops board) |
| Choice dialog | `await PL.choose({ title, body, choices: [{ value, label, danger, primary }], cancel })` → the value, or `""` for Cancel, Escape or the backdrop | one of a few actions, each hard to undo (close a session, or take its folder out) |
| Pills | `PL.pills(box, [{value, label}], selected, toggle, { mono, remove })` into `div.pills`; each a `button.pill` with `aria-pressed`; `remove` gives each a × that calls it instead | several of a set (engines), or a list being built (models, folders) |
| Switch row | `PL.switchRow(name, sub, on, change, locked)` → `div.switch-row` with a `button.switch` (`role="switch"`, `aria-checked`), in a `div.switch-list`; a locked one is disabled | one on/off per item (an MCP server) |
| Definition list | `PL.kv([[term, value]])` → `dl.kv`; a value may be a node | a thing's settings, in a side panel |
| Plan steps | `ul.steps` > `li` with `PL.verb(action)` (`span.verb.restart`, `.close`, `.leave`) and the session; `li.where` heads a group | what a change will do to each session, before it is done |
| Decision box | `div.decide` (`h3`, `p`, `ul.steps`, `div.actions`) inside a panel | a plan shown in place with its buttons; the button still asks with `PL.confirm` |
| Choice list | `div.choices` > `label.choice` (a radio `input`, the text with `.sub`, a tag); `.off` dims one its rules refuse | pick one row of several, each with whether it can be picked |
| Completion | `PL.complete(input, ask, pick)`: `ask(text)` resolves to `[{ value, note }]`, drawn in `div.dropdown` (`role="listbox"`) under the input; ↑↓ marks one, Tab takes it, ⏎ and Escape close the list (⏎ stays the page's); it asks only after something is typed, never on focus | a path or a name typed with help |
| Banner | `div.banner` (`.fail`; `.plain` for a state that is not a warning) holding the text and `div.actions` | a refusal with its ways out (start what is allowed instead, edit the rules) |
| Phone strip | `div#phone-strip`, filled by `localpage/phonestrip.js` with one `div.banner.plain` per switch: "☎ Phone access for loops — Off · your phone sees nothing here" and its button | the top of the Loops page (loops, then chat: the web has no chat page) and the Jobs page; it reads `/api/phone` and changes through `/api/phone/switch`, which runs `ptln remote access on` or `off` (`phone_web.go`) and refuses a request passed on by a proxy |
| Danger panel | `section.panel.danger` with a `p` and the `.button.danger` | removing something |
| Local badge | `span.local-badge` | says the page stays on this machine |

`kind` is one of `ok`, `warn`, `fail`, `neutral`, `accent`, `work` (statuses only).

Requests: `PL.get(url, byTimer)` reads JSON; pass `true` for a page's own timer so an open tab does not keep the server up. `PL.post(url, body)` sends a change with the page's token and resolves to `{ ok, status, text }`.

## Gallery

```js
const g = PL.gallery(box, items, opts);
```

| Argument | Meaning |
|----------|---------|
| `items` | `[{ src, label, caption, alt, full }]`; `src` from the page's own origin (the policy allows `img-src 'self'` only) |
| `opts.slot(item, index, box)` | fills the area under the large view, once per item; the box is kept, so verdicts and notes survive moving between items; shown in single view only |
| `opts.overlay(item, index, box)` | fills a layer over the large image, once per item: where a drawing layer goes |
| `opts.hash` | `false` leaves the address alone |
| `opts.onChange(state)` | after every change |

It returns `select(i)`, `view("single" \| "grid" \| "compare")`, `compare(a, b)`, `state()`, `slot(i)` and `overlay(i)`.

| What a person does | Result |
|--------------------|--------|
| ← / → (focus not in a field), Prev / Next, a swipe on the large view | the item before or after |
| a thumbnail | that item |
| One / All / Compare | one large item; every item as a grid (a tile opens it); two side by side, each with its own picker |
| Open full size | the image alone, in a new tab |

The address keeps the state, one-based: `#item=3`, `#item=3&view=grid`, `#item=1&view=compare&with=4`.

## Boundary form controls

The create form puts Folder and its existing completion before Name (prefilled from the
selected folder, using the shared naming function). Limits starts collapsed, showing the engine, model and MCP policy.
`PL.collapse(button, content)` maintains `hidden` and `aria-expanded`; the native button
supports Enter and Space and stays in place when the section opens.

`PL.checkbox(label, checked, change, reason, key)` creates a native, labelled checkbox.
`PL.keepFocus(box)` returns a function that restores the active checkbox by its stable
key after a list redraw, so keyboard navigation continues in place.
A nonempty reason disables the control and shows the reason below its name. `.check-list`
and `.control-stack` wrap long ids and stack controls at phone widths. Disclosures use
`.collapse` and `.collapse-heading` in the shared stylesheet. Fieldset and legend styling
is scoped to `.control-stack` so other page fieldsets retain their existing appearance.
Pill wrapping is scoped to `.control-stack` and the `.pills.wrap` modifier.
Unavailable engines already in a legacy list keep their disabled checkbox and have a
separate removable rule pill; unrelated saves preserve them. Removable model rules use
`PL.pills` with its existing `remove` option; suffix and interior patterns remain literal
rules, never rewritten by an unrelated save.

Initial policy modes come from the shared constructor via `/api/boundaries` defaults.
Any engine and Any model are explicit policy choices. Unavailable engines show the shared
server reason. Model choices are grouped by allowed engine and loaded from
`/api/boundaries/models`. Add a model id and the optional “ids starting with…” checkbox
ask `/api/boundaries/picker` to validate the candidate and compute the default dropdown
with the shared Go model functions and server-cached engine catalogs; catalogs are never
uploaded by the picker. Pattern-covered checkboxes show the covering rule and direct removal
to its rule chip. The page performs no wildcard matching. Empty restricted engine or model
lists cannot be saved. Catalog loading and failure have separate states, with a Retry button
for failures. Picker failures preserve the selected default and its dropdown option; only a
successful response can establish that the rules exclude it. Unrelated redraws do not refresh
the picker. Folder suggestions follow folder changes until Name is edited manually.
Accepting a folder immediately updates the selected folder, MCP offers, and plan. Replacing
it clears the previous automatic name; failed name lookups show a notice asking for a name.

MCP choices are None besides Partyline, Only these, and Not limited. Only these shows the
shared switches, locks Partyline on, and explains that a chosen server is withheld outside.
Allow all asks in `PL.confirm` before selecting Not limited. An edit with an empty rule
shows the shared repair suggestion; confirmation sends the chosen rule to
`/api/boundaries/repair`. It checks that same rule again through the shared repair action,
including under its write lock. Repair reloads the form.
Create still plans first and submits each returned folder plan id. Modes travel separately
from lists; legacy literal `any` model ids stay in a list.

## Browser verification

`node localpage/_boundaryform.browser.cjs <output-directory>` uses installed Chrome
(or the `CHROME` executable) headlessly, with fixture API responses and the real local
page scripts and shared styles. It captures create collapsed, Limits unrestricted,
Limits restricted with a preserved pattern, blocked edit, and a 390px phone view.
It also checks horizontal overflow, disabled engine reasons, and checkbox focus after
redraw. Chrome exits before its temporary profile is removed; screenshots remain in the
requested output directory. API tests separately exercise the real policy functions and plan guard.
The harness requires permission to launch a headless browser in restricted environments.
Set `CHROME` when running `node --test localpage/` to include the full browser harness
as an automated test. Without `CHROME`, that test explicitly skips and browser checks
remain manual. The fixture returns a plan for the selected folder, and capture waits for
that folder to appear in the plan. Inspect all five PNGs after capture. The shared
`.pills.wrap` modifier lets long pill labels wrap within their container.

## Tests

`node --test localpage/` runs the page and card tests. On Node 24, the directory
resolves through `package.json` to `_tests.cjs`, which discovers the same test files
recursively. The asset-only Go embed patterns exclude `_tests.cjs`, test files, and `package.json`.
`TestLocalPageEmbedsEveryProductionAsset` checks the disk tree against the embed so a
new production asset type cannot silently disappear from the served files.
Folder completion passes `pick(value, method)`: a pointer selection accepts the folder;
Tab keeps the path in the input for deeper completion. Empty model catalogs offer Retry,
which refreshes a completed empty cache entry without discarding successful catalogs.

| Test | Checks |
|------|--------|
| `TestCardHostSharesTheTokens` | each token `card/host.css` copies has `ui.css`'s value; the gallery scrolls only its strip |
| `TestLocalPagesShareOneShell` | each page loads `ui.css` and `ui.js`, has the shell, nothing inline, no browser dialogs |
| `TestWebSignInPage` | the sign-in page on `/` and `/board` without the cookie: 403, the policy, the ways in, no script; only `ui.css` served before the cookie |
| `TestLocalPageScripts` | runs `node --test` on `localpage/_*.test.js` (skipped without node) |
| `TestUsageWebServesOnlyLocally` | nothing refers outside the page; the access rules |
| `TestBoardPageFields` | the Loops board's fields in `/api/board` |
| `TestLoopsWaiting*`, `TestLoopsDecide*` | `/api/loops/waiting` gives the approval popup's own screens (`gateScreenFor`); `/api/loops/code` and `/api/loops/decide` refuse a view-only sign-in, the relay and a phone, take a fresh single-use code per decision, count wrong codes toward the popup's lockout, and call the popup's decision functions with method `web` |
| `TestWebSignInMintedBelowAnEngineIsViewOnly` | a sign-in link minted below an engine signs in to view only; ctrl-\ W's link may decide |
| `TestPhoneWeb*` | the phone strip's API: each switch turned on and off through `ptln remote access`, a request with a forwarding header, from another address or from a view-only sign-in refused; `_phonestrip.test.js` draws the strip in both states |
| `TestBoundaryWeb*` | the Boundaries page's API: every route keeps the access rules, refusals come back in the shared functions' words, a stale plan is answered with the new one and nothing is done, inputs are checked, folder completion stays in the home folder |

## Show mockups

For a choice between two interfaces, send the following as the arguments to the Show tool. The preview uses local components and accepts no supplied script. Controls only change the example. Feedback can name a specific component and is submitted with the selected variant. Reuse the preview ID in the same session for a revision. Text, diffs, tables and charts also work as standalone previews.

```json
{
  "kind": "comparison",
  "title": "Report delivery",
  "preview_id": "report-delivery",
  "wants_approval": true,
  "variants": [
    {"label": "Compact", "body": "One daily report", "blocks": [
      {"kind": "heading", "label": "Daily summary"},
      {"kind": "toggle", "label": "Send on weekdays"},
      {"kind": "button", "label": "Preview", "value": "Next report on Monday at 9 am"}
    ]},
    {"label": "Detailed", "body": "Review the schedule before sending", "blocks": [
      {"kind": "metric", "label": "Recipients", "value": "8"},
      {"kind": "disclosure", "label": "Schedule", "value": "Monday to Friday at 9 am"},
      {"kind": "text", "label": "Includes jobs that need attention."}
    ]}
  ]
}
```
