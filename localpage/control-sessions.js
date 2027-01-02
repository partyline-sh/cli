// What sessions started: /sessions lists each open session's processes and containers with a Stop
// each and Stop all; /sessions/left is what closed sessions left running, ticked to stop, and what
// was started before tracking, unticked. A stop posts the identity the page was shown (pid and
// start time, or the container ID) and the server checks it again before any signal.
(function (C) {
  "use strict";

  const { el, asList, action } = C;
  const expanded = new Set(); // session ids shown open, kept across refreshes
  const BEFORE_SHOWN = 10;
  let showAllBefore = false;

  function count(n, one, many) { return n + " " + (n === 1 ? one : many); }
  function isContainer(e) { return Boolean(e.container); }
  function processes(entries) { return entries.filter((e) => !isContainer(e)); }
  function containers(entries) { return entries.filter(isContainer); }
  function memory(entries) { return processes(entries).reduce((sum, e) => sum + (e.mem_mb || 0), 0); }
  function matched(e) { return e.match === "matched by folder" || e.match === "matched by compose"; }
  function identity(e) { return isContainer(e) ? { container: e.container } : { pid: e.pid, start: e.start }; }
  function ports(entries) {
    return [...new Set(entries.flatMap((e) => asList(e.ports)))].sort((a, b) => a - b).map((p) => ":" + p).join(" ");
  }

  function running(entries) {
    const parts = [count(processes(entries).length, "process", "processes")];
    const n = containers(entries).length;
    if (n) parts.push(count(n, "container", "containers"));
    const open = ports(entries);
    return parts.join(" · ") + (open ? " · " + open : "");
  }

  function upFor(e) {
    const at = C.millis(e.start || e.created || "");
    return at === null ? "—" : PL.ago(Date.now() - at);
  }

  function command(e) {
    const what = isContainer(e) ? [e.name, e.image].filter(Boolean).join(" ") : e.command || "";
    const notes = [];
    if (e.dir) notes.push(e.dir);
    if (e.detached) notes.push("detached");
    if (matched(e)) notes.push(e.match);
    return el("span", {}, what, notes.length ? el("div", { class: "sub", text: notes.join(" · ") }) : null);
  }

  function describe(e) {
    return isContainer(e) ? "⧉ " + (e.name || e.container.slice(0, 12)) : e.pid + " " + (e.command || "").split(" ")[0];
  }

  // stopLabel is the left page's button: what is ticked, and the memory it frees.
  function stopLabel(entries) {
    const procs = processes(entries).length;
    const boxes = containers(entries).length;
    let text = "Stop " + (procs + boxes) + " selected · frees " + memory(entries) + " MB";
    if (boxes) text += " + " + count(boxes, "container", "containers");
    return text;
  }

  async function stop(entries, button) {
    if (!entries.length) return;
    const yes = await PL.confirm({
      title: "Stop " + count(entries.length, "item", "items") + "?",
      body: entries.map(describe).join(" · ") + ". Each gets SIGTERM, then SIGKILL after 10 seconds if still running; a container gets docker stop.",
      ok: "Stop", danger: true,
    });
    if (!yes) return;
    button.disabled = true;
    try {
      const result = await C.post("/api/processes/stop", { items: entries.map(identity) });
      const stopped = asList(result?.lines).filter((line) => line.startsWith("✓")).length;
      let text = stopped ? "Stopped " + stopped + ". " + result.freed : "Nothing stopped.";
      if (result?.refused) text += " " + result.refused + " no longer listed, left alone.";
      PL.toast(text);
      await C.refresh(false, true);
    } catch (error) {
      C.failure(error);
    } finally {
      button.disabled = false;
    }
  }

  function entryRow(e, extra) {
    return el("tr", {},
      el("td", { class: "n", text: isContainer(e) ? "⧉" : String(e.pid) }),
      el("td", {}, command(e)),
      el("td", { class: "n", text: ports([e]) || "—" }),
      el("td", { class: "n", text: upFor(e) }),
      el("td", { class: "n", text: isContainer(e) ? "—" : (e.mem_mb || 0) + " MB" }),
      el("td", {}, extra));
  }

  function entryTable(head, rows) {
    return el("div", { class: "scroll" }, el("table", { class: "table" },
      el("thead", {}, el("tr", {}, ...head.map((name) => el("th", { scope: "col", text: name })))),
      el("tbody", {}, ...rows)));
  }

  function sessionDetail(s) {
    const entries = asList(s.entries);
    const all = entries.filter((e) => !matched(e));
    const skipped = entries.length - all.length;
    const rows = entries.map((e) => entryRow(e, action("Stop", (b) => stop([e], b), "small")));
    const stopAll = all.length ? action("Stop all " + all.length + (skipped ? " (" + skipped + " matched by folder or compose not included)" : ""),
      (b) => stop(all, b), "danger") : null;
    return el("div", { class: "control-stack" },
      entryTable(["PID", "Command", "Port", "Up for", "Memory", ""], rows),
      el("div", { class: "control-actions" }, stopAll),
      el("p", { class: "record-note", text: all.length ? "Closing this session stops all " + all.length + "." : "Closing this session stops nothing." }));
  }

  function sessionRows(s) {
    const entries = asList(s.entries);
    const detail = el("tr", { class: "detail", hidden: !expanded.has(s.id) }, el("td", { colspan: "5" }, sessionDetail(s)));
    const toggle = action(expanded.has(s.id) ? "Hide" : "Show", (b) => {
      if (expanded.has(s.id)) expanded.delete(s.id); else expanded.add(s.id);
      detail.hidden = !expanded.has(s.id);
      b.textContent = expanded.has(s.id) ? "Hide" : "Show";
    }, "small");
    toggle.setAttribute("aria-expanded", String(expanded.has(s.id)));
    const meta = [s.engine, s.repo, s.tab].filter(Boolean).join(" · ");
    return [el("tr", {},
      el("td", {}, s.name || s.id, meta ? el("div", { class: "sub", text: meta }) : null),
      el("td", {}, s.state ? PL.status((s.glyph ? s.glyph + " " : "") + s.state, { working: "work", "needs you": "warn" }[s.state] || "") : "—"),
      el("td", { text: running(entries) }),
      el("td", { class: "n", text: memory(entries) + " MB" }),
      el("td", {}, toggle)), detail];
  }

  C.sessions = {
    load: () => PL.get("/api/processes"),
    render(data) {
      const sessions = asList(data.sessions);
      const left = data.left ? el("p", { class: "notice" },
        el("a", { href: "/sessions/left", class: "control-link", text: "‼ " + data.left + " left running from closed sessions · Review" })) : null;
      const body = sessions.length ? el("div", { class: "scroll" }, el("table", { class: "table" },
        el("thead", {}, el("tr", {}, ...["Session", "State", "Running", "Memory", ""].map((name) => el("th", { scope: "col", text: name })))),
        el("tbody", {}, ...sessions.flatMap(sessionRows)))) : PL.empty("Nothing running", "No open session has started a process or container.");
      return el("div", { class: "control-stack" },
        el("p", { class: "record-note", text: data.summary || "" }), left,
        C.panel("Sessions", el("span", { class: "control-count", text: String(sessions.length) }), body));
    },
  };

  // tickable is a list of entries with a checkbox each; picked holds the ticked ones.
  function tickable(entries, picked, changed, label) {
    return entries.map((e) => {
      const box = el("input", { type: "checkbox", "aria-label": label(e) });
      box.checked = picked.has(e);
      box.addEventListener("change", () => {
        if (box.checked) picked.add(e); else picked.delete(e);
        changed();
      });
      return entryRow(e, box);
    });
  }

  C.left = {
    load: () => PL.get("/api/processes/left"),
    render(data) {
      const sessions = asList(data.sessions);
      const before = asList(data.before);
      const picked = new Set(sessions.flatMap((s) => asList(s.entries)).filter((e) => !matched(e)));
      const region = el("div", { class: "control-stack" });
      const button = action("", () => stop([...picked], button), "danger");
      const changed = () => {
        button.textContent = stopLabel([...picked]);
        button.disabled = picked.size === 0;
        region.setAttribute("data-draft", "true"); // a live refresh keeps the ticks
      };
      const groups = sessions.map((s) => {
        const closed = C.millis(s.closed || "");
        const title = (s.name || s.id) + (closed === null ? "" : " · closed " + PL.ago(Date.now() - closed) + " ago");
        return C.panel(title, el("span", { class: "control-count", text: String(asList(s.entries).length) }),
          entryTable(["PID", "Command", "Port", "Up for", "Memory", "Stop"], tickable(asList(s.entries), picked, changed, describe)));
      });
      const shown = showAllBefore ? before : before.slice(0, BEFORE_SHOWN);
      const more = before.length > shown.length ? action("Show all " + before.length, () => {
        showAllBefore = true;
        C.refresh(false, true);
      }) : null;
      const beforePanel = C.panel("Started before tracking", el("span", { class: "control-count", text: String(before.length) }),
        el("p", { class: "record-note", text: "Nothing here stops unless you tick it." }),
        before.length ? entryTable(["PID", "Command", "Port", "Up for", "Memory", "Stop"], tickable(shown, picked, changed, describe)) : PL.empty("Nothing found"),
        more);
      button.textContent = stopLabel([...picked]);
      button.disabled = picked.size === 0;
      region.append(
        sessions.length ? el("div", { class: "control-actions" }, button) : PL.empty("Nothing left running", "Closed sessions left nothing running."),
        ...groups, beforePanel);
      if (!sessions.length && before.length) region.prepend(el("div", { class: "control-actions" }, button));
      return region;
    },
  };

  C.sessionsView = { running, stopLabel, matched, identity };
})(Control);
