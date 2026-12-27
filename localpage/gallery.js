// The gallery: several images (mockups, screenshots, drawings) shown one at a time with a strip
// of thumbnails, as a grid, or two side by side. docs/web-ui.md has its API. It needs ui.js
// loaded first. The part without a DOM (where the hash points, which item is next) also loads
// under Node, for _ui.test.js.
(function (root) {
  "use strict";

  const views = ["single", "grid", "compare"];

  // clamp keeps an index inside a list of n items.
  function clamp(i, n) { return n ? Math.min(Math.max(Math.round(Number(i) || 0), 0), n - 1) : 0; }

  // parseHash reads "#item=3&view=compare&with=5" (one-based, as a person reads them) into
  // zero-based indexes; what is missing or wrong falls back to the first item, single view.
  function parseHash(hash, n) {
    const q = new URLSearchParams(String(hash || "").replace(/^#/, ""));
    const i = clamp(Number(q.get("item")) - 1, n);
    const view = views.includes(q.get("view")) ? q.get("view") : "single";
    let other = q.has("with") ? clamp(Number(q.get("with")) - 1, n) : clamp(i + 1, n);
    if (other === i && n > 1) other = i === 0 ? 1 : i - 1;
    return { index: i, view: view, other: other };
  }

  function formatHash(s) {
    let h = "#item=" + (s.index + 1);
    if (s.view !== "single") h += "&view=" + s.view;
    if (s.view === "compare") h += "&with=" + (s.other + 1);
    return h;
  }

  const pure = { clamp: clamp, parseHash: parseHash, formatHash: formatHash, views: views };
  if (typeof document === "undefined") {
    if (typeof module === "object" && module.exports) module.exports = pure;
    return;
  }

  const { el } = root.PL;
  const fields = new Set(["INPUT", "TEXTAREA", "SELECT"]);
  const editable = (t) => t && (t.isContentEditable || fields.has(t.tagName));

  // gallery draws items into box. items: [{ src, label, caption, alt, full }]. opts:
  //   slot(item, index, box)     fills the area under the large view for one item, once; the box
  //                              is kept, so what a person typed there stays (verdicts, a note).
  //   overlay(item, index, box)  fills a layer laid over the large image, once (a drawing layer).
  //   hash                       false to leave the address alone; otherwise the state is in it.
  //   onChange(state)            called after every change of item or view.
  // It returns { select(i), view(name), compare(a, b), state(), slot(i), overlay(i) }.
  function gallery(box, items, opts) {
    opts = opts || {};
    const n = items.length;
    let s = opts.hash === false ? { index: 0, view: "single", other: clamp(1, n) } : parseHash(location.hash, n);
    const slots = [], overlays = [];
    const made = (list, i, fill) => {
      if (!list[i]) {
        list[i] = el("div");
        if (fill) fill(items[i], i, list[i]);
      }
      return list[i];
    };
    const slotOf = (i) => made(slots, i, opts.slot);
    const overlayOf = (i) => made(overlays, i, opts.overlay);

    const modes = el("div", { class: "segmented", role: "group", "aria-label": "View" });
    const counter = el("span", { class: "gallery-counter", "aria-live": "polite" });
    const prev = el("button", { type: "button", class: "button small", "aria-label": "Previous", text: "← Prev" });
    const next = el("button", { type: "button", class: "button small", "aria-label": "Next", text: "Next →" });
    const full = el("a", { class: "button small ghost", target: "_blank", rel: "noopener", text: "Open full size" });
    const stage = el("div", { class: "gallery-stage" });
    const slotBox = el("div", { class: "gallery-slot" });
    const strip = el("div", { class: "gallery-strip", role: "listbox", "aria-label": "Items", tabindex: "-1" });
    box.classList.add("gallery");
    box.replaceChildren(el("div", { class: "gallery-bar" }, modes, el("div", { class: "gallery-nav" }, counter, prev, next, full)), stage, slotBox, strip);

    const thumbs = items.map((it, i) => {
      const t = el("button", { type: "button", class: "gallery-thumb", role: "option", title: it.label || "" },
        el("img", { src: it.src, alt: "", loading: "lazy", draggable: "false" }), el("span", { text: it.label || String(i + 1) }));
      t.addEventListener("click", () => set({ index: i, view: s.view === "grid" ? "single" : s.view }));
      return t;
    });
    strip.append(...thumbs);

    function figure(i, picker) {
      const it = items[i];
      const frame = el("div", { class: "gallery-frame" }, el("img", { src: it.src, alt: it.alt || it.label || "" }));
      if (opts.overlay && !picker) frame.append(el("div", { class: "gallery-overlay" }, overlayOf(i)));
      let head = null;
      if (picker) {
        const sel = el("select", { "aria-label": picker.label });
        items.forEach((o, j) => sel.append(el("option", { value: String(j), text: (j + 1) + ". " + (o.label || "") })));
        sel.value = String(i);
        sel.addEventListener("change", () => picker.pick(Number(sel.value)));
        head = el("div", { class: "gallery-pick" }, sel);
      }
      return el("figure", { class: "gallery-figure" }, head, frame,
        el("figcaption", {}, el("strong", { text: it.label || "" }), it.caption ? el("span", { text: it.caption }) : null));
    }

    function draw() {
      box.dataset.view = s.view;
      PL.segmented(modes, [{ value: "single", label: "One" }, { value: "grid", label: "All" }, { value: "compare", label: "Compare" }].filter((m) => m.value !== "compare" || n > 1),
        s.view, (v) => set({ view: v }));
      counter.textContent = (s.index + 1) + " of " + n;
      prev.disabled = s.index === 0;
      next.disabled = s.index >= n - 1;
      full.href = items[s.index].full || items[s.index].src;
      thumbs.forEach((t, i) => {
        t.setAttribute("aria-selected", String(i === s.index || (s.view === "compare" && i === s.other)));
        t.tabIndex = i === s.index ? 0 : -1;
      });
      if (s.view === "grid") {
        stage.replaceChildren(el("div", { class: "gallery-grid" }, ...items.map((it, i) => {
          const b = el("button", { type: "button", class: "gallery-tile", "aria-current": i === s.index ? "true" : null },
            el("img", { src: it.src, alt: "", loading: "lazy" }), el("span", { class: "gallery-tile-label" }, el("span", { class: "count", text: String(i + 1) }), " ", it.label || ""));
          b.addEventListener("click", () => set({ index: i, view: "single" }));
          return b;
        })));
      } else if (s.view === "compare") {
        stage.replaceChildren(el("div", { class: "gallery-compare" },
          figure(s.index, { label: "Left", pick: (j) => set({ index: j, other: j === s.other ? s.index : s.other }) }),
          figure(s.other, { label: "Right", pick: (j) => set({ other: j === s.index ? s.other : j }) })));
      } else {
        stage.replaceChildren(figure(s.index));
      }
      // An item's slot shows with that item alone: in a grid or a comparison it would be unclear
      // which item it answers.
      slotBox.replaceChildren(...(opts.slot && s.view === "single" ? [slotOf(s.index)] : []));
      slotBox.hidden = !opts.slot || s.view !== "single";
      reveal(thumbs[s.index]);
    }

    // reveal scrolls the strip, and only the strip, sideways until thumbnail t is in view; the page
    // stays where it is (the browser's own scroll-into-view would move it too).
    function reveal(t) {
      if (!t) return;
      const box = strip.getBoundingClientRect(), r = t.getBoundingClientRect();
      if (r.left < box.left) strip.scrollLeft -= box.left - r.left + 8;
      else if (r.right > box.right) strip.scrollLeft += r.right - box.right + 8;
    }

    function set(change) {
      const was = formatHash(s);
      s = Object.assign({}, s, change);
      s.index = clamp(s.index, n);
      s.other = clamp(s.other, n);
      if (s.view === "compare" && s.other === s.index && n > 1) s.other = s.index === n - 1 ? s.index - 1 : s.index + 1;
      draw();
      const now = formatHash(s);
      if (opts.hash !== false && now !== was) history.replaceState(null, "", now);
      if (opts.onChange) opts.onChange(Object.assign({}, s));
    }

    prev.addEventListener("click", () => set({ index: s.index - 1 }));
    next.addEventListener("click", () => set({ index: s.index + 1 }));
    document.addEventListener("keydown", (e) => {
      if (e.defaultPrevented || e.altKey || e.ctrlKey || e.metaKey || editable(e.target) || document.querySelector("dialog[open]")) return;
      if (e.key === "ArrowLeft" && s.index > 0) { e.preventDefault(); set({ index: s.index - 1 }); }
      if (e.key === "ArrowRight" && s.index < n - 1) { e.preventDefault(); set({ index: s.index + 1 }); }
    });
    if (opts.hash !== false) window.addEventListener("hashchange", () => set(parseHash(location.hash, n)));
    // A swipe on the large view: left for the next item, right for the one before.
    let x0 = null;
    stage.addEventListener("pointerdown", (e) => { if (s.view === "single") x0 = e.clientX; });
    stage.addEventListener("pointerup", (e) => {
      if (x0 === null) return;
      const dx = e.clientX - x0;
      x0 = null;
      if (Math.abs(dx) > 50) set({ index: s.index + (dx < 0 ? 1 : -1) });
    });

    draw();
    return {
      select: (i) => set({ index: i }),
      view: (v) => set({ view: views.includes(v) ? v : "single" }),
      compare: (a, b) => set({ view: "compare", index: a, other: b }),
      state: () => Object.assign({}, s),
      slot: slotOf,
      overlay: overlayOf,
    };
  }

  root.PL.gallery = gallery;
  Object.assign(root.PL.gallery, pure);
})(typeof globalThis !== "undefined" ? globalThis : this);
