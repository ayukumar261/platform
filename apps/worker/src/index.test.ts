// Node.js
import assert from "node:assert/strict";
import { test } from "node:test";

// App
import { loadConfiguration } from "./index.ts";

// Constants
const TEST_ENVIRONMENT = {
  DATABASE_URL: "postgres://postgres:postgres@127.0.0.1:5432/postgres",
};

test("configuration reads the database URL", () => {
  assert.deepEqual(loadConfiguration(TEST_ENVIRONMENT), {
    databaseURL: "postgres://postgres:postgres@127.0.0.1:5432/postgres",
  });
});

test("configuration reports all missing settings without their values", () => {
  assert.throws(() => loadConfiguration({}), /DATABASE_URL/);
  for (const name of Object.keys(TEST_ENVIRONMENT)) {
    for (const value of ["", " ", undefined]) {
      assert.throws(
        () => loadConfiguration({ ...TEST_ENVIRONMENT, [name]: value }),
        new RegExp(name),
      );
    }
  }
});

test("configuration rejects malformed database URLs", () => {
  for (const DATABASE_URL of [
    "invalid",
    "mysql://postgres:postgres@127.0.0.1:5432/postgres",
    "postgres://postgres:postgres@127.0.0.1/postgres",
    "postgres://postgres@127.0.0.1:5432/postgres",
    "postgres://postgres:postgres@127.0.0.1:5432",
  ]) {
    assert.throws(
      () => loadConfiguration({ ...TEST_ENVIRONMENT, DATABASE_URL }),
      /DATABASE_URL/,
    );
  }
});
