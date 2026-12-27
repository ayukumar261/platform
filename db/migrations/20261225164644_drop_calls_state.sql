-- Modify "calls" table
ALTER TABLE "calls" DROP CONSTRAINT "calls_answered_by_check", DROP CONSTRAINT "calls_ended_by_check", DROP COLUMN "answered_at", DROP COLUMN "ended_at", DROP COLUMN "ended_by", DROP COLUMN "failure_code", DROP COLUMN "failure_message", DROP COLUMN "answered_by";
