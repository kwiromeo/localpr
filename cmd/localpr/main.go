/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. If a copy of the MPL was not distributed with this
 * file, you can obtain one at https://mozilla.org/MPL/2.0/.
 *
 * Copyright Oxide Computer Company
 */

// Command localpr runs a local pull-request review for two git branches.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"localpr/pkg/prreview"
)

func main() {
	repo := flag.String("repo", ".", "repository to review")
	base := flag.String("base", "", "base branch (required)")
	head := flag.String("head", "", "head branch (required)")
	addr := flag.String("addr", "127.0.0.1:0", "loopback address to listen on")
	open := flag.Bool("open", true, "open the review page in a browser")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	result, err := prreview.Run(ctx, prreview.ReviewOptions{
		RepoPath:    *repo,
		BaseBranch:  *base,
		HeadBranch:  *head,
		Addr:        *addr,
		OpenBrowser: *open,
		OnReady:     func(url string) { fmt.Println(url) },
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
