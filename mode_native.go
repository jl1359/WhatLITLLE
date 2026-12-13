//go:build windows || cgo

package main

import (
	"context"
	"log"

	"github.com/jl1359/WhatLITLLE/internal/store"
	"github.com/jl1359/WhatLITLLE/internal/ui"
	"github.com/jl1359/WhatLITLLE/internal/wa"
)

func runDefaultMode(db *store.DB, dataDir string, maxCacheMB, port int, noBrowser bool) {
	var desktopApp *ui.App
	waMgr, err := wa.NewManager(dataDir, maxCacheMB, db, func(eventType string, payload any) {
		if desktopApp != nil {
			desktopApp.OnWAEvent(eventType, payload)
		}
	})
	if err != nil {
		log.Fatalf("Error inicializando motor WhatsApp: %v", err)
	}
	defer waMgr.Close()

	desktopApp = ui.New(db, waMgr)

	go func() {
		if err := waMgr.Start(context.Background()); err != nil {
			log.Printf("Aviso al iniciar WhatsApp: %v", err)
		}
	}()

	desktopApp.Run(version)
}
