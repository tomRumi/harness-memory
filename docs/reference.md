# Reference

Commands, MCP tools, settings and file formats. For what the service is and why, read the [README](../README.md) and
[design.md](design.md).

## Commands

`harness-memory [--home DIR] [--repo DIR] [--db FILE] <command> [arguments]`. `harness-memory -h` prints the same list.

| Command | What it does |
|---|---|
| `init [--yes]` | create the memory repository (with git) and the index; check the embedder and offer to download a missing model (`--yes` answers yes; it never installs a program) |
| `doctor` | check git, the repository, the index, the embedder and the wiki links; OK / WARN / FAIL per line; changes nothing; exit 1 on a FAIL |
| `serve [-addr A] [-vectors=false]` | the MCP server over HTTP at `/mcp`, health at `/healthz`; loopback addresses only (default `127.0.0.1:8765`) |
| `recall [-p P] [-k K,K] [-n N] [-json] <words...>` | search from the command line; `-format=context -hook` reads a hook payload on standard input and prints a `<memory-context>` block |
| `rescan` | make the index match the files (changed files only) |
| `embed [-reset] [-prune]` | embed every chunk that has no vector yet; safe to stop and run again |
| `stats` | counts per kind and project, the vector state, notes waiting, commit health |
| `wiki links [-p P]` | broken and ambiguous `[[links]]`, one per line, then a summary |
| `wiki index [-p P]` | regenerate each project's `Index` page and commit it when it changed |
| `wiki related <page> [-n 5] [-p P]` | the pages closest in meaning to a page |
| `wiki duplicates [-p P] [-t T]` | pairs of pages that look like copies |
| `curate` | notes waiting per project and the age of the oldest |
| `curate -pending [-p P] [-max N]` | the batches to merge, as JSON (see below) |
| `curate -submit FILE\|- [-p P]` | check and write a merge answer; one commit; exit 1 on an error |
| `curate -apply [-p P] [-max N]` | the same with the built-in model client (`HMS_LLM_*`) |
| `hash`, `digests`, `bench`, `wiki eval-pairs` | diagnostics: digests of the derived state, recall latency, related-page scoring |

A command that writes first commits what an interrupted earlier run left behind, as far as it can see it.
One committer per process makes the commits; a lock file keeps the writes of separate processes apart. A commit that
fails is reported as `committed: NO (reason)` with exit status 1, and the files stay saved. `harness-memory doctor`
shows what it can see of the cause: a merge or rebase in progress, a detached HEAD, an index.lock, foreign staged files,
project folders with capital letters and memory folders that git ignores.

## MCP tools

| Tool | What it does |
|---|---|
| `recall` | search wiki pages, notes and facts together; optional layer and project filters; short hits with their source |
| `learn` | save a note (up to 500 characters; project; optional `kind` label, informational only; optional `supersedes` id of a note it replaces) |
| `wiki_read` | read a page by path or title, with its links, backlinks and related pages |
| `fact_add` | save a durable fact |
| `retire` | delete a wrong note or fact (its text is committed first) |
| `verify` | mark an unverified note as checked |
| `list_memory` | list the notes of one project, newest first, as JSON; optionally only the unverified ones |
| `feedback` | rate a recalled note helpful or unhelpful, once per session; a note that five sessions rated unhelpful (none helpful) is listed by `harness-memory curate` as a candidate to retire |
| `stats` | counts, vector state, notes waiting, commit health; the connection check |
| `purge` | delete every note, fact and page of one project in one commit (git history keeps them); for a project that is itself being deleted |

`learn` and `fact_add` refuse text that looks like a secret: a credential assignment, a private key block, a bearer
token, a token with a well-known prefix, a web token (JWT) or a URL with a password. The answer names the rule, never
the text, and nothing is written.

## Settings

All settings are environment variables; there is no settings file.

| Variable | Meaning | Default |
|---|---|---|
| `HMS_HOME` | the memory home: `memory/` (the git repository), the index files and the lock | `$XDG_DATA_HOME/harness-memory`, else `~/.local/share/harness-memory` |
| `HMS_REPO`, `HMS_DB` | the memory repository and the index file, when they are not under `HMS_HOME` | `$HMS_HOME/memory`, `$HMS_HOME/index.db` |
| `HMS_VECTORS` | `0` turns search by meaning off | on |
| `HMS_EMBED_API` | `ollama` or `openai` | `ollama` |
| `HMS_EMBED_URL` | the embedding server | `http://localhost:11434` |
| `HMS_EMBED_MODEL` | the embedding model | `nomic-embed-text` |
| `HMS_EMBED_KEY` | the embedding server's key, if it wants one | none |
| `HMS_EMBED_DOC_PREFIX`, `HMS_EMBED_QUERY_PREFIX` | text put before documents and queries, for models that expect it | `search_document: ` and `search_query: ` for the default model, none for another |
| `HMS_TOKENS_DIR` | a directory of token files; turns token mode on for `serve` | off |
| `HMS_LLM_URL`, `HMS_LLM_MODEL` | an OpenAI-compatible chat endpoint for `curate -apply`; both must be set | none |
| `HMS_LLM_KEY`, `HMS_LLM_TIMEOUT` | its key, and its timeout in seconds | none, 180 |

Without an embedder, recall answers by keyword and says so on the first line (`[vectors unavailable: <reason>; keyword
match only]`). `serve` embeds what is missing at start and every 60 seconds.

## The wiki

A page is `wiki/<project>/<Title>.md`; the title is the file name. Open the memory repository in Obsidian and the pages,
the link graph and the backlinks work with no plugin. Frontmatter, all optional:

```
---
title: Page Title            # default: the file name
summary: One line about the page
tags: [rag, gotcha]
sources: [dates and ids of the notes merged into the page]
aliases: [Other Name]        # more names a [[link]] may use
---
Text with [[Another Page]], [[Another Page|shown text]], [[Another Page#Heading]] or [[project/Another Page]] links.
```

- **Titles:** not empty, at most 100 characters and 200 bytes, no `/ \ : | # ^ [ ] * " < > ?` or control character,
  no leading dot or surrounding space, and neither `Index` nor `Unsorted` (both belong to the service).
- **Titles are compared case-insensitively and Unicode-normalised**, so `Ports` and `ports`, or `Strasse` and
  `Straße`, name the same page. A new page is never written over a file that exists.
- **Links** resolve as in Obsidian: by file name or alias, ignoring case, the same project first.
- **Related pages and duplicates** (`wiki_read`, `wiki related`, `wiki duplicates`) use the stored vectors, so run
  `embed` first; the embedder is not called, except by the copy warning of a merge, which warns when a merge creates a
  page that is nearly a copy of an existing one.
- **Project names** are lower-case. A project folder spelled with capital letters makes every write refuse, with the
  `git mv` to run.
- `Index` is generated from the titles and summaries. `Unsorted` collects the notes of pages that failed the merge
  check; read it now and then and sort it into pages.

## The merge exchange

`curate -pending` prints one batch per project with waiting notes; the harness's model answers; `curate -submit`
takes the answer back.

```
batch      {"project", "notes":[{"id","text"}], "pages":[{"title","summary","path"}],
            "related":[{"title","hash","body"}], "prompt"}
answer     {"pages":[{"title","summary","tags":[...],"body","notes":[ids],"base_hash"}]}
submission {"project", "pages":[...]}          (the answer plus the project)
```

The model returns the whole new body of each changed page and copies the page's `hash` into `base_hash` (empty for a
new page). The service writes the frontmatter. Each page comes back as **merged**, **unsorted** (it failed the check;
its notes went to `Unsorted`) or **stale** (the page changed meanwhile, or the title names an existing file; its notes
stay pending). The rules of the check are in [design.md](design.md#4-the-merge-check).

## Tokens

With `HMS_TOKENS_DIR` set, `/mcp` needs `Authorization: Bearer <token>`, and every tool is limited to the token's
projects. The `harness-memory` commands are the local operator and are not limited. The directory holds one file per
project, `<project>.json`, holding only sha256 digests of the tokens:

```json
{"version":1,"project":"myproject","tokens":{"<sha256 of the token, 64 lower-case hex>":{"write":true,"verify":false,"learn_status":"","name":"short label"}}}
```

- `write` allows `learn`, `fact_add` and `retire`; `verify` allows `verify`; `purge` needs both. Reading needs no right.
- `learn_status: "unverified"` makes the token *staged*: its notes are stored unverified, stay out of the merge until
  verified, and it may replace or retire only its own unverified notes. A staged token may not also have `verify`.
- `name` is written as the `author` of the token's notes.
- Files are read on every request, so removing a file revokes its tokens at once. Any fault in the directory or a file
  refuses every request and names the file; the service never falls back to open. Make the files `chmod 600` and the
  directory `chmod 700`.

## Development

`git config core.hooksPath scripts/hooks` turns on the leak check for commits to this source repository. `init` does
not install it in a memory repository. Third-party licences are in [NOTICE](../NOTICE), regenerated with
`sh scripts/notice.sh`.
