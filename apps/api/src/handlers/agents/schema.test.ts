// Node.js
import assert from "node:assert/strict";
import { test } from "node:test";

// Handlers
import { parseCreateAgentRequest } from "./schema.ts";

// Constants
const AGENT = {
  name: "Support",
  provider: "cartesia",
  providerAgentId: "agent_123",
};

/**
 * expectBadRequest checks that parsing a body fails with a BadRequestError.
 *
 * @param body - The invalid request body.
 * @param code - The error code it should produce.
 */
function expectBadRequest(body: unknown, code: string): void {
  assert.throws(() => parseCreateAgentRequest(body), {
    name: "BadRequestError",
    code,
  });
}

test("parseCreateAgentRequest accepts an agent from a supported provider", () => {
  // Check the agent is the same
  assert.deepEqual(parseCreateAgentRequest(AGENT), AGENT);
});

test("parseCreateAgentRequest rejects other bodies with invalid_request", () => {
  // Try bodies that are not objects
  for (const body of [undefined, null, [], true, 123, "agent_123"]) {
    expectBadRequest(body, "invalid_request");
  }
});

test("parseCreateAgentRequest rejects extra fields with unknown_field", () => {
  // Try fields that cannot be set
  for (const extra of [{ id: "1" }, { provider_agent_id: "agent_123" }]) {
    expectBadRequest({ ...AGENT, ...extra }, "unknown_field");
  }
});

test("parseCreateAgentRequest rejects invalid names with invalid_name", () => {
  // Try missing and blank names
  for (const name of [undefined, null, 123, [], "", "   "]) {
    expectBadRequest({ ...AGENT, name }, "invalid_name");
  }
});

test("parseCreateAgentRequest rejects other providers with unsupported_provider", () => {
  // Try missing and unknown providers
  for (const provider of [undefined, null, 1, "", "Cartesia", "elevenlabs"]) {
    expectBadRequest({ ...AGENT, provider }, "unsupported_provider");
  }
});

test("parseCreateAgentRequest rejects invalid agent IDs with invalid_provider_agent_id", () => {
  // Try missing IDs and IDs with spaces
  for (const id of [undefined, null, 123, "", " ", " agent_123", "a b"]) {
    expectBadRequest(
      { ...AGENT, providerAgentId: id },
      "invalid_provider_agent_id",
    );
  }
});
