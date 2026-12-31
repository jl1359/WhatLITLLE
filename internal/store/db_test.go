package store

import (
	"path/filepath"
	"testing"
)

func TestStoreChatsMessagesPhase2(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "messages.db")
	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer db.Close()

	jid := "5215512345678@s.whatsapp.net"
	db.UpsertContact(jid, "Ana López", "Ana")

	for i := 1; i <= 5; i++ {
		inserted, err := db.SaveMessage(Message{
			ID:         "msg-" + string(rune('0'+i)),
			ChatJID:    jid,
			SenderJID:  jid,
			SenderName: "Ana",
			FromMe:     i == 5,
			Timestamp:  int64(1000 + i*10),
			MsgType:    "text",
			Body:       "Mensaje especial " + string(rune('0'+i)),
		}, true)
		if err != nil || !inserted {
			t.Fatalf("SaveMessage %d failed: inserted=%v err=%v", i, inserted, err)
		}
	}

	// Verify contact name priority over push name
	chats, err := db.ListChats("", false, 20)
	if err != nil || len(chats) != 1 || chats[0].Name != "Ana López" {
		t.Fatalf("unexpected chats: %+v err=%v", chats, err)
	}
	if chats[0].UnreadCount != 4 {
		t.Fatalf("expected 4 unread (msg 5 is fromMe), got %d", chats[0].UnreadCount)
	}

	// Receipt status upgrade: sent -> delivered -> read (and no downgrade)
	_ = db.UpdateMessageStatus(jid, []string{"msg-5"}, "delivered")
	_ = db.UpdateMessageStatus(jid, []string{"msg-5"}, "read")
	_ = db.UpdateMessageStatus(jid, []string{"msg-5"}, "delivered")
	m5, err := db.GetMessage(jid, "msg-5")
	if err != nil || m5.Status != "read" {
		t.Fatalf("expected status 'read', got %+v err=%v", m5, err)
	}

	// Reactions add & remove
	reacts, err := db.SetReaction(jid, "msg-5", jid, "🔥")
	if err != nil || reacts[jid] != "🔥" {
		t.Fatalf("SetReaction add failed: %+v err=%v", reacts, err)
	}
	reacts, err = db.SetReaction(jid, "msg-5", jid, "")
	if err != nil || len(reacts) != 0 {
		t.Fatalf("SetReaction remove failed: %+v err=%v", reacts, err)
	}

	// Edit message
	if err := db.EditMessage(jid, "msg-5", "Mensaje editado con éxito"); err != nil {
		t.Fatalf("EditMessage failed: %v", err)
	}
	m5, _ = db.GetMessage(jid, "msg-5")
	if !m5.Edited || m5.Body != "Mensaje editado con éxito" {
		t.Fatalf("unexpected edited msg: %+v", m5)
	}

	// Global search
	hits, err := db.SearchMessages("editado", 10)
	if err != nil || len(hits) != 1 || hits[0].MessageID != "msg-5" {
		t.Fatalf("SearchMessages failed: %+v err=%v", hits, err)
	}

	// Revoke message
	if err := db.RevokeMessage(jid, "msg-5"); err != nil {
		t.Fatalf("RevokeMessage failed: %v", err)
	}
	m5, _ = db.GetMessage(jid, "msg-5")
	if !m5.Deleted || m5.MsgType != "revoked" || m5.Body != "" {
		t.Fatalf("unexpected revoked msg: %+v", m5)
	}

	// Pin / Archive flags
	tr := true
	if err := db.SetChatFlags(jid, &tr, &tr, nil); err != nil {
		t.Fatalf("SetChatFlags failed: %v", err)
	}
	activeChats, _ := db.ListChats("", false, 20)
	archivedChats, _ := db.ListChats("", true, 20)
	if len(activeChats) != 0 || len(archivedChats) != 1 || !archivedChats[0].Pinned {
		t.Fatalf("archive/pin filter mismatch: active=%d archived=%+v", len(activeChats), archivedChats)
	}

	// LID chat merge & redacted phone cleanup
	lid := "98765432109876@lid"
	pn := "59171234567@s.whatsapp.net"
	_ = db.UpsertChat(lid, "+591\u2219\u2219\u2219\u2219\u2219\u221916", false)
	_, _ = db.SaveMessage(Message{
		ID:        "lid-msg-1",
		ChatJID:   lid,
		SenderJID: lid,
		Timestamp: 2000,
		MsgType:   "text",
		Body:      "Mensaje desde LID",
	}, true)
	db.UpsertContact(pn, "Carlos Perez", "Carlos")
	if err := db.MergeChatJID(lid, pn); err != nil {
		t.Fatalf("MergeChatJID failed: %v", err)
	}
	msgs, err := db.GetMessages(pn, 0, 10)
	if err != nil || len(msgs) != 1 || msgs[0].ID != "lid-msg-1" {
		t.Fatalf("expected migrated message under PN chat, got %+v err=%v", msgs, err)
	}
	contacts, err := db.ListContacts("Carlos", 20)
	if err != nil || len(contacts) != 1 || contacts[0].Phone != "+59171234567" {
		t.Fatalf("ListContacts failed: %+v err=%v", contacts, err)
	}

	// Selective unread incoming messages & MarkAllChatIncomingRead
	unreadMsgs, err := db.GetUnreadIncomingMessages(pn, 10)
	if err != nil || len(unreadMsgs) != 1 || unreadMsgs[0].ID != "lid-msg-1" {
		t.Fatalf("expected 1 unread incoming msg, got %+v err=%v", unreadMsgs, err)
	}
	if err := db.MarkAllChatIncomingRead(pn); err != nil {
		t.Fatalf("MarkAllChatIncomingRead failed: %v", err)
	}
	unreadMsgs, err = db.GetUnreadIncomingMessages(pn, 10)
	if err != nil || len(unreadMsgs) != 0 {
		t.Fatalf("expected 0 unread incoming msgs after read, got %+v err=%v", unreadMsgs, err)
	}

	// FTS5 search after LID merge
	hits, err = db.SearchMessages("LID", 10)
	if err != nil || len(hits) != 1 || hits[0].ChatJID != pn {
		t.Fatalf("expected FTS5 search hit under merged PN, got %+v err=%v", hits, err)
	}
}
