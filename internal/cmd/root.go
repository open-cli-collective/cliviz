// Package cmd is the cliviz command line.
package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/spf13/cobra"

	"github.com/open-cli-collective/cliviz/internal/sandbox"
	"github.com/open-cli-collective/cliviz/internal/version"
)

// usageError is a command line cliviz cannot act on.
type usageError struct{ error }

// Execute runs cliviz and returns its exit code: 2 for a bad command line, 1 for a failure.
func Execute(args []string, stdout, stderr io.Writer) int {
	if code, ok := sandbox.Probe(args, stdout); ok {
		return code
	}
	root := &cobra.Command{
		Use:           "cliviz",
		Short:         "Show what a pull request changes for the people and scripts that use a CLI",
		Version:       version.Version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return usageError{err} })
	root.AddCommand(compareCommand())

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := root.ExecuteContext(ctx); err != nil {
		_, _ = fmt.Fprintln(stderr, "Error:", err)
		if errors.As(err, new(usageError)) {
			return 2
		}
		return 1
	}
	return 0
}
