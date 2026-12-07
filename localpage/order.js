// The ordering logic of the board's Backlog column, with nothing of the page in it: given one
// repository's list of item ids and what the person did, which move to ask the server for, and how
// the list looks after it. The drag handler and the "move to position" control both use it, and
// _order.test.js runs it under Node.
(function (root) {
  "use strict";

  // dropMove is the request for dropping item id before or after item target; null when that
  // changes nothing or cannot be done.
  function dropMove(list, id, target, place) {
    if (id === target || !list.includes(id) || !list.includes(target)) return null;
    if (place !== "before" && place !== "after") return null;
    const request = { id: id, target: target, place: place };
    return same(applyMove(list, request), list) ? null : request;
  }

  // positionMove is the request that puts item id at a one-based position in its list; a position
  // past either end is the end. null when the item is already there.
  function positionMove(list, id, position) {
    const rest = list.filter((other) => other !== id);
    if (rest.length === list.length || rest.length === 0) return null;
    const at = Math.min(Math.max(Math.round(position), 1), list.length);
    const request = at === 1 ? { id: id, target: rest[0], place: "before" } : { id: id, target: rest[at - 2], place: "after" };
    return same(applyMove(list, request), list) ? null : request;
  }

  // applyMove is the list after the server has done the request.
  function applyMove(list, request) {
    const rest = list.filter((other) => other !== request.id);
    const at = rest.indexOf(request.target) + (request.place === "after" ? 1 : 0);
    rest.splice(at, 0, request.id);
    return rest;
  }

  function same(a, b) {
    return a.length === b.length && a.every((v, i) => v === b[i]);
  }

  const api = { dropMove: dropMove, positionMove: positionMove, applyMove: applyMove };
  if (typeof module === "object" && module.exports) module.exports = api;
  else root.partylineOrder = api;
})(typeof globalThis !== "undefined" ? globalThis : this);
