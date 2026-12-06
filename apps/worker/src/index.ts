// Node.js
import process from "node:process";

// NATS
import { type Consumer, jetstream } from "@nats-io/jetstream";
import { connect } from "@nats-io/transport-node";

// Clients
import { createDatabase } from "./clients/database.ts";

// Handlers
import { handleCallEvent } from "./handlers/events/jetstream.ts";

// Logs
import { log } from "./lib/logs/index.ts";

// Constants
const STREAM = "CALL_EVENTS";
const CONSUMER = "worker";

export interface Configuration {
  databaseURL: string;
  natsURL: string;
}

async function main(): Promise<void> {
  // Read the settings first
  let configuration: Configuration;
  try {
    configuration = loadConfiguration();
  } catch (error) {
    fatal("Load configuration failed", error);
  }
  const database = createDatabase(configuration.databaseURL);

  // Connect to NATS and retry forever
  const connection = await connect({
    servers: configuration.natsURL,
    name: "worker",
    waitOnFirstConnect: true,
    maxReconnectAttempts: -1,
  });

  // Find the consumer that NATS creates on startup
  let consumer: Consumer;
  try {
    consumer = await jetstream(connection).consumers.get(STREAM, CONSUMER);
  } catch (error) {
    fatal("Find call events consumer failed", error);
  }
  const messages = await consumer.consume();
  log.info("Storing call events", { stream: STREAM, consumer: CONSUMER });

  // Finish the current event and then stop
  for (const signal of ["SIGINT", "SIGTERM"] as const) {
    process.once(signal, () => messages.stop());
  }

  const handle = handleCallEvent(database);
  for await (const message of messages) {
    await handle(message);
  }

  const error = await messages.closed();
  if (error) fatal("Read call events failed", error);
  await connection.drain();
  await database.destroy();
  log.info("Worker stopped");
}

/**
 * fatal logs why the worker cannot keep running, then exits with status 1.
 *
 * @param message - What failed, such as "Load configuration failed".
 * @param error - Why it failed.
 */
function fatal(message: string, error: unknown): never {
  log.error(message, {
    error: error instanceof Error ? error.message : String(error),
  });
  process.exit(1);
}

/**
 * loadConfiguration reads and checks the worker's environment variables.
 *
 * The development command loads the repository's .env file before this runs.
 * Docker supplies these values directly to the process.
 *
 * @param environment - Variables to read; defaults to the current process.
 * @returns Settings ready to use without contacting another service.
 * @throws Error when required settings are missing or malformed.
 */
export function loadConfiguration(
  environment: typeof process.env = process.env,
): Configuration {
  // Collect the names of invalid settings
  const invalid = new Set<string>();
  const required = (name: string): string => {
    const value = environment[name] ?? "";
    if (value.trim() === "") invalid.add(name);
    return value;
  };

  // Require every part of the PostgreSQL URL
  const databaseURL = required("DATABASE_URL");
  try {
    const url = new URL(databaseURL);
    if (
      !["postgres:", "postgresql:"].includes(url.protocol) ||
      !url.hostname ||
      !url.port ||
      !url.username ||
      !url.password ||
      url.pathname.length <= 1
    )
      invalid.add("DATABASE_URL");
  } catch {
    invalid.add("DATABASE_URL");
  }

  // Require the NATS host and port
  const natsURL = required("NATS_URL");
  try {
    const url = new URL(natsURL);
    if (url.protocol !== "nats:" || !url.hostname || !url.port) {
      invalid.add("NATS_URL");
    }
  } catch {
    invalid.add("NATS_URL");
  }

  // Report every invalid setting at once
  if (invalid.size > 0) {
    throw new Error(
      `Invalid environment variables: ${[...invalid].join(", ")}`,
    );
  }
  return { databaseURL, natsURL };
}

// Start the worker only when this file is run directly
if (import.meta.main) {
  main().catch((error: unknown) => fatal("Worker failed", error));
}
