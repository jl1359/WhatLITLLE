# Cómo contribuir a WhatLITLLE

¡Gracias por tu interés en mejorar **WhatLITLLE**!

## Reglas de oro del proyecto
1. **Obsesión por la baja RAM:** evita agregar dependencias pesadas (Electron, React, frameworks JS grandes o caches sin límite en memoria).
2. **Compilación sin CGO (`CGO_ENABLED=0`):** cualquier nueva librería Go debe compilar limpio en Windows, Linux y macOS sin requerir GCC.
3. **Privacidad primero:** nunca agregues telemetría ni conexiones externas fuera de los servidores oficiales de WhatsApp mediante `whatsmeow`.

## Desarrollo local
```powershell
git clone https://github.com/jl1359/WhatLITLLE.git
cd WhatLITLLE
$env:CGO_ENABLED = "0"
go test -v ./...
go run .
```

## Flujo para Pull Requests
1. Crea una rama descriptiva (`feat/mi-mejora` o `fix/mi-correccion`).
2. Asegúrate de ejecutar `go vet ./...` y `go test -v ./...` antes de abrir el PR.
3. Si tu cambio impacta rendimiento o memoria, incluye una breve medición antes/después en la descripción del PR.
