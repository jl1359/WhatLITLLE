package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/jl1359/WhatLITLLE/internal/store"
	"github.com/jl1359/WhatLITLLE/internal/wa"
)

func TestServerEndpoints(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "messages.db"))
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	defer db.Close()

	mgr, err := wa.NewManager(dir, 50, db, nil)
	if err != nil {
		t.Fatalf("wa.NewManager failed: %v", err)
	}
	defer mgr.Close()

	// Seed sample contact, chat, and message
	jid := "59171234567@s.whatsapp.net"
	db.UpsertContact(jid, "Maria Gomez", "Maria")
	_, err = db.SaveMessage(store.Message{
		ID:         "test-msg-1",
		ChatJID:    jid,
		SenderJID:  jid,
		SenderName: "Maria",
		FromMe:     false,
		Timestamp:  1700000000,
		MsgType:    "text",
		Body:       "Hola desde prueba automatizada",
	}, true)
	if err != nil {
		t.Fatalf("SaveMessage failed: %v", err)
	}

	srv := New(db, mgr)
	h := srv.Handler()

	// 1. Embedded HTML UI
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("WhatLITLLE")) {
		t.Fatalf("GET / unexpected response: code=%d", rec.Code)
	}

	// 2. /api/status
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/status failed: %d", rec.Code)
	}

	// 3. /api/chats
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/chats", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/chats failed: %d", rec.Code)
	}
	var chatsResp struct {
		Chats []store.Chat `json:"chats"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &chatsResp); err != nil || len(chatsResp.Chats) != 1 || chatsResp.Chats[0].Name != "Maria Gomez" {
		t.Fatalf("unexpected /api/chats payload: %s", rec.Body.String())
	}

	// 4. /api/contacts
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/contacts?q=Maria", nil))
	var contactsResp struct {
		Contacts []store.Contact `json:"contacts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &contactsResp); err != nil || len(contactsResp.Contacts) != 1 || contactsResp.Contacts[0].Phone != "+59171234567" {
		t.Fatalf("unexpected /api/contacts payload: %s", rec.Body.String())
	}

	// 5. /api/search
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/search?q=automatizada", nil))
	var searchResp struct {
		Hits []store.SearchHit `json:"hits"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &searchResp); err != nil || len(searchResp.Hits) != 1 || searchResp.Hits[0].MessageID != "test-msg-1" {
		t.Fatalf("unexpected /api/search payload: %s", rec.Body.String())
	}

	// 6. /api/chats/flags (pin + archive)
	body := bytes.NewBufferString(`{"chat":"59171234567@s.whatsapp.net","pinned":true,"archived":true}`)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/chats/flags", body))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/chats/flags failed: %d %s", rec.Code, rec.Body.String())
	}

	// Verify moved to archived
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/chats?archived=1", nil))
	chatsResp.Chats = nil
	if err := json.Unmarshal(rec.Body.Bytes(), &chatsResp); err != nil || len(chatsResp.Chats) != 1 || !chatsResp.Chats[0].Pinned {
		t.Fatalf("expected archived+pinned chat, got: %s", rec.Body.String())
	}

	// 7. /api/presence/focus & /api/presence/subscribe
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/presence/focus", bytes.NewBufferString(`{"focused":false}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/presence/focus failed: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/presence/subscribe", bytes.NewBufferString(`{"chat":"59171234567@s.whatsapp.net"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/presence/subscribe failed: %d", rec.Code)
	}
}
