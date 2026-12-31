// Partyline's bridge inside a card's frame. It is the card's only capability:
//   card.setAnswer(name, value)   register an answer that is not a form control
// It also answers the host's request for the card's answers by reading the named form controls,
// reports the card's height, restores answers after the card is replaced, and draws the markers
// data-card-recommended, data-card-current and data-card-write-in.
(function () {
  'use strict';
  // WebRTC is a way out that the card's policy does not cover: a peer connection sends packets to
  // an address the page chooses. The macOS viewer turns it off, and here the constructors are
  // taken away before any of the card's scripts run. Only this frame's: a frame the card makes for
  // itself has its own. In a browser no card script runs at all (card_page.go), which is what
  // protects that path; the host policy's webrtc 'block' is ignored by Chrome.
  ['RTCPeerConnection', 'webkitRTCPeerConnection', 'mozRTCPeerConnection', 'RTCDataChannel', 'RTCIceTransport'].forEach(function (name) {
    try { Object.defineProperty(window, name, { value: undefined, writable: false, configurable: false }); } catch (e) { /* already fixed */ }
  });
  var MAX = { answers: 64, name: 128, value: 8192 };
  var host = window.parent, extra = Object.create(null), lastHeight = '';
  function post(message) { try { host.postMessage(message, '*'); } catch (e) { /* the host drops what it cannot read */ } }
  function clip(value, limit) { value = String(value); return value.length > limit ? value.slice(0, limit) : value; }

  function setAnswer(name, value) {
    name = String(name);
    if (!name || name.length > MAX.name) return false;
    if (!(name in extra) && Object.keys(extra).length >= MAX.answers) return false;
    extra[name] = clip(value, MAX.value);
    return true;
  }
  Object.defineProperty(window, 'card', { value: Object.freeze({ setAnswer: setAnswer }) });

  function writeIn(control) { return control.__cardWriteIn || null; }
  function chosen(control) {
    if (control.tagName === 'OPTION') return control.selected;
    return control.checked;
  }

  function answers() {
    var out = Object.create(null), count = 0;
    function put(name, value, many) {
      if (!name || name.length > MAX.name) return;
      if (!(name in out)) { if (count >= MAX.answers) return; count++; out[name] = clip(value, MAX.value); return; }
      if (many) out[name] = clip(out[name] + '\n' + value, MAX.value);
    }
    var controls = document.querySelectorAll('input[name], select[name], textarea[name]');
    for (var i = 0; i < controls.length; i++) {
      var c = controls[i], type = (c.getAttribute('type') || '').toLowerCase();
      if (c.disabled) continue;
      if (c.tagName === 'INPUT' && /^(submit|button|reset|image|file)$/.test(type)) continue;
      if (c.tagName === 'INPUT' && (type === 'radio' || type === 'checkbox')) {
        if (!c.checked) continue;
        var text = writeIn(c);
        put(c.name, text && text.value ? text.value : c.value, type === 'checkbox');
      } else if (c.tagName === 'SELECT') {
        for (var j = 0; j < c.options.length; j++) {
          var o = c.options[j];
          if (!o.selected) continue;
          var other = writeIn(o);
          put(c.name, other && other.value ? other.value : o.value, c.multiple);
        }
      } else {
        put(c.name, c.value, false);
      }
    }
    for (var name in extra) {
      if (name in out) out[name] = extra[name]; else if (count < MAX.answers) { count++; out[name] = extra[name]; }
    }
    return out;
  }

  // restore puts answers back into the controls whose name still exists.
  function restore(kept) {
    if (typeof kept !== 'object' || kept === null) return;
    Object.keys(kept).forEach(function (name) {
      var value = kept[name];
      if (typeof value !== 'string') return;
      var parts = value.split('\n'), matched = false, spare = null;
      var controls = document.querySelectorAll('input[name], select[name], textarea[name]');
      for (var i = 0; i < controls.length; i++) {
        var c = controls[i], type = (c.getAttribute('type') || '').toLowerCase();
        if (c.name !== name) continue;
        if (c.tagName === 'INPUT' && (type === 'radio' || type === 'checkbox')) {
          c.checked = type === 'radio' ? c.value === value : parts.indexOf(c.value) >= 0;
          if (c.checked) matched = true;
          if (writeIn(c)) spare = c;
        } else if (c.tagName === 'SELECT') {
          for (var j = 0; j < c.options.length; j++) {
            var o = c.options[j];
            o.selected = c.multiple ? parts.indexOf(o.value) >= 0 : o.value === value;
            if (o.selected) matched = true;
            if (writeIn(o)) spare = o;
          }
        } else if (!(c.tagName === 'INPUT' && /^(submit|button|reset|image|file|hidden)$/.test(type))) {
          c.value = value; matched = true;
        }
        c.dispatchEvent(new Event('input', { bubbles: true }));
        c.dispatchEvent(new Event('change', { bubbles: true }));
      }
      // A value no option carries was typed into the write-in.
      if (!matched && spare) {
        if (spare.tagName === 'OPTION') spare.selected = true; else spare.checked = true;
        writeIn(spare).value = value;
        (spare.tagName === 'OPTION' ? spare.parentNode : spare).dispatchEvent(new Event('change', { bubbles: true }));
      }
    });
  }

  function badge(element, text, kind) {
    if (element.tagName === 'OPTION') { element.textContent += ' (' + text + ')'; return; }
    var target = element.closest('label') || element;
    if (/^(INPUT|SELECT|TEXTAREA)$/.test(target.tagName)) {
      var span = document.createElement('span'); span.className = 'card-badge ' + kind; span.textContent = text;
      target.insertAdjacentElement('afterend', span);
      return;
    }
    var mark = document.createElement('span'); mark.className = 'card-badge ' + kind; mark.textContent = text;
    target.appendChild(mark);
  }

  function markers() {
    var i, list = document.querySelectorAll('[data-card-recommended]');
    for (i = 0; i < list.length; i++) badge(list[i], 'recommended', 'recommended');
    list = document.querySelectorAll('[data-card-current]');
    for (i = 0; i < list.length; i++) badge(list[i], 'current', 'current');
    list = document.querySelectorAll('[data-card-write-in]');
    for (i = 0; i < list.length; i++) (function (control) {
      var text = document.createElement('input');
      text.type = 'text'; text.className = 'card-write-in'; text.hidden = true;
      text.setAttribute('aria-label', 'Your own answer');
      text.placeholder = 'Your own answer';
      var owner = control.tagName === 'OPTION' ? control.closest('select') : control;
      if (!owner) return;
      (owner.closest('label') || owner).insertAdjacentElement('afterend', text);
      control.__cardWriteIn = text;
      function sync() { var show = chosen(control); text.hidden = !show; if (show && document.activeElement === owner) text.focus(); }
      // A radio hears nothing when another in its group is picked, so listen on the document.
      document.addEventListener('change', sync);
      sync();
    })(list[i]);
  }

  // size reports the card's height when it changes. The host takes at most a few changes a
  // second and ignores the rest, so the height is also sent again every second: one it ignored
  // is applied then.
  function size(again) {
    var height = String(Math.min(100000, Math.ceil(document.documentElement.getBoundingClientRect().height)));
    if (height !== lastHeight || again === true) { lastHeight = height; post({ type: 'size', height: height }); }
  }

  window.addEventListener('message', function (event) {
    if (event.source !== host || typeof event.data !== 'object' || event.data === null) return;
    if (event.data.type === 'collect') post({ type: 'answers', answers: answers() });
    if (event.data.type === 'restore') { restore(event.data.answers); size(); }
  });

  function start() {
    try { markers(); } catch (e) { /* a card with odd markup still shows */ }
    post({ type: 'ready' });
    size();
    if (window.ResizeObserver) new ResizeObserver(size).observe(document.documentElement);
    window.addEventListener('load', size);
    setInterval(function () { size(true); }, 1000);
  }
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', start); else start();
})();
