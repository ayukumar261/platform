// Node.js
import assert from "node:assert/strict";
import { test } from "node:test";

// Express
import type { NextFunction, Request, Response } from "express";

// Errors
import { errorHandler } from "./handler.ts";

test("a failure after the response started is logged and ends the response", (t) => {
  const print = t.mock.method(console, "log", () => {});
  const destroy = t.mock.fn();
  const next = t.mock.fn();
  const req = {
    method: "POST",
    path: "/call",
    socket: { remoteAddress: "127.0.0.1" },
  } as unknown as Request;
  const res = { headersSent: true, destroy } as unknown as Response;

  errorHandler(new Error("late"), req, res, next as unknown as NextFunction);

  assert.equal(destroy.mock.callCount(), 1);
  assert.equal(next.mock.callCount(), 0);
  const entry = JSON.parse(String(print.mock.calls[0]?.arguments[0]));
  assert.equal(entry.level, "ERROR");
  assert.equal(entry.message, "Request failed");
  assert.equal(entry.path, "/call");
});
