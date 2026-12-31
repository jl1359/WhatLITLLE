//go:build windows

// Ventana de escritorio nativa en Windows usando WebView2 (Go puro, sin CGO y sin abrir Edge/Chrome aparte).
// Usa la interfaz web completa embebida en el .exe y guarda el perfil WebView2 en LocalAppData (fuera de OneDrive).
package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	webview2 "github.com/jchv/go-webview2"

	"github.com/jl1359/WhatLITLLE/internal/server"
	"github.com/jl1359/WhatLITLLE/internal/store"
	"github.com/jl1359/WhatLITLLE/internal/wa"
)

func runDesktopMode(db *store.DB, dataDir string, maxCacheMB, port int, noBrowser bool) {
	var srv *server.Server
	waMgr, err := wa.NewManager(dataDir, maxCacheMB, db, func(eventType string, payload any) {
		if srv != nil {
			srv.Broadcast(eventType, payload)
		}
	})
	if err != nil {
		log.Fatalf("Error inicializando motor WhatsApp: %v", err)
	}

	srv = server.New(db, waMgr)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		waMgr.Close()
		log.Fatalf("No se pudo abrir puerto local: %v", err)
	}

	httpServer := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		if err := httpServer.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("Error servidor HTTP local: %v", err)
		}
	}()

	go func() {
		if err := waMgr.Start(context.Background()); err != nil {
			log.Printf("Aviso al iniciar WhatsApp: %v", err)
		}
	}()

	// Guarda datos temporales de WebView2 en %LOCALAPPDATA%\WhatLITLLE\webview2 (fuera de OneDrive)
	wvDataDir := resolveWebViewDataDir(dataDir)
	_ = os.MkdirAll(wvDataDir, 0o755)

	w := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     false,
		AutoFocus: true,
		DataPath:  wvDataDir,
		WindowOptions: webview2.WindowOptions{
			Title:  fmt.Sprintf("WhatLITLLE v%s — WhatsApp Ligero", version),
			Width:  1120,
			Height: 760,
			IconId: 1,
			Center: true,
		},
	})
	if w == nil {
		// Si WebView2 Runtime no esta instalado, hace fallback automatico al modo nativo Gio (-lite)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = httpServer.Shutdown(ctx)
		cancel()
		waMgr.Close()
		runGioMode(db, dataDir, maxCacheMB, port, noBrowser)
		return
	}

	defer func() {
		w.Destroy()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		waMgr.SetWindowFocus(ctx, false)
		_ = httpServer.Shutdown(ctx)
		waMgr.Close()
	}()

	url := "http://" + ln.Addr().String()
	w.Navigate(url)
	w.Run()
}

func resolveWebViewDataDir(fallbackDataDir string) string {
	if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
		return filepath.Join(localAppData, "WhatLITLLE", "webview2")
	}
	return filepath.Join(fallbackDataDir, "webview2")
}
