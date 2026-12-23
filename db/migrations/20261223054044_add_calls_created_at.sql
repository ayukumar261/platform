-- Modify "calls" table
ALTER TABLE "calls" ADD COLUMN "created_at" timestamptz NOT NULL DEFAULT now();
