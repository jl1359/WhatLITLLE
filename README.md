# WhatLITLLE ⚡

**Cliente alternativo ultra-ligero de WhatsApp para escritorio (Windows / Linux / macOS)** diseñado para laptops donde la app oficial supera **1 GB de RAM**.

Construido con **Go + `whatsmeow` + SQLite puro + interfaz web minimalista sin frameworks**, empaquetado en **un solo ejecutable portable (~19 MB)** sin Electron, sin Node.js y sin dependencias externas.

---

## ¿Por qué existe WhatLITLLE?

WhatsApp Desktop en Windows corre sobre WebView2 (Chromium) cargando toda la aplicación web de Meta, lo que fácilmente supera **1,000 – 1,500 MB de RAM** al abrir varios chats.

**WhatLITLLE** reemplaza el frontend pesado por un motor nativo en Go y una interfaz HTML/CSS/JS pura (~35 KB):

| Métrica | WhatsApp Desktop (oficial) | WhatLITLLE (motor Go) |
| :--- | :---: | :---: |
| **Motor / Backend RAM** | ~1,000 – 1,500 MB (WebView2 + JS) | **~16 – 70 MB** (`Go heap ~3–10 MB`) |
| **Instalación** | Instalador + WebView2 pesado | **1 solo ejecutable portable (`.exe`)** |
| **Historial de chats** | IndexedDB + RAM alta | **SQLite WAL en disco** con paginación |
| **Archivos y medios** | Caché pesada en memoria | **Descarga perezosa** a disco con límite LRU |

---

## Funciones incluidas

- **Vinculación Multi-Device por código QR** (igual que WhatsApp Web) y sincronización inicial de historial, contactos y grupos.
- **Mensajes de texto** con enlaces clicables, respuestas citadas (*reply*), **edición de mensajes**, **eliminación para todos** y **reacciones con emojis**.
- **Checks de estado** (`✓` enviado, `✓✓` entregado, `✓✓` leído) e indicador en vivo de **«escribiendo…»** / **«grabando audio…»**.
- **Fotos y stickers (`.webp`, incluidos animados):** visor ampliado, arrastrar y soltar, y pegado directo con `Ctrl+V`.
- **Notas de voz:** reproducción bajo demanda con velocidad `1x / 1.5x / 2x` y **grabación directa desde el micrófono** (convertida internamente a Ogg/Opus PTT en Go puro, sin necesidad de `ffmpeg`).
- **Archivos y documentos:** envío y descarga de cualquier archivo con límite automático de caché en disco (LRU).
- **Gestión de chats:** fotos de perfil cacheadas en disco, fijar, archivar, silenciar, buscador de chats y **búsqueda global en todos los mensajes**.
- **Comodidad de escritorio:** selector de emojis integrado, notificaciones de escritorio, tema oscuro/claro, atajos de teclado (`Ctrl+K`, `Esc`) y monitor de RAM en tiempo real.

---

## Arquitectura

```text
┌──────────────────────────────────────────────────────────┐
│                 Interfaz Web Minimalista                 │
│     HTML + CSS + Vanilla JS (~35 KB, sin frameworks)     │
│     Ventana dedicada (Edge/Chrome --app) o navegador     │
└──────────────────────────┬───────────────────────────────┘
                           │ HTTP REST + SSE (127.0.0.1)
┌──────────────────────────▼───────────────────────────────┐
│                 WhatLITLLE (Binario Go)                  │
│  • internal/wa     → Protocolo Multi-Device (whatsmeow)  │
│  • internal/audio  → Remuxer puro WebM/Opus → Ogg/Opus   │
│  • internal/store  → SQLite WAL (chats, mensajes, busca) │
│  • internal/server → API local + SSE + archivos embed    │
└──────────────────────────┬───────────────────────────────┘
                           │ Disco local (./data/)
       session.db · messages.db · media/ (LRU) · avatars/
```

---

## Instalación y uso rápido

### Opción 1: Descargar el ejecutable (sin instalar nada)
1. Ve a la sección **Releases** de este repositorio y descarga `WhatLITLLE-windows-amd64.exe` (o el binario de tu sistema).
2. Ejecútalo con doble clic.
   > *Nota en Windows:* al ser un proyecto open-source sin firma comercial, la primera vez Windows SmartScreen puede mostrar un aviso → haz clic en **Más información → Ejecutar de todas formas**.
3. Escanea el código QR en tu teléfono: **WhatsApp → Dispositivos vinculados → Vincular un dispositivo**.

### Opción 2: Compilar desde código fuente
Requiere **Go 1.23+** (no requiere GCC ni CGO).

```powershell
git clone https://github.com/jl1359/WhatLITLLE.git
cd WhatLITLLE
$env:CGO_ENABLED = "0"
go build -ldflags="-s -w" -o WhatLITLLE.exe .
.\WhatLITLLE.exe
```

O en Windows simplemente haz doble clic en **`Iniciar WhatLITLLE.bat`**.

### Opciones de línea de comandos
```powershell
.\WhatLITLLE.exe -port=8765             # Puerto local (127.0.0.1)
.\WhatLITLLE.exe -browser=default       # Abrir en tu navegador normal en lugar de ventana --app
.\WhatLITLLE.exe -no-browser            # Iniciar solo el motor/servidor local
.\WhatLITLLE.exe -max-cache-mb=300      # Límite automático de caché de medios en disco (MB)
.\WhatLITLLE.exe -data=./mi-data        # Carpeta personalizada para sesión y mensajes
```

### Atajos de teclado
- `Ctrl + K`: enfocar buscador de chats / mensajes
- `Enter`: enviar mensaje (`Shift + Enter` para salto de línea)
- `Ctrl + V`: pegar imagen del portapapeles directamente en el chat
- `Esc`: cerrar modales o cancelar respuesta/edición

---

## Privacidad y portabilidad

- **100% local:** toda tu sesión (`data/session.db`), mensajes (`data/messages.db`) y archivos descargados (`data/media/`) se almacenan únicamente en tu equipo.
- **Portabilidad:** si cambias de laptop, solo abre `WhatLITLLE.exe` en la nueva PC y vincula con QR (o copia tu carpeta `data/` para conservar tu historial local).
- **Importante:** nunca compartas tu carpeta `data/` ni la subas a repositorios públicos.

---

## Limitaciones conocidas y aviso legal

- **Sin llamadas de voz ni video:** el protocolo VoIP propietario de WhatsApp no está soportado por `whatsmeow`.
- **Aviso:** WhatLITLLE es un proyecto independiente y open-source que utiliza la librería comunitaria [`whatsmeow`](https://github.com/tulir/whatsmeow). No está afiliado, patrocinado ni respaldado por WhatsApp LLC ni Meta Platforms, Inc. Úsalo bajo tu propia responsabilidad para uso personal.

---

## Roadmap y contribuciones

Consulta [ROADMAP.md](ROADMAP.md) para ver las próximas funciones planeadas y [CONTRIBUTING.md](CONTRIBUTING.md) si deseas colaborar.

Licencia [MIT](LICENSE).
