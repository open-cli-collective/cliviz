# cliviz

Show what a pull request changes for the people and scripts that use a command-line tool.

cliviz builds the tool from both sides of a pull request, runs the commands its documentation tells people to run against each build, and draws the differences as a card for the pull request body.

![A card saying 162 of 175 documented commands stop working](docs/example-break.png)

That is [a real change](https://github.com/open-cli-collective/slack-chat-api/pull/235). [One that breaks nothing](https://github.com/open-cli-collective/slack-chat-api/pull/233) looks like this:

![A card saying 1 new command; every documented command is still accepted](docs/example-safe.png)

## Use

There are no releases yet. With Go installed:

```sh
go install github.com/open-cli-collective/cliviz/cmd/cliviz@latest
cd mytool
cliviz compare --tool mytool --base origin/main
```

That builds `./cmd/mytool` from `HEAD` and from the commit where it left `origin/main`, and writes to `cliviz-out/`:

| File | What it is |
|---|---|
| `card-light.png`, `card-dark.png` | the card |
| `blurb.md` | the text for the pull request, with every documented command that breaks, hangs, does not exist or prints something different |
| `report.html` | the card as a page |
| `diff.json` | every difference, everything that was run, and what it printed |

The images need Chrome. `--no-png` skips them.

To put the card in a pull request, add your own text to `blurb.md` and let `gh` (2.99.0 or later) upload the image and fix its link:

```sh
cd cliviz-out
gh pr edit 12 --repo owner/mytool --body-file blurb.md --attach ./card-light.png
```

That replaces the pull request's description, so start from the current one if it has text to keep.

Options for tools that need more:

| Option | Use it when |
|---|---|
| `--build 'make build && cp bin/mytool "$CLIVIZ_OUT"'` | `go build ./cmd/<tool>` is not how the tool is built |
| `--setup 'profiles add default'` | commands are refused until something is configured |
| `--env NAME=VALUE` | the tool needs a setting, for example to run without a keychain |
| `--docs guide` | commands are documented elsewhere in the repository. It replaces the default `README.md`, `docs` and `skills`, so repeat the ones you still want |
| `--extra-docs ../other/docs` | commands are also documented outside the repository |
| `--timeout 30s` | some commands are slow |
| `--notes notes.json` | you want your own headline, or questions for the reviewer, on the card |

A notes file looks like this:

```json
{
  "headline": "Every command now needs --profile",
  "decisions": [{"title": "break now, or warn first?", "body": "Every script has to change on the day it upgrades."}]
}
```

## What it checks

- **Documented commands.** Commands come from the tool's `--help` output and from Markdown code. Placeholders such as `<id>` are passed as written. Commands that need a shell to expand them, such as ones with `$(...)`, and synopses with `...` or `[flags]` are skipped and not listed anywhere. One counts as rejected when the tool exits with code 2, or fails with a message that argument parsers use, such as `unknown flag`. Otherwise it counts as accepted. A command that both builds reject is left off the card and kept in `diff.json`. When that is because the tool is not configured, use `--setup` or `--env`. The exception is a command that the change newly documents and the tool says does not exist, which the card lists as a mistake in the documentation. With no network or account most commands then fail, and that is expected: cliviz tells you a command is still understood, not that it still does the right thing.
- **Output.** When both builds accept a command and print something different, `blurb.md` lists it, and the card shows the first line that differs unless other commands stop working. A command whose output changes from run to run is left out.
- **Commands that hang.** A command may run for 10 seconds, or for `--timeout`. One that finished within that before and no longer does is listed. One that did not finish before is listed only when it is now rejected.
- **Commands and flags.** Read from `--help`. One that is gone from the help but still works is listed as hidden, not removed.

It reads the help layout that [Cobra](https://github.com/spf13/cobra) prints. When help changes in a part it cannot read, the card says so.

## Isolation

The built tool runs with no network, no stored credentials, none of your environment variables, no terminal, and an empty home directory. Before running anything, cliviz checks from inside that the network, your home directory, your environment, your terminal and your other processes are out of reach, and stops if they are not.

- **macOS** uses `sandbox-exec` with everything denied except what a command-line tool needs. The tool can read system files and Homebrew libraries. It cannot read or list your files, but it can see whether a path it names exists, with its size and dates. A program the tool starts and detaches can keep running, still isolated. cliviz stops the ones started from the tool's own file when it ends.
- **Linux** uses [bubblewrap](https://github.com/containers/bubblewrap), which you install as the `bubblewrap` package. The tool sees only system programs and libraries. Bubblewrap needs unprivileged user namespaces, which recent Ubuntu releases restrict. On a disposable CI runner, `sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0` allows them. That setting loosens the whole system, so on a workstation give bubblewrap its own AppArmor profile instead.
- **Windows** is not supported.

**The build step is not isolated.** It runs on your machine as you, with your environment, and can do whatever the pull request's build does. Run cliviz on code you would build anyway, or in a CI job that holds no secrets.

## License

[MIT](LICENSE)
