// Node.js
import assert from "node:assert/strict";
import { test } from "node:test";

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

// Protobuf
import { create, toBinary } from "@bufbuild/protobuf";
import { timestampNow } from "@bufbuild/protobuf/wkt";

// Call Events
import { CallEventSchema } from "@repo/proto/calls/v1/events";

// Clients
import type { Database } from "../../clients/database.ts";
import type { DB } from "../../clients/database.types.ts";

// Handlers
import { type CallEventMessage, handleCallEvent } from "./jetstream.ts";

// Constants
const AGENT_SAID = toBinary(
  CallEventSchema,
  create(CallEventSchema, {
    id: "0b6f7c1e-2d3a-4b5c-8d9e-0f1a2b3c4d5e",
    callId: "20bcefc3-f22d-5e65-a10c-ab17eb921376",
    occurredAt: timestampNow(),
    event: { case: "agentSaid", value: { text: "Hello" } },
  }),
);

/**
 * fakeDatabase builds a database that records each query instead of sending it.
 *
 * @param failure - The error every query throws, if any.
 * @returns The database and the queries it has received.
 */
function fakeDatabase(failure?: Error): {
  database: Database;
  queries: CompiledQuery[];
} {
  const queries: CompiledQuery[] = [];

  // Answer every query with no rows unless it should fail
  const driver = new DummyDriver();
  driver.acquireConnection = async () => ({
    async executeQuery<R>(query: CompiledQuery): Promise<QueryResult<R>> {
      queries.push(query);
      if (failure) throw failure;
      return { rows: [] };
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
 * fakeMessage builds a JetStream message that records how it was settled.
 *
 * @param data - The message's bytes.
 * @returns The message and how it was settled, such as "ack".
 */
function fakeMessage(data: Uint8Array): {
  message: CallEventMessage;
  settled: string[];
} {
  const settled: string[] = [];
  const message: CallEventMessage = {
    subject: "calls.v1.agent_said",
    data,
    ack: () => {
      settled.push("ack");
    },
    nak: (delay) => {
      settled.push(`nak ${delay}`);
    },
    term: () => {
      settled.push("term");
    },
  };
  return { message, settled };
}

test("a valid event is stored, then acknowledged", async () => {
  const { database, queries } = fakeDatabase();
  const { message, settled } = fakeMessage(AGENT_SAID);

  await handleCallEvent(database)(message);

  assert.equal(queries.length, 2);
  assert.deepEqual(settled, ["ack"]);
});

test("an invalid event is dropped without being stored", async (t) => {
  t.mock.method(console, "log", () => {});
  const { database, queries } = fakeDatabase();
  const { message, settled } = fakeMessage(new Uint8Array([1, 2, 3]));

  await handleCallEvent(database)(message);

  assert.equal(queries.length, 0);
  assert.deepEqual(settled, ["term"]);
});

test("an event that cannot be stored is sent again after a delay", async (t) => {
  const print = t.mock.method(console, "log", () => {});
  const { database } = fakeDatabase(new Error("connection refused"));
  const { message, settled } = fakeMessage(AGENT_SAID);

  await handleCallEvent(database)(message);

  assert.deepEqual(settled, ["nak 5000"]);
  const entry = JSON.parse(String(print.mock.calls[0]?.arguments[0]));
  assert.equal(entry.msg, "Store call event failed");
  assert.equal(entry.call_id, "20bcefc3-f22d-5e65-a10c-ab17eb921376");
  assert.equal(entry.error, "connection refused");
});
