# Development

`make check` runs what CI runs. The isolation tests skip where isolation is not installed, and fail instead when `CLIVIZ_REQUIRE_SANDBOX=1`.

## Layout

| Package | Job |
|---|---|
| `internal/cmd` | command line, builds, and the order of the steps |
| `internal/repo` | commits, worktrees and documentation files, through git |
| `internal/sandbox` | running a binary in isolation, and proving the isolation |
| `internal/surface` | commands and flags, from help text |
| `internal/samples` | documented commands, from help text and Markdown |
| `internal/compare` | what differs between two builds |
| `internal/report` | the card, its images and the pull request text |

## Rules

- Nothing from a compared commit runs outside `sandbox.Box.Run`, except its build.
- `sandbox.New` fails when it cannot prove isolation. Do not add a way to continue without it.
- A command is refused only when the tool rejects the command line. `refusal` and `absent` in `internal/compare` hold the messages that mean that. Add a parser's wording there.
- A claim on the card comes from a run. Where a run cannot tell, such as a placeholder the tool rejects, the card says nothing.

`internal/cmd/testdata` holds a small stand-in CLI in two versions. `TestCompare` builds both and checks every outcome, so a new outcome starts there.
