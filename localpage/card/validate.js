// What the host page accepts from a card. Pure functions with no page around them, so they are
// tested alone (_validate.test.mjs). The card is untrusted: anything that is not exactly one of
// the three messages below, with strings of bounded size, is dropped.
var CARD_LIMITS = { answers: 64, name: 128, value: 8192, height: 100000 };

function cardOwnKeys(value) {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) return null;
  return Object.keys(value);
}

// cardAnswers returns a clean copy of a name -> string map, or null when it is out of bounds.
function cardAnswers(value) {
  var keys = cardOwnKeys(value);
  if (!keys || keys.length > CARD_LIMITS.answers) return null;
  var out = Object.create(null);
  for (var i = 0; i < keys.length; i++) {
    var name = keys[i], v = value[name];
    if (name.length === 0 || name.length > CARD_LIMITS.name) return null;
    if (typeof v !== 'string' || v.length > CARD_LIMITS.value) return null;
    out[name] = v;
  }
  return out;
}

// cardMessage returns the message in a fixed shape, or null to drop it.
//   {type: 'ready'}
//   {type: 'size', height: '412'}      a whole number of CSS pixels, as a string
//   {type: 'answers', answers: {name: 'value', ...}}
function cardMessage(data) {
  var keys = cardOwnKeys(data);
  if (!keys || typeof data.type !== 'string') return null;
  if (data.type === 'ready') {
    return keys.length === 1 ? { type: 'ready' } : null;
  }
  if (data.type === 'size') {
    if (keys.length !== 2 || typeof data.height !== 'string' || !/^[0-9]{1,6}$/.test(data.height)) return null;
    var height = parseInt(data.height, 10);
    return height <= CARD_LIMITS.height ? { type: 'size', height: height } : null;
  }
  if (data.type === 'answers') {
    if (keys.length !== 2) return null;
    var answers = cardAnswers(data.answers);
    return answers ? { type: 'answers', answers: answers } : null;
  }
  return null;
}

// cardSizeGuard keeps a card from moving the host's buttons under the pointer by resizing its
// frame: at most four size changes are applied in any second (the rest are ignored), and a press
// on a host button within half a second of an applied change is ignored. now is in milliseconds.
var CARD_SIZE_RULES = { perSecond: 4, settle: 500 };
function cardSizeGuard() {
  var applied = [], last = -Infinity;
  return {
    // resize reports whether a change of the frame's height may be applied now, and counts it.
    resize: function (now) {
      while (applied.length && now - applied[0] >= 1000) applied.shift();
      if (applied.length >= CARD_SIZE_RULES.perSecond) return false;
      applied.push(now);
      last = now;
      return true;
    },
    // pressable reports whether a press on a host button counts now.
    pressable: function (now) { return now - last >= CARD_SIZE_RULES.settle; }
  };
}
