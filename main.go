// Punto de entrada principal de WhatLITLLE.
// Por defecto abre una ventana 100% nativa en Windows (sin Edge, sin Chrome y sin consola negra).
// Opcionalmente se puede iniciar el modo web con la bandera -web.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/jl1359/WhatLITLLE/internal/server"
	"github.com/jl1359/WhatLITLLE/internal/store"
	"github.com/jl1359/WhatLITLLE/internal/wa"
)

var version = "0.4.0"

func main() {
	// Equilibrio entre bajo consumo de RAM y fluidez sin GC thrashing al abrir imagenes/videos
	debug.SetGCPercent(50)
	debug.SetMemoryLimit(96 << 20)

	defaultDataDir := resolveDefaultDataDir()
	dataDir := flag.String("data", defaultDataDir, "Directorio de datos locales (sesion, mensajes y cache)")
	maxCacheMB := flag.Int("max-cache-mb", 300, "Limite automatico de cache de medios en disco (MB)")
	webMode := flag.Bool("web", false, "Usar interfaz en el navegador predeterminado")
	liteMode := flag.Bool("lite", false, "Usar interfaz ultra ligera Gio UI sin WebView2")
	port := flag.Int("port", 8765, "Puerto local (solo en modo -web)")
	noBrowser := flag.Bool("no-browser", false, "No abrir navegador automaticamente (solo en modo -web)")
	showVer := flag.Bool("version", false, "Mostrar version y salir")
	flag.Parse()

	if *showVer {
		fmt.Printf("WhatLITLLE v%s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)
		return
	}

	if err := os.MkdirAll(*dataDir, 0o755); err != nil {
		log.Fatalf("Error creando directorio de datos: %v", err)
	}

	// Limpia cualquier perfil antiguo de Edge de versiones anteriores
	_ = os.RemoveAll(filepath.Join(*dataDir, "ui-profile"))

	dbPath := filepath.Join(*dataDir, "messages.db")
	db, err := store.Open(dbPath)
	if err != nil {
		log.Fatalf("Error abriendo base de datos local: %v", err)
	}
	defer db.Close()

	// Libera memoria temporal periodicamente
	go func() {
		ticker := time.NewTicker(90 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			debug.FreeOSMemory()
		}
	}()

	if *webMode {
		runWebMode(db, *dataDir, *maxCacheMB, *port, *noBrowser)
		return
	}
	if *liteMode {
		runGioMode(db, *dataDir, *maxCacheMB, *port, *noBrowser)
		return
	}

	runDesktopMode(db, *dataDir, *maxCacheMB, *port, *noBrowser)
}

func runWebMode(db *store.DB, dataDir string, maxCacheMB, port int, noBrowser bool) {
	var srv *server.Server
	waMgr, err := wa.NewManager(dataDir, maxCacheMB, db, func(eventType string, payload any) {
		if srv != nil {
			srv.Broadcast(eventType, payload)
		}
	})
	if err != nil {
		log.Fatalf("Error inicializando motor WhatsApp: %v", err)
	}
	defer waMgr.Close()

	srv = server.New(db, waMgr)

	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			log.Fatalf("No se pudo abrir puerto local: %v", err)
		}
		addr = ln.Addr().String()
	}

	httpServer := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		if err := waMgr.Start(context.Background()); err != nil {
			log.Printf("Aviso al iniciar WhatsApp: %v", err)
		}
	}()

	url := "http://" + addr
	fmt.Printf("WhatLITLLE v%s (modo web) en %s\n", version, url)

	go func() {
		if err := httpServer.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Error servidor HTTP: %v", err)
		}
	}()

	if !noBrowser {
		go func() {
			time.Sleep(250 * time.Millisecond)
			openDefaultBrowser(url)
		}()
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(ctx)
}

func resolveDefaultDataDir() string {
	exe, err := os.Executable()
	if err == nil {
		return filepath.Join(filepath.Dir(exe), "data")
	}
	return "data"
}

func openDefaultBrowser(url string) {
	switch runtime.GOOS {
	case "windows":
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	case "darwin":
		_ = exec.Command("open", url).Start()
	default:
		_ = exec.Command("xdg-open", url).Start()
	}
}
