# Roadmap de WhatLITLLE

Este documento describe la evolución planificada de **WhatLITLLE** manteniendo siempre como prioridad el **bajo consumo de RAM**.

## Fase 1 — Motor ligero y mensajería esencial (Completado)
- [x] Conexión Multi-Device vía `whatsmeow` con QR en interfaz web.
- [x] Persistencia en SQLite puro (`modernc.org/sqlite`, sin CGO) en modo WAL.
- [x] Sincronización de historial inicial (`HistorySync`), contactos y grupos.
- [x] Envío y recepción de texto, respuestas citadas, fotos, stickers, videos y documentos.
- [x] Reproducción y grabación de notas de voz con conversor puro WebM/Opus → Ogg/Opus PTT.
- [x] Pegar imágenes con `Ctrl+V`, arrastrar y soltar, visor ampliado y tema claro/oscuro.
- [x] Lanzador Windows con ventana dedicada aislada (`--app`) y monitor de RAM en tiempo real.

## Fase 2 — Experiencia diaria tipo WhatsApp Web (Completado)
- [x] Checks de estado de envío (`✓` enviado, `✓✓` entregado, `✓✓` leído).
- [x] Indicador en tiempo real «escribiendo…» y «grabando audio…».
- [x] Reacciones con emojis (recibir, enviar y quitar).
- [x] Editar mensajes enviados y eliminar mensajes para todos (*revoke*).
- [x] Fotos de perfil cacheadas en disco con expiración automática.
- [x] Fijar, archivar y silenciar chats.
- [x] Búsqueda global dentro de todos los mensajes.
- [x] Selector rápido de emojis y notificaciones de escritorio.
- [x] Limpieza automática LRU de caché de medios en disco.
- [x] CI y Releases automáticos multiplataforma con GitHub Actions.

## Fase 3 — Funciones avanzadas y modo nativo (Próximo)
- [ ] Reenvío de mensajes a otros chats.
- [ ] Soporte para encuestas, ubicaciones y tarjetas de contacto (vCard).
- [ ] Visor de Estados (*Status / Stories*) bajo demanda.
- [ ] Mensajes destacados (*starred messages*) y panel de información de grupos.
- [ ] Modo *System Tray* (bandeja del sistema en Windows sin ventana de consola).
- [ ] Virtualización estricta de listas (*virtual scrolling*) para chats con >100k mensajes.
- [ ] Exploración de UI 100% nativa sin navegador (Gio / Fyne) reutilizando el mismo backend Go.
