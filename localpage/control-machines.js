(function (C) {
  "use strict";

  const { el, details, fields, asList, time, badge, action, panel, label } = C;

  function bytes(value) {
    if (typeof value !== "number" || !Number.isFinite(value) || value < 0) return "Unknown";
    const units = ["B", "KiB", "MiB", "GiB", "TiB"];
    let unit = 0;
    while (value >= 1024 && unit < units.length - 1) { value /= 1024; unit++; }
    return new Intl.NumberFormat(undefined, { maximumFractionDigits: 1 }).format(value) + " " + units[unit];
  }

  function workerAction(machine, name, kind) {
    return action(label(name), async (button) => {
      const confirm = name === "remove" || name === "approve";
      const params = { id: machine.id, action: name };
      if (confirm) {
        const message = name === "approve"
          ? machine.name + " reported fingerprint " + machine.id + ". Confirm it matches the fingerprint displayed on the worker."
          : "Remove " + machine.name + " from this cluster?";
        if (!await PL.confirm({ title: label(name) + " machine", body: message, ok: label(name), danger: name === "remove" })) return;
        if (name === "approve") params.fingerprint = machine.id;
      }
      button.disabled = true;
      try {
        await C.post("/api/machines/action", params);
        PL.toast("Machine updated.");
        await C.refresh(false, true);
      } catch (err) { C.failure(err); }
      finally { button.disabled = false; }
    }, kind);
  }

  function machineDetails(worker, coordinator, tasks) {
    const actions = coordinator && worker.id ? [
      worker.state !== "pending" && worker.online ? action("Manage accounts", async (button) => {
        button.disabled = true;
        try { await C.openWorkerAccounts(worker); } catch (err) { C.failure(err); }
        finally { button.disabled = false; }
      }) : null,
      worker.state === "pending" ? workerAction(worker, "approve", "primary") : null,
      worker.state === "ready" ? workerAction(worker, "pause") : null,
      ["paused", "draining"].includes(worker.state) ? workerAction(worker, "resume") : null,
      ["ready", "paused"].includes(worker.state) ? workerAction(worker, "drain") : null,
      worker.active > 0 ? null : workerAction(worker, "remove", "danger"),
    ] : [];
    const state = worker.state === "pending" ? "Pending approval" : worker.online ? "Online" : "Offline";
    const record = details(worker.name || worker.id, el("span", { class: "record-highlights" },
      el("span", { class: "record-host", text: worker.role || "Worker" }),
      badge(state)),
    fields([
      ["Enrollment", label(worker.state)], ["Last contact", worker.lastSeen ? time(worker.lastSeen) : "No contact yet"],
      ["Active assignments", worker.active ?? "Unknown"], ["Free storage", bytes(worker.availableBytes)],
      ["Open loops", worker.health?.live], ["Paused loops", worker.health?.paused],
      ["Last browser test", worker.health?.browser ? badge(worker.health.browser) : null],
      ["Browser checked", time(worker.health?.browser_at)], ["Cleanup failures", worker.health?.cleanup_failures],
      ["Capabilities", asList(worker.capabilities).join(", ")], ["Account aliases", asList(worker.accounts).join(", ")],
      ["Projects", asList(worker.projects).join(", ")], ["Version", worker.version],
      ["Fingerprint", worker.id ? el("code", { text: worker.id }) : null],
    ]),
    tasks.length ? el("div", { class: "machine-tasks" }, el("h3", { text: "Assignments" }),
      ...tasks.map((task) => el("div", { class: "machine-task" }, el("strong", { text: task.job || task.id }),
        time(task.slot), badge(task.state), task.delivery ? badge("Delivery " + task.delivery) : null))) : null,
    actions.length ? el("div", { class: "control-actions" }, ...actions) : null);
    if (worker.id) record.setAttribute("data-record", "machine:" + worker.id);
    if (worker.id && worker.id === C.params.get("machine")) record.open = true;
    return record;
  }

  function invite() {
    return action("Add machine", async (button) => {
      button.disabled = true;
      try {
        const result = await C.post("/api/machines/invite", {});
        if (!result?.invitation) throw new Error("Partyline did not return an invitation.");
        const invite = el("input", { type: "text", readonly: true, autocomplete: "off", spellcheck: "false" });
        invite.value = result.invitation;
        const close = action("Done", () => dialog.close(), "primary");
        const dialog = el("dialog", { class: "dialog", "aria-labelledby": "invite-title" },
          el("div", { class: "dialog-body invite-dialog" },
            el("h2", { id: "invite-title", text: "Add machine" }),
            el("p", {}, "On the worker, run ", el("code", { text: "ptln cluster pair URL NAME" }), " with your private coordinator address. Enter the invitation when prompted."),
            el("label", { class: "control-field" }, "One-time invitation", invite),
            result.expires ? el("p", {}, "Expires ", time(result.expires)) : null),
          el("div", { class: "dialog-actions" }, close));
        dialog.addEventListener("close", () => {
          invite.value = "";
          dialog.remove();
          button.disabled = false;
          button.focus();
        }, { once: true });
        document.body.append(dialog);
        dialog.showModal();
        invite.select();
      } catch (err) {
        C.failure(err);
        button.disabled = false;
      }
    }, "primary");
  }

  function pair() {
    return action("Join as worker", (button) => {
      const url = el("input", {type:"url", placeholder:"Coordinator address", autocomplete:"off"});
      const name = el("input", {type:"text", autocomplete:"off"});
      const invitation = el("input", {type:"password", autocomplete:"off"});
      const status = el("p", {role:"status"});
      const close = action("Close", () => dialog.close());
      const join = action("Join", async () => {
        join.disabled = true;
        status.textContent = "Contacting coordinator…";
        try {
          const result = await C.post("/api/machines/pair", {url:url.value.trim(), name:name.value.trim(), invitation:invitation.value.trim()});
          status.textContent = "Match this fingerprint on the coordinator before approving the worker. " + result.fingerprint + " • Then run ptln cluster worker.";
          join.remove();
        } catch (err) {
          status.textContent = err.message;
          join.disabled = false;
        } finally { invitation.value = ""; }
      }, "primary");
      const dialog = el("dialog", {class:"dialog", "aria-labelledby":"pair-title"},
        el("div", {class:"dialog-body invite-dialog"},
          el("h2", {id:"pair-title", text:"Join as worker"}),
          el("label", {class:"control-field"}, "Private coordinator URL", url),
          el("label", {class:"control-field"}, "Worker name", name),
          el("label", {class:"control-field"}, "One-time invitation", invitation), status),
        el("div", {class:"dialog-actions"}, close, join));
      dialog.addEventListener("close", () => { invitation.value=""; dialog.remove(); button.focus(); C.refresh(false,true); }, {once:true});
      document.body.append(dialog);
      dialog.showModal();
    });
  }

  function initialize() {
    return action("Set up coordinator", async (button) => {
      if (!await PL.confirm({title: "Use this machine as coordinator?", body: "This creates the local registry. Start the coordinator service separately to accept workers.", ok: "Set up"})) return;
      button.disabled = true;
      try {
        await C.post("/api/machines/init", {confirm:true});
        await C.refresh(false,true);
      } catch(err) { C.failure(err); }
      finally { button.disabled=false; }
    }, "primary");
  }

  function workerConsent(enabled) {
    return action(enabled ? "Disable remote account management" : "Allow remote account management", async (button) => {
      if (!enabled && !await PL.confirm({ title: "Allow this coordinator to manage accounts?",
        body: "An operator with a fresh coordinator sign-in can inspect provider sign-in status, start sign-in, and replace API keys on this worker.", ok: "Allow" })) return;
      button.disabled = true;
      try {
        await C.post("/api/machines/account-consent", { action: enabled ? "deny" : "allow" });
        await C.refresh(false, true);
      } catch (err) { C.failure(err); }
      finally { button.disabled = false; }
    });
  }

  function health(data) {
    const disk = data?.disk;
    const scratch = data?.scratch;
    const browser = data?.browser;
    const probe = action("Test browser", async (button) => {
      button.disabled = true;
      try {
        await C.post("/api/health/probe", {});
        await C.refresh(false, true);
      } catch (err) { C.failure(err); }
      finally { button.disabled = false; }
    });
    return panel("Local health", data ? probe : null,
      !data ? PL.empty("Health status unavailable") : el("div", { class: "health-body" },
        fields([
          ["Browser", badge(browser?.state || "untested")],
          ["Browser checked", time(browser?.checked_at)],
          ["Free storage", bytes(disk?.free_bytes)],
          ["Worktree cleanup", time(disk?.last_sweep)],
          ["Removed", disk?.removed ?? null], ["Kept", disk?.kept ?? null], ["Cleanup failures", disk?.failed ?? null],
          ["Temporary files checked", time(scratch?.last_sweep)], ["Folders removed", scratch?.removed ?? null],
          ["Folders retained", scratch?.kept ?? null], ["Temporary file errors", scratch?.failed ?? null],
        ]),
        browser?.detail ? el("p", { class: "record-note", text: browser.detail }) : null));
  }

  function storageSetup(data) {
    const mount = el("input", {type:"text", value:"/mnt/data", autocomplete:"off"});
    const root = el("input", {type:"text", value:"/mnt/data/partyline", autocomplete:"off"});
    const role = el("select", {}, el("option",{value:"worker",text:"Worker"}), el("option",{value:"coordinator",text:"Coordinator"}));
    const output = el("code", {class:"record-note"});
    const form = el("details", {class:"health-body"},
      el("summary",{text:"Choose storage for a Linux service"}),
      el("p", {text:"For a new service, place ptln and cluster-service in the storage folder’s bin directory. Use a private folder you own. This command installs a unit on the target machine. It won’t move existing files."}),
      el("label", {class:"control-field"}, "Role",role),
      el("label", {class:"control-field"}, "Mount point",mount),
      el("label", {class:"control-field"}, "Storage folder",root), output);
    function update() {
      const valid = path => path.startsWith("/") && !/[^a-zA-Z0-9_./-]/.test(path) && !path.includes("//") &&
        !path.split("/").some(part => part === ".." || part === ".") && (path === "/" || !path.endsWith("/"));
      const volume = mount.value, dir = root.value;
      output.textContent = valid(volume) && volume !== "/" && valid(dir) && dir.startsWith(volume + "/")
        ? dir + "/bin/cluster-service install " + (role.value === "coordinator" ? "coordinator" : "worker") + " " + volume + " " + dir
        : "Choose an absolute folder inside the selected mount. Use letters, numbers, dots, underscores and hyphens.";
    }
    form.addEventListener("input", () => { form.setAttribute("data-draft","true"); update(); });
    form.addEventListener("toggle", () => { if (!form.open) form.removeAttribute("data-draft"); });
    update();
    return panel("Service storage", null, data.storage_root ? el("p",{text:"Current profile · " + data.storage_root}) : null, form);
  }

  C.machines = {
    async load(url, timer) {
      const [registry, localHealth] = await Promise.allSettled([PL.get(url + "?dashboard=1", timer), PL.get("/api/health", timer)]);
      if (registry.status === "rejected") throw registry.reason;
      const access = registry.value.role === "worker" ? await PL.get("/api/machines/account-access", timer) : null;
      return { ...registry.value, accountAccess: access, health: localHealth.status === "fulfilled" ? localHealth.value : null };
    },
    render(data) {
      const coordinator = data.role === "coordinator";
      const tasks = asList(data.tasks);
      const machines = asList(data.machines);
      const host = data.name || "This machine";
      const owner = el("div", { class: "coordinator-row" },
        el("span", { class: "machine-symbol", "aria-hidden": "true" }),
        el("div", {}, el("strong", { text: host }),
          el("div", { class: "record-note", text: label(data.role || "standalone") })));
      return el("div", { class: "control-stack" }, C.fleet(data.dashboard, "machines"), panel("Membership", coordinator ? invite() : data.role === "standalone" ? el("div", {class:"control-actions"}, pair(), initialize()) : data.role === "worker" ? workerConsent(data.accountAccess?.enabled) : null,
        el("div", { class: "machine-tree" }, owner,
          machines.length ? el("ul", { class: "worker-list", "aria-label": "Registered machines" },
            ...machines.map((worker) => el("li", {}, machineDetails(worker, coordinator,
              tasks.filter((task) => task.worker === worker.id))))) : PL.empty(coordinator ? "No workers registered" : "No cluster membership reported",
            coordinator ? "Run ptln cluster serve before pairing a worker." : data.role === "worker" ? "Manage this worker on its coordinator." : "Choose an always-on machine to coordinate jobs."))), health(data.health), storageSetup(data));
    },
  };
})(Control);
