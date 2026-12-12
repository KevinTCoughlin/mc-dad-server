// Package mcdadserver holds the files the mc-dad-server binary carries with
// it: server configs, service and container templates, the blocked-words
// list, and the Bun sidecar.
//
// The embed directive lives at the module root because go:embed can only
// reach files at or below its own package directory. It used to sit in
// cmd/mc-dad-server, which needed a second copy of the embedded tree beside
// main.go. The tests read the top-level tree, so the copy that shipped fell
// behind it without any test noticing.
package mcdadserver

import "embed"

// Embedded is the embedded tree. Paths start with "embedded/".
//
//go:embed all:embedded
var Embedded embed.FS
