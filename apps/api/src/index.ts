// Node.js
import process from "node:process";

// Express
import express from "express";

// NATS
import { connect } from "@nats-io/transport-node";

// Clients
import { BridgeClient } from "./clients/bridge.ts";
import type { Bridge } from "./clients/bridge.types.ts";
import { createDatabase, type Database } from "./clients/database.ts";

// Handlers
import { createAgent } from "./handlers/agents/http.ts";
import { createCall } from "./handlers/calls/http.ts";

// Errors
import { MethodNotAllowedError, NotFoundError } from "./lib/errors/index.ts";
import { errorHandler } from "./lib/errors/handler.ts";

// Logs
import { log } from "./lib/logs/index.ts";

export interface Configuration {
  port: number;
  bridgeURL: string;
  bridgeApiToken: string;
  databaseURL: string;
  natsURL: string;
}

async function main(): Promise<void> {
  // Read the settings before accepting requests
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
    name: "api",
    waitOnFirstConnect: true,
    maxReconnectAttempts: -1,
  });

  const app = createApp(configuration, database);

  // Start the HTTP server, which reports a port in use to this callback
  const server = app.listen(configuration.port, (error) => {
    if (error) fatal("Listen for HTTP requests failed", error);
    log.info("Listening for HTTP requests", { port: configuration.port });
  });

  // Let active requests finish, then close the connections
  for (const signal of ["SIGINT", "SIGTERM"] as const) {
    process.once(signal, () => {
      server.close(() => {
        void Promise.all([connection.drain(), database.destroy()]).then(() =>
          log.info("API stopped"),
        );
      });
      setTimeout(() => server.closeAllConnections(), 5000).unref();
    });
  }
}

/**
 * fatal logs why the API cannot keep running, then exits with status 1.
 *
 * @param message - What failed, such as "Load configuration failed".
 * @param error - Why it failed; its message must not hold request data.
 */
function fatal(message: string, error: unknown): never {
  log.error(message, {
    error: error instanceof Error ? error.message : String(error),
  });
  process.exit(1);
}

/**
 * loadConfiguration reads and checks the API's environment variables.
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

  // Read the private bridge credential without including it in errors
  const bridgeApiToken = required("BRIDGE_API_TOKEN");
  if (/\s/.test(bridgeApiToken)) invalid.add("BRIDGE_API_TOKEN");

  // Require an HTTP origin without embedded credentials or a path
  const bridgeURL = required("BRIDGE_URL");
  try {
    const url = new URL(bridgeURL);
    if (
      !["http:", "https:"].includes(url.protocol) ||
      url.username ||
      url.password ||
      url.search ||
      url.hash ||
      url.pathname !== "/"
    )
      invalid.add("BRIDGE_URL");
  } catch {
    invalid.add("BRIDGE_URL");
  }

  // Require a valid listening port
  const portText = required("API_PORT");
  const port = Number(portText);
  if (!/^\d+$/.test(portText) || port < 1 || port > 65535) {
    invalid.add("API_PORT");
  }

  // Require every part of the PostgreSQL URL so no defaults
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
  return { port, bridgeURL, bridgeApiToken, databaseURL, natsURL };
}

/**
 * createApp assembles the API without opening a listening socket.
 *
 * Keeping construction separate from startup lets tests use a local bridge
 * substitute, so checking the API cannot accidentally place a real call.
 *
 * @param configuration - Validated settings for this process.
 * @param database - The PostgreSQL database that stores agents.
 * @param bridge - An optional bridge substitute for tests.
 * @returns The configured Express application.
 */
export function createApp(
  configuration: Configuration,
  database: Database,
  bridge: Bridge = new BridgeClient(
    configuration.bridgeURL,
    configuration.bridgeApiToken,
  ),
): express.Express {
  const app = express();
  app.disable("x-powered-by");

  // Allow health probes without credentials
  app.get("/health", (_req, res) => {
    res.json({ status: "ok" });
  });

  // Read call requests before checking the destination allowlist
  app.post(
    "/call",
    express.json({ limit: "4kb", inflate: false }),
    createCall(bridge, database),
  );

  // Read agent requests before checking their fields
  app.post(
    "/agents",
    express.json({ limit: "4kb", inflate: false }),
    createAgent(database),
  );

  // Reject other methods on the endpoints above
  app.all(["/call", "/agents"], (_req, res) => {
    res.set("Allow", "POST");
    throw new MethodNotAllowedError({
      code: "method_not_allowed",
      message: "Use POST for this endpoint.",
    });
  });

  // Report unmatched routes using the same error format
  app.use((_req, _res) => {
    throw new NotFoundError({
      code: "not_found",
      message: "The requested endpoint does not exist.",
    });
  });

  // Handle errors after every route
  app.use(errorHandler);
  return app;
}

// Start the server only when this file is run directly
if (import.meta.main) {
  main().catch((error: unknown) => fatal("API failed", error));
}
