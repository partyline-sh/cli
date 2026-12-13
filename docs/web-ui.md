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
- Dark only.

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
| Choice dialog | `await PL.choose({ title, body, choices: [{ value, label, danger, primary }], cancel })` → the value, or `""` for Cancel, Escape or the backdrop | one of a few actions, each hard to undo (close a session, or take its folder out) |
| Pills | `PL.pills(box, [{value, label}], selected, toggle, { mono, remove })` into `div.pills`; each a `button.pill` with `aria-pressed`; `remove` gives each a × that calls it instead | several of a set (engines), or a list being built (models, folders) |
| Switch row | `PL.switchRow(name, sub, on, change, locked)` → `div.switch-row` with a `button.switch` (`role="switch"`, `aria-checked`), in a `div.switch-list`; a locked one is disabled | one on/off per item (an MCP server) |
| Definition list | `PL.kv([[term, value]])` → `dl.kv`; a value may be a node | a thing's settings, in a side panel |
| Plan steps | `ul.steps` > `li` with `PL.verb(action)` (`span.verb.restart`, `.close`, `.leave`) and the session; `li.where` heads a group | what a change will do to each session, before it is done |
| Decision box | `div.decide` (`h3`, `p`, `ul.steps`, `div.actions`) inside a panel | a plan shown in place with its buttons; the button still asks with `PL.confirm` |
| Choice list | `div.choices` > `label.choice` (a radio `input`, the text with `.sub`, a tag); `.off` dims one its rules refuse | pick one row of several, each with whether it can be picked |
| Completion | `PL.complete(input, ask, pick)`: `ask(text)` resolves to `[{ value, note }]`, drawn in `div.dropdown` (`role="listbox"`) under the input; ↑↓ marks one, Tab takes it, ⏎ and Escape close the list (⏎ stays the page's); it asks only after something is typed, never on focus | a path or a name typed with help |
| Banner | `div.banner` (`.fail`) holding the text and `div.actions` | a refusal with its ways out (start what is allowed instead, edit the rules) |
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

## Tests

| Test | Checks |
|------|--------|
| `TestCardHostSharesTheTokens` | each token `card/host.css` copies has `ui.css`'s value; the gallery scrolls only its strip |
| `TestLocalPagesShareOneShell` | each page loads `ui.css` and `ui.js`, has the shell, nothing inline, no browser dialogs |
| `TestWebSignInPage` | the sign-in page on `/` and `/board` without the cookie: 403, the policy, the ways in, no script; only `ui.css` served before the cookie |
| `TestLocalPageScripts` | runs `node --test` on `localpage/_*.test.js` (skipped without node) |
| `TestUsageWebServesOnlyLocally` | nothing refers outside the page; the access rules |
| `TestBoardPageFields` | the Loops board's fields in `/api/board` |
| `TestBoundaryWeb*` | the Boundaries page's API: every route keeps the access rules, refusals come back in the shared functions' words, a stale plan is answered with the new one and nothing is done, inputs are checked, folder completion stays in the home folder |
