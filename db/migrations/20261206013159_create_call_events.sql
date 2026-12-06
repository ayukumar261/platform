-- Create "call_events" table
CREATE TABLE "call_events" ("id" uuid NOT NULL, "call_id" uuid NOT NULL, "type" text NOT NULL, "occurred_at" timestamptz NOT NULL, "payload" jsonb NOT NULL, PRIMARY KEY ("id"), CONSTRAINT "call_events_call_id_fkey" FOREIGN KEY ("call_id") REFERENCES "calls" ("id") ON UPDATE NO ACTION ON DELETE NO ACTION);
-- Create index "call_events_call_id_occurred_at_idx" to table: "call_events"
CREATE INDEX "call_events_call_id_occurred_at_idx" ON "call_events" ("call_id", "occurred_at");
