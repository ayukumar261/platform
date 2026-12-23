// Node.js
import assert from "node:assert/strict";
import { once } from "node:events";
import { createServer, type RequestListener } from "node:http";
import { test, type TestContext } from "node:test";

// Errors
import {
  BadGatewayError,
  ServiceUnavailableError,
} from "../lib/errors/index.ts";

// Clients
import { BridgeClient } from "./bridge.ts";

// Constants
const REQUEST = {
  callId: "7f89fb58-646e-44f1-b91c-a430c06bc912",
  from: "+15550000000",
  to: "+15551234567",
  carrier: "twilio",
  provider: "cartesia",
  providerAgentId: "agent_123",
};
const BRIDGE_API_TOKEN = "private-token";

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

test("failed bridge responses are mapped without leaking bodies or retrying", async (t) => {
  for (const status of [400, 401, 403, 500, 503]) {
    let requests = 0;
    const url = await listen(t, (req, res) => {
      requests++;
      req.resume();
      res.writeHead(status);
      res.end("private-provider-detail");
    });
    await assert.rejects(
      new BridgeClient(url, BRIDGE_API_TOKEN).createCall(REQUEST),
      (error: unknown) => {
        assert.ok(
          error instanceof
            (status === 503 ? ServiceUnavailableError : BadGatewayError),
        );
        assert.ok(!error.message.includes("private-provider-detail"));
        return true;
      },
    );
    assert.equal(requests, 1);
  }
});

test("an accepted call sends every field once", async (t) => {
  const bodies: unknown[] = [];
  const url = await listen(t, async (req, res) => {
    const chunks: Buffer[] = [];
    for await (const chunk of req) chunks.push(Buffer.from(chunk));
    bodies.push(JSON.parse(Buffer.concat(chunks).toString()));
    res.writeHead(202);
    res.end();
  });
  await new BridgeClient(url, BRIDGE_API_TOKEN).createCall(REQUEST);
  assert.deepEqual(bodies, [REQUEST]);
});

test("a timeout leaves the call unconfirmed without retrying", async (t) => {
  let requests = 0;
  const url = await listen(t, (req) => {
    requests++;
    req.resume();
  });
  await assert.rejects(
    new BridgeClient(url, BRIDGE_API_TOKEN, 100).createCall(REQUEST),
    { name: "ServiceUnavailableError", code: "call_not_confirmed" },
  );
  assert.equal(requests, 1);
});

test("redirects cannot forward bridge credentials or start a second request", async (t) => {
  let forwarded = 0;
  const destination = await listen(t, (req, res) => {
    forwarded++;
    req.resume();
    res.end();
  });
  const url = await listen(t, (req, res) => {
    req.resume();
    res.writeHead(307, { Location: `${destination}/call` });
    res.end();
  });
  await assert.rejects(
    new BridgeClient(url, BRIDGE_API_TOKEN).createCall(REQUEST),
    ServiceUnavailableError,
  );
  assert.equal(forwarded, 0);
});

test("a dropped connection leaves the call unconfirmed", async (t) => {
  const url = await listen(t, (req) => req.socket.destroy());
  await assert.rejects(
    new BridgeClient(url, BRIDGE_API_TOKEN).createCall(REQUEST),
    { name: "ServiceUnavailableError", code: "call_not_confirmed" },
  );
});

test("a refused connection rules out a started call and keeps its reason", async () => {
  // Use port 65534, which has no listener, so the connection is refused
  await assert.rejects(
    new BridgeClient(
      "http://127.0.0.1:65534",
      BRIDGE_API_TOKEN,
      1000,
    ).createCall(REQUEST),
    (error: unknown) => {
      assert.ok(error instanceof ServiceUnavailableError);
      assert.equal(error.code, "bridge_unavailable");
      assert.ok(error.cause instanceof Error);
      return true;
    },
  );
});
