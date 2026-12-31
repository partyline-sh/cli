(function (C) {
  "use strict";

  const { el, details, asList, time, badge, action } = C;
  const svgNS = document.getElementById("control-svg-seed").namespaceURI;
  const statusName = { pending: "Needs a decision", answered: "Answered", expired: "Expired", reference: "Preview" };

  function table(columns, rows) {
    let sortBy = -1;
    let direction = 1;
    const body = el("tbody");
    const headers = [];
    function paint() {
      const shown = rows.slice();
      if (sortBy >= 0) shown.sort((a, b) => direction * String(a[sortBy] ?? "").localeCompare(String(b[sortBy] ?? ""), undefined, { numeric: true }));
      body.replaceChildren(...shown.map((row) => el("tr", {},
        ...columns.map((_, i) => el("td", { text: row[i] ?? "—" })))));
    }
    columns.forEach((name, i) => {
      const button = action(name, () => {
        direction = sortBy === i ? -direction : 1;
        sortBy = i;
        headers.forEach((cell) => cell.removeAttribute("aria-sort"));
        headers[i].setAttribute("aria-sort", direction === 1 ? "ascending" : "descending");
        paint();
      }, "sort-button");
      headers.push(el("th", { scope: "col" }, button));
    });
    paint();
    return el("div", { class: "scroll" }, el("table", { class: "table preview-table" },
      el("thead", {}, el("tr", {}, ...headers)), body));
  }

  function svg(name, attrs, text) {
    const node = document.createElementNS(svgNS, name);
    for (const [key, value] of Object.entries(attrs)) node.setAttribute(key, value);
    if (text !== undefined) node.textContent = text;
    return node;
  }

  function chart(data) {
    const labels = asList(data.labels);
    const series = asList(data.series);
    const values = series.flatMap((s) => asList(s.values)).filter(Number.isFinite);
    if (!labels.length || !values.length) return PL.empty("Chart values unavailable");
    const maxMagnitude = Math.max(1, ...values.map(Math.abs));
    const scaled = values.map((value) => value / maxMagnitude);
    const bars = data.type === "bar";
    let min = Math.min(...scaled);
    let max = Math.max(...scaled);
    if (bars) { min = Math.min(0, min); max = Math.max(0, max); }
    const span = max - min;
    const y = (value) => span ? 180 - 160 * ((value / maxMagnitude - min) / span) : 100;
    const baseline = bars ? y(0) : 180;
    const x = (i) => bars ? 30 + (i + 0.5) * 540 / labels.length : 30 + i * 540 / Math.max(1, labels.length - 1);
    const root = svg("svg", { viewBox: "0 0 600 215", role: "img", "aria-label": data.title || "Chart" });
    const number = new Intl.NumberFormat(undefined, { maximumSignificantDigits: 3, notation: "compact" });
    root.append(svg("line", { x1: 30, y1: baseline, x2: 570, y2: baseline }));
    root.append(svg("text", { x: 8, y: 19 }, number.format(max * maxMagnitude)));
    if (span) root.append(svg("text", { x: 8, y: 184 }, number.format(min * maxMagnitude)));
    root.append(svg("text", { x: 30, y: 202 }, labels[0]));
    if (labels.length > 1) root.append(svg("text", { x: 570, y: 202, "text-anchor": "end" }, labels.at(-1)));
    series.forEach((s, j) => {
      const points = [];
      const width = 440 / (series.length * labels.length);
      asList(s.values).slice(0, labels.length).forEach((value, i) => {
        if (!Number.isFinite(value)) return;
        const position = y(value);
        if (bars) {
          const bar = svg("rect", {
            class: "plot-series plot-" + j, x: x(i) + (j - series.length / 2) * width,
            y: Math.min(position, baseline), width: Math.max(1, width - 2), height: Math.abs(position - baseline),
          });
          bar.append(svg("title", {}, labels[i] + " · " + s.name + " · " + value));
          root.append(bar);
        } else {
          points.push(x(i) + "," + position);
        }
      });
      if (points.length === 1) {
        const [cx, cy] = points[0].split(",");
        root.append(svg("circle", { cx, cy, r: 3, class: "plot-series plot-" + j }));
      } else if (points.length > 1) {
        root.append(svg("polyline", { points: points.join(" "), class: "plot-series plot-" + j }));
      }
    });
    const columns = ["Label", ...series.map((s) => s.name)];
    const rows = labels.map((name, i) => [name, ...series.map((s) => s.values?.[i])]);
    return el("figure", { class: "preview-figure" },
      el("figcaption", { text: data.title }),
      root,
      el("ul", { class: "plot-legend", "aria-label": "Series" }, ...series.map((s, i) =>
        el("li", {}, el("span", { class: "plot-series plot-" + i, "aria-hidden": "true" }), s.name))),
      el("details", { class: "chart-values" }, el("summary", { text: "Show exact values" }), table(columns, rows)));
  }

  function mockup(variant) {
    const blocks = asList(variant.blocks);
    if (!blocks.length) return null;
    const result = el("p", { class: "record-note", role: "status" });
    const body = el("div", {class:"mockup", "aria-label":variant.label},
      el("small", {text:"Interactive preview · Changes stay here"}));
    function show(text) {
      result.textContent = text;
      body.setAttribute("data-draft","true");
    }
    for (const block of blocks) {
      const {kind, label, value} = block;
      if (kind === "heading") body.append(el("h4", {text:label}));
      if (kind === "text") body.append(el("p", {text:label}));
      if (kind === "metric") body.append(el("div", {class:"mockup-metric"}, el("small",{text:label}), el("strong",{text:value})));
      if (kind === "button") body.append(action(label, () => show(value), "primary"));
      if (kind === "toggle") {
        const input = el("input",{type:"checkbox"});
        input.addEventListener("change", () => show(label + (input.checked ? " on" : " off")));
        body.append(el("label", {class:"decision-option"}, input, label));
      }
      if (kind === "disclosure") body.append(el("details",{},el("summary",{text:label}),el("p",{text:value})));
    }
    body.append(result, action("Reset preview", () => body.replaceWith(mockup(variant))));
    return body;
  }

  function renderContent(item) {
    if (item.chart) return chart(item.chart);
    if (item.table) return table(asList(item.table.columns), asList(item.table.rows));
    if (item.kind === "image" && C.localHref(item.image_url)) {
      return el("img", { class: "preview-image", src: item.image_url, alt: item.body || item.title || "Session preview", loading: "lazy" });
    }
    if (asList(item.variants).length) {
      return el("div", { class: "variant-grid" }, ...item.variants.map((v) =>
        el("section", { class: "variant" }, el("h3", { text: v.label }), el("p", { class: "preview-text", text: v.body }), mockup(v))));
    }
    return item.body ? el("p", { class: "preview-text", text: item.body })
      : item.kind === "choices" ? null : PL.empty("No web preview available");
  }

  function responseForm(item) {
    if (item.status === "answered") return C.fields([["Response", item.option], ["Comment", item.comment]]);
    if (item.status !== "pending" || !asList(item.options).length) return null;
    const group = el("fieldset", { class: "decision-options" },
      el("legend", { text: "Choose a response" }), ...item.options.map((option, i) => el("label", { class: "decision-option" },
        el("input", { type: "radio", name: "response", value: option, required: i === 0 }), option)));
    const comment = el("textarea", { name: "comment", rows: 3, maxlength: 2000 });
    const targets = asList(item.variants).flatMap(v => asList(v.blocks).map((b,i) => v.label + " · " + (i+1) + " · " + b.label));
    const target = targets.length ? el("select", {name:"target"}, el("option",{value:"",text:"Whole preview"}),
      ...targets.map(text => el("option",{value:text,text}))) : null;
    const submit = el("button", { class: "button primary", type: "submit", text: "Send response" });
    const form = el("form", { class: "preview-response" }, group, target ? el("label",{class:"control-field"}, "Feedback on", target) : null, el("label", { class: "control-field" }, "Comment (optional)", comment),
      el("div", { class: "control-actions" }, submit));
    form.addEventListener("input", () => {
      form.toggleAttribute("data-draft", Boolean(form.elements.response.value || comment.value || target?.value));
    });
    form.addEventListener("submit", async (event) => {
      event.preventDefault();
      const option = form.elements.response.value;
      if (!option) return;
      submit.disabled = true;
      try {
        await C.post("/api/previews/respond", { id: item.id, revision: item.revision, option, comment: (target?.value ? "[" + target.value + "] "+ "\n" : "") + comment.value });
        PL.toast("Response accepted.");
        await C.refresh(false, true);
      } catch (err) {
        if (err.status === 409) {
          group.disabled = true;
          PL.notice("This preview changed or was already answered. Refresh to review its current revision.", "fail");
          return;
        }
        C.failure(err);
      } finally { submit.disabled = group.disabled; }
    });
    return form;
  }

  function preview(item, expanded) {
    const status = statusName[item.status] || C.label(item.status);
    const record = details(item.title || "Untitled preview", el("span", { class: "record-highlights" },
      el("span", { class: "record-host" }, time(item.created_at)), PL.tag(status, C.tone(item.status))),
    C.fields([["Session", item.session], ["Revision", item.revision]]),
    item.session && !C.params.get("session") ? C.link("/previews?session=" + encodeURIComponent(item.session), "View session history") : null,
    renderContent(item), responseForm(item));
    if (item.id) record.setAttribute("data-record", "preview:" + item.id);
    if (expanded) record.open = true;
    return record;
  }

  C.previews = {
    render(data) {
      const records = asList(data.previews);
      const session = C.params.get("session");
      const selected = C.params.get("preview");
      const visible = records.filter((item) => !session || item.session === session);
      const pending = visible.filter((item) => item.status === "pending");
      const history = visible.filter((item) => item.status !== "pending");
      const render = (item) => preview(item, item.id === selected);
      return el("div", { class: "control-stack" },
        session ? C.link("/previews", "Show all sessions") : null,
        C.listPanel("Needs a decision", pending.map(render), "No decisions waiting"),
        C.listPanel("Preview history", history.map(render), "No previews yet"));
    },
  };
})(Control);
