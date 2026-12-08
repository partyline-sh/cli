// The Loops board on the local page. It talks only to the server that served it and puts every
// value on the page as text. The one thing it changes is the order of backlog items, through
// order.js: a drop and the "move to position" control both end in the same request.
"use strict";

const order = window.partylineOrder;
let headerToken = "";
let dragged = null; // the card being dragged: { id, list }

function el(tag, attrs, ...children) {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (k === "text") node.textContent = v;
    else if (k === "class") node.className = v;
    else node.setAttribute(k, v);
  }
  node.append(...children);
  return node;
}

function notice(text) {
  const n = document.getElementById("notice");
  n.textContent = text;
  n.hidden = !text;
}

async function get(url, byTimer) {
  const res = await fetch(url, { credentials: "same-origin", cache: "no-store", headers: byTimer ? { "X-Partyline-Timer": "1" } : {} });
  if (!res.ok) throw new Error((await res.text()).trim() || "request refused");
  return res.json();
}

// send asks the server for a move and draws the board again, with the server's reason when it refuses.
async function send(request) {
  if (!request) return;
  try {
    const res = await fetch("/api/backlog/move", {
      method: "POST", credentials: "same-origin",
      headers: { "Content-Type": "application/json", "X-Partyline-Token": headerToken },
      body: JSON.stringify(request),
    });
    const text = res.ok ? "" : (await res.text()).trim() || "The item was not moved.";
    await refresh(false);
    notice(text);
  } catch (err) {
    notice("Could not reach Partyline: " + err.message);
  }
}

// listOf is the ids of one repository's backlog items, in the order drawn.
function listOf(cards, list) {
  return cards.filter((c) => c.backlog && c.list === list).map((c) => c.backlog);
}

function backlogCard(card, cards) {
  const list = listOf(cards, card.list);
  const node = el("li", { class: "item" + (card.movable ? " movable" : "") });
  if (!card.movable) return node;
  node.setAttribute("draggable", "true");
  node.addEventListener("dragstart", (e) => {
    dragged = { id: card.backlog, list: card.list };
    e.dataTransfer.effectAllowed = "move";
    e.dataTransfer.setData("text/plain", card.backlog);
  });
  node.addEventListener("dragend", () => { dragged = null; });
  const place = (e) => (e.clientY - node.getBoundingClientRect().top < node.getBoundingClientRect().height / 2 ? "before" : "after");
  node.addEventListener("dragover", (e) => {
    if (dragged && dragged.list === card.list && dragged.id !== card.backlog) e.preventDefault();
  });
  node.addEventListener("drop", (e) => {
    e.preventDefault();
    if (dragged) send(order.dropMove(list, dragged.id, card.backlog, place(e)));
  });
  // The same move without dragging: for a keyboard, and for a screen too narrow to drag on.
  const now = list.indexOf(card.backlog) + 1;
  const select = el("select", { "aria-label": "Move " + card.title + " to position" });
  list.forEach((_, i) => select.append(el("option", { value: String(i + 1), text: String(i + 1) + " of " + list.length })));
  select.value = String(now);
  const go = el("button", { type: "button", text: "Move" });
  go.addEventListener("click", () => send(order.positionMove(list, card.backlog, Number(select.value))));
  node.append(el("div", { class: "move" }, el("label", {}, "Move to position", select), go));
  return node;
}

function draw(columns) {
  const board = document.getElementById("board");
  board.replaceChildren(...columns.map((col) => {
    const items = col.cards.map((card) => {
      const node = card.backlog ? backlogCard(card, col.cards) : el("li", { class: "item" });
      const lines = [el("div", { class: "title", text: card.title }),
        el("div", { class: "where", text: [card.repo, card.detail, card.where].filter(Boolean).join(" · ") })];
      for (const more of [card.why, card.note]) if (more) lines.push(el("div", { class: "where", text: more }));
      node.prepend(...lines);
      return node;
    });
    if (!items.length) items.push(el("li", { class: "item empty", text: "Nothing here" }));
    return el("section", { class: "column" }, el("h2", { text: col.name + " " }, el("span", { class: "sub", text: String(col.cards.length) })), el("ul", {}, ...items));
  }));
}

async function refresh(byTimer) {
  try {
    if (!headerToken) headerToken = (await get("/api/session", byTimer)).token;
    draw((await get("/api/board", byTimer)).columns);
    if (byTimer !== true) notice("");
  } catch (err) {
    notice("Could not load the board: " + err.message + ". The page's server stops when it has not been used for a while: open the page from Partyline again.");
  }
}

document.addEventListener("visibilitychange", () => { if (!document.hidden) refresh(false); });
setInterval(() => { if (!document.hidden && !dragged) refresh(true); }, 5000);
refresh(false);
