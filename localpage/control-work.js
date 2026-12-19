(function (C) {
  "use strict";

  const { el, fields, asList, listPanel, details, time, link, badge, label } = C;

  function elapsed(item) {
    if (typeof item.elapsed === "string" && item.elapsed) return item.elapsed;
    const start = C.millis(item.started_at);
    if (start === null) return "";
    const end = C.millis(item.finished_at) ?? Date.now();
    return PL.ago(Math.max(0, end - start));
  }

  function activity(item) {
    const title = item.title || item.id || "Untitled work";
    const destination = link(item.href, "Open " + (item.kind ? label(item.kind).toLowerCase() : "details"));
    return el("li", { class: "activity-row" },
      el("div", { class: "activity-main" },
        el("strong", { text: title }),
        item.reason ? el("p", { class: "record-note", text: item.reason }) : null),
      el("div", { class: "activity-meta" },
        item.phase ? badge(item.phase) : null,
        item.host ? el("span", { title: "Machine", text: item.host }) : null,
        elapsed(item) ? el("span", { class: "mono", title: "Elapsed time", text: elapsed(item),
          "data-started": item.finished_at ? null : C.millis(item.started_at) }) : null),
      destination);
  }

  function activitySection(id, title, items, emptyText) {
    const count = el("span", { class: "control-count", text: String(items.length) });
    const section = C.panel(title, count, items.length
      ? el("ul", { class: "activity-list" }, ...items.map(activity))
      : PL.empty(emptyText));
    section.id = id;
    return section;
  }

  function money(n) {
    return typeof n === "number" ? "$" + n.toFixed(n < 0.1 ? 3 : 2) : "Unreported";
  }

  function jobSummary(job) {
    if (!job) return null;
    return el("div", {class:"fleet-job"},
      el("div", {}, el("strong", {text:job.name}), " ", badge(job.enabled ? job.state || "Scheduled" : "Paused"),
        el("div", {class:"record-note"}, job.model, " · ", job.schedule)),
      el("div", {}, el("div",{class:"record-note",text:"Next run"}), job.enabled ? time(job.next) : "Paused"),
      el("div", {}, el("div",{class:"record-note",text:"Last delivery"}), badge(job.delivery)),
      el("div", {title:"Token estimate at standard rates. Excludes search fees and cache write premiums."},
        el("div",{class:"record-note",text:"Est. tokens · USD"}), money(job.estimate)));
  }

  function machineCard(m, full) {
    const h = m.health;
    const disk = typeof m.availableBytes === "number" ? (m.availableBytes / 1073741824).toFixed(1) + " GiB" : "Unknown";
    return el("section", {class:"fleet-machine"},
      el("div", {class:"fleet-heading"}, el("strong", {text:m.name}), badge(!m.online ? "Offline" : m.state === "ready" ? "Online" : m.state)),
      el("p", {class:"record-note"}, String(m.active), " active · ", disk, " free"),
      m.codex || m.claude ? el("div",{class:"fleet-accounts"},
        ...["codex","claude"].map(key => el("span",{},label(key)," ", badge(m[key] || "Unknown")))) : null,
      full ? fields([
        ["Last contact", time(m.lastSeen)], ["Version", m.version],
        ["Open loops", h?.live ?? "Unknown"], ["Paused", h?.paused ?? "Unknown"],
        ["Cleanup failures", h?.cleanup_failures ?? "Unknown"],
        ["Last browser test", h?.browser ? badge(h.browser) : "No result"],
        ["Browser checked", h?.browser_at ? time(h.browser_at) : null]
      ]) : null);
  }

  function loopRow(l) {
    const active = ["reserved","assigned"].includes(l.state);
    const phase = active ? l.phase || l.state : l.state;
    const progress = [l.builder && (label(l.builder) + (l.reviewers ? " → " + label(l.reviewers) : "")),
      l.steps > 1 && "Step " + l.step + "/" + l.steps,
      l.round > 0 && "Round " + l.round].filter(Boolean);
    return el("li",{class:"activity-row fleet-run"},
      el("div",{class:"activity-main"},el("strong",{text:l.branch}),
        el("div",{class:"record-note"},progress.join(" · "),progress.length ? " · " : "", time(l.started))),
      el("div",{class:"activity-meta"}, badge(phase), !active && l.phase && l.phase !== phase ? badge(l.phase) : null),
      el("span",{class:"mono fleet-cost",title:"Reported model cost in USD. Partial means at least one call lacks a price. Subscription charges may differ."},
        money(l.cost), l.partial ? " partial" : ""));
  }

  function fleet(data, view) {
    if (!data) return null;
    if (data.stale) return C.panel("Cluster",badge("Stale"),
      el("p",{class:"fleet-message"},"Cluster data unavailable. ",data.host ? "Last update " : "",data.host ? time(data.at) : null));
    const machines=asList(data.machines);
    const loops=asList(data.loops);
    const heading=el("div",{class:"activity-meta"},badge(data.active ? "Online" : "Offline"),time(data.at));
    return C.panel(label(data.host)+" · Coordinator",heading,
      view === "jobs" ? null : el("div",{class:"fleet-grid"},...machines.map(m=>machineCard(m,view === "machines"))),
      view !== "jobs" && loops.length ? el("div",{},
        el("h3",{class:"fleet-title",text:"Remote loops"}),
        el("ul",{class:"activity-list"},...loops.slice(0,view === "machines" ? 10 : 4).map(loopRow))) : null,
      view === "machines" ? null : jobSummary(data.job),
      view === "overview" ? el("div",{class:"fleet-links"},link("/machines","Machine health"),link("/jobs","Schedules")) : null);
  }
  C.fleet = fleet;

  let selected;
  function inbox(items) {
    const box = el("section", { class: "panel decisions", id: "attention" });
    if (!items.length) {
      box.append(PL.empty("Nothing needs attention", "Stopped work and requests for your input appear here."));
      return box;
    }
    const key = item => JSON.stringify([item.kind, item.id, item.host, item.title]);
    const detail = el("div", { class: "decision", "aria-live": "polite" });
    const buttons = items.map((item, i) => {
      const button = C.action("", () => pick(i), "choice");
      button.append(el("small", { text: item.phase ? label(item.phase) : item.kind || "Needs attention" }),
        el("strong", { text: item.title || item.id || "Untitled work" }));
      return button;
    });
    function pick(i) {
      const item = items[i];
      selected = key(item);
      buttons.forEach((b, j) => b.setAttribute("aria-pressed", String(j === i)));
      const children = [
        el("h2", { text: item.title || item.id || "Untitled work" }),
        el("p", { text: item.reason || (item.kind === "Preview" ? "Open this preview to reply." : "Open the details to check what happened.") }),
        el("p", { class: "dim", text: [item.host, item.phase].filter(Boolean).join(" · ") }),
        el("div", { class: "fleet-links" }, link(item.href, "Open " + (item.kind || "details").toLowerCase(), true),
          items.length > 1 ? C.action("Next item", () => {
            const next = (i + 1) % items.length;
            pick(next);
            buttons[next].focus();
          }) : null)
      ];
      detail.replaceChildren(...children);
    }
    pick(Math.max(0, items.findIndex(item => key(item) === selected)));
    box.append(el("div", { class: "choices" }, ...buttons), detail);
    return box;
  }

  // Keep history reads independent of the coordinator refresh and off its critical path.
  let history, expires = 0;
  async function renderUsage(region, timer) {
    const target = region.querySelector(".week");
    if (!target) return;
    try {
      if (!history || !timer || Date.now() >= expires) {
        expires = Date.now() + 300000;
        history = PL.get("/api/page?since=7d", timer).then(data => data.reports.day.rows);
      }
      const rows = await history;
      const keys = ["input", "cache_write", "cache_read", "output"];
      const count = n => n.toLocaleString(undefined, { notation: "compact", maximumFractionDigits: 2 });
      function chart(output) {
        const days = rows.slice().reverse().map(row => ({
          day: row.key, value: output ? row.tokens.output : keys.reduce((n, k) => n + (row.tokens[k] || 0), 0)
        }));
        const peak = Math.max(1, ...days.map(d => d.value));
        const total = days.reduce((n, d) => n + d.value, 0);
        const ns = document.getElementById("control-svg-seed").namespaceURI;
        const plot = document.createElementNS(ns, "svg");
        plot.setAttribute("viewBox", "0 0 " + Math.max(70, days.length * 70) + " 148");
        plot.setAttribute("role", "img");
        plot.setAttribute("aria-label", days.map(d => d.day + " " + d.value).join(", "));
        days.forEach(({ day, value }, i) => {
          const height = 94 * value / peak;
          const x = i * 70 + 35;
          const rect = document.createElementNS(ns, "rect");
          for (const [k,v] of Object.entries({ x:x-28, y:120-height, width:56, height, rx:4, class:value === peak ? "peak" : "bar" }))
            rect.setAttribute(k, v);
          plot.append(rect);
          for (const [y, text] of [[112-height, count(value)], [140, day.slice(5)]]) {
            const t = document.createElementNS(ns, "text");
            t.setAttribute("x", x);
            t.setAttribute("y", y);
            t.textContent = text;
            plot.append(t);
          }
        });
        target.replaceChildren(el("div", { class:"fleet-heading" },
          el("strong", { text:count(total) + (output ? " output tokens" : " tokens") }),
          C.action(output ? "All tokens" : "Output only", () => { chart(!output); target.querySelector("button").focus(); })),
          days.length ? plot : el("p", { text:"No usage recorded." }),
          el("small", { text:"This machine · Last 7 days" + (output ? "" : " · Includes cached tokens") }));
      }
      chart(false);
    } catch (_) {
      target.textContent = "Usage unavailable. Refresh to try again.";
    }
  }

  C.overview = {
    mounted: renderUsage,
    render(data) {
      const attention = [...asList(data.attention)];
      const running = asList(data.running);
      const remote = data.dashboard;
      const machines = remote?.stale ? [] : asList(remote?.machines);
      const job = !remote?.stale && remote?.job;
      function addIssue(title, reason, host, href = "/machines") {
        attention.push({ kind: href === "/machines" ? "Machines" : "Jobs", title, reason, host, href });
      }
      if (remote?.stale) addIssue("Cluster data unavailable", "Check the connection before relying on worker status.", remote.host);
      else if (remote && !remote.active) addIssue("Coordinator offline", "Check the coordinator before scheduling more work.", remote.host);
      for (const m of machines) {
        if (!m.online) addIssue(m.name + " is offline", "Check the worker connection.", m.name);
        else {
          if (/failed|unavailable/i.test(m.health?.browser)) addIssue("Browser unavailable", "Check the last browser test before assigning browser work.", m.name);
          for (const engine of ["codex", "claude"])
            if (/check login|signed out|expired/i.test(m[engine])) addIssue("Check " + label(engine) + " sign-in", m[engine], m.name);
        }
      }
      if (job && /failed|error/i.test(job.state + " " + job.delivery))
        addIssue(job.name, "Run · " + label(job.state) + " · Delivery · " + label(job.delivery), remote.host, "/jobs");
      for (const loop of remote?.stale ? [] : asList(remote?.loops)) {
        if (/^(failed|blocked|paused|rejected)$/i.test(loop.state))
          addIssue(loop.branch || "Remote loop", [label(loop.state), loop.phase, loop.round && "Round " + loop.round].filter(Boolean).join(" · "), remote.host);
      }
      const stat = (name, value) => el("div", {}, el("small",{text:name}), el("strong",{text:String(value)}));
      const more = remote && !remote.stale ? details("Cluster details", badge(remote.active ? "Online" : "Offline"), fleet(remote, "overview")) : null;
      if (more) more.setAttribute("data-record", "fleet");
      return el("div", { class:"control-stack overview" },
        inbox(attention),
        el("div", {class:"totals"}, stat("Needs attention", attention.length), stat("Running locally", running.length),
          machines.length ? stat("Workers online", machines.filter(m => m.online).length + " / " + machines.length) : null,
          job?.enabled && C.millis(job.next) !== null ? stat("Next · " + job.name, new Date(job.next).toLocaleString(undefined, {month:"short",day:"numeric",hour:"numeric",minute:"2-digit"})) : null),
        running.length ? activitySection("running", "Running", running) : null,
        el("div", {class:"inbox-columns"},
          C.panel("Token usage", link("/", "Breakdown"), el("div", {class:"week", text:"Loading usage…"})),
          C.panel("Latest results", null, job ? jobSummary(job) : null,
            asList(data.recent).length ? el("ul", {class:"activity-list"}, ...data.recent.map(activity)) :
              !job ? PL.empty("No recent results") : null)),
        more);
    },
  };

  function runDetails(run) {
    return details(run.id || "Run", badge(run.status),
      fields([
        ["Started", time(run.started_at)], ["Finished", time(run.finished_at)],
        ["Elapsed", elapsed(run)], ["Delivery", run.delivery ? badge(run.delivery) : "Unknown"],
      ]),
      run.error ? el("p", { class: "run-error", text: run.error }) : null,
      link(run.href, "Open run"));
  }

  function jobDetails(job) {
    const runs = asList(job.runs);
    const record = details(job.name || job.id, el("span", { class: "record-highlights" },
      job.worker ? el("span", { class: "record-host", text: job.worker }) : null,
      job.next_run ? el("span", { title: "Next run" }, time(job.next_run)) : null,
      badge(job.status)),
    fields([
      ["Schedule", job.schedule], ["Time zone", job.timezone], ["Machine", job.worker],
      ["Next run", time(job.next_run)], ["Last run", time(job.last_run)],
      ["Approval", job.approval ? badge(job.approval) : "Unknown"],
      ["Delivery", job.delivery ? badge(job.delivery) : "Unknown"],
    ]),
    job.reason ? el("p", { class: "record-note", text: job.reason }) : null,
    runs.length ? el("div", { class: "nested-records" },
      el("h3", { text: "Runs" }), ...runs.map(runDetails)) : null);
    if (job.id) record.setAttribute("data-record", "job:" + job.id);
    if (job.id === C.params.get("job")) record.open = true;
    return record;
  }

  C.jobs = {
    render(data) {
      const jobs = asList(data.jobs);
      return el("div", { class: "control-stack" }, fleet(data.dashboard, "jobs"), listPanel(data.dashboard ? "Local schedules" : "Schedules", jobs.map(jobDetails), "No jobs configured"));
    },
  };
})(Control);
