// The gallery fixture: verdict buttons and a note in each item's slot, as the Asks page will fill them.
"use strict";
const { el } = PL;
const verdicts = {};
PL.nav("");
function count() { document.getElementById("answered").textContent = Object.keys(verdicts).length + " answered"; }
const g = PL.gallery(document.getElementById("gallery"), window.demoItems, {
  slot(item, i, box) {
    const pick = el("div", { class: "segmented", role: "group", "aria-label": "Verdict on " + item.label });
    const draw = () => PL.segmented(pick, [{ value: "yes", label: "Looks right" }, { value: "change", label: "Change it" }, { value: "no", label: "No" }], verdicts[i], (v) => { verdicts[i] = v; draw(); count(); });
    draw();
    box.append(el("div", { class: "fields" }, el("div", { class: "field" }, "Verdict", pick),
      el("label", { class: "field" }, "Note", el("textarea", { class: "text-input", rows: "2", placeholder: "What to change" }))));
  },
  overlay() {}, // where a drawing layer goes
});
document.getElementById("send").addEventListener("click", async () => {
  const missing = window.demoItems.length - Object.keys(verdicts).length;
  if (missing && !(await PL.confirm({ title: "Send with " + missing + " unanswered?", body: "The agent gets your verdicts and notes as they are now.", ok: "Send" }))) return;
  PL.toast("Sent (demo: nothing left the page).");
});
window.demoGallery = g;
