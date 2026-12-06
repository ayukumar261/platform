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
  started_at timestamptz,
  answered_at timestamptz,
  ended_at timestamptz,
  ended_by text CHECK (ended_by IN ('agent', 'sip', 'platform')),
  failure_code text,
  failure_message text
);
