(function (C) {
  "use strict";

  const { el, asList, fields, action, panel, badge } = C;
  const providerNames = { codex: "Codex", claude: "Claude", jev: "Jev" };
  const providerHosts = { codex: ["auth.openai.com", "chatgpt.com"], claude: ["claude.ai", "platform.claude.com", "console.anthropic.com"] };

  function providerLink(provider, value) {
    if (!value || /[\\\x00-\x20]/.test(value)) return "";
    const address = el("a", { href: value });
    const allowed = providerHosts[provider] || [];
    if (address.protocol === "https:" && !address.username && !address.password && !address.port && allowed.includes(address.hostname)) return address.href;
    return "";
  }

  const localAccount = (request) => C.post("/api/accounts/action", request);

  function encode64(bytes) {
    return btoa(String.fromCharCode(...new Uint8Array(bytes)));
  }

  function decode64(value) {
    return Uint8Array.from(atob(value), (c) => c.charCodeAt(0));
  }

  // The page and selected worker share a per-command key. Only the public
  // keys, nonce, and authenticated ciphertext traverse the coordinator.
  async function workerAccount(worker) {
    const api = "/api/machines/accounts";
    const subtle = globalThis.crypto?.subtle;
    if (!subtle) throw new Error("Open Partyline in a secure browser context to manage worker accounts.");
    const peer = await C.post(api, { worker });
    const algorithm = { name: "ECDH", namedCurve: "P-256" };
    const pub = await subtle.importKey("raw", decode64(peer.public), algorithm, false, []);
    const encoder = new TextEncoder();
    return async (command) => {
      const ephemeral = await subtle.generateKey(algorithm, false, ["deriveBits"]);
      const shared = await subtle.deriveBits({ name: "ECDH", public: pub }, ephemeral.privateKey, 256);
      const material = await subtle.importKey("raw", shared, "HKDF", false, ["deriveKey"]);
      const key = await subtle.deriveKey({ name: "HKDF", hash: "SHA-256", salt: new Uint8Array(0),
        info: encoder.encode("partyline/worker-accounts/v1/" + worker) }, material,
        { name: "AES-GCM", length: 256 }, false, ["encrypt", "decrypt"]);
      const iv = crypto.getRandomValues(new Uint8Array(12));
      const bytes = encoder.encode(JSON.stringify({ ...command, expires: Math.floor(Date.now() / 1000) + 45 }));
      const encrypted = await subtle.encrypt({ name: "AES-GCM", iv, additionalData: encoder.encode("request") }, key, bytes);
      const response = await C.post(api, { worker, box: {
        public: encode64(await subtle.exportKey("raw", ephemeral.publicKey)), nonce: encode64(iv), data: encode64(encrypted),
      } });
      const plain = await subtle.decrypt({ name: "AES-GCM", iv: decode64(response.nonce), additionalData: encoder.encode("reply") },
        key, decode64(response.data));
      return JSON.parse(new TextDecoder().decode(plain));
    };
  }

  function challenge(provider, begin, update, keyMode = false, send = localAccount, title = "This machine") {
    const content = el("div", { class: "account-challenge", role: "status" });
    const dialog = el("dialog", { class: "dialog", "aria-labelledby": "login-title" },
      el("div", { class: "dialog-body" }, el("h2", { id: "login-title", text: (keyMode ? "Set Codex API key" : "Sign in to " + providerNames[provider]) + " · " + title }), content));
    let challengeID = begin.id;
    let closed = false;
    let sending = false;
    let callbackSent = false;
    let timer;
    const callback = el("input", { type: "password", required: true, autocomplete: "off", spellcheck: "false" });
    const callbackStatus = el("p", { role: "status" });
    const callbackButton = el("button", { type: "submit", class: "button", text: "Submit code" });
    const callbackForm = el("form", { class: "account-challenge" },
      el("label", { class: "control-field" }, "Callback code from Claude", callback), callbackButton, callbackStatus);
    callbackForm.addEventListener("submit", async (event) => {
      event.preventDefault();
      const key = callback.value.trim();
      callback.value = "";
      if (!key || !challengeID || sending) return;
      sending = true;
      clearTimeout(timer);
      callbackButton.disabled = true;
      try {
        const result = await send({ provider, id: challengeID, action: "code", key });
        callbackSent = true;
        draw(result);
      } catch (_) {
        callbackStatus.textContent = "Partyline could not submit the Claude callback code.";
      } finally {
        sending = false;
        callbackButton.disabled = false;
      }
    });
    dialog.addEventListener("close", async () => {
      closed = true;
      callback.value = "";
      clearTimeout(timer);
      dialog.remove();
      if (challengeID) {
        const id = challengeID;
        challengeID = "";
        try { await send({ provider, id, action: "cancel" }); }
        catch (err) { C.failure(err); }
      }
      update();
    }, { once: true });

    function draw(result) {
      if (closed || !result) return;
      clearTimeout(timer);
      const state = result.state || "pending";
      if (["complete","completed","connected","success","succeeded","verified","failed","error","expired","canceled","cancelled","denied"].includes(state) || !challengeID) {
        challengeID = "";
        content.replaceChildren(badge(state), el("p", { text: result.detail }), action("Done", () => dialog.close(), "primary"));
        return;
      }
      const url = providerLink(provider, result.url || begin.url);
      const code = result.code || begin.code;
      const focused = callbackForm.contains(document.activeElement);
      content.replaceChildren(
        badge(state),
        el("p", { text: result.detail || (keyMode ? "Waiting for Codex to verify the key." : "Complete sign-in with your provider.") }),
        code ? el("div", { class: "device-code" }, el("span", { text: "Device code" }), el("code", { text: code })) : null,
        url ? el("a", { href: url, target: "_blank", rel: "noopener noreferrer", class: "button primary", text: "Open provider sign-in" }) : null,
        provider === "claude" && url && !callbackSent ? callbackForm : null,
        action("Cancel", () => dialog.close()));
      if (focused && callbackForm.isConnected) callback.focus();
      timer = setTimeout(async () => {
        if (closed || !challengeID || sending) return;
        try {
          const next = await send({ provider, id: challengeID, action: "status" });
          if (!sending) draw(next);
        } catch (err) {
          if (closed) return;
          content.replaceChildren(el("p", { text: err.message }), action("Done", () => dialog.close()));
        }
      }, 2500);
    }

    document.body.append(dialog);
    dialog.showModal();
    draw(begin);
  }

  function keyDialog(provider, update, send = localAccount, title = "This machine") {
    const input = el("input", { type: "password", name: "key", required: true, autocomplete: "off", spellcheck: "false" });
    const node = el("dialog", { class: "dialog", "aria-labelledby": "key-title" });
    const cancel = action("Cancel", () => node.close());
    const save = el("button", { type: "submit", class: "button primary", text: "Save key" });
    const status = el("p", { role: "status" });
    const form = el("form", {}, el("div", { class: "dialog-body key-dialog" },
      el("h2", { id: "key-title", text: "Set " + providerNames[provider] + " API key" }),
      el("p", { text: "Confirm which account will be billed before saving this key on " + title + "." }),
      el("label", { class: "control-field" }, "API key", input), status),
    el("div", { class: "dialog-actions" }, cancel, save));
    form.addEventListener("submit", async (event) => {
      event.preventDefault();
      const key = input.value.trim();
      input.value = "";
      if (!key) return;
      save.disabled = true;
      cancel.disabled = true;
      try {
        const result = await send({ provider, action: "key", key });
        if (!result || !["pending", "connected"].includes(result.state)) throw new Error("Key update failed");
        node.close();
        if (result.state === "pending" && result.id) challenge(provider, result, update, true, send, title);
        else {
          PL.toast(result.detail || "Key saved.");
          update();
        }
      } catch (error) {
        status.textContent = error.status === 403
          ? "Open a fresh ptln web sign-in link in a private window to change account access."
          : "Partyline could not save the key. Check the key and try again.";
        input.focus();
      } finally { save.disabled = false; cancel.disabled = false; }
    });
    node.addEventListener("close", () => { input.value = ""; node.remove(); }, { once: true });
    node.append(form);
    document.body.append(node);
    node.showModal();
  }

  function accountsView(first, send = localAccount, title = "This machine", remote = false) {
    const rows = el("div", { class: "record-list" });
    function draw(accounts) {
      rows.replaceChildren(...asList(accounts).map((account) => {
        const provider = account.provider;
        const supported = provider === "codex" || provider === "claude";
        const name = providerNames[provider] || provider;
        return el("div", { class: "account-row" },
          el("div", {}, el("strong", { text: name }), el("div", { class: "record-note", text: [account.alias, account.method].filter(Boolean).join(" · ") })),
          badge(account.state),
          supported ? action("Sign in", async (button) => {
            button.disabled = true;
            try {
              const result = await send({ provider, action: "login" });
              if (!result) throw new Error("Partyline did not return a sign-in status.");
              challenge(provider, result, refreshAccounts, false, send, title);
            } catch (err) { C.failure(err); }
            finally { button.disabled = false; }
          }) : null,
          ["codex", "jev"].includes(provider) ? action("Set API key", () => keyDialog(provider, refreshAccounts, send, title)) : null);
      }));
      if (!rows.childElementCount) rows.replaceChildren(PL.empty("No account status available"));
    }
    let generation = 0;
    async function refreshAccounts() {
      const version = ++generation;
      try {
        const data = remote ? await send({ action: "health" }) : await PL.get("/api/accounts", false);
        if (version === generation && rows.isConnected) draw(data.accounts);
      } catch (err) { if (rows.isConnected) C.failure(err); }
    }
    draw(first);
    return panel("Accounts", el("span", { class: "record-note", text: title }), rows,
      el("p", { class: "account-scope", text: "Account connections apply to " + title + ". Keep web access on an authenticated private connection. Job and repository approvals are managed separately." }));
  }

  C.openWorkerAccounts = async (worker) => {
    const send = await workerAccount(worker.id);
    const data = await send({ action: "health" });
    if (!data.accounts) throw new Error(data.detail || "Worker account health unavailable.");
    const dialog = el("dialog", { class: "dialog", "aria-label": "Accounts on " + worker.name });
    dialog.append(el("div", { class: "dialog-body" }, accountsView(data.accounts, send, worker.name, true)),
      el("div", { class: "dialog-actions" }, action("Done", () => dialog.close())));
    dialog.addEventListener("close", () => dialog.remove(), { once: true });
    document.body.append(dialog);
    dialog.showModal();
  };

  function settingsForm(model, changed) {
    const pending = new Map();
    const output = el("p", { class: "record-note", role: "status" });
    const controls = [];

    const preview = el("button", { class: "button", type: "submit", text: "Review changes", disabled: true });
    function setting(field) {
      const value = String(field.value ?? "");
      const options = asList(field.options);
      const source = el("span", { class: "record-note", text: field.source ? "Source · " + field.source : "" });
      if (!field.editable) {
        return el("div", { class: "setting-row" },
          el("div", {}, el("strong", { text: field.label }), field.help ? el("p", { class: "record-note", text: field.help }) : null),
          el("div", { class: "setting-value" }, el("span", { text: value || "Unknown" }), source));
      }

      const input = options.length
        ? el("select", { "aria-label": field.label },
          ...options.map((option) => el("option", { value: option.value, text: option.label })))
        : el("input", { type: "text", value, "aria-label": field.label });
      if (options.length && !options.some((option) => String(option.value) === value)) {
        input.prepend(el("option", { value, text: value || "Unset" }));
      }
      input.value = value;
      controls.push(input);
      input.addEventListener("input", () => {
        if (input.value === value) pending.delete(field.id);
        else pending.set(field.id, input.value);
        preview.disabled = pending.size === 0;
        output.textContent = "";
      });
      return el("label", { class: "setting-row" },
        el("span", {}, el("strong", { text: field.label }), field.help ? el("span", { class: "record-note", text: field.help }) : null),
        el("span", { class: "setting-value" }, input, source));
    }
    const sections = asList(model.sections).map((section) => panel(section.title, null,
      el("div", { class: "record-list" }, ...asList(section.fields).map(setting))));
    const form = el("form", { class: "control-stack" }, ...sections,
      controls.length ? el("div", { class: "settings-footer" }, output, preview) : null);
    form.addEventListener("submit", async (event) => {
      event.preventDefault();
      if (!pending.size) return;
      const request = { revision: model.revision, changes: Object.fromEntries(pending) };
      preview.disabled = true;
      controls.forEach((control) => { control.disabled = true; });
      try {
        const impact = await C.post("/api/settings/update", { ...request, preview: true });
        if (!await PL.confirm({ title: "Save settings", body: impact?.impact || "Apply these changes?", ok: "Save settings" })) return;
        const response = await C.post("/api/settings/update", request);
        PL.toast("Settings saved.");
        changed(response);
      } catch (err) {
        output.textContent = err.status === 409 ? "Settings changed elsewhere. Refresh before making further changes." : err.message;
      } finally {
        preview.disabled = pending.size === 0;
        controls.forEach((control) => { control.disabled = false; });
      }
    });
    return form;
  }

  C.settings = {
    async load(url, timer) {
      const [settings, accountData] = await Promise.allSettled([PL.get(url, timer), PL.get("/api/accounts", timer)]);
      if (settings.status === "rejected") throw settings.reason;
      return { ...settings.value, accountData: accountData.status === "fulfilled" ? accountData.value.accounts : null };
    },
    render(data) {
      const stack = el("div", { class: "control-stack" });
      const existing = accountsView(data.accountData);
      const boundaries = panel("Boundaries", C.link("/boundaries", "Manage boundaries", true));
      const settingsBox = el("div", { class: "control-stack" });
      function draw(model) {
        if (!model?.sections) { C.refresh(false, true); return; }
        settingsBox.replaceChildren(settingsForm(model, draw));
      }
      draw(data);
      stack.append(settingsBox, existing, boundaries);
      return stack;
    },
  };
})(Control);
