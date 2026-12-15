# Development

`make check` runs what CI runs. It needs `golangci-lint`, Chrome, and bubblewrap on Linux, and fails without them. `make test` skips the tests whose tool is missing, unless `CLIVIZ_REQUIRE_TOOLS=1`.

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

- Nothing from a compared commit runs outside `sandbox.Box.Run`, except its build. The linter refuses `exec.Command` outside `internal/sandbox` and `internal/repo`.
- The macOS profile denies by default. Allow something new only when a CLI cannot run without it, and say why in a comment.
- `sandbox.New` fails when it cannot prove isolation. Do not add a way to continue without it.
- A command is refused only when the tool rejects the command line: exit code 2, or another failure with a message that `absent` or `refusal` in `internal/compare` matches. `absent` holds the messages that mean a command or flag does not exist. Add a parser's wording to one of them and to `TestRefusedAndAbsent`.
- A claim on the card comes from a run. A placeholder the tool rejects says nothing about the change, so it stays off the card. When help cannot be read or does not finish, call `Report.unsure`, so that the card and the headline say the comparison is partial.

`internal/cmd/testdata` holds a small stand-in CLI in two versions. `TestCompare` builds and runs both. Outcomes that depend on timing are tested in `internal/compare`, with canned results in place of a CLI.
