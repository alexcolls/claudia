// Package web holds the browser UI, which is served as is: there's no build step.
package web

import "embed"

// Files is everything the browser loads.
//
//go:embed index.html manifest.webmanifest icon.svg style.css js vendor
var Files embed.FS
