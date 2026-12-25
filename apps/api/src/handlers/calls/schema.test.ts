// Node.js
import assert from "node:assert/strict";
import { test } from "node:test";

// Errors
import { BadRequestError } from "../../lib/errors/index.ts";

// Handlers
import { parseCreateCallRequest, parseGetCallRequest } from "./schema.ts";

// Constants
const AGENT_ID = "019a8f3e-7c1d-7b2a-9e4f-3c5d6e7f8a9b";

/**
 * expectBadRequest checks that parsing body fails with a BadRequestError.
 *
 * @param body - The invalid request body.
 * @param code - The error code the body should produce.
 */
function expectBadRequest(body: unknown, code: string): void {
  assert.throws(
    () => parseCreateCallRequest(body),
    (error: unknown) => {
      assert.ok(error instanceof BadRequestError);
      assert.equal(error.code, code);
      return true;
    },
    `Body: ${JSON.stringify(body)}`,
  );
}

test("parseCreateCallRequest accepts correctly formatted international numbers", () => {
  // Check formatting independently of the endpoint's destination allowlist
  for (const to of [
    "+19452412002",
    "+15551234567",
    "+919452412002",
    "+123456789012345",
  ]) {
    assert.deepEqual(parseCreateCallRequest({ to, agentId: AGENT_ID }), {
      to,
      agentId: AGENT_ID,
    });
  }
});

test("parseCreateCallRequest rejects non-object bodies with invalid_request", () => {
  for (const body of [undefined, null, [], true, 123, "+15551234567"]) {
    expectBadRequest(body, "invalid_request");
  }
});

test("parseCreateCallRequest rejects missing or invalid destinations with invalid_phone_number", () => {
  expectBadRequest({}, "invalid_phone_number");
  for (const to of [
    undefined,
    null,
    15551234567,
    true,
    [],
    {},
    "",
    "5551234567",
    "9452412002",
    "+1",
    "+0123456789",
    "+1234567890123456",
    " +15551234567",
    "+15551234567\n",
    "sip:someone@example.com",
    "+19452412002;ext=123",
  ]) {
    expectBadRequest({ to, agentId: AGENT_ID }, "invalid_phone_number");
  }
});

test("parseCreateCallRequest rejects extra fields with unknown_field", () => {
  for (const extra of [{ carrier: "telnyx" }, { from: "+15551230000" }]) {
    expectBadRequest(
      { to: "+19452412002", agentId: AGENT_ID, ...extra },
      "unknown_field",
    );
  }
});

test("parseCreateCallRequest rejects missing or malformed agent IDs with invalid_agent_id", () => {
  expectBadRequest({ to: "+19452412002" }, "invalid_agent_id");
  for (const agentId of [
    null,
    123,
    "",
    "agent_123",
    "019a8f3e7c1d7b2a9e4f3c5d6e7f8a9b",
    ` ${AGENT_ID}`,
    `${AGENT_ID}0`,
  ]) {
    expectBadRequest({ to: "+19452412002", agentId }, "invalid_agent_id");
  }
});

test("parseGetCallRequest accepts a UUID", () => {
  assert.deepEqual(parseGetCallRequest({ id: AGENT_ID }), { id: AGENT_ID });
});

test("parseGetCallRequest rejects anything else with invalid_call_id", () => {
  for (const id of [undefined, "", "call_123", `${AGENT_ID}0`]) {
    assert.throws(
      () => parseGetCallRequest({ id }),
      (error: unknown) => {
        assert.ok(error instanceof BadRequestError);
        assert.equal(error.code, "invalid_call_id");
        return true;
      },
    );
  }
});
