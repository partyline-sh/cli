// The host page of a card: Partyline's own page, trusted. It frames the card, draws the title and
// the action buttons OUTSIDE the frame, and carries what the person chose back to Partyline.
//
// THE SEAL. The card is untrusted; the frame built in frame() is the boundary, and it is exactly:
//   - <iframe sandbox="allow-scripts">, no allow-same-origin, loaded with srcdoc;
//   - a card document whose policy is default-src 'none'; img-src data:; style-src
//     'unsafe-inline'; script-src and the hash of each inline script present when the card
//     arrived. No network, no script by address, no script added later, no inline handlers;
//   - no <meta http-equiv=refresh> and no <base> (stripped before framing), and this page's own
//     policy lets the frame go nowhere else;
//   - one channel, postMessage, and every message goes through cardMessage (validate.js):
//     ready, size, answers, strings only, bounded. Anything else is dropped;
//   - the card can never send: only a press on a button drawn here does, and this page then
//     ASKS the frame for its answers;
//   - a card that does not say ready within a few seconds, or stops answering, is shown as
//     unresponsive, and this page stays usable;
//   - a press counts only when the person made it (event.isTrusted), and not within half a second
//     of the card resizing its frame, which could have moved the buttons under the pointer; the
//     frame takes at most four size changes a second (cardSizeGuard, validate.js).
// Nothing in the card's HTML is sanitised beyond the strips in card_html.go. Do not loosen the sandbox or the
// policy to make a card work, and never write card text into this page except as textContent.
(function () {
  'use strict';
  var READY_WAIT = 4000, ANSWER_WAIT = 2000;
  var data = JSON.parse(document.getElementById('card-data').textContent);
  var native = data.channel === 'viewer' && window.webkit && window.webkit.messageHandlers && window.webkit.messageHandlers.partyline;
  var stage = document.getElementById('stage'), status = document.getElementById('status'), bar = document.getElementById('actions');
  var view = null, ready = false, finished = false, leaving = false, token = '', waiting = null, buttons = [];
  var sizes = cardSizeGuard(), height = '';

  function say(text, problem) {
    status.textContent = text;
    status.hidden = !text;
    status.className = problem ? 'problem' : '';
  }

  // tell carries one event to Partyline. In the viewer it goes to the window; on the local page
  // server it is a POST to this page's own origin with the page's token.
  function tell(event) {
    event.rev = data.rev;
    if (data.channel === 'viewer') {
      if (native) native.postMessage(JSON.stringify(event));
      return Promise.resolve(true);
    }
    if (data.channel !== 'served') return Promise.resolve(false);
    return session().then(function () {
      return fetch('/api/card/event', { method: 'POST', headers: { 'Content-Type': 'application/json', 'X-Partyline-Token': token }, body: JSON.stringify(event) });
    }).then(function (res) { return res.ok; }, function () { return false; });
  }
  function session() {
    if (token) return Promise.resolve();
    return fetch('/api/session').then(function (res) { return res.json(); }).then(function (body) { token = String(body.token || ''); });
  }

  function frame() {
    view = document.createElement('iframe');
    // The whole sandbox. allow-same-origin, allow-forms, allow-popups and allow-top-navigation
    // are absent on purpose.
    view.setAttribute('sandbox', 'allow-scripts');
    view.setAttribute('title', data.title);
    view.srcdoc = data.document;
    stage.appendChild(view);
  }

  // collect asks the frame for its answers and resolves with them, or with null when the card
  // does not answer in time.
  function collect() {
    return new Promise(function (resolve) {
      if (!ready || !view.contentWindow) { resolve(null); return; }
      var timer = setTimeout(function () { waiting = null; resolve(null); }, ANSWER_WAIT);
      waiting = function (answers) { clearTimeout(timer); waiting = null; resolve(answers); };
      view.contentWindow.postMessage({ type: 'collect' }, '*');
    });
  }

  window.addEventListener('message', function (event) {
    if (!view || event.source !== view.contentWindow) return;
    var message = cardMessage(event.data);
    if (!message) return;
    if (message.type === 'ready') {
      if (ready) return;
      ready = true;
      say('', false);
      buttons.forEach(function (b) { b.disabled = false; });
      if (Object.keys(data.kept).length) view.contentWindow.postMessage({ type: 'restore', answers: data.kept }, '*');
      tell({ event: 'ready' });
    } else if (message.type === 'size') {
      var next = Math.max(40, Math.min(message.height, 20000)) + 'px';
      if (next !== height && sizes.resize(Date.now())) { height = next; view.style.height = next; }
    } else if (message.type === 'answers' && waiting) {
      waiting(message.answers);
    }
  });

  function finish(text) {
    finished = true;
    buttons.forEach(function (b) { b.disabled = true; });
    if (data.channel === 'served') { say(text + ' You can close this tab.', false); stage.hidden = true; bar.hidden = true; }
  }

  function press(action, event) {
    if (finished || !event.isTrusted || !sizes.pressable(Date.now())) return;
    buttons.forEach(function (b) { b.disabled = true; });
    collect().then(function (answers) {
      var event = { event: 'result', action: action.id, answers: answers || {} };
      if (!answers) { event.unresponsive = true; say('The card did not answer. Your choice was sent without its fields.', true); }
      return tell(event);
    }).then(function (sent) {
      if (sent) finish('Sent.'); else { say('Partyline could not be reached, so nothing was sent.', true); buttons.forEach(function (b) { b.disabled = false; }); }
    });
  }

  function close() {
    if (finished) return;
    tell({ event: 'closed' }).then(function () { finish('Closed.'); });
  }

  // snapshot hands Partyline the answers as they stand, before the card is replaced by its next
  // version. The viewer calls it; on the local page server the poll below does.
  function snapshot() {
    return collect().then(function (answers) { return tell({ event: 'kept', answers: answers || {} }); });
  }
  Object.defineProperty(window, 'partylineHost', { value: Object.freeze({ snapshot: snapshot }) });

  function poll() {
    if (finished || leaving) return;
    fetch('/api/card/poll').then(function (res) { return res.ok ? res.json() : null; }).then(function (body) {
      if (!body || body.gone) { finish('This card is no longer open.'); return; }
      if (body.rev !== data.rev) {
        leaving = true;
        snapshot().then(function () { location.reload(); });
        return;
      }
      setTimeout(poll, 1000);
    }, function () { finish('Partyline stopped serving this card.'); });
  }

  document.title = 'Partyline · ' + data.title;
  document.getElementById('title').textContent = data.title;
  document.querySelector('main').style.width = (data.width + 34) + 'px';
  document.getElementById('close').addEventListener('click', close);
  if (data.channel === 'file') document.getElementById('close').hidden = true;
  data.actions.forEach(function (action) {
    var b = document.createElement('button');
    b.type = 'button';
    b.textContent = action.label;
    b.setAttribute('data-action', action.id);
    b.className = (action.default ? 'default ' : '') + (action.danger ? 'danger' : '');
    b.disabled = true;
    b.addEventListener('click', function (event) { press(action, event); });
    bar.appendChild(b);
    buttons.push(b);
  });
  bar.hidden = data.actions.length === 0 || data.channel === 'file';
  frame();
  setTimeout(function () {
    if (!ready) say('This card is not responding. Close it, or wait.', true);
  }, READY_WAIT);
  if (data.channel === 'served') {
    setTimeout(poll, 1000);
    window.addEventListener('pagehide', function () {
      if (finished || leaving || !token) return;
      navigator.sendBeacon('/api/card/bye', token);
    });
    session();
  }
})();
