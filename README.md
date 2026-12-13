# WhatLITLLE

**Alternativa ligera de WhatsApp para tu computadora (Windows, Linux y macOS)** pensada para laptops donde la aplicacion oficial supera **1 GB de RAM**.

Todo viene en **un solo archivo ejecutable (`WhatLITLLE.exe`, ~19 MB)**: no necesitas instalar programas extra ni librerias.

---

## Por que consume mucha menos memoria?

La aplicacion oficial de WhatsApp Desktop carga una version pesada de navegador en memoria y suele superar los **1,000 a 1,500 MB de RAM**.

**WhatLITLLE** guarda tu historial en disco y carga solo lo que estas viendo en pantalla:

| Aspecto | WhatsApp Desktop (oficial) | WhatLITLLE |
| :--- | :---: | :---: |
| **Consumo del motor en RAM** | ~1,000 - 1,500 MB | **~25 - 70 MB** |
| **Instalacion** | Instalador pesado | **1 solo archivo portable (.exe)** |
| **Historial de mensajes** | Alto uso en memoria | **Guardado en disco (SQLite)** |
| **Fotos y archivos** | Descarga pesada en memoria | **Se descargan solo al abrirlos** |

---

## Que puedes hacer con WhatLITLLE

- **Conectar tu cuenta con codigo QR**, igual que en WhatsApp Web.
- **Leer y enviar mensajes de texto**, enlaces, respuestas citadas, editar mensajes enviados y eliminar mensajes para todos.
- **Ver estados de entrega** (Enviado, Entregado, Leido) y cuando la otra persona esta escribiendo o grabando audio.
- **Reaccionar a mensajes** y usar el selector rapido de emojis al escribir.
- **Enviar y ver fotos y stickers** (incluidos animados), arrastrar archivos al chat o pegar capturas con `Ctrl+V`.
- **Reproducir y grabar notas de voz** directamente desde tu microfono, con selector de velocidad (`1x`, `1.5x`, `2x`).
- **Enviar y descargar documentos o archivos** de cualquier tipo.
- **Organizar tus chats:** fijar, silenciar, archivar, buscar conversaciones y buscar palabras dentro de todos tus mensajes.
- **Usar modo oscuro o claro**, activar avisos de escritorio y liberar memoria cuando quieras con el boton **Limpiar**.

---

## Como usarlo (para cualquier usuario)

### Paso 1: Descargar
1. Entra a la seccion **Releases** de este repositorio.
2. Descarga el archivo `WhatLITLLE-windows-amd64.exe` (en Windows).

### Paso 2: Abrir y vincular
1. Haz doble clic en el archivo descargado.
   > Nota en Windows: si aparece una ventana azul que dice *"Windows protegio su PC"*, haz clic en **Mas informacion** y luego en **Ejecutar de todas formas**. Esto es normal en programas independientes sin certificado comercial.
2. Se abrira WhatLITLLE mostrando un **codigo QR**.
3. En tu telefono, abre **WhatsApp -> Dispositivos vinculados -> Vincular un dispositivo** y escanea el codigo.
4. En unos segundos apareceran tus chats recientes y ya puedes usarlo normalmente.

### Atajos utiles
- `Ctrl + K`: ir directo al buscador de chats y mensajes.
- `Enter`: enviar el mensaje (`Shift + Enter` para bajar de linea).
- `Ctrl + V`: pegar una imagen del portapapeles en el chat abierto.
- `Esc`: cerrar ventanas emergentes o cancelar una respuesta/edicion.

---

## Privacidad y cambio de computadora

- **Todo es 100% local:** tu sesion (`data/session.db`), tus mensajes (`data/messages.db`) y tus archivos descargados (`data/media/`) se guardan unicamente dentro de la carpeta `data` en tu propia computadora. Nada pasa por servidores externos.
- **Si cambias de laptop:** solo descarga `WhatLITLLE.exe` en la nueva computadora y escanea el QR de nuevo.
- **Importante:** nunca compartas tu carpeta `data` con otras personas, ya que contiene tu sesion privada.

---

## Como compilarlo desde el codigo fuente (opcional para desarrolladores)

Requiere **Go 1.23 o superior** (no requiere GCC ni CGO):

```powershell
git clone https://github.com/jl1359/WhatLITLLE.git
cd WhatLITLLE
$env:CGO_ENABLED = "0"
go build -ldflags="-s -w" -o WhatLITLLE.exe .
.\WhatLITLLE.exe
```

Opciones de linea de comandos disponibles:
```powershell
.\WhatLITLLE.exe -port=8765             # Cambiar puerto local
.\WhatLITLLE.exe -browser=default       # Abrir en tu navegador normal
.\WhatLITLLE.exe -no-browser            # Iniciar solo el motor sin abrir ventana
.\WhatLITLLE.exe -max-cache-mb=300      # Limite automatico de cache en disco (MB)
.\WhatLITLLE.exe -data=./mi-carpeta     # Carpeta personalizada para datos locales
```

---

## Estructura del proyecto

- `main.go`: arranca la aplicacion, limita el uso de memoria y abre la ventana principal.
- `internal/wa`: conexion directa con WhatsApp (QR, historial, envio/recepcion y archivos).
- `internal/store`: base de datos local SQLite para guardar chats, contactos y mensajes.
- `internal/audio`: conversor interno de audio para grabar notas de voz compatibles con WhatsApp.
- `internal/server`: servidor local (solo `127.0.0.1`) y la interfaz grafica (`internal/server/web`).

---

## Limitaciones conocidas y aviso

- **Llamadas de voz y video:** no estan disponibles actualmente porque el protocolo de llamadas de WhatsApp no esta soportado por la libreria base.
- **Aviso legal:** WhatLITLLE es un proyecto independiente de codigo abierto basado en [`whatsmeow`](https://github.com/tulir/whatsmeow). No esta afiliado ni respaldado por WhatsApp LLC ni Meta Platforms, Inc. Usalo bajo tu propia responsabilidad para uso personal.

Consulta [ROADMAP.md](ROADMAP.md) para ver futuras mejoras y [CONTRIBUTING.md](CONTRIBUTING.md) si deseas colaborar. Licencia [MIT](LICENSE).
