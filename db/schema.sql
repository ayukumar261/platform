-- Agents
CREATE TABLE agents (
  id uuid PRIMARY KEY DEFAULT uuidv7(),
  name text NOT NULL,
  provider text NOT NULL CHECK (provider IN ('cartesia')),
  provider_agent_id text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (provider, provider_agent_id)
);

-- Calls
CREATE TABLE calls (
  id uuid PRIMARY KEY,
  direction text CHECK (direction IN ('inbound', 'outbound')),
  "from" text,
  "to" text,
  created_at timestamptz NOT NULL DEFAULT now(),
  answered_at timestamptz,
  answered_by text CHECK (answered_by IN ('agent', 'sip')),
  ended_at timestamptz,
  ended_by text CHECK (ended_by IN ('agent', 'sip', 'platform')),
  failure_code text,
  failure_message text
);

-- Call Events
CREATE TABLE call_events (
  id uuid PRIMARY KEY,
  call_id uuid NOT NULL REFERENCES calls (id),
  type text NOT NULL,
  occurred_at timestamptz NOT NULL,
  payload jsonb NOT NULL
);
CREATE INDEX call_events_call_id_occurred_at_idx ON call_events (call_id, occurred_at);
