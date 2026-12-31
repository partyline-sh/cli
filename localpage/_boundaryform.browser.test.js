"use strict";
const { test } = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { spawnSync } = require("node:child_process");

test("browser controls and five screenshots", { skip: !process.env.CHROME && "Set CHROME to run browser verification" }, () => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "boundary-browser-test-"));
  try {
    const result = spawnSync(process.execPath, [path.join(__dirname, "_boundaryform.browser.cjs"), root], {
      env: process.env, encoding: "utf8", timeout: 60000,
    });
    assert.equal(result.error, undefined);
    assert.equal(result.status, 0, result.stderr);
    assert.equal(fs.readdirSync(root).filter((f) => f.endsWith(".png")).length, 5);
  } finally {
    fs.rmSync(root, { recursive: true, force: true });
  }
});

test("browser harness handles a missing Chrome and cleans up its profile and server", () => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "boundary-harness-test-"));
  try {
    const result = spawnSync(process.execPath, [path.join(__dirname, "_boundaryform.browser.cjs"), path.join(root, "shots")], {
      env: { ...process.env, TMPDIR: root, TMP: root, TEMP: root, CHROME: path.join(root, "missing-chrome") },
      encoding: "utf8", timeout: 5000,
    });
    assert.equal(result.error, undefined); // An open server or uncleared timer would time out.
    assert.equal(result.status, 1);
    assert.match(result.stderr, /ENOENT/);
    assert.deepEqual(fs.readdirSync(root), ["shots"]);
  } finally {
    fs.rmSync(root, { recursive: true, force: true });
  }
});
