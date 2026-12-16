# harness-memory

harness-memory is a memory service for AI agents. Agents save short notes while they work and recall them later, from
any agent harness that speaks MCP. Notes, facts and wiki pages are plain markdown files in a git repository, so a
person can read, edit and repair them with an editor, and the folder opens in Obsidian as it is. A scheduled job in
the agent's own harness merges the notes into interlinked wiki pages; the service checks every merge mechanically,
files it and makes one git commit.

## Quick start

Requires Go 1.26 or later and git. An embedding server (Ollama, or any OpenAI-compatible one) is optional; without it
recall works by keyword.

```sh
go install github.com/tomRumi/harness-memory/cmd/harness-memory@latest
export HMS_HOME=$HOME/.local/share/harness-memory
harness-memory init     # creates the memory repository (with git) and the index, checks the embedder
harness-memory serve    # MCP on http://127.0.0.1:8765/mcp, this machine only
```

Connect a harness, for example Claude Code:

```sh
claude mcp add --transport http memory http://127.0.0.1:8765/mcp
```

Ask the agent to remember something ("remember that the nightly backup keeps 7 copies"); it calls the `learn` tool.
Then, from any harness or from the command line:

```sh
harness-memory recall "how many backup copies"
```

Other harnesses: [Hermes](integrations/hermes/README.md), [any MCP client](integrations/any-mcp-client.md). Merging
notes into pages: [integrations/curation-by-a-harness.md](integrations/curation-by-a-harness.md).

## The problem

An agent forgets everything when its chat ends. The usual fix is a store the agent can write to and search, and three
things keep breaking it:

- **Memory is tied to one harness.** Switch tools and the memory stays behind; two tools cannot share it.
- **Nobody can read the store.** When an index or a database is the record, a wrong entry stays until someone writes
  code to remove it, and a corrupt index means lost memory.
- **Notes pile up.** Agents either write nothing or write unstructured piles. Nobody merges them, the same fact exists
  five times, and recall turns to noise.

harness-memory answers each: one local MCP service any harness can use; markdown in git as the record; and an automatic
merge into wiki pages that a mechanical check guards.

## Core concepts

| Concept | What it is |
|---|---|
| **Note** | One short observation an agent just learned (up to 500 characters). Searchable at once. A write cache: it waits for the next merge and is deleted once its text is in a page. |
| **Fact** | A short durable statement written on purpose (a preference, a decision). Not merged; stays until deleted. |
| **Wiki page** | A topic page written by agents from notes, linked to other pages with `[[Title]]`. The long-term knowledge. People may edit it too. |
| **Project** | A lower-case name that groups notes, facts and pages. `global` holds what applies everywhere. |

**The record** is the git repository of markdown files under `$HMS_HOME/memory`. Everything else under `HMS_HOME` is
derived from it: the search index and the cached vectors can be deleted at any time and are rebuilt with
`harness-memory rescan` and `harness-memory embed`. One thing is not derived and not in git: a small history of
recalls and helpful/unhelpful ratings (`events.db`). Losing it loses only those ratings.

## How it behaves

- **Save.** An agent calls `learn` with a sentence or two and a project. The note is written, indexed and committed.
  Saving the same text twice gives the same note. Text that looks like a secret (a credential assignment, a private key,
  a token) is refused and nothing is written. Saving never waits for the embedder and never fails because of it.
- **Recall.** Keyword search and search by meaning run together and their rankings are fused, so an exact name is
  found and so is a paraphrase. The answer is a few short hits, each with its source. Notes, facts and wiki pages are
  searched together, so a note is found before it is merged. `wiki_read` returns a whole page with the pages it links
  to, the pages linking to it and the pages closest in meaning.
- **Merge.** A scheduled job in a harness asks the service for the waiting notes and the pages most related to them,
  has its own model write the new page text, and hands it back. The service has no model of its own.
- **The check.** The service does not trust the model. A merged page may only add: every old line stays, in order; each
  note must arrive (an 8-word run of it, or all of a short note); its numbers must be in the same section; new links
  must resolve; the page may not grow without bound. A page that fails is not written and goes to Unsorted: its notes
  are appended to the page `Unsorted` as plain bullets, so a failed merge never blocks the queue and never drops a note.
- **Everything is committed.** Saves are committed in small batches after a quiet moment; a whole merge is one commit.
  A note or fact is deleted only once its text is in a commit, so git history keeps everything that was ever saved.
- **Degraded states are said out loud.** If the embedder is down, recall answers by keyword and says so on its first
  line. An empty result, an empty layer and a failing part are three different messages, so a broken service never looks
  like an empty memory. A commit that fails is reported, and the files stay saved.
- **Who may call.** By default anything on the machine may read and write. Optional per-project access tokens limit
  each caller to its projects and rights, and a token can be *staged*: its notes stay unverified, and out of the merge,
  until someone with the verify right checks them.

## Why it is built this way

- **Files in git as the record.** A person can read, diff, fix and roll back memory with tools they already have. An
  index can be rebuilt; a lost record cannot.
- **No model inside the service.** The harness already has a model and its credentials. The service holds no model
  credentials; the harness's own model does the merge. A machine with no harness can point the service at any
  OpenAI-compatible chat endpoint instead.
- **A merge may only add.** A model can drop a number, rewrite a heading or invent a link without anyone noticing. A
  check that counts and compares is cheap, predictable and does not need another model.
- **Loopback only.** The service listens on this machine only. Optional per-project tokens separate callers on the same
  machine.
- **One Go binary.** No runtime, no virtual environment and no C compiler: SQLite with full-text search through a
  pure-Go driver, and the official MCP Go SDK.

## Limits and non-goals

- It is not an agent, a chat UI, a code indexer, a hosted service or a multi-user server.
- Secrets are refused by shape only. A secret in another shape is stored and stays in git history; keep secrets in a
  vault and store only their names.
- Tokens are plain bearer tokens over HTTP on loopback. They separate well-behaved callers; they do not defend against
  a hostile local user.
- The merge check counts and compares; it does not judge meaning. A page that keeps an 8-word run and the numbers of a
  note can still paraphrase the rest badly.
- Search by meaning needs an embedding server. Without one, recall is keyword-only, and related pages and duplicate
  warnings are not available.
- Linux and macOS are supported. No Windows build is claimed; the cross-process write lock is a no-op there.

## Using it

- Connect a harness: [Claude Code](integrations/claude-code/README.md), [Hermes](integrations/hermes/README.md),
  [any MCP client](integrations/any-mcp-client.md).
- Merge notes into pages with a harness job: [integrations/curation-by-a-harness.md](integrations/curation-by-a-harness.md).
- The ten MCP tools, the commands, the settings and the token files: [docs/reference.md](docs/reference.md).
- How memory lives and moves, in more detail: [docs/design.md](docs/design.md).

## Development

```sh
go build ./... && go vet ./... && gofmt -l . && go test ./...
sh scripts/test/crash.sh && sh scripts/test/recipe-git.sh   # kill a merge mid-commit; the recipe's git steps
git config core.hooksPath scripts/hooks                      # leak check before each commit
```

The automated tests run on Linux and macOS; a few file-system tests check the behaviour that fits the file system they
run on (case-folding or not). The shell tests need only go and git. The pre-commit hook refuses a commit that carries a
home path, a credential shape, a private key or a public IP address; a maintainer can add a private deny-list in the
untracked file `.leak-denylist`, and without it the generic checks still run.

After a dependency change, regenerate the third-party notices with `sh scripts/notice.sh`.

## Licence

Copyright (C) 2026 tomRumi.

harness-memory is free software under the GNU Affero General Public License, version 3 ([LICENSE](LICENSE)). Earlier
versions were published under Apache-2.0 and remain available under it.

The binary includes third-party code under BSD, MIT and Apache-2.0 licences; [NOTICE](NOTICE) lists each module and
carries its licence text. The `git` program is called as a separate command and is not part of the binary.
