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
| `blurb.md` | the text for the pull request, with every affected command |
| `report.html` | the card as a page |
| `diff.json` | everything that was run, and what it printed |

The images need Chrome. `--no-png` skips them.

Options for tools that need more:

| Option | Use it when |
|---|---|
| `--build 'make build && cp bin/mytool "$CLIVIZ_OUT"'` | `go build ./cmd/<tool>` is not how the tool is built |
| `--setup 'profiles add default'` | commands are refused until something is configured |
| `--env NAME=VALUE` | the tool needs a setting, for example to run without a keychain |
| `--docs`, `--extra-docs` | commands are documented somewhere other than `README.md`, `docs/` and `skills/` |
| `--notes notes.json` | you want your own headline, or questions for the reviewer, on the card |

A notes file looks like this:

```json
{
  "headline": "Every command now needs --profile",
  "decisions": [{"title": "break now, or warn first?", "body": "Every script has to change on the day it upgrades."}]
}
```

## What it checks

- **Documented commands.** Commands come from the tool's `--help` output and from Markdown code. One counts as accepted when the tool does not reject the command line. With no network or account most commands then fail, and that is expected: cliviz tells you a command is still understood, not that it still does the right thing.
- **Output.** When both builds accept a command and print something different, `blurb.md` lists it, and the card shows the first line that differs unless other commands stop working. A command whose output changes from run to run is left out.
- **Commands and flags.** Read from `--help`. One that is gone from the help but still works is listed as hidden, not removed.

It reads the help layout that [Cobra](https://github.com/spf13/cobra) prints. Other layouts may be read only in part.

## Isolation

The built tool runs with no network, no stored credentials, none of your environment variables, and an empty home directory, using `sandbox-exec` on macOS and [bubblewrap](https://github.com/containers/bubblewrap) on Linux. Before running anything, cliviz checks from inside that the network and your home directory are out of reach, and stops if they are not. It does not run on Windows.

**The build step is not isolated.** It runs on your machine as you, with your environment, and can do whatever the pull request's build does. Run cliviz on code you would build anyway, or in a CI job that holds no secrets.

## License

[MIT](LICENSE)
