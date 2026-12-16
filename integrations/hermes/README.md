# Hermes Agent

## Tools: register the MCP address

Hermes reads HTTP MCP servers from `mcp_servers` in its `config.yaml` (an entry with `url`). With `harness-memory serve` running:

```yaml
mcp_servers:
  memory:
    url: "http://127.0.0.1:8765/mcp"
    enabled: true
```

Hermes then lists the ten tools (`recall`, `learn`, `wiki_read`, `fact_add`, `retire`, `verify`, `list_memory`,
`feedback`, `stats`, `purge`). Change the configuration with `hermes config set`, not by hand.

## Weekly merge

A scheduled Hermes job writes the merged wiki text with Hermes' own default model and submits it. The job prompt and the
rules are in [curation-by-a-harness.md](../curation-by-a-harness.md). The job needs a terminal tool and `HMS_HOME`; no key
for the memory service.

## Memory before every turn, and saving at the end of a session

Both belong on the Hermes side: Hermes has one memory-provider slot, and a provider is Hermes code. This repository does
not ship one. Until one exists, the agent uses the tools: tell it in its instructions to call `recall` before answering
questions about earlier work and `learn` for conclusions worth keeping.

## Status

The configuration format follows Hermes' own documentation. The merge job prompt has been run by a Hermes agent with a
hosted model on a sample wiki (10 notes merged into 4 pages, one commit, none to `Unsorted`).
