// Node.js
import assert from "node:assert/strict";
import { test } from "node:test";

// Logs
import { log } from "./index.ts";

test("each log line is one JSON object in the bridge's format", (t) => {
  const print = t.mock.method(console, "log", () => {});

  log.error("Store call event failed", { error: "connection refused" });

  assert.equal(print.mock.callCount(), 1);
  const entry = JSON.parse(String(print.mock.calls[0]?.arguments[0]));
  assert.equal(entry.level, "ERROR");
  assert.equal(entry.message, "Store call event failed");
  assert.equal(entry.error, "connection refused");
  assert.ok(!Number.isNaN(Date.parse(entry.time)));
});
