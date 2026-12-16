// Command cliviz draws what a pull request changes for people and scripts that use a CLI.
package main

import (
	"os"

	"github.com/open-cli-collective/cliviz/internal/cmd"
)

func main() { os.Exit(cmd.Execute(os.Args[1:], os.Stdout, os.Stderr)) }
