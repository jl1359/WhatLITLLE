//go:build !windows && !cgo

package main

import "github.com/jl1359/WhatLITLLE/internal/store"

func runDefaultMode(db *store.DB, dataDir string, maxCacheMB, port int, noBrowser bool) {
	runWebMode(db, dataDir, maxCacheMB, port, noBrowser)
}
