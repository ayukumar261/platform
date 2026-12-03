// Express
import type { ErrorRequestHandler } from "express";

// Errors
import {
  BadRequestError,
  HttpError,
  PayloadTooLargeError,
  UnsupportedMediaTypeError,
} from "./index.ts";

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
 * Only the class name and the error code are recorded. A message can repeat a
 * request body, so it stays out of the logs, as the failure below the logged
 * line is what distinguishes a timeout from a refused connection.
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
 * four arguments, including next. Only our explicit HTTP errors expose their
 * messages; unexpected failures receive a generic HTTP 500 response.
 *
 * @param error - The failure thrown by a route or by body parsing.
 * @param req - The request, recorded so that the failing route is named.
 * @param res - Receives the JSON error envelope.
 * @param next - Passes the failure to Express if a response has already started.
 */
export const errorHandler: ErrorRequestHandler = (
  error: unknown,
  req,
  res,
  next,
) => {
  // Delegate failures after a response has already started
  if (res.headersSent) {
    next(error);
    return;
  }

  const known = requestError(error);
  const status = known?.status ?? 500;
  const code = known?.code ?? "internal_error";

  // Log the failing route, the error class, and its causes, without bodies,
  // credentials, error messages, or provider messages
  if (status >= 500) {
    console.error("Request failed", {
      method: req.method,
      path: req.path,
      status,
      code,
      name: error instanceof Error ? error.name : undefined,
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

  // Return only the public error fields
  res.status(status).json({
    error: {
      code,
      message: known?.message ?? "An unexpected error occurred.",
    },
  });
};
