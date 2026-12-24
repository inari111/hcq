# hcq

[日本語](README.ja.md)

hcq (**Human Call Queue**) queues the calls that only a human can make — decisions, approvals, and tasks — requested by Claude Code agents running as commanders or leads in hc (herdr-core). Commanders can also run in tabs of [Rex](https://www.superlogical.com/rex), a terminal app (see [Rex support](#rex-support)). Queues are grouped by GitHub organization. Use the terminal UI (TUI) or a browser to review requests across all organizations or switch between queues. Replies are delivered to the requesting agent via `hc send`, or through `hcq wait` for commanders running in Rex.

The [Japanese usage guide](docs/usage.md) covers user operations, how agents submit requests with `hcq add`, reply delivery, and upgrades.

## Installation

```sh
go build -o ~/.local/bin/hcq .
```

If a commander is running or you have `hcq tui` or `hcq serve` open, follow the [upgrade instructions](docs/usage.md#5-新しいバイナリへの入れ替え).

## Quick reference

```sh
# Agents: submit, read, and close items. Set the org each time with --org or HCQ_ORG.
hcq add --org myorg --type decision --area blog --from myorg --title "…" --summary "…" --option "A=…" --option "B=…" --recommend A
hcq get <id> --org myorg
hcq close <id> --org myorg

# Users: review items. The TUI starts in the all-org view by default. Use [ and ] to switch.
hcq tui
hcq tui --layout column   # Use a single column, e.g. beside an hc attach session in a split terminal.
hcq tui --plans           # Show the plans pane, hidden by default. See also hcq plan ls.
hcq serve
```

## Rex support

To run an organization's commander in a Rex tab instead of hc, create an empty file at `<HCQ_ROOT>/<org>/rex`. For that organization:

- hcq does not use `hc send`. Configure the commander's Claude Code to start `hcq wait` from its `SessionStart` and `Stop` hooks. `hcq wait` waits in the background and notifies the commander when a reply, a comment, or a closed-request notice arrives.
- `hcq req ls`, the TUI, and the browser read workers' status from the Rex session named after the organization, not from hc. Link a worker to a request with `hcq req child`.

The [Japanese usage guide, section 9](docs/usage.md#9-rex-で動く-org待って届ける形) covers the hook settings and details.

## Storage

Queues live at `<HCQ_ROOT>/<org>/queue`. The default value of `HCQ_ROOT` is `~/.claude/commander`. Set `--dir` or `HCQ_DIR` to work with a single queue directory.

```text
<queue>/<id>/item.json    Queue item
<queue>/<id>/body.md      Request body
<queue>/<id>/evidence/    Files copied by hcq add --evidence
<queue>/<id>/.lock        Lock used when updating the item
<queue>/decisions.jsonl   Decision log (one reply per line)
```

hcq stores items on disk without a database. Each item gets its own directory, so concurrent submissions do not collide. Before accepting a reply, hcq takes a per-item `flock` and checks the item's status. If the TUI and browser submit a reply at the same time, only one is accepted. The conversation log (`thread.jsonl`) and the decision log (`decisions.jsonl`) are appended to in place; every other file is written to a temporary file and applied with `rename`. If a crash cuts a `thread.jsonl` line short, hcq skips that line when reading and writes the next entry on a new line.

IDs are unique within a queue, so each item is identified by its organization and ID. When reading `item.json`, hcq uses the queue's organization, so older items without an `org` field still work.

## Web UI security

- The server listens on `127.0.0.1` and validates the `Host` header.
- Each startup generates a random token. Requests must include the token, and POST requests must pass an `Origin` check.
- The Content Security Policy blocks external resources and inline scripts. Evidence files are served with a `sandbox` policy.

## Answers recorded by agents

Agents can run `hcq answer`. When `CLAUDECODE` or `HCQ_FROM` is set in the environment, hcq records the answer as `via: cli-agent` and says so in the message sent to the commander, in `hcq get`, in the TUI, and in the browser. Answers sent from the TUI or the browser always count as the user's.

This label prevents mix-ups; it is not a security boundary. Agents running as the same OS user can write queue files directly, and the label is not added if the environment variables are unset. To stop agents from running the command, add it to `permissions.deny` in your Claude Code settings:

```json
{ "permissions": { "deny": ["Bash(hcq answer:*)"] } }
```

## License

MIT. See [LICENSE](LICENSE).
