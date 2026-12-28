<!-- platform:start -->
# Platform

These rules cover `apps/bridge` and `apps/api`. Test helpers and fakes follow them too. Match `apps/bridge/internal/inbound/setup.go` and `apps/api/src/handlers/calls/http.ts`.

## Types

- No documentation comments on types, interfaces, classes, structs, or type aliases, and none inside their bodies. Their names already say what they are.
- Put a type's contract in the documentation of the function that implements it.

## Functions

- Start with a summary. Add a numbered "The steps are:" list and extra paragraphs only when they help.
- Document every named parameter and every result, however trivial the function: constructors, getters, and fakes included.
- Describe endpoints in words and name their fields. Never paste example request payloads.
- Test functions get no documentation.

### Go

```go
// Setup makes sure LiveKit accepts calls to phoneNumber and places each one
// in its own room.
//
// The steps are:
//  1. Find the inbound trunk, or create it if it is missing.
//  2. Find the dispatch rule, or create it if it is missing.
//
// Parameters:
//   - ctx: stops the requests early if it is cancelled or times out
//   - sipClient: the client used to talk to the LiveKit SIP API
//
// Returns:
//   - nil when both records exist, whether they were found or created
//   - an error if LiveKit cannot be reached or rejects a request
```

- Write each `Parameters:` and `Returns:` bullet as `//   - name: description` with no full stop, on one line. Shorten the wording instead of wrapping it.
- Leave `_` and unnamed parameters out, and drop a section that would be empty. A fake that always succeeds still says `//   - nil, always`.
- A function with no named parameters and no results gets a one-line documentation comment, such as `Close()`.
- `New` functions get full documentation. No package comments.

### TypeScript

```ts
/**
 * loadConfiguration reads and checks the API's environment variables.
 *
 * @param environment - Variables to read; defaults to the current process.
 * @returns Settings ready to use without contacting another service.
 * @throws Error when required settings are missing or malformed.
 */
```

- Use JSDoc in this order: summary, optional steps, then `@param`, `@returns`, and `@throws`.
- Write `@param` for each used parameter and skip `_req`-style ones. Write `@returns` whenever the function returns a value.
- `main` and class `constructor`s never get a documentation comment.

## Imports

```go
import (
	// Standard Library
	"context"
	"fmt"

	// LiveKit
	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"
)
```

```ts
// Express
import type { RequestHandler } from "express";

// Clients
import type { Database } from "../../clients/database.ts";
import type { PublishCallRequest } from "../../clients/nats.ts";

// Handlers
import { parseCreateCallRequest } from "./schema.ts";
```

- Group imports by where they come from, with a blank line between groups.
- Label every group with a one- or two-word Title Case comment and no full stop, even a group with a single import or a single-line `import`.
- Name a package group after its library, such as `// LiveKit`, `// Protobuf`, or `// Kysely`.
- Built-ins go under `// Standard Library` in Go and `// Node.js` in TypeScript.
- In the bridge, all `bridge/internal/...` packages go under `// Internal`.
- In the API, name a local group after its folder under `src`: `// Clients`, `// Handlers`, or `// Errors` for `lib/errors`. Imports of `src/index.ts` go under `// App`.
- Order the groups as standard library, internal, then libraries in Go, and as Node.js, libraries, then local folders in TypeScript.

## Comments

- Add a short step comment only where the code isn't easy to read on its own. Skip it when the code already says what it does.
- Test files are the exception: single-line step comments are fine on any step, such as `// Start with nothing in LiveKit`, but never add big multi-line comments.
- Step comments are one line, start with a verb, are capitalised, and have no full stop, such as `// Find or create the trunk that accepts our calls`. Never write multi-line or noun-first step comments.
- Each file declares its constants right after the imports under a single `// Constants` label, test files included.
- In Go, `// Constants` labels only `const` blocks. Each top-level `var` gets its own one- or two-word Title Case label with no full stop, such as `// Audio Format`.
- Put a TODO on the line above its constant, such as `// TODO: Delete when Corbyn AI is live`.
<!-- platform:end -->

<!-- turborepo:start -->
# Turborepo

Turborepo configuration, task behavior, and CLI commands can vary between installed versions and may differ from your training data. Resolve the `turbo` package from this file's directory or relevant workspace; in monorepos, it may not be visible from the repository root. For example, run `node -p "require.resolve('turbo/package.json')"` from a workspace that depends on `turbo`.

Read `docs/README.md` inside that installed package first, then read the relevant pages from its `docs/` directory before changing Turborepo configuration or commands. Heed deprecation notices. These bundled docs match the installed package version and are available without network access.

This block is written and re-added by `turbo` before repository-scoped commands when an AI agent is detected. In the Turborepo source repository, its template is defined in `crates/turborepo-cli/src/cli/agent_guidance.rs`. Removing the managed block while updates are enabled means a later qualifying invocation will add it again. Set `"agentGuidance": true` in the root `turbo.json` or `turbo.jsonc` to opt in; this does not remove an existing block. Keep the block committed with your work to avoid an uncommitted change on the next agent invocation.
<!-- turborepo:end -->

<!-- polylane:start -->
## Polylane

[Polylane](https://polylane.com/?ref=github.onboarding-pr) is an AI production engineer. It monitors deploys, telemetry, provider incidents, and your infrastructure. It records suspected problems as Issues. It investigates them and proposes fixes as pull requests. It connects to this repository and serves coding agents through the [Polylane MCP server](https://mcp.polylane.com/mcp).

- For a production question about an error, spike, deploy, or missing signal, query Polylane through its MCP tools before you inspect code.
- When debugging a failure, start from the Issue Polylane recorded. It carries the evidence from its investigation.
- Polylane assesses pull requests in this repository for production impact. Read the impact assessment comment before you merge a change to a production path.
<!-- polylane:end -->
