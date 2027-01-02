// The phone strip at the top of the Loops and Jobs pages: whether the phone sees the board, the
// jobs and the chat room, and a button that turns it on or off through /api/phone/switch, which
// runs `ptln remote access on|off` (phone_web.go). The web has no chat page, so the chat switch
// sits under the loops one. view and strip are pure; _phonestrip.test.js runs them under Node.
(function (root) {
  "use strict";

  // What the phone sees while a switch is on.
  const sees = { loops: "the board", jobs: "the jobs", chat: "the chat room" };
  // The switches each page shows, by its address.
  const pages = { "/board": ["loops", "chat"], "/jobs": ["jobs"] };

  // view is what the strip for one switch says, on and off.
  function view(name, on) {
    return {
      title: "☎ Phone access for " + name,
      state: on ? "On · your phone sees " + sees[name] : "Off · your phone sees nothing here",
      button: on ? "Turn off" : "Turn on for phone",
    };
  }

  // strip is one switch's strip, built with el (PL.el); a press calls press(name, on, button)
  // with the state to set.
  function strip(el, name, on, press) {
    const v = view(name, on);
    const button = el("button", { type: "button", class: "button small", text: v.button });
    button.addEventListener("click", () => press(name, !on, button));
    return el("div", { class: "banner plain", "data-switch": name },
      el("span", {}, el("strong", { text: v.title }), " — " + v.state),
      el("div", { class: "actions" }, button));
  }

  const api = { view: view, strip: strip, pages: pages };
  if (typeof document === "undefined") {
    if (typeof module === "object" && module.exports) module.exports = api;
    return;
  }

  const names = pages[location.pathname];
  const box = document.getElementById("phone-strip");
  if (!names || !box) return;

  function draw(state) {
    box.replaceChildren(...names.map((name) => strip(PL.el, name, state[name] === true, press)));
    box.hidden = false;
  }

  async function load(byTimer) {
    try {
      draw(await PL.get("/api/phone", byTimer));
    } catch (_) {
      // The page's own notice says when Partyline cannot be reached; the strip waits for the next read.
    }
  }

  async function press(name, on, button) {
    button.disabled = true;
    try {
      const res = await PL.post("/api/phone/switch", { switch: name, on: on });
      if (!res.ok) {
        PL.toast(res.text || "Phone access was not changed.", "fail");
        await load(false);
        return;
      }
      const state = JSON.parse(res.text);
      PL.toast(state.text + (state.paired ? "" : " No phone is paired yet: ptln remote pair."));
      draw(state);
    } catch (err) {
      PL.toast("Could not reach Partyline: " + err.message, "fail");
      button.disabled = false;
    }
  }

  document.addEventListener("DOMContentLoaded", () => {
    load(false);
    setInterval(() => load(true), 15000);
  });
})(globalThis);
