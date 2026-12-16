# Any other MCP client

The service speaks MCP over HTTP (the streamable transport) at `http://127.0.0.1:8765/mcp` once `harness-memory serve`
is running. It listens on the loopback interface only and refuses requests with another `Host` header. By default it
needs no login; with `HMS_TOKENS_DIR` set, every request needs a bearer token (`Authorization: Bearer <token>`) and each
token reaches only its own projects (see [the reference](../docs/reference.md#tokens)). Point any MCP client at that
address.

| Tool | Use |
|---|---|
| `recall` | search wiki pages, notes and facts together; returns short hits with their source |
| `learn` | save a note (up to 500 characters, with a project and an optional `topic:type` label that is informational only) |
| `wiki_read` | read a wiki page by path or title; the answer ends with its links, backlinks and related pages |
| `fact_add` | save a durable fact |
| `retire` | delete a wrong note or fact (the text is committed first) |
| `verify` | mark an unverified note (one written with a staged token) as checked |
| `list_memory` | list the notes of one project, newest first, optionally only the unverified ones |
| `feedback` | say whether a recalled note helped; needs a session name; a note that 5 sessions rated unhelpful is listed by `harness-memory curate`; only `retire` deletes |
| `stats` | counts, whether vectors are on, notes waiting, last commit problem; use it as the connection check |
| `purge` | delete every note, fact and page of one project in one commit, when the project itself is deleted |

A client that cannot reach the service must say so (`stats` fails) rather than act as if memory were empty.

A client without MCP can read with the command line (`harness-memory recall`, `harness-memory wiki related`); writing a
note goes through the `learn` tool.
