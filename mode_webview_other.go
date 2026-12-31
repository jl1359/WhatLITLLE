//go:build !windows

package main

import "github.com/jl1359/WhatLITLLE/internal/store"

func runDesktopMode(db *store.DB, dataDir string, maxCacheMB, port int, noBrowser bool) {
	runGioMode(db, dataDir, maxCacheMB, port, noBrowser)
}
