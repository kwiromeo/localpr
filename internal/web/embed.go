/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. See the LICENSE file at the repository root.
 */

// Package web embeds the built review page.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// FS is the built page, rooted at dist/.
func FS() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
