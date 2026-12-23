// Node.js
import assert from "node:assert/strict";
import { once } from "node:events";
import { createServer, type RequestListener } from "node:http";
import { test, type TestContext } from "node:test";

// Kysely
import {
  CamelCasePlugin,
  type CompiledQuery,
  DummyDriver,
  Kysely,
  PostgresAdapter,
  PostgresIntrospector,
  PostgresQueryCompiler,
  type QueryResult,
} from "kysely";

// Clients
import type { Database } from "./clients/database.ts";
import type { DB } from "./clients/database.types.ts";

// App
import { createApp, loadConfiguration } from "./index.ts";

// Errors
import { ForbiddenError } from "./lib/errors/index.ts";

// Constants
const TEST_ENVIRONMENT = {
  API_PORT: "3000",
  BRIDGE_API_TOKEN: "test-bridge-token",
  BRIDGE_URL: "http://127.0.0.1:8080",
  DATABASE_URL: "postgres://postgres:postgres@127.0.0.1:5432/postgres",
  NATS_URL: "nats://127.0.0.1:4222",
};
const ALLOWED_PHONE_NUMBER = "+19452412002";
const AGENT_ID = "019a8f3e-7c1d-7b2a-9e4f-3c5d6e7f8a9b";
const STORED_AGENT = { provider: "cartesia", provider_agent_id: "agent_123" };

/**
 * listen serves a test handler on an unused local port.
 *
 * @param t - The test that closes the server when it ends.
 * @param handler - Answers each request.
 * @returns The server's base URL.
 */
async function listen(
  t: TestContext,
  handler: RequestListener,
): Promise<string> {
  const server = createServer(handler);
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  t.after(async () => {
    server.closeAllConnections();
    await new Promise<void>((resolve, reject) => {
      server.close((error) => (error ? reject(error) : resolve()));
    });
  });
  const address = server.address();
  assert.ok(address && typeof address !== "string");
  return `http://127.0.0.1:${address.port}`;
}

/**
 * fakeDatabase builds a database that records each query instead of sending it.
 *
 * @param rows - The snake_case rows that every query returns, as PostgreSQL would.
 * @returns The database and the queries it has received.
 */
function fakeDatabase(rows: Record<string, unknown>[]): {
  database: Database;
  queries: CompiledQuery[];
} {
  const queries: CompiledQuery[] = [];

  // Answer every query with the given rows
  const driver = new DummyDriver();
  driver.acquireConnection = async () => ({
    async executeQuery<R>(query: CompiledQuery): Promise<QueryResult<R>> {
      queries.push(query);
      return { rows: rows as R[] };
    },
    async *streamQuery() {},
  });

  // Compile PostgreSQL with the same column mapping as createDatabase
  const database = new Kysely<DB>({
    dialect: {
      createAdapter: () => new PostgresAdapter(),
      createDriver: () => driver,
      createIntrospector: (db) => new PostgresIntrospector(db),
      createQueryCompiler: () => new PostgresQueryCompiler(),
    },
    plugins: [new CamelCasePlugin()],
  });
  return { database, queries };
}

/**
 * postCall sends POST /call with a JSON content type.
 *
 * @param url - The API's base URL.
 * @param body - The raw request body.
 * @param headers - Headers that add to or replace the JSON content type.
 * @returns The API's response.
 */
function postCall(
  url: string,
  body: string,
  headers: Record<string, string> = {},
): Promise<Response> {
  return fetch(`${url}/call`, {
    method: "POST",
    headers: { "Content-Type": "application/json", ...headers },
    body,
  });
}

/**
 * captureLogs records the API's log lines for one test instead of printing them.
 *
 * @param t - The test that restores console.log when it ends.
 * @returns A function that returns each log line so far, parsed from JSON.
 */
function captureLogs(t: TestContext): () => Record<string, unknown>[] {
  const print = t.mock.method(console, "log", () => {});
  return () =>
    print.mock.calls.map((call) => JSON.parse(String(call.arguments[0])));
}

test("health probes need no token and unknown routes return JSON", async (t) => {
  const createCall = t.mock.fn(async () => {});
  const { database } = fakeDatabase([STORED_AGENT]);
  const url = await listen(
    t,
    createApp(loadConfiguration(TEST_ENVIRONMENT), database, { createCall }),
  );
  const health = await fetch(`${url}/health`);
  assert.equal(health.status, 200);
  assert.deepEqual(await health.json(), { status: "ok" });
  const missing = await fetch(`${url}/missing`);
  assert.equal(missing.status, 404);
  assert.deepEqual(await missing.json(), {
    error: {
      code: "not_found",
      message: "The requested endpoint does not exist.",
    },
  });
  assert.equal(createCall.mock.callCount(), 0);
});

test("named errors expose only their safe fields", async (t) => {
  const { database } = fakeDatabase([STORED_AGENT]);
  const url = await listen(
    t,
    createApp(loadConfiguration(TEST_ENVIRONMENT), database, {
      async createCall() {
        throw new ForbiddenError({
          code: "call_not_allowed",
          message: "This call is not permitted.",
        });
      },
    }),
  );
  const response = await postCall(
    url,
    JSON.stringify({ to: ALLOWED_PHONE_NUMBER, agentId: AGENT_ID }),
  );
  assert.equal(response.status, 403);
  assert.deepEqual(await response.json(), {
    error: { code: "call_not_allowed", message: "This call is not permitted." },
  });
});

test("the wrong method on a known endpoint gets 405 with Allow", async (t) => {
  const { database } = fakeDatabase([STORED_AGENT]);
  const url = await listen(
    t,
    createApp(loadConfiguration(TEST_ENVIRONMENT), database, {
      async createCall() {
        throw new Error("The bridge must not be called");
      },
    }),
  );
  for (const path of ["/call", "/agents"]) {
    const response = await fetch(`${url}${path}`);
    assert.equal(response.status, 405);
    assert.equal(response.headers.get("allow"), "POST");
    assert.deepEqual(await response.json(), {
      error: {
        code: "method_not_allowed",
        message: "Use POST for this endpoint.",
      },
    });
  }
});

test("a rejected request is logged as a warning without its body", async (t) => {
  const logs = captureLogs(t);
  const { database } = fakeDatabase([STORED_AGENT]);
  const url = await listen(
    t,
    createApp(loadConfiguration(TEST_ENVIRONMENT), database, {
      async createCall() {
        throw new Error("The bridge must not be called");
      },
    }),
  );
  const response = await postCall(
    url,
    JSON.stringify({ to: "+15551234567", agentId: AGENT_ID }),
  );
  assert.equal(response.status, 403);

  const [entry] = logs();
  assert.equal(entry?.level, "WARN");
  assert.equal(entry?.msg, "Request rejected");
  assert.equal(entry?.path, "/call");
  assert.equal(entry?.status, 403);
  assert.equal(entry?.code, "destination_not_allowed");
  assert.ok(!JSON.stringify(logs()).includes("+15551234567"));
});

test("unexpected errors receive a generic 500 without leaking their details", async (t) => {
  const logs = captureLogs(t);
  const { database } = fakeDatabase([STORED_AGENT]);
  const url = await listen(
    t,
    createApp(loadConfiguration(TEST_ENVIRONMENT), database, {
      async createCall() {
        throw Object.assign(new Error("private-secret"), { status: 400 });
      },
    }),
  );
  const response = await postCall(
    url,
    JSON.stringify({ to: ALLOWED_PHONE_NUMBER, agentId: AGENT_ID }),
  );
  assert.equal(response.status, 500);
  assert.deepEqual(await response.json(), {
    error: { code: "internal_error", message: "An unexpected error occurred." },
  });
  assert.equal(logs().length, 1);
  assert.ok(!JSON.stringify(logs()).includes("private-secret"));

  // Check that the log names the failing route and the error class
  const [entry] = logs();
  assert.equal(entry?.level, "ERROR");
  assert.equal(entry?.msg, "Request failed");
  assert.equal(entry?.method, "POST");
  assert.equal(entry?.path, "/call");
  assert.equal(entry?.error, "Error");
});

test("configuration uses the explicitly configured port", () => {
  assert.deepEqual(loadConfiguration(TEST_ENVIRONMENT), {
    port: 3000,
    bridgeApiToken: "test-bridge-token",
    bridgeURL: "http://127.0.0.1:8080",
    databaseURL: "postgres://postgres:postgres@127.0.0.1:5432/postgres",
    natsURL: "nats://127.0.0.1:4222",
  });
  assert.equal(
    loadConfiguration({ ...TEST_ENVIRONMENT, API_PORT: "4500" }).port,
    4500,
  );
});

test("configuration reports all missing settings without their values", () => {
  assert.throws(
    () => loadConfiguration({}),
    /BRIDGE_API_TOKEN, BRIDGE_URL, API_PORT, DATABASE_URL, NATS_URL/,
  );
  for (const name of Object.keys(TEST_ENVIRONMENT)) {
    for (const value of ["", " ", undefined]) {
      assert.throws(
        () => loadConfiguration({ ...TEST_ENVIRONMENT, [name]: value }),
        new RegExp(name),
      );
    }
  }
});

test("configuration rejects malformed ports, URLs, and tokens", () => {
  for (const API_PORT of ["", "0", "65536", "NaN", "3.5", "3000abc"]) {
    assert.throws(
      () => loadConfiguration({ ...TEST_ENVIRONMENT, API_PORT }),
      /API_PORT/,
    );
  }
  for (const BRIDGE_URL of [
    "invalid",
    "ws://bridge:8080",
    "http://bridge:8080/path",
    "http://user:private-secret@bridge:8080",
    "http://bridge:8080?token=private-secret",
  ]) {
    assert.throws(
      () => loadConfiguration({ ...TEST_ENVIRONMENT, BRIDGE_URL }),
      (error: unknown) => {
        assert.ok(error instanceof Error);
        assert.equal(
          error.message,
          "Invalid environment variables: BRIDGE_URL",
        );
        return true;
      },
    );
  }
  assert.throws(
    () =>
      loadConfiguration({
        ...TEST_ENVIRONMENT,
        BRIDGE_API_TOKEN: "private secret",
      }),
    /BRIDGE_API_TOKEN/,
  );
  for (const NATS_URL of ["invalid", "http://nats:4222", "nats://nats"]) {
    assert.throws(
      () => loadConfiguration({ ...TEST_ENVIRONMENT, NATS_URL }),
      /NATS_URL/,
    );
  }
  for (const DATABASE_URL of [
    "invalid",
    "postgres://",
    "mysql://postgres:private-secret@127.0.0.1:3306/postgres",
    "http://postgres:private-secret@127.0.0.1:5432/postgres",
    "postgres://postgres:private-secret@:5432/postgres",
    "postgres://postgres:private-secret@127.0.0.1/postgres",
    "postgres://:private-secret@127.0.0.1:5432/postgres",
    "postgres://postgres@127.0.0.1:5432/postgres",
    "postgres://postgres:private-secret@127.0.0.1:5432",
    "postgres://postgres:private-secret@127.0.0.1:5432/",
  ]) {
    assert.throws(
      () => loadConfiguration({ ...TEST_ENVIRONMENT, DATABASE_URL }),
      (error: unknown) => {
        assert.ok(error instanceof Error);
        assert.equal(
          error.message,
          "Invalid environment variables: DATABASE_URL",
        );
        return true;
      },
    );
  }
  assert.equal(
    loadConfiguration({
      ...TEST_ENVIRONMENT,
      DATABASE_URL: "postgresql://postgres:postgres@postgres:5432/postgres",
    }).databaseURL,
    "postgresql://postgres:postgres@postgres:5432/postgres",
  );
});

test("a call we could not confirm names the transport failure under it", async (t) => {
  const logs = captureLogs(t);
  const { database } = fakeDatabase([STORED_AGENT]);
  const url = await listen(
    t,
    createApp(
      loadConfiguration({
        ...TEST_ENVIRONMENT,
        BRIDGE_URL: "http://127.0.0.1:65534",
      }),
      database,
    ),
  );
  const response = await postCall(
    url,
    JSON.stringify({ to: ALLOWED_PHONE_NUMBER, agentId: AGENT_ID }),
  );
  assert.equal(response.status, 503);

  // Check that the cause tells a refused connection from a timeout
  const [entry] = logs();
  assert.equal(entry?.code, "bridge_unavailable");
  const logged = JSON.stringify(entry?.causes);
  assert.ok(logged.includes('"name":"TypeError"'));
  assert.ok(logged.includes('"code":"ECONNREFUSED"'));
});

test("an accepted call records its agent and call ID without the number", async (t) => {
  const logs = captureLogs(t);
  const createCall = t.mock.fn(async () => {});
  const { database } = fakeDatabase([STORED_AGENT]);
  const url = await listen(
    t,
    createApp(loadConfiguration(TEST_ENVIRONMENT), database, { createCall }),
  );
  const response = await postCall(
    url,
    JSON.stringify({ to: ALLOWED_PHONE_NUMBER, agentId: AGENT_ID }),
  );
  assert.equal(response.status, 202);
  const { callId } = (await response.json()) as { callId: string };

  // Check that the log ties the call to its agent without the number
  const [entry] = logs();
  assert.equal(entry?.msg, "Call accepted");
  assert.equal(entry?.call_id, callId);
  assert.equal(entry?.agent_id, AGENT_ID);
  assert.equal(entry?.provider, "cartesia");
  assert.equal(entry?.provider_agent_id, "agent_123");
  assert.ok(!JSON.stringify(logs()).includes(ALLOWED_PHONE_NUMBER));
});
