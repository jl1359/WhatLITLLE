// Punto de entrada principal de WhatLITLLE.
// Inicia la base de datos local, conecta con WhatsApp, levanta el servidor en 127.0.0.1
// y abre automaticamente la ventana ligera de la aplicacion.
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

var version = "0.2.3"

func main() {
	// Mantiene el consumo de RAM del motor Go al minimo devolviendo memoria libre a Windows
	debug.SetGCPercent(35)
	debug.SetMemoryLimit(40 << 20)

	defaultDataDir := resolveDefaultDataDir()
	port := flag.Int("port", 8765, "Puerto local (127.0.0.1)")
	dataDir := flag.String("data", defaultDataDir, "Directorio de datos locales (sesión, mensajes y caché)")
	maxCacheMB := flag.Int("max-cache-mb", 300, "Límite automático de caché de medios en disco (MB)")
	noBrowser := flag.Bool("no-browser", false, "No abrir ventana automáticamente")
	browserMode := flag.String("browser", "app", "Modo de apertura: 'app' (ventana dedicada) o 'default'")
	showVer := flag.Bool("version", false, "Mostrar versión y salir")
	flag.Parse()

	if *showVer {
		fmt.Printf("WhatLITLLE v%s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)
		return
	}

	if err := os.MkdirAll(*dataDir, 0o755); err != nil {
		log.Fatalf("Error creando directorio de datos: %v", err)
	}

	dbPath := filepath.Join(*dataDir, "messages.db")
	db, err := store.Open(dbPath)
	if err != nil {
		log.Fatalf("Error abriendo base de datos de mensajes: %v", err)
	}
	defer db.Close()

	var srv *server.Server
	waMgr, err := wa.NewManager(*dataDir, *maxCacheMB, db, func(eventType string, payload any) {
		if srv != nil {
			srv.Broadcast(eventType, payload)
		}
	})
	if err != nil {
		log.Fatalf("Error inicializando motor WhatsApp: %v", err)
	}
	defer waMgr.Close()

	srv = server.New(db, waMgr)

	addr := fmt.Sprintf("127.0.0.1:%d", *port)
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
	fmt.Println("==============================================")
	fmt.Printf("  WhatLITLLE v%s — WhatsApp Ultra Ligero\n", version)
	fmt.Printf("  URL local : %s\n", url)
	fmt.Printf("  Datos     : %s\n", *dataDir)
	fmt.Println("  Presiona Ctrl+C para cerrar WhatLITLLE.")
	fmt.Println("==============================================")

	go func() {
		if err := httpServer.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Error servidor HTTP: %v", err)
		}
	}()

	// Devuelve periodicamente memoria temporal al sistema operativo
	go func() {
		ticker := time.NewTicker(90 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			debug.FreeOSMemory()
		}
	}()

	// Intenta limpiar la carpeta antigua ui-profile si quedo de versiones previas
	_ = os.RemoveAll(filepath.Join(*dataDir, "ui-profile"))

	if !*noBrowser {
		go func() {
			time.Sleep(250 * time.Millisecond)
			openUI(url, *browserMode)
		}()
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh

	fmt.Println("\nCerrando WhatLITLLE...")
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

func openUI(url, mode string) {
	if runtime.GOOS == "windows" && mode == "app" {
		if browserPath := findLightweightBrowser(); browserPath != "" {
			// Sin --user-data-dir para reutilizar el navegador existente en lugar de abrir 10 procesos nuevos (~700 MB extra)
			cmd := exec.Command(
				browserPath,
				"--app="+url,
				"--window-size=1080,740",
				"--disable-features=msEdgeSidebarV2,msUndersideButton",
				"--no-first-run",
				"--no-default-browser-check",
			)
			if err := cmd.Start(); err == nil {
				return
			}
		}
	}

	switch runtime.GOOS {
	case "windows":
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	case "darwin":
		_ = exec.Command("open", url).Start()
	default:
		_ = exec.Command("xdg-open", url).Start()
	}
}

func findLightweightBrowser() string {
	candidates := []string{
		filepath.Join(os.Getenv("ProgramFiles(x86)"), "Microsoft", "Edge", "Application", "msedge.exe"),
		filepath.Join(os.Getenv("ProgramFiles"), "Microsoft", "Edge", "Application", "msedge.exe"),
		filepath.Join(os.Getenv("ProgramFiles"), "Google", "Chrome", "Application", "chrome.exe"),
		filepath.Join(os.Getenv("ProgramFiles(x86)"), "Google", "Chrome", "Application", "chrome.exe"),
		filepath.Join(os.Getenv("LocalAppData"), "Google", "Chrome", "Application", "chrome.exe"),
	}
	for _, p := range candidates {
		if p != "" {
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
	}
	return ""
}
