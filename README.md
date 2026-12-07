# cch — Claude Code session history

A terminal browser for your [Claude Code](https://claude.com/claude-code) sessions.
Pick a past session and `cch` changes to its folder and runs `claude --resume <id>`.

It reads the session transcripts Claude Code keeps under `~/.claude/projects`.

![Folders view](docs/folders.svg)

![All sessions view (Tab)](docs/all-sessions.svg)

## Install

```sh
go build -o ~/.local/bin/cch .
```

## Views

- **Folders** (default): folders on the left, that folder's sessions on the right.
  `/` searches folder paths.
- **All sessions** (press `Tab`): every session in one list, newest first.
  `/` searches session names, paths and last messages (name matches rank first).

Each session row shows when it was last active, its name (from `/rename`; `·` if
unnamed), and your last message in that session.

Long paths are shortened using your own folder list: folder names that appear in most
paths (such as `/mnt/c/local`) are hidden, other shared parents are dropped when space
is short, and the last folder name is always kept. If even that is too long, its most
common pieces (such as `Workspace`) are dropped first.

Sessions started with `claude -p` or the Agent SDK are hidden.

## Keys

| Key | Action |
|---|---|
| `↑/↓`, `j/k` | move |
| `→`, `l`, `Enter` | open folder |
| `←`, `h` | back to folders |
| `Enter` (on a session) | resume it |
| `/` | search (`Enter` keeps the filter, `Esc` clears it) |
| `Tab` | switch between folders and all sessions |
| `PgUp/PgDn` | page (all-sessions view) |
| `q`, `Ctrl+C` | quit |

## Options

| Flag / env | Effect |
|---|---|
| `-y`, `--skip-permissions` | resume with `--dangerously-skip-permissions` |
| `--no-skip-permissions` | resume normally, overriding the env var |
| `CCH_SKIP_PERMISSIONS=1` | make skipping permissions the default |
| `CCH_ALL=1` | also show `claude -p` / Agent SDK sessions |
| `CCH_DUMP=1` | print a text summary instead of opening the UI |

Permissions are **not** skipped unless you ask for it.

## Tip: keep more history

Claude Code deletes transcripts after 30 days of inactivity by default. To keep a
year, add this to `~/.claude/settings.json`:

```json
{ "cleanupPeriodDays": 365 }
```

## Screenshots

The images above are rendered from made-up demo data, not real sessions:

```sh
go test -run Screenshot . && python3 docs/ansi2svg.py docs/*.ansi
```

## License

MIT — see [LICENSE](LICENSE).
