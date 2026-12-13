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

  C.overview = {
    render(data) {
      const attention = asList(data.attention);
      const running = asList(data.running);
      const recent = asList(data.recent);
      return el("div", { class: "control-stack overview" },
        activitySection("attention", "Needs attention", attention, "Nothing needs attention"),
        activitySection("running", "Running", running, "Nothing is running"),
        activitySection("recent", "Recently finished", recent, "No recent results"));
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
      return el("div", { class: "control-stack" }, listPanel("Schedules", jobs.map(jobDetails), "No jobs configured"));
    },
  };
})(Control);
