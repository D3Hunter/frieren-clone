# frieren-clone

Feishu bot for Codex-style replies, plus a reusable markdown preparation library.

## Quickstart

1. If you want to integrate the reusable library, start with [`docs/specs/2026-03-20-feishu-markdown-library-usage.md`](docs/specs/2026-03-20-feishu-markdown-library-usage.md).
2. If you want a copy-paste handoff prompt for another coding agent, use [`docs/specs/2026-03-20-feishu-markdown-library-agent-prompt.md`](docs/specs/2026-03-20-feishu-markdown-library-agent-prompt.md).
3. In Go code, call `feishumarkdown.PrepareCodexMarkdown(input, feishumarkdown.PrepareOptions{})` for raw Codex markdown and send the returned chunks in order.

The library default chunk budget is `1380` runes. If you use a separate interactive markdown sender budget, keep the sender cap in sync so final Feishu cards stay within the expected size range.

## Issue statistics dashboard

Copy `issuestats.example.toml` to `config.toml` and edit the repository names, queries and labels. Start the service with `go run ./cmd/issuestats serve`. It reads `config.toml` from the current directory by default. To keep using an existing `issuestats.toml`, add `-config issuestats.toml`. The default dashboard is at [http://127.0.0.1:18080/](http://127.0.0.1:18080/).

### GitHub token

To start collection automatically, set a GitHub token with read access to the configured repositories before the first `[[repo]]` in your private `config.toml`. Keep the file readable only by the service account.

```toml
github_token = "REPLACE_ME"
```

Omit `github_token` to serve cached data while waiting for a token. To supply one in memory or rotate it, run the following on the server in a second terminal. The hidden prompt keeps the token out of shell history and command arguments.

```sh
python3 -c 'import getpass, json; print(json.dumps({"token": getpass.getpass("GitHub token: ")}))' |
  curl --fail --silent --show-error --request PUT \
    --header 'Content-Type: application/json' --data-binary @- \
    http://127.0.0.1:18080/api/github-token
```

HTTP 204 means the service accepted the token. GitHub checks access during scans, so check the logs for authentication errors. A changed token cancels the running scan and starts a new one. Rotation only affects the running service. The next restart uses the configured token again.

The first scan backfills four calendar months for each new repository and updates existing repositories incrementally. Scans run every five minutes without overlapping. Failed scans retry automatically. The former `init` and `sync` commands are removed.

The token endpoint accepts direct loopback requests only. Keep a loopback address reachable if you change `listen`, and exclude `/api/github-token` from any reverse proxy. Any local process that can reach the endpoint can change the token.

### Critical issue alerts

In the target Lark or Feishu group, open the custom bot's settings, enable signature verification and copy its webhook URL and signing secret. Set both values before the first `[[repo]]` in the private issue-stats config and restart the service. Keep the file readable only by the service account. The webhook selects one group for all configured repositories.

```toml
lark_webhook_url = "https://open.feishu.cn/open-apis/bot/v2/hook/REPLACE_ME"
lark_webhook_secret = "REPLACE_ME"
```

The service posts Markdown cards directly over HTTPS. It signs each attempt with a current timestamp for Feishu to verify. Keep the server clock synchronized. Omit `lark_webhook_secret` for a bot with signature verification turned off. Omit `lark_webhook_url` or leave it empty to disable alerts.

Initialization and historical backfill stay silent. Each subsequent scan compares open issues with the last saved open snapshot. An issue entering the critical set triggers one card with its title and GitHub link. This includes severity upgrades and issues reopened as critical. Severity follows the dashboard's label precedence and matches `severity/critical` or a configured `critical` label case-insensitively.

Delivery failures appear in the logs. The next successful scan retries pending alerts while the issue is still open and critical. A webhook can deliver a duplicate if the server accepts the message but its response is lost.
