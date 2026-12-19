// Node 24 resolves an explicit test directory through its package entry point.
// Keep this runner out of the Go embed and include the card tests as well.
const fs = require('node:fs');
const path = require('node:path');

for (const file of fs.readdirSync(__dirname, { recursive: true }).sort()) {
  if (/\.test\.(?:js|mjs|cjs)$/.test(file)) {
    require(path.join(__dirname, file));
  }
}
