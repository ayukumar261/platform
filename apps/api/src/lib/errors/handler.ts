// Express
import type { ErrorRequestHandler } from "express";

// Errors
import {
  BadRequestError,
  HttpError,
  PayloadTooLargeError,
  UnsupportedMediaTypeError,
} from "./index.ts";

// Logs
import { log } from "../logs/index.ts";

/**
 * requestError translates Express body-parser failures into our public errors.
 *
 * @param error - The value passed to the error middleware.
 * @returns A safe HTTP error, or undefined for an unexpected failure.
 */
function requestError(error: unknown): HttpError | undefined {
  if (error instanceof HttpError) return error;
  if (!(error instanceof Error) || !("type" in error)) return;

  // Translate known parser failures without exposing their request bodies
  switch (error.type) {
    case "entity.parse.failed":
    case "request.size.invalid":
    case "request.aborted":
      return new BadRequestError({
        code: "invalid_json",
        message: "Provide a complete JSON object as the request body.",
      });
    case "entity.too.large":
      return new PayloadTooLargeError({
        code: "payload_too_large",
        message: "Keep the request body within the size limit.",
      });
    case "encoding.unsupported":
    case "charset.unsupported":
      return new UnsupportedMediaTypeError({
        code: "unsupported_media_type",
        message: "Send uncompressed JSON encoded as UTF-8.",
      });
  }
}

/**
 * causeChain names each failure underneath the logged one.
 *
 * The causes are what tell a timeout from a refused connection. Only each
 * cause's class name and error code are kept, because a message can repeat a
 * request body.
 *
 * @param error - The failure whose causes to read.
 * @returns Up to five failures, outermost cause first, possibly empty.
 */
function causeChain(error: unknown): Array<{ name: string; code?: string }> {
  const chain: Array<{ name: string; code?: string }> = [];
  let current: unknown = error instanceof Error ? error.cause : undefined;
  while (current instanceof Error && chain.length < 5) {
    const code = (current as { code?: unknown }).code;
    chain.push({
      name: current.name,
      ...(code === undefined ? {} : { code: String(code) }),
    });
    current = current.cause;
  }
  return chain;
}

/**
 * errorHandler sends every failure using the same JSON envelope.
 *
 * Register it after the routes. Express recognizes error middleware by its
 * four arguments, so it keeps an unused fourth one. Only our explicit HTTP
 * errors expose their messages; unexpected failures receive a generic HTTP 500
 * response. A response that has already started is ended instead, because its
 * status has already been sent.
 *
 * Every error is logged with the method, path, status, code, and sender, the
 * same fields as the bridge's httperror.Handler. A rejected request is logged
 * as "Request rejected" at WARN. A status of 500 or above is logged as
 * "Request failed" at ERROR, with the error class, the error's context, its
 * causes, and its stack frames. An error's context and causes never reach the
 * caller. No message is logged, because a message can repeat a request body
 * or a credential.
 *
 * @param error - The failure thrown by a route or by body parsing.
 * @param req - The request whose method, path, and sender are logged.
 * @param res - Receives the JSON error envelope.
 */
export const errorHandler: ErrorRequestHandler = (
  error: unknown,
  req,
  res,
  _next,
) => {
  const known = requestError(error);
  const status = known?.status ?? 500;
  const code = known?.code ?? "internal_error";

  const request = {
    method: req.method,
    path: req.path,
    status,
    code,
    remote: req.socket.remoteAddress?.replace(/^::ffff:/, ""),
  };
  if (status < 500) {
    log.warn("Request rejected", request);
  } else {
    log.error("Request failed", {
      ...request,
      error: error instanceof Error ? error.name : undefined,
      context: known?.context,
      causes: causeChain(error),
      frames:
        error instanceof Error
          ? error.stack
              ?.split("\n")
              .filter((line) => line.trimStart().startsWith("at "))
          : undefined,
    });
  }

  // End a response that has already started, because its status was sent
  if (res.headersSent) {
    res.destroy();
    return;
  }

  // Return only the public error fields
  res.status(status).json({
    error: {
      code,
      message: known?.message ?? "An unexpected error occurred.",
    },
  });
};
