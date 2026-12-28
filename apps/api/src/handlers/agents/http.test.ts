// Node.js
import assert from "node:assert/strict";
import { once } from "node:events";
import type { AddressInfo } from "node:net";
import { test, type TestContext } from "node:test";

// PostgreSQL
import { Pool } from "pg";

// Clients
import { createDatabase, type Database } from "../../clients/database.ts";

// App
import { createApp } from "../../index.ts";

// Constants
const AGENT = {
  name: "Support",
  provider: "cartesia",
  providerAgentId: "agent_123",
};
const STORED_AGENT = {
  id: "019a8f3e-7c1d-7b2a-9e4f-3c5d6e7f8a9b",
  name: "Support",
  provider: "cartesia",
  provider_agent_id: "agent_123",
  created_at: new Date("2026-11-21T12:00:00.000Z"),
  updated_at: new Date("2026-11-21T12:00:00.000Z"),
};

/**
 * fakeDatabase makes a database that never connects to PostgreSQL.
 *
 * @param t - The test that restores the connection when it ends.
 * @param rows - The snake_case rows that every query returns.
 * @returns The database, and the SQL and parameters of each query.
 */
function fakeDatabase(
  t: TestContext,
  rows: object[],
): { database: Database; queries: unknown[][] } {
  const queries: unknown[][] = [];
  const connection = {
    async query(sql: string, parameters: unknown[]) {
      queries.push([sql, parameters]);
      return { command: "SELECT", rowCount: rows.length, rows };
    },
    release() {},
  };
  t.mock.method(Pool.prototype, "connect", async () => connection);
  return { database: createDatabase("postgres://test"), queries };
}

/**
 * startAPI runs the API on an unused local port.
 *
 * @param t - The test that stops the API when it ends.
 * @param database - The database that stores agents.
 * @returns The API's base URL.
 */
async function startAPI(t: TestContext, database: Database): Promise<string> {
  const server = createApp(database, async () => {}).listen(0, "127.0.0.1");
  t.after(() => server.close());
  await once(server, "listening");
  const { port } = server.address() as AddressInfo;
  return `http://127.0.0.1:${port}`;
}

/**
 * postAgent sends POST /agents.
 *
 * @param url - The API's base URL.
 * @param agent - The agent to send as JSON.
 * @param contentType - The Content-Type header; defaults to JSON.
 * @returns The API's response.
 */
function postAgent(
  url: string,
  agent: object,
  contentType = "application/json",
): Promise<Response> {
  return fetch(`${url}/agents`, {
    method: "POST",
    headers: { "Content-Type": contentType },
    body: JSON.stringify(agent),
  });
}

/**
 * expectError checks that a response is the expected JSON error.
 *
 * @param response - The API's response.
 * @param status - The HTTP status it should have.
 * @param code - The error code it should have.
 * @param message - The error message it should have.
 */
async function expectError(
  response: Response,
  status: number,
  code: string,
  message: string,
): Promise<void> {
  assert.equal(response.status, status);
  assert.deepEqual(await response.json(), { error: { code, message } });
}

test("POST /agents stores the agent and returns it with HTTP 201", async (t) => {
  // Start with a database that stores the agent
  const { database, queries } = fakeDatabase(t, [STORED_AGENT]);
  const url = await startAPI(t, database);

  // Send the agent
  const response = await postAgent(url, AGENT);

  // Check the agent was returned
  assert.equal(response.status, 201);
  assert.deepEqual(await response.json(), {
    id: STORED_AGENT.id,
    name: "Support",
    provider: "cartesia",
    providerAgentId: "agent_123",
    createdAt: "2026-11-21T12:00:00.000Z",
    updatedAt: "2026-11-21T12:00:00.000Z",
  });

  // Check the agent was stored
  assert.deepEqual(queries, [
    [
      'insert into "agents" ("name", "provider", "provider_agent_id") values ($1, $2, $3) on conflict ("provider", "provider_agent_id") do nothing returning *',
      ["Support", "cartesia", "agent_123"],
    ],
  ]);
});

test("POST /agents rejects an existing agent with HTTP 409", async (t) => {
  // Start with a database that already has the agent
  const { database } = fakeDatabase(t, []);
  const url = await startAPI(t, database);

  // Send the agent
  const response = await postAgent(url, AGENT);

  // Check the agent was rejected
  await expectError(
    response,
    409,
    "agent_exists",
    "An agent with this provider agent ID already exists.",
  );
});

test("POST /agents rejects an invalid agent with HTTP 400", async (t) => {
  // Start the API
  const { database, queries } = fakeDatabase(t, []);
  const url = await startAPI(t, database);

  // Send an agent from an unsupported provider
  const response = await postAgent(url, { ...AGENT, provider: "elevenlabs" });

  // Check the agent was rejected
  await expectError(
    response,
    400,
    "unsupported_provider",
    "Provide provider as one of: cartesia.",
  );

  // Check nothing was stored
  assert.deepEqual(queries, []);
});

test("POST /agents rejects a large body with HTTP 413", async (t) => {
  // Start the API
  const { database, queries } = fakeDatabase(t, []);
  const url = await startAPI(t, database);

  // Send an agent with a long name
  const response = await postAgent(url, { ...AGENT, name: "x".repeat(5000) });

  // Check the agent was rejected
  await expectError(
    response,
    413,
    "payload_too_large",
    "Keep the request body within the size limit.",
  );

  // Check nothing was stored
  assert.deepEqual(queries, []);
});

test("POST /agents rejects other content types with HTTP 415", async (t) => {
  // Start the API
  const { database, queries } = fakeDatabase(t, []);
  const url = await startAPI(t, database);

  // Send the agent as plain text
  const response = await postAgent(url, AGENT, "text/plain");

  // Check the agent was rejected
  await expectError(
    response,
    415,
    "unsupported_media_type",
    "Set Content-Type to application/json.",
  );

  // Check nothing was stored
  assert.deepEqual(queries, []);
});
