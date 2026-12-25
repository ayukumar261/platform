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

// Call Requests
import { Provider } from "@repo/proto/calls/v1/events";
import { Carrier } from "@repo/proto/calls/v1/requests";

// Clients
import type { Database } from "../../clients/database.ts";
import type { DB } from "../../clients/database.types.ts";
import type { CallRequest } from "../../clients/nats.ts";

// App
import { createApp } from "../../index.ts";

// Errors
import { ServiceUnavailableError } from "../../lib/errors/index.ts";

// Constants
const UUID = /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/;
const ALLOWED_PHONE_NUMBER = "+16695776260";
const PHONE_NUMBER = "+16692011081";
const CALL_ID = "7d9f2c1e-5b3a-4c8d-9e6f-1a2b3c4d5e6f";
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
 * @param rows - The snake_case rows that most queries return, as PostgreSQL would.
 * @param eventRows - The snake_case rows that call_events queries return.
 * @returns The database and the queries it has received.
 */
function fakeDatabase(
  rows: Record<string, unknown>[],
  eventRows: Record<string, unknown>[] = [],
): {
  database: Database;
  queries: CompiledQuery[];
} {
  const queries: CompiledQuery[] = [];

  // Answer every query with the given rows
  const driver = new DummyDriver();
  driver.acquireConnection = async () => ({
    async executeQuery<R>(query: CompiledQuery): Promise<QueryResult<R>> {
      queries.push(query);
      if (query.sql.includes('from "call_events"')) {
        return { rows: eventRows as R[] };
      }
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

test("POST /call saves the call, queues it, and returns its ID", async (t) => {
  const { database, queries } = fakeDatabase([STORED_AGENT]);
  const requests: CallRequest[] = [];
  let savedBeforeQueueing = false;
  const url = await listen(
    t,
    createApp(database, async (request) => {
      savedBeforeQueueing = queries.some(({ sql }) => sql.startsWith("insert"));
      requests.push(request);
    }),
  );
  const response = await postCall(
    url,
    JSON.stringify({ to: ALLOWED_PHONE_NUMBER, agentId: AGENT_ID }),
  );

  assert.equal(response.status, 202);
  const { callId, ...rest } = (await response.json()) as { callId: string };
  assert.match(callId, UUID);
  assert.deepEqual(rest, {});
  assert.ok(savedBeforeQueueing);
  assert.deepEqual(requests, [
    {
      callId,
      from: PHONE_NUMBER,
      to: ALLOWED_PHONE_NUMBER,
      carrier: Carrier.TWILIO,
      provider: Provider.CARTESIA,
      providerAgentId: "agent_123",
    },
  ]);
  assert.deepEqual(
    queries.map(({ sql, parameters }) => ({ sql, parameters })),
    [
      {
        sql: 'select "provider", "provider_agent_id" from "agents" where "id" = $1',
        parameters: [AGENT_ID],
      },
      {
        sql: 'insert into "calls" ("id", "direction", "from", "to") values ($1, $2, $3, $4)',
        parameters: [callId, "outbound", PHONE_NUMBER, ALLOWED_PHONE_NUMBER],
      },
    ],
  );
});

test("POST /call marks the call as failed when NATS does not confirm it", async (t) => {
  const { database, queries } = fakeDatabase([STORED_AGENT]);
  const url = await listen(
    t,
    createApp(database, async () => {
      throw new ServiceUnavailableError({
        code: "nats_unavailable",
        message: "Test failure.",
      });
    }),
  );
  const response = await postCall(
    url,
    JSON.stringify({ to: ALLOWED_PHONE_NUMBER, agentId: AGENT_ID }),
  );

  assert.equal(response.status, 503);
  const insert = queries.find(({ sql }) => sql.startsWith("insert"));
  const update = queries.at(-1);
  assert.equal(
    update?.sql,
    'update "calls" set "ended_at" = $1, "failure_code" = $2, "failure_message" = $3 where "id" = $4',
  );
  const [endedAt, ...rest] = update.parameters;
  assert.ok(endedAt instanceof Date);
  assert.deepEqual(rest, [
    "nats_unavailable",
    "Test failure.",
    insert?.parameters[0],
  ]);
});

test("POST /call does not queue a call that cannot be saved", async (t) => {
  const publish = t.mock.fn(async () => {});
  const { database } = fakeDatabase([STORED_AGENT]);
  t.mock.method(database, "insertInto", () => {
    throw new Error("The database is unavailable");
  });
  const url = await listen(t, createApp(database, publish));
  const response = await postCall(
    url,
    JSON.stringify({ to: ALLOWED_PHONE_NUMBER, agentId: AGENT_ID }),
  );
  assert.equal(response.status, 500);
  assert.equal(publish.mock.callCount(), 0);
});

test("POST /call rejects an unknown agentId with HTTP 404 before queueing it", async (t) => {
  const publish = t.mock.fn(async () => {});
  const { database } = fakeDatabase([]);
  const url = await listen(t, createApp(database, publish));
  const response = await postCall(
    url,
    JSON.stringify({ to: ALLOWED_PHONE_NUMBER, agentId: AGENT_ID }),
  );

  assert.equal(response.status, 404);
  assert.deepEqual(await response.json(), {
    error: {
      code: "agent_not_found",
      message: "No agent exists with this agentId.",
    },
  });
  assert.equal(publish.mock.callCount(), 0);
});

test("POST /call rejects other destination numbers with HTTP 403 before queueing it", async (t) => {
  const publish = t.mock.fn(async () => {});
  const { database } = fakeDatabase([STORED_AGENT]);
  const url = await listen(t, createApp(database, publish));

  // Check numbers that are close to the allowed number
  for (const to of [
    "+15551234567",
    "+916695776260",
    "+19452412003",
    "+166957762600",
  ]) {
    const response = await postCall(
      url,
      JSON.stringify({ to, agentId: AGENT_ID }),
    );
    assert.equal(response.status, 403, to);
    assert.deepEqual(await response.json(), {
      error: {
        code: "destination_not_allowed",
        message: "Calls are limited to the configured test number.",
      },
    });
  }
  assert.equal(publish.mock.callCount(), 0);
});

test("POST /call rejects invalid input with HTTP 400 before queueing it", async (t) => {
  const publish = t.mock.fn(async () => {});
  const { database } = fakeDatabase([STORED_AGENT]);
  const url = await listen(t, createApp(database, publish));

  // Check empty bodies, malformed JSON, and a schema validation failure
  for (const scenario of [
    { body: "", code: "invalid_phone_number" },
    { body: "{", code: "invalid_json" },
    { body: '{"to":"6695776260"}', code: "invalid_phone_number" },
  ]) {
    const response = await postCall(url, scenario.body);
    assert.equal(response.status, 400, scenario.body);
    const result = (await response.json()) as {
      error: { code: string; message: string };
    };
    assert.deepEqual(Object.keys(result.error).sort(), ["code", "message"]);
    assert.equal(result.error.code, scenario.code, scenario.body);
  }
  assert.equal(publish.mock.callCount(), 0);
});

test("POST /call rejects oversized and unsupported bodies before queueing it", async (t) => {
  const publish = t.mock.fn(async () => {});
  const { database } = fakeDatabase([STORED_AGENT]);
  const url = await listen(t, createApp(database, publish));

  const scenarios: {
    body: string;
    headers: Record<string, string>;
    status: number;
    code: string;
  }[] = [
    {
      body: JSON.stringify({ to: "x".repeat(5000), agentId: AGENT_ID }),
      headers: {},
      status: 413,
      code: "payload_too_large",
    },
    {
      body: "{}",
      headers: { "Content-Type": "text/plain" },
      status: 415,
      code: "unsupported_media_type",
    },
    {
      body: "{}",
      headers: { "Content-Type": "application/json; charset=iso-8859-1" },
      status: 415,
      code: "unsupported_media_type",
    },
    {
      body: "{}",
      headers: { "Content-Encoding": "gzip" },
      status: 415,
      code: "unsupported_media_type",
    },
  ];
  for (const scenario of scenarios) {
    const response = await postCall(url, scenario.body, scenario.headers);
    assert.equal(response.status, scenario.status, scenario.code);
    const result = (await response.json()) as { error: { code: string } };
    assert.equal(result.error.code, scenario.code);
  }
  assert.equal(publish.mock.callCount(), 0);
});

test("GET /call/:id returns the call with its events and transcript", async (t) => {
  const { database, queries } = fakeDatabase(
    [
      {
        id: CALL_ID,
        direction: "outbound",
        from: PHONE_NUMBER,
        to: ALLOWED_PHONE_NUMBER,
        created_at: new Date("2026-12-24T10:00:00Z"),
        answered_at: new Date("2026-12-24T10:00:05Z"),
        answered_by: "sip",
        ended_at: null,
        ended_by: null,
        failure_code: null,
        failure_message: null,
      },
    ],
    [
      {
        id: "event-1",
        type: "call_answered",
        occurred_at: new Date("2026-12-24T10:00:05Z"),
        payload: { sip_call_id: "sip_123", answered_by: "ANSWERED_BY_SIP" },
      },
      {
        id: "event-2",
        type: "agent_said",
        occurred_at: new Date("2026-12-24T10:00:06Z"),
        payload: { text: "Hello" },
      },
    ],
  );
  const url = await listen(
    t,
    createApp(database, async () => {}),
  );
  const response = await fetch(`${url}/call/${CALL_ID}`);

  assert.equal(response.status, 200);
  assert.deepEqual(await response.json(), {
    id: CALL_ID,
    direction: "outbound",
    from: PHONE_NUMBER,
    to: ALLOWED_PHONE_NUMBER,
    createdAt: "2026-12-24T10:00:00.000Z",
    answeredAt: "2026-12-24T10:00:05.000Z",
    answeredBy: "sip",
    endedAt: null,
    endedBy: null,
    failureCode: null,
    failureMessage: null,
    events: [
      {
        id: "event-1",
        type: "call_answered",
        occurredAt: "2026-12-24T10:00:05.000Z",
        payload: { sipCallId: "sip_123", answeredBy: "ANSWERED_BY_SIP" },
      },
      {
        id: "event-2",
        type: "agent_said",
        occurredAt: "2026-12-24T10:00:06.000Z",
        payload: { text: "Hello" },
      },
    ],
  });
  assert.deepEqual(
    queries.map(({ parameters }) => parameters),
    [[CALL_ID], [CALL_ID]],
  );
  assert.match(
    queries[1]!.sql,
    /where "call_id" = \$1 order by "occurred_at", "id"$/,
  );
});

test("GET /call/:id returns no events for a queued call", async (t) => {
  const { database } = fakeDatabase([{ id: CALL_ID, answered_at: null }]);
  const url = await listen(
    t,
    createApp(database, async () => {}),
  );
  const response = await fetch(`${url}/call/${CALL_ID}`);
  assert.equal(response.status, 200);
  assert.deepEqual(await response.json(), {
    id: CALL_ID,
    answeredAt: null,
    events: [],
  });
});

test("GET /call/:id rejects an unknown call with HTTP 404", async (t) => {
  const { database } = fakeDatabase([]);
  const url = await listen(
    t,
    createApp(database, async () => {}),
  );
  const response = await fetch(`${url}/call/${CALL_ID}`);
  assert.equal(response.status, 404);
  assert.deepEqual(await response.json(), {
    error: { code: "call_not_found", message: "No call exists with this ID." },
  });
});

test("GET /call/:id rejects a malformed ID with HTTP 400 before querying", async (t) => {
  const { database, queries } = fakeDatabase([]);
  const url = await listen(
    t,
    createApp(database, async () => {}),
  );
  const response = await fetch(`${url}/call/123`);
  assert.equal(response.status, 400);
  assert.deepEqual(await response.json(), {
    error: {
      code: "invalid_call_id",
      message: "Provide the call ID as a UUID.",
    },
  });
  assert.equal(queries.length, 0);
});
