// Package ui provides the offline browser assets shared by both entry points.
package ui

import "embed"

//go:embed *.html *.css *.js
var Assets embed.FS
