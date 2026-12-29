/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. See the LICENSE file at the repository root.
 */

// Command localpr runs a local pull-request review for two git branches.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/kwiromeo/localpr/pkg/prreview"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := newRootCmd().ExecuteContext(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// version is the module version for a build from a release tag. A build from a
// checkout reports the pseudo-version Git implies, or "devel" when the
// toolchain records no version.
func version() string {
	info, ok := debug.ReadBuildInfo()
	if ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return strings.TrimPrefix(info.Main.Version, "v")
	}
	return "devel"
}

func newRootCmd() *cobra.Command {
	var opts prreview.ReviewOptions

	cmd := &cobra.Command{
		Use:           "localpr",
		Short:         "Run a local pull-request review for two git branches",
		Version:       version(),
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts.OnReady = func(url string) { _, _ = fmt.Fprintln(cmd.OutOrStdout(), url) }
			result, err := prreview.Run(cmd.Context(), opts)
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(result)
		},
	}

	f := cmd.Flags()
	f.StringVar(&opts.RepoPath, "repo", ".", "repository to review")
	f.StringVar(&opts.BaseBranch, "base", "", "base branch; omit to choose in the page")
	f.StringVar(&opts.HeadBranch, "head", "", "head branch; omit to choose in the page")
	f.BoolVar(&opts.Uncommitted, "uncommitted", false,
		"review the working tree's changes against HEAD")
	f.StringVar(&opts.Addr, "addr", "127.0.0.1:0", "loopback address to listen on")
	f.BoolVar(&opts.OpenBrowser, "open", true, "open the review page in a browser")

	return cmd
}
