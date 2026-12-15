# cliviz

Show what a pull request changes for the people and scripts that use a command-line tool.

cliviz builds the tool from both sides of a pull request, runs the same commands against each build, and draws the differences as a card for the pull request body.

**Status: in development.** There is nothing to install yet.

## What the card will show

- Commands, flags and arguments that were added, changed or removed.
- Documented commands that worked before and stop working with the change, taken from the tool's own help and from any docs you point it at.
- The output of the same command before and after, when it differs.

## How it will run commands

Building and running a pull request executes its code. cliviz will run each command with no network, no access to stored credentials, and an empty home directory, and will not run commands on a system where it cannot set that up.

## License

[MIT](LICENSE)
