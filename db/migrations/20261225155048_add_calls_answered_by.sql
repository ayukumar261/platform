-- Modify "calls" table
ALTER TABLE "calls" ADD CONSTRAINT "calls_answered_by_check" CHECK (answered_by = ANY (ARRAY['agent'::text, 'sip'::text])), ADD COLUMN "answered_by" text NULL;
