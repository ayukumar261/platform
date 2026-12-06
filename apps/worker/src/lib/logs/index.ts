export const log = {
  /**
   * info records an expected event, such as the worker starting.
   *
   * @param message - What happened, in a few words, such as "Worker stopped".
   * @param fields - Values that identify the event, with snake_case keys, if any.
   */
  info(message: string, fields: Record<string, unknown> = {}): void {
    write("INFO", message, fields);
  },

  /**
   * error records a failure that someone should look at.
   *
   * @param message - What failed, in a few words, such as "Store call event failed".
   * @param fields - Values that identify the failure, with snake_case keys, if any.
   */
  error(message: string, fields: Record<string, unknown> = {}): void {
    write("ERROR", message, fields);
  },
};

/**
 * write prints one log line as JSON, in the same format as the bridge's slog.
 *
 * Every line has time, level, and msg first, then the fields, so that one
 * query can search the worker, the API, and the bridge for the same call_id.
 *
 * @param level - The severity, spelled the way slog spells it.
 * @param message - What happened.
 * @param fields - Values that identify the event.
 */
function write(
  level: "INFO" | "ERROR",
  message: string,
  fields: Record<string, unknown>,
): void {
  console.log(
    JSON.stringify({
      time: new Date().toISOString(),
      level,
      msg: message,
      ...fields,
    }),
  );
}
