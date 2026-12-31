// El paquete server expone la API HTTP local (solo en 127.0.0.1) y el canal de eventos en tiempo real (SSE)
// que utiliza la interfaz web embebida dentro del mismo ejecutable.
package server

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"sync"
	"time"

	"github.com/jl1359/WhatLITLLE/internal/store"
	"github.com/jl1359/WhatLITLLE/internal/wa"
)

//go:embed web/*
var webFS embed.FS

type sseClient struct {
	ch chan []byte
}

type Server struct {
	db  *store.DB
	wa  *wa.Manager
	mux *http.ServeMux

	sseMu   sync.RWMutex
	clients map[*sseClient]struct{}
}

func New(db *store.DB, waMgr *wa.Manager) *Server {
	s := &Server{
		db:      db,
		wa:      waMgr,
		mux:     http.NewServeMux(),
		clients: make(map[*sseClient]struct{}),
	}
	s.routes()
	return s
}

func (s *Server) Broadcast(eventType string, payload any) {
	data, err := json.Marshal(map[string]any{
		"type": eventType,
		"data": payload,
	})
	if err != nil {
		return
	}
	msg := append([]byte("data: "), data...)
	msg = append(msg, '\n', '\n')

	s.sseMu.RLock()
	for c := range s.clients {
		select {
		case c.ch <- msg:
		default:
		}
	}
	s.sseMu.RUnlock()
}

func (s *Server) Handler() http.Handler {
	return s.mux
}

func (s *Server) routes() {
	sub, _ := fs.Sub(webFS, "web")
	fileServer := http.FileServer(http.FS(sub))

	s.mux.HandleFunc("/api/status", s.handleStatus)
	s.mux.HandleFunc("/api/events", s.handleEvents)
	s.mux.HandleFunc("/api/chats", s.handleListChats)
	s.mux.HandleFunc("/api/chats/new", s.handleNewChat)
	s.mux.HandleFunc("/api/chats/read", s.handleMarkRead)
	s.mux.HandleFunc("/api/chats/flags", s.handleChatFlags)
	s.mux.HandleFunc("/api/contacts", s.handleListContacts)
	s.mux.HandleFunc("/api/contacts/sync", s.handleSyncContacts)
	s.mux.HandleFunc("/api/search", s.handleSearchMessages)
	s.mux.HandleFunc("/api/avatar", s.handleAvatar)
	s.mux.HandleFunc("/api/messages", s.handleListMessages)
	s.mux.HandleFunc("/api/messages/edit", s.handleEditMessage)
	s.mux.HandleFunc("/api/messages/delete", s.handleDeleteMessage)
	s.mux.HandleFunc("/api/react", s.handleReact)
	s.mux.HandleFunc("/api/typing", s.handleTyping)
	s.mux.HandleFunc("/api/presence/focus", s.handleWindowFocus)
	s.mux.HandleFunc("/api/presence/subscribe", s.handleSubscribePresence)
	s.mux.HandleFunc("/api/presence/debug", s.handleDebugPresence)
	s.mux.HandleFunc("/api/send/text", s.handleSendText)
	s.mux.HandleFunc("/api/send/media", s.handleSendMedia)
	s.mux.HandleFunc("/api/media", s.handleGetMedia)
	s.mux.HandleFunc("/api/reconnect", s.handleReconnect)
	s.mux.HandleFunc("/api/logout", s.handleLogout)
	s.mux.HandleFunc("/api/cache/clear", s.handleClearCache)

	s.mux.Handle("/", fileServer)
}

type memStats struct {
	AllocMB float64 `json:"alloc_mb"`
	SysMB   float64 `json:"sys_mb"`
	CacheMB float64 `json:"cache_mb"`
}

func (s *Server) currentStats() memStats {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	cacheBytes := s.wa.MediaCacheSizeBytes()
	return memStats{
		AllocMB: float64(ms.Alloc) / (1024 * 1024),
		SysMB:   float64(ms.Sys) / (1024 * 1024),
		CacheMB: float64(cacheBytes) / (1024 * 1024),
	}
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status": s.wa.GetStatus(),
		"stats":  s.currentStats(),
	})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	client := &sseClient{ch: make(chan []byte, 48)}
	s.sseMu.Lock()
	s.clients[client] = struct{}{}
	s.sseMu.Unlock()

	defer func() {
		s.sseMu.Lock()
		delete(s.clients, client)
		s.sseMu.Unlock()
	}()

	initPayload, _ := json.Marshal(map[string]any{
		"type": "init",
		"data": map[string]any{
			"status": s.wa.GetStatus(),
			"stats":  s.currentStats(),
		},
	})
	fmt.Fprintf(w, "data: %s\n\n", initPayload)
	flusher.Flush()

	ticker := time.NewTicker(12 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case msg := <-client.ch:
			_, _ = w.Write(msg)
			flusher.Flush()
		case <-ticker.C:
			statsPayload, _ := json.Marshal(map[string]any{
				"type": "stats",
				"data": s.currentStats(),
			})
			fmt.Fprintf(w, "data: %s\n\n", statsPayload)
			flusher.Flush()
		}
	}
}

func (s *Server) handleListChats(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	archived := r.URL.Query().Get("archived") == "1"
	chats, err := s.db.ListChats(q, archived, 200)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"chats": chats})
}

func (s *Server) handleChatFlags(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var req struct {
		Chat     string `json:"chat"`
		Pinned   *bool  `json:"pinned"`
		Archived *bool  `json:"archived"`
		Muted    *bool  `json:"muted"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Chat == "" {
		writeErr(w, http.StatusBadRequest, "chat requerido")
		return
	}
	if err := s.wa.SetChatFlags(r.Context(), req.Chat, req.Pinned, req.Archived, req.Muted); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListContacts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	contacts, err := s.db.ListContacts(q, 300)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"contacts": contacts})
}

func (s *Server) handleSyncContacts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	s.wa.SyncContactsAndGroups(true)
	contacts, _ := s.db.ListContacts("", 300)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(contacts)})
}

func (s *Server) handleSearchMessages(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	hits, err := s.db.SearchMessages(q, 50)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"hits": hits})
}

func (s *Server) handleAvatar(w http.ResponseWriter, r *http.Request) {
	jid := r.URL.Query().Get("jid")
	if jid == "" {
		http.NotFound(w, r)
		return
	}
	path, err := s.wa.GetAvatarFile(r.Context(), jid)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=43200")
	http.ServeFile(w, r, path)
}

func (s *Server) handleNewChat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var req struct {
		Phone string `json:"phone"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	chat, err := s.wa.StartChatByPhone(req.Phone)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"chat": chat})
}

func (s *Server) handleMarkRead(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var req struct {
		Chat string `json:"chat"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Chat == "" {
		writeErr(w, http.StatusBadRequest, "chat requerido")
		return
	}
	_ = s.wa.MarkChatRead(r.Context(), req.Chat)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	chatJID := r.URL.Query().Get("chat")
	if chatJID == "" {
		writeErr(w, http.StatusBadRequest, "chat requerido")
		return
	}
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 50
	}
	msgs, err := s.db.GetMessages(chatJID, before, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": msgs})
}

func (s *Server) handleReact(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var req struct {
		Chat  string `json:"chat"`
		ID    string `json:"id"`
		Emoji string `json:"emoji"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Chat == "" || req.ID == "" {
		writeErr(w, http.StatusBadRequest, "chat e id requeridos")
		return
	}
	reacts, err := s.wa.SendReaction(r.Context(), req.Chat, req.ID, req.Emoji)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"reactions": reacts})
}

func (s *Server) handleEditMessage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var req struct {
		Chat string `json:"chat"`
		ID   string `json:"id"`
		Text string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Chat == "" || req.ID == "" || req.Text == "" {
		writeErr(w, http.StatusBadRequest, "chat, id y text requeridos")
		return
	}
	if err := s.wa.EditMessage(r.Context(), req.Chat, req.ID, req.Text); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteMessage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var req struct {
		Chat string `json:"chat"`
		ID   string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Chat == "" || req.ID == "" {
		writeErr(w, http.StatusBadRequest, "chat e id requeridos")
		return
	}
	if err := s.wa.RevokeMessage(r.Context(), req.Chat, req.ID); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTyping(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var req struct {
		Chat      string `json:"chat"`
		Composing bool   `json:"composing"`
		Audio     bool   `json:"audio"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err == nil && req.Chat != "" {
		go s.wa.SendTyping(context.Background(), req.Chat, req.Composing, req.Audio)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleWindowFocus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var req struct {
		Focused bool `json:"focused"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	go s.wa.SetWindowFocus(context.Background(), req.Focused)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSubscribePresence(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var req struct {
		Chat string `json:"chat"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	cached := s.wa.SetActiveChat(r.Context(), req.Chat)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "presence": cached})
}

func (s *Server) handleDebugPresence(w http.ResponseWriter, r *http.Request) {
	chat := r.URL.Query().Get("chat")
	writeJSON(w, http.StatusOK, s.wa.DebugPresenceInfo(r.Context(), chat))
}

func (s *Server) handleSendText(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var req struct {
		Chat     string `json:"chat"`
		Text     string `json:"text"`
		QuotedID string `json:"quoted_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	if req.Chat == "" || req.Text == "" {
		writeErr(w, http.StatusBadRequest, "chat y text son requeridos")
		return
	}
	msg, err := s.wa.SendText(r.Context(), req.Chat, req.Text, req.QuotedID)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"message": msg})
}

func (s *Server) handleSendMedia(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<20)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, "archivo demasiado grande o formulario inválido: "+err.Error())
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	chat := r.FormValue("chat")
	caption := r.FormValue("caption")
	kind := r.FormValue("kind")
	quotedID := r.FormValue("quoted_id")
	if chat == "" {
		writeErr(w, http.StatusBadRequest, "chat requerido")
		return
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "archivo requerido")
		return
	}
	defer file.Close()

	data, err := io.ReadAll(file)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "error leyendo archivo")
		return
	}

	mimeType := header.Header.Get("Content-Type")
	if mimeType == "" || mimeType == "application/octet-stream" {
		if ext := filepath.Ext(header.Filename); ext != "" {
			if guessed := mime.TypeByExtension(ext); guessed != "" {
				mimeType = guessed
			}
		}
	}

	msg, err := s.wa.SendMedia(r.Context(), chat, data, header.Filename, mimeType, caption, kind, quotedID)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"message": msg})
}

func (s *Server) handleGetMedia(w http.ResponseWriter, r *http.Request) {
	chatJID := r.URL.Query().Get("chat")
	msgID := r.URL.Query().Get("id")
	if chatJID == "" || msgID == "" {
		writeErr(w, http.StatusBadRequest, "chat e id requeridos")
		return
	}
	filePath, mimeType, filename, err := s.wa.EnsureMediaDownloaded(r.Context(), chatJID, msgID)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	if mimeType != "" {
		w.Header().Set("Content-Type", mimeType)
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	if r.URL.Query().Get("download") == "1" {
		dlName := filename
		if dlName == "" {
			dlName = filepath.Base(filePath)
		}
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", dlName))
	}
	http.ServeFile(w, r, filePath)
}

func (s *Server) handleReconnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	if err := s.wa.Reconnect(context.Background()); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	if err := s.wa.Logout(context.Background()); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleClearCache(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	_ = s.wa.ClearMediaCache()
	runtime.GC()
	debug.FreeOSMemory()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"stats": s.currentStats(),
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": msg})
}
