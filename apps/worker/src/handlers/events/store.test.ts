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
import { create, type MessageInitShape, toBinary } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";

// Call Events
import {
  AnsweredBy,
  CallEventSchema,
  Direction,
  EndedBy,
} from "@repo/proto/calls/v1/events";

// Clients
import type { Database } from "../../clients/database.ts";
import type { DB } from "../../clients/database.types.ts";

// Handlers
import { type ParsedCallEvent, parseCallEvent } from "./schema.ts";
import { storeCallEvent } from "./store.ts";

// Constants
const EVENT_ID = "0b6f7c1e-2d3a-4b5c-8d9e-0f1a2b3c4d5e";
const CALL_ID = "20bcefc3-f22d-5e65-a10c-ab17eb921376";
const OCCURRED_AT = new Date("2026-12-05T12:00:00.000Z");

/**
 * fakeDatabase builds a database that records each query instead of sending it.
 *
 * @returns The database and the queries it has received.
 */
function fakeDatabase(): { database: Database; queries: CompiledQuery[] } {
  const queries: CompiledQuery[] = [];

  // Answer every query with no rows
  const driver = new DummyDriver();
  driver.acquireConnection = async () => ({
    async executeQuery<R>(query: CompiledQuery): Promise<QueryResult<R>> {
      queries.push(query);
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
 * callEvent builds a checked call event with the given payload.
 *
 * @param event - The event's payload.
 * @returns The event, as parseCallEvent returns it.
 */
function callEvent(
  event: MessageInitShape<typeof CallEventSchema>["event"],
): ParsedCallEvent {
  return parseCallEvent(
    toBinary(
      CallEventSchema,
      create(CallEventSchema, {
        id: EVENT_ID,
        callId: CALL_ID,
        occurredAt: timestampFromDate(OCCURRED_AT),
        event,
      }),
    ),
  );
}

test("call_started creates its call, is saved once, and sets the call's columns", async () => {
  const { database, queries } = fakeDatabase();

  await storeCallEvent(
    database,
    callEvent({
      case: "callStarted",
      value: {
        direction: Direction.OUTBOUND,
        from: "+19452412002",
        to: "+15551234567",
      },
    }),
  );

  assert.deepEqual(
    queries.map((query) => query.sql),
    [
      'insert into "calls" ("id") values ($1) on conflict ("id") do nothing',
      'insert into "call_events" ("id", "call_id", "type", "occurred_at", "payload") values ($1, $2, $3, $4, $5) on conflict ("id") do nothing',
      'update "calls" set "direction" = $1, "from" = $2, "to" = $3 where "id" = $4',
    ],
  );
  assert.deepEqual(queries[1]?.parameters, [
    EVENT_ID,
    CALL_ID,
    "call_started",
    OCCURRED_AT,
    {
      direction: "DIRECTION_OUTBOUND",
      from: "+19452412002",
      to: "+15551234567",
    },
  ]);
  assert.deepEqual(queries[2]?.parameters, [
    "outbound",
    "+19452412002",
    "+15551234567",
    CALL_ID,
  ]);
});

test("call_answered sets the call's answer time and who answered it", async () => {
  const { database, queries } = fakeDatabase();

  await storeCallEvent(
    database,
    callEvent({
      case: "callAnswered",
      value: { sipCallId: "sip_123", answeredBy: AnsweredBy.AGENT },
    }),
  );

  assert.equal(
    queries[2]?.sql,
    'update "calls" set "answered_at" = $1, "answered_by" = $2 where "id" = $3',
  );
  assert.deepEqual(queries[2]?.parameters, [OCCURRED_AT, "agent", CALL_ID]);
});

test("call_ended sets the call's end time and who ended it", async () => {
  const { database, queries } = fakeDatabase();

  await storeCallEvent(
    database,
    callEvent({ case: "callEnded", value: { endedBy: EndedBy.SIP } }),
  );

  assert.equal(
    queries[2]?.sql,
    'update "calls" set "ended_at" = $1, "ended_by" = $2 where "id" = $3',
  );
  assert.deepEqual(queries[2]?.parameters, [OCCURRED_AT, "sip", CALL_ID]);
});

test("call_failed ends the call and leaves out an empty failure code", async () => {
  const { database, queries } = fakeDatabase();

  await storeCallEvent(
    database,
    callEvent({ case: "callFailed", value: { message: "dial outbound call" } }),
  );

  assert.deepEqual(queries[1]?.parameters[4], {
    code: "",
    message: "dial outbound call",
  });
  assert.deepEqual(queries[2]?.parameters, [
    OCCURRED_AT,
    null,
    "dial outbound call",
    CALL_ID,
  ]);
});

test("agent_said is saved with its text and leaves the call unchanged", async () => {
  const { database, queries } = fakeDatabase();

  await storeCallEvent(
    database,
    callEvent({ case: "agentSaid", value: { text: "Hello" } }),
  );

  assert.equal(queries.length, 2);
  assert.deepEqual(queries[1]?.parameters.slice(2), [
    "agent_said",
    OCCURRED_AT,
    { text: "Hello" },
  ]);
});
