# Cards

A card is a small web page an agent puts in front of the person through the `show` and `ask`
tools: a wireframe they can click through, a question with real form controls, a chart of
something just measured. The agent writes it as an HTML fragment with inline style and script.
It runs sealed, with no network, and can only talk back through buttons Partyline draws. Its
scripts run only in the macOS viewer: write every card so it still makes sense without them.

## Which to use

| The person needs to see | Use | Why |
|---|---|---|
| A styled, real-looking design | an image (`show` kind `image`), or their own app (`show` kind `app`) | The look has to come from their code and design system. |
| Interaction, flow, wireframes | a card | The point is structure and behaviour. Plain is correct. |
| Data | a card | Draw the chart or table yourself. Prefer inline SVG or an HTML table: they need no script. |
| A question with more than a few fixed choices | a card with form fields and actions (`ask` kind `card`) | The answer comes back to you. |

Do not style a card to look finished. Partyline gives every card one small neutral stylesheet
(system fonts, spacing, legible form controls and tables, light and dark) so it reads as a sketch.
A card dressed up as a final design gets reviewed as one. For the real look, show an image or
the running app.

## The card

`show` with kind `card`, or `ask` with kind `card`, takes a `card` object:

| Field | Meaning |
|---|---|
| `title` | Shown above the card. |
| `body` | An HTML fragment, at most 256 KiB. Inline `<style>` and inline `<script>` are allowed; scripts run only in the macOS viewer. |
| `actions` | Buttons Partyline draws outside the card: `id`, `label`, and optionally `default` or `danger`. At most six. |
| `id` | Optional. Send a card with the same `id` again to replace the open card in place. |
| `width` | Optional width in CSS pixels, 320 to 1600. The default is 720. |

With no actions a card is a note: `show` returns at once and nothing comes back. With actions the
call waits and returns the action the person pressed and the card's answers, as
`{"action": "...", "answers": {...}}`. `ask` needs at least one action.

## The seal: never rely on the network

- No request of any kind leaves a card: no fetch, no images, fonts, scripts or stylesheets by
  address. Images are `data:` URIs. Put everything the card needs inside `body`.
- Scripts run only in the macOS viewer, and there only the inline scripts present when the card
  arrives. A script with `src`, a script added later, and inline handlers such as
  `onclick="..."` never run. Attach handlers with `addEventListener` from an inline script.
- In a browser (Linux, a Mac without the viewer, or a card written to a file) the card's scripts
  are left out, and the result says "Shown in a browser: the card's scripts were not run." A
  browser's own rules leave gaps a script could use to reach the network, so there the scripts
  go, not the seal. Form controls, the markers and the answers still work there. Write the
  question so it makes sense without script, and draw a static chart as inline SVG.
- Links, forms and redirects go nowhere. A card cannot open a window, read a file, or press its
  own actions. `<meta http-equiv="refresh">`, `<base>` and `<link>` elements, `srcdoc`
  attributes, the `src` of an `<iframe>`, and the address of a link (`<a>`, `<area>`) are
  removed. A link to a `#fragment` of the card stays.
- There is no storage. Keep state in script variables.

## Answers

When the person presses an action, the answers are the named form controls as they stand
(`<input name>`, `<select name>`, `<textarea name>`, with the usual rules: an unchecked box or
radio is absent, a disabled control is absent), plus anything a script registered with the one
bridge call (in the macOS viewer, where scripts run):

```js
card.setAnswer("sort", "slowest first");
```

Values are strings, at most 8192 characters each, at most 64 names. Several checked boxes with one
name come back joined by newlines.

## Markers

Plain attributes on a form control (or on an `<option>`):

| Attribute | Effect |
|---|---|
| `data-card-recommended` | Marks the option you recommend. |
| `data-card-current` | Marks what is in place today. |
| `data-card-write-in` | An "other" option: choosing it reveals a text field, and what is typed there becomes the answer. |

## Updating a card

Send a card with the `id` of a card that is still open and it replaces that card in the same
window. Answers the person already gave are put back into every control whose `name` still exists.
The call that was waiting on the replaced card returns `{"status": "replaced"}`.

## The running app, and screenshots

`show` with kind `app` and a `url` opens the person's own app where it runs on this machine. Only
`http://127.0.0.1:<port>`, `http://localhost:<port>` and `http://[::1]:<port>` are accepted. In the
macOS viewer every request to any other host is blocked. Without the viewer the app opens in the
default browser, which does not confine it, and the result says so.

`show` takes `screenshot` (`width`, and optionally `height` and `scheme`, `light` or `dark`) for a
card or an app. On macOS the result carries the path of a PNG of the window, so you can look at
what you drew. Elsewhere the result says screenshots are not available.

## Where a card appears

On macOS, in the Partyline viewer window. Elsewhere, in the default browser, served from this
machine only, without the card's scripts. Where no window can be opened (SSH without forwarding, a headless machine), `show`
writes the card to a file and returns its path, and a card with actions is asked in the terminal
panel: its title, what its fields would have asked, and its actions. The fields themselves are not
collected there, and the result says so. Every result names where the card was shown.

## Examples

A wireframe with a pick. Radios choose the variant, and the notes come back with it.

```json
{"kind": "card", "card": {
  "title": "Pricing page: which layout?",
  "actions": [{"id": "use", "label": "Use this layout", "default": true}, {"id": "neither", "label": "Neither"}],
  "body": "<div class=row><div class=box><b>A</b><p>Three plans side by side</p></div><div class=box><b>B</b><p>One plan, a slider for seats</p></div></div><label><input type=radio name=layout value=a checked> A</label><label><input type=radio name=layout value=b> B</label><label>Notes <textarea name=notes></textarea></label>"
}}
```

A trade-off question, with a recommendation and a write-in.

```json
{"kind": "card", "question": "How should the migration run?", "card": {
  "title": "How should the migration run?",
  "actions": [{"id": "go", "label": "Go ahead", "default": true}, {"id": "wait", "label": "Not yet"}],
  "body": "<fieldset><legend>Order</legend><label><input type=radio name=order value=expand checked data-card-recommended> Expand, backfill, contract: no downtime, three deploys</label><label><input type=radio name=order value=lock data-card-current> Lock the table: one deploy, about four minutes of downtime</label><label><input type=radio name=order value=other data-card-write-in> Something else</label></fieldset>"
}}
```

A chart, drawn as inline SVG.

```json
{"kind": "card", "card": {
  "title": "Test timings",
  "body": "<svg viewBox='0 0 300 70' width=300 role=img aria-label='Test timings in seconds'><g font-size=10 fill=currentColor><rect x=60 y=6 width=220 height=14 /><text x=0 y=17>api 44s</text><rect x=60 y=28 width=90 height=14 /><text x=0 y=39>web 18s</text><rect x=60 y=50 width=35 height=14 /><text x=0 y=61>cli 7s</text></g></svg>"
}}
```

The first and third go to `show`, the second to `ask`.

## Credit

The card format follows the ideas of the MIT-licensed Infinitary cards (an HTML body, marked fields, host-drawn buttons that send, update by id), with Partyline's own smaller renderer.
