# frieren-clone

Feishu bot for Codex-style replies, plus a reusable markdown preparation library.

## Quickstart

1. If you want to integrate the reusable library, start with [`docs/specs/2026-03-20-feishu-markdown-library-usage.md`](docs/specs/2026-03-20-feishu-markdown-library-usage.md).
2. If you want a copy-paste handoff prompt for another coding agent, use [`docs/specs/2026-03-20-feishu-markdown-library-agent-prompt.md`](docs/specs/2026-03-20-feishu-markdown-library-agent-prompt.md).
3. In Go code, call `feishumarkdown.PrepareCodexMarkdown(input, feishumarkdown.PrepareOptions{})` for raw Codex markdown and send the returned chunks in order.

The library default chunk budget is `1380` runes. If you use a separate interactive markdown sender budget, keep the sender cap in sync so final Feishu cards stay within the expected size range.

## Issue statistics dashboard

Copy `issuestats.example.toml` to `config.toml` and edit the repository names, queries and labels. Start the service with `go run ./cmd/issuestats serve`. It reads `config.toml` from the current directory by default. To keep using an existing `issuestats.toml`, add `-config issuestats.toml`. The default dashboard is at [http://127.0.0.1:18080/](http://127.0.0.1:18080/).

After each start, run the following on the server in a second terminal. Use a GitHub token with read access to the configured repositories. The hidden prompt keeps the token out of shell history and command arguments.

```sh
python3 -c 'import getpass, json; print(json.dumps({"token": getpass.getpass("GitHub token: ")}))' |
  curl --fail --silent --show-error --request PUT \
    --header 'Content-Type: application/json' --data-binary @- \
    http://127.0.0.1:18080/api/github-token
```

Repeat the request to rotate the token. HTTP 204 means the server accepted the value. GitHub checks it during the scan, so check the logs for access errors. A changed token cancels the running scan and starts a new one. The service keeps the token in memory only. Cached statistics remain available across restarts.

The first scan backfills four calendar months for each new repository and updates existing repositories incrementally. Scans run every five minutes without overlapping. Failed scans retry automatically. The former `init` and `sync` commands are removed.

The token endpoint accepts direct loopback requests only. Keep a loopback address reachable if you change `listen`, and exclude `/api/github-token` from any reverse proxy. Any local process that can reach the endpoint can change the token.
