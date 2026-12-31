// El paquete store administra la base de datos local SQLite (contactos, chats y mensajes).
// Al guardar el historial en disco y cargar bloques pequenos, evita consumir memoria RAM innecesaria.
package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	_ "modernc.org/sqlite"
)

type MediaMeta struct {
	URL           string `json:"url,omitempty"`
	DirectPath    string `json:"direct_path,omitempty"`
	MediaKey      []byte `json:"media_key,omitempty"`
	FileEncSHA256 []byte `json:"file_enc_sha256,omitempty"`
	FileSHA256    []byte `json:"file_sha256,omitempty"`
	FileLength    uint64 `json:"file_length,omitempty"`
	MediaType     string `json:"media_type,omitempty"` // image, audio, video, document, sticker
}

type Chat struct {
	JID         string `json:"jid"`
	Name        string `json:"name"`
	Phone       string `json:"phone,omitempty"`
	IsGroup     bool   `json:"is_group"`
	LastMsgText string `json:"last_msg_text"`
	LastMsgTime int64  `json:"last_msg_time"`
	UnreadCount int    `json:"unread_count"`
	Pinned      bool   `json:"pinned"`
	Archived    bool   `json:"archived"`
	Muted       bool   `json:"muted"`
}

type Contact struct {
	JID      string `json:"jid"`
	Name     string `json:"name"`
	PushName string `json:"push_name,omitempty"`
	Phone    string `json:"phone,omitempty"`
}

type Message struct {
	ID             string            `json:"id"`
	ChatJID        string            `json:"chat_jid"`
	SenderJID      string            `json:"sender_jid"`
	SenderName     string            `json:"sender_name"`
	FromMe         bool              `json:"from_me"`
	Timestamp      int64             `json:"timestamp"`
	MsgType        string            `json:"msg_type"` // text, image, sticker, audio, ptt, video, document, revoked
	Body           string            `json:"body"`
	Status         string            `json:"status,omitempty"` // sent, delivered, read
	Edited         bool              `json:"edited,omitempty"`
	Deleted        bool              `json:"deleted,omitempty"`
	Reactions      map[string]string `json:"reactions,omitempty"` // senderJID -> emoji
	QuotedID       string            `json:"quoted_id,omitempty"`
	QuotedSender   string            `json:"quoted_sender,omitempty"`
	QuotedBody     string            `json:"quoted_body,omitempty"`
	MediaMime      string            `json:"media_mime,omitempty"`
	MediaFilename  string            `json:"media_filename,omitempty"`
	MediaSize      int64             `json:"media_size,omitempty"`
	MediaDuration  int               `json:"media_duration,omitempty"`
	HasMedia       bool              `json:"has_media"`
	MediaLocalPath string            `json:"-"`
	MediaMetaJSON  string            `json:"-"`
}

type SearchHit struct {
	MessageID  string `json:"message_id"`
	ChatJID    string `json:"chat_jid"`
	ChatName   string `json:"chat_name"`
	SenderName string `json:"sender_name"`
	FromMe     bool   `json:"from_me"`
	Body       string `json:"body"`
	Timestamp  int64  `json:"timestamp"`
}

type DB struct {
	sql *sql.DB
	mu  sync.RWMutex
}

func Open(dbPath string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, err
	}
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)&_pragma=cache_size(-2000)", filepath.ToSlash(dbPath))
	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	conn.SetMaxOpenConns(1)

	db := &DB{sql: conn}
	if err := db.migrate(); err != nil {
		conn.Close()
		return nil, err
	}
	return db, nil
}

func (d *DB) Close() error {
	return d.sql.Close()
}

func (d *DB) migrate() error {
	schema := `
	CREATE TABLE IF NOT EXISTS contacts (
		jid TEXT PRIMARY KEY,
		name TEXT NOT NULL DEFAULT '',
		push_name TEXT NOT NULL DEFAULT ''
	);

	CREATE TABLE IF NOT EXISTS chats (
		jid TEXT PRIMARY KEY,
		name TEXT NOT NULL DEFAULT '',
		is_group INTEGER NOT NULL DEFAULT 0,
		last_msg_text TEXT NOT NULL DEFAULT '',
		last_msg_time INTEGER NOT NULL DEFAULT 0,
		unread_count INTEGER NOT NULL DEFAULT 0,
		pinned INTEGER NOT NULL DEFAULT 0,
		archived INTEGER NOT NULL DEFAULT 0,
		muted INTEGER NOT NULL DEFAULT 0
	);

	CREATE TABLE IF NOT EXISTS messages (
		id TEXT NOT NULL,
		chat_jid TEXT NOT NULL,
		sender_jid TEXT NOT NULL DEFAULT '',
		sender_name TEXT NOT NULL DEFAULT '',
		from_me INTEGER NOT NULL DEFAULT 0,
		timestamp INTEGER NOT NULL,
		msg_type TEXT NOT NULL DEFAULT 'text',
		body TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL DEFAULT 'sent',
		edited INTEGER NOT NULL DEFAULT 0,
		deleted INTEGER NOT NULL DEFAULT 0,
		reactions_json TEXT NOT NULL DEFAULT '{}',
		quoted_id TEXT NOT NULL DEFAULT '',
		quoted_sender TEXT NOT NULL DEFAULT '',
		quoted_body TEXT NOT NULL DEFAULT '',
		media_mime TEXT NOT NULL DEFAULT '',
		media_filename TEXT NOT NULL DEFAULT '',
		media_size INTEGER NOT NULL DEFAULT 0,
		media_duration INTEGER NOT NULL DEFAULT 0,
		media_local_path TEXT NOT NULL DEFAULT '',
		media_meta_json TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (chat_jid, id)
	);

	CREATE INDEX IF NOT EXISTS idx_messages_chat_time ON messages (chat_jid, timestamp DESC);
	CREATE INDEX IF NOT EXISTS idx_messages_id ON messages (id);
	CREATE INDEX IF NOT EXISTS idx_chats_sort ON chats (archived, pinned DESC, last_msg_time DESC);
	`
	if _, err := d.sql.Exec(schema); err != nil {
		return err
	}

	// Safe incremental column migrations for pre-existing databases
	alterCols := []string{
		`ALTER TABLE chats ADD COLUMN pinned INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE chats ADD COLUMN archived INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE chats ADD COLUMN muted INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE messages ADD COLUMN status TEXT NOT NULL DEFAULT 'sent'`,
		`ALTER TABLE messages ADD COLUMN edited INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE messages ADD COLUMN deleted INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE messages ADD COLUMN reactions_json TEXT NOT NULL DEFAULT '{}'`,
	}
	for _, stmt := range alterCols {
		_, _ = d.sql.Exec(stmt) // ignores "duplicate column name"
	}

	// Indice FTS5 para busqueda global instantanea (<5ms) sin escanear toda la tabla
	_, _ = d.sql.Exec(`
		CREATE VIRTUAL TABLE IF NOT EXISTS messages_fts USING fts5(
			chat_jid UNINDEXED,
			msg_id UNINDEXED,
			body,
			media_filename,
			tokenize='unicode61 remove_diacritics 2'
		);
	`)
	var ftsCount, msgCount int
	_ = d.sql.QueryRow(`SELECT COUNT(1) FROM messages WHERE deleted = 0`).Scan(&msgCount)
	if err := d.sql.QueryRow(`SELECT COUNT(1) FROM messages_fts`).Scan(&ftsCount); err == nil && msgCount > 0 && ftsCount == 0 {
		_, _ = d.sql.Exec(`
			INSERT INTO messages_fts (chat_jid, msg_id, body, media_filename)
			SELECT chat_jid, id, body, media_filename FROM messages WHERE deleted = 0
		`)
	}
	return nil
}

// IsRedactedPhone detecta numeros ocultos por WhatsApp (ejemplo: "+591······16")
// para evitar que reemplacen nombres reales o numeros completos.
func IsRedactedPhone(s string) bool {
	return strings.ContainsAny(s, "\u2219\u00b7\u2022") || strings.Contains(s, "...")
}

// PhoneFromJID devuelve el numero completo con "+" si el JID corresponde a un numero real de WhatsApp.
func PhoneFromJID(jid string) string {
	if !strings.HasSuffix(jid, "@s.whatsapp.net") && !strings.HasSuffix(jid, "@c.us") {
		return ""
	}
	user := jid[:strings.IndexByte(jid, '@')]
	if colon := strings.IndexByte(user, ':'); colon > 0 {
		user = user[:colon]
	}
	if user == "" {
		return ""
	}
	return "+" + user
}

func (d *DB) UpsertContact(jid, name, pushName string) {
	if jid == "" {
		return
	}
	if IsRedactedPhone(name) {
		name = ""
	}
	if IsRedactedPhone(pushName) {
		pushName = ""
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	_, _ = d.sql.Exec(`
		INSERT INTO contacts (jid, name, push_name) VALUES (?, ?, ?)
		ON CONFLICT(jid) DO UPDATE SET
			name = CASE WHEN excluded.name != '' THEN excluded.name ELSE contacts.name END,
			push_name = CASE WHEN excluded.push_name != '' THEN excluded.push_name ELSE contacts.push_name END
	`, jid, name, pushName)

	best := name
	if best == "" {
		best = pushName
	}
	if best != "" {
		_, _ = d.sql.Exec(`
			UPDATE chats SET name = ?
			WHERE jid = ? AND is_group = 0
			  AND (name = '' OR name = jid OR name LIKE '%@%' OR name LIKE '+%' OR name LIKE '%∙%' OR name LIKE '%·%' OR name LIKE '%•%')
		`, best, jid)
	}
}

// CleanRedactedNames limpia nombres de chat o contacto que hayan quedado guardados con numeros enmascarados.
func (d *DB) CleanRedactedNames() {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, _ = d.sql.Exec(`UPDATE chats SET name = '' WHERE is_group = 0 AND (name LIKE '%∙%' OR name LIKE '%·%' OR name LIKE '%•%')`)
	_, _ = d.sql.Exec(`UPDATE contacts SET name = '' WHERE name LIKE '%∙%' OR name LIKE '%·%' OR name LIKE '%•%'`)
	_, _ = d.sql.Exec(`UPDATE contacts SET push_name = '' WHERE push_name LIKE '%∙%' OR push_name LIKE '%·%' OR push_name LIKE '%•%'`)
}

// MergeChatJID unifica un chat guardado bajo un ID privado (@lid) hacia el JID real del numero de telefono (@s.whatsapp.net).
func (d *DB) MergeChatJID(oldJID, newJID string) error {
	if oldJID == "" || newJID == "" || oldJID == newJID {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	var exists int
	if err := d.sql.QueryRow(`SELECT COUNT(1) FROM chats WHERE jid = ?`, oldJID).Scan(&exists); err != nil || exists == 0 {
		return nil
	}

	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Migra mensajes sin duplicar los que ya existan en el chat destino
	_, _ = tx.Exec(`UPDATE OR IGNORE messages SET chat_jid = ? WHERE chat_jid = ?`, newJID, oldJID)
	_, _ = tx.Exec(`DELETE FROM messages WHERE chat_jid = ?`, oldJID)
	_, _ = tx.Exec(`UPDATE messages SET sender_jid = ? WHERE sender_jid = ?`, newJID, oldJID)
	_, _ = tx.Exec(`UPDATE messages_fts SET chat_jid = ? WHERE chat_jid = ?`, newJID, oldJID)

	// Conserva el ultimo mensaje y los no leidos en el chat destino
	var oldName, oldLastText string
	var oldLastTime int64
	var oldUnread, oldPinned, oldArchived, oldMuted int
	_ = tx.QueryRow(`SELECT name, last_msg_text, last_msg_time, unread_count, pinned, archived, muted FROM chats WHERE jid = ?`, oldJID).
		Scan(&oldName, &oldLastText, &oldLastTime, &oldUnread, &oldPinned, &oldArchived, &oldMuted)
	if IsRedactedPhone(oldName) {
		oldName = ""
	}

	_, _ = tx.Exec(`
		INSERT INTO chats (jid, name, is_group, last_msg_text, last_msg_time, unread_count, pinned, archived, muted)
		VALUES (?, ?, 0, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(jid) DO UPDATE SET
			name = CASE WHEN chats.name = '' AND excluded.name != '' THEN excluded.name ELSE chats.name END,
			last_msg_text = CASE WHEN excluded.last_msg_time > chats.last_msg_time THEN excluded.last_msg_text ELSE chats.last_msg_text END,
			last_msg_time = CASE WHEN excluded.last_msg_time > chats.last_msg_time THEN excluded.last_msg_time ELSE chats.last_msg_time END,
			unread_count = chats.unread_count + excluded.unread_count,
			pinned = CASE WHEN excluded.pinned = 1 THEN 1 ELSE chats.pinned END,
			muted = CASE WHEN excluded.muted = 1 THEN 1 ELSE chats.muted END
	`, newJID, oldName, oldLastText, oldLastTime, oldUnread, oldPinned, oldArchived, oldMuted)

	_, _ = tx.Exec(`DELETE FROM chats WHERE jid = ?`, oldJID)
	return tx.Commit()
}

// ListContacts devuelve la agenda de contactos sincronizados ordenados alfabeticamente.
func (d *DB) ListContacts(query string, limit int) ([]Contact, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	d.mu.RLock()
	defer d.mu.RUnlock()

	var rows *sql.Rows
	var err error
	q := strings.TrimSpace(query)
	if q == "" {
		rows, err = d.sql.Query(`
			SELECT jid, name, push_name
			FROM contacts
			WHERE jid LIKE '%@s.whatsapp.net' AND (name != '' OR push_name != '')
			ORDER BY LOWER(COALESCE(NULLIF(name, ''), push_name)) ASC
			LIMIT ?
		`, limit)
	} else {
		like := "%" + q + "%"
		rows, err = d.sql.Query(`
			SELECT jid, name, push_name
			FROM contacts
			WHERE jid LIKE '%@s.whatsapp.net'
			  AND (name LIKE ? OR push_name LIKE ? OR jid LIKE ?)
			ORDER BY LOWER(COALESCE(NULLIF(name, ''), push_name, jid)) ASC
			LIMIT ?
		`, like, like, like, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]Contact, 0, 32)
	for rows.Next() {
		var c Contact
		if err := rows.Scan(&c.JID, &c.Name, &c.PushName); err != nil {
			return nil, err
		}
		c.Phone = PhoneFromJID(c.JID)
		if c.Name == "" {
			c.Name = c.PushName
		}
		if c.Name == "" {
			c.Name = c.Phone
		}
		list = append(list, c)
	}
	return list, rows.Err()
}

// ListLIDChatJIDs devuelve todos los chats actualmente guardados bajo @lid para intentar migrarlos a numero real.
func (d *DB) ListLIDChatJIDs() ([]string, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.sql.Query(`SELECT jid FROM chats WHERE jid LIKE '%@lid'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jids []string
	for rows.Next() {
		var j string
		if rows.Scan(&j) == nil {
			jids = append(jids, j)
		}
	}
	return jids, rows.Err()
}

func (d *DB) GetContactName(jid string) string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var name, pushName string
	err := d.sql.QueryRow(`SELECT name, push_name FROM contacts WHERE jid = ?`, jid).Scan(&name, &pushName)
	if err == nil {
		if name != "" {
			return name
		}
		if pushName != "" {
			return pushName
		}
	}
	return FormatJIDFallback(jid)
}

func FormatJIDFallback(jid string) string {
	if strings.HasSuffix(jid, "@lid") {
		return "Usuario de WhatsApp"
	}
	if idx := strings.IndexByte(jid, '@'); idx > 0 {
		user := jid[:idx]
		if colon := strings.IndexByte(user, ':'); colon > 0 {
			user = user[:colon]
		}
		return "+" + user
	}
	return jid
}

func (d *DB) UpsertChat(jid, name string, isGroup bool) error {
	if jid == "" {
		return nil
	}
	if !isGroup && IsRedactedPhone(name) {
		name = ""
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	grp := 0
	if isGroup {
		grp = 1
	}
	_, err := d.sql.Exec(`
		INSERT INTO chats (jid, name, is_group) VALUES (?, ?, ?)
		ON CONFLICT(jid) DO UPDATE SET
			name = CASE WHEN excluded.name != '' THEN excluded.name ELSE chats.name END,
			is_group = CASE WHEN excluded.is_group = 1 THEN 1 ELSE chats.is_group END
	`, jid, name, grp)
	return err
}

func (d *DB) SetChatFlags(chatJID string, pinned, archived, muted *bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if pinned != nil {
		v := boolInt(*pinned)
		if _, err := d.sql.Exec(`UPDATE chats SET pinned = ? WHERE jid = ?`, v, chatJID); err != nil {
			return err
		}
	}
	if archived != nil {
		v := boolInt(*archived)
		if _, err := d.sql.Exec(`UPDATE chats SET archived = ? WHERE jid = ?`, v, chatJID); err != nil {
			return err
		}
	}
	if muted != nil {
		v := boolInt(*muted)
		if _, err := d.sql.Exec(`UPDATE chats SET muted = ? WHERE jid = ?`, v, chatJID); err != nil {
			return err
		}
	}
	return nil
}

// PreviewText devuelve un texto corto para mostrar en la lista de chats segun el tipo de mensaje.
func PreviewText(m Message) string {
	if m.Deleted || m.MsgType == "revoked" {
		return "Mensaje eliminado"
	}
	switch m.MsgType {
	case "image":
		if m.Body != "" {
			return "[Foto] " + m.Body
		}
		return "[Foto]"
	case "sticker":
		return "[Sticker]"
	case "ptt":
		return "[Nota de voz]"
	case "audio":
		return "[Audio]"
	case "video":
		if m.Body != "" {
			return "[Video] " + m.Body
		}
		return "[Video]"
	case "document":
		if m.MediaFilename != "" {
			return "[Archivo] " + m.MediaFilename
		}
		return "[Archivo]"
	default:
		return m.Body
	}
}

func (d *DB) SaveMessage(m Message, incrementUnread bool) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if m.Status == "" {
		m.Status = "sent"
	}
	reactJSON := "{}"
	if len(m.Reactions) > 0 {
		if b, err := json.Marshal(m.Reactions); err == nil {
			reactJSON = string(b)
		}
	}

	res, err := d.sql.Exec(`
		INSERT OR IGNORE INTO messages (
			id, chat_jid, sender_jid, sender_name, from_me, timestamp,
			msg_type, body, status, edited, deleted, reactions_json,
			quoted_id, quoted_sender, quoted_body,
			media_mime, media_filename, media_size, media_duration,
			media_local_path, media_meta_json
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		m.ID, m.ChatJID, m.SenderJID, m.SenderName, boolInt(m.FromMe), m.Timestamp,
		m.MsgType, m.Body, m.Status, boolInt(m.Edited), boolInt(m.Deleted), reactJSON,
		m.QuotedID, m.QuotedSender, m.QuotedBody,
		m.MediaMime, m.MediaFilename, m.MediaSize, m.MediaDuration,
		m.MediaLocalPath, m.MediaMetaJSON,
	)
	if err != nil {
		return false, err
	}
	affected, _ := res.RowsAffected()
	inserted := affected > 0
	if inserted && !m.Deleted && (m.Body != "" || m.MediaFilename != "") {
		_, _ = d.sql.Exec(`INSERT INTO messages_fts (chat_jid, msg_id, body, media_filename) VALUES (?, ?, ?, ?)`,
			m.ChatJID, m.ID, m.Body, m.MediaFilename)
	}

	isGroup := 0
	if strings.HasSuffix(m.ChatJID, "@g.us") {
		isGroup = 1
	}
	preview := PreviewText(m)
	if len([]rune(preview)) > 90 {
		preview = string([]rune(preview)[:90]) + "…"
	}
	unreadInc := 0
	if inserted && incrementUnread && !m.FromMe {
		unreadInc = 1
	}

	chatName := ""
	if isGroup == 0 && !m.FromMe && m.SenderName != "" {
		chatName = m.SenderName
	}

	// Unarchive chat on new live incoming message
	unarchive := 0
	if inserted && incrementUnread {
		unarchive = 1
	}

	_, err = d.sql.Exec(`
		INSERT INTO chats (jid, name, is_group, last_msg_text, last_msg_time, unread_count)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(jid) DO UPDATE SET
			name = CASE
				WHEN chats.name = '' AND excluded.name != '' THEN excluded.name
				ELSE chats.name
			END,
			last_msg_text = CASE
				WHEN excluded.last_msg_time >= chats.last_msg_time THEN excluded.last_msg_text
				ELSE chats.last_msg_text
			END,
			last_msg_time = CASE
				WHEN excluded.last_msg_time >= chats.last_msg_time THEN excluded.last_msg_time
				ELSE chats.last_msg_time
			END,
			unread_count = chats.unread_count + ?,
			archived = CASE WHEN ? = 1 THEN 0 ELSE chats.archived END
	`, m.ChatJID, chatName, isGroup, preview, m.Timestamp, unreadInc, unreadInc, unarchive)
	return inserted, err
}

func (d *DB) UpdateMessageStatus(chatJID string, msgIDs []string, status string) error {
	if len(msgIDs) == 0 || (status != "delivered" && status != "read") {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, id := range msgIDs {
		if status == "read" {
			_, _ = d.sql.Exec(`UPDATE messages SET status = 'read' WHERE chat_jid = ? AND id = ?`, chatJID, id)
		} else {
			_, _ = d.sql.Exec(`UPDATE messages SET status = 'delivered' WHERE chat_jid = ? AND id = ? AND status = 'sent'`, chatJID, id)
		}
	}
	return nil
}

func (d *DB) EditMessage(chatJID, msgID, newBody string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`
		UPDATE messages SET body = ?, edited = 1
		WHERE chat_jid = ? AND id = ? AND deleted = 0
	`, newBody, chatJID, msgID)
	if err != nil {
		return err
	}
	// Refresh chat preview if this was the latest message
	preview := newBody
	if len([]rune(preview)) > 90 {
		preview = string([]rune(preview)[:90]) + "…"
	}
	_, _ = d.sql.Exec(`
		UPDATE chats SET last_msg_text = ?
		WHERE jid = ? AND last_msg_time = (SELECT timestamp FROM messages WHERE chat_jid = ? AND id = ?)
	`, preview, chatJID, chatJID, msgID)
	_, _ = d.sql.Exec(`DELETE FROM messages_fts WHERE chat_jid = ? AND msg_id = ?`, chatJID, msgID)
	_, _ = d.sql.Exec(`INSERT INTO messages_fts (chat_jid, msg_id, body, media_filename) SELECT chat_jid, id, body, media_filename FROM messages WHERE chat_jid = ? AND id = ? AND deleted = 0`, chatJID, msgID)
	return nil
}

func (d *DB) RevokeMessage(chatJID, msgID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`
		UPDATE messages
		SET body = '', msg_type = 'revoked', deleted = 1,
		    media_local_path = '', media_meta_json = '', reactions_json = '{}'
		WHERE chat_jid = ? AND id = ?
	`, chatJID, msgID)
	if err != nil {
		return err
	}
	_, _ = d.sql.Exec(`DELETE FROM messages_fts WHERE chat_jid = ? AND msg_id = ?`, chatJID, msgID)
	_, _ = d.sql.Exec(`
		UPDATE chats SET last_msg_text = 'Mensaje eliminado'
		WHERE jid = ? AND last_msg_time = (SELECT timestamp FROM messages WHERE chat_jid = ? AND id = ?)
	`, chatJID, chatJID, msgID)
	return nil
}

func (d *DB) SetReaction(chatJID, msgID, senderJID, emoji string) (map[string]string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	var raw string
	err := d.sql.QueryRow(`SELECT reactions_json FROM messages WHERE chat_jid = ? AND id = ?`, chatJID, msgID).Scan(&raw)
	if err != nil {
		return nil, err
	}
	reacts := make(map[string]string)
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &reacts)
	}
	if emoji == "" {
		delete(reacts, senderJID)
	} else {
		reacts[senderJID] = emoji
	}
	encoded, _ := json.Marshal(reacts)
	_, err = d.sql.Exec(`UPDATE messages SET reactions_json = ? WHERE chat_jid = ? AND id = ?`, string(encoded), chatJID, msgID)
	return reacts, err
}

func (d *DB) MarkChatRead(chatJID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`UPDATE chats SET unread_count = 0 WHERE jid = ?`, chatJID)
	return err
}

// MarkAllChatIncomingRead resetea el contador de no leidos y marca como leidos los mensajes entrantes
// para evitar reenviar recibos duplicados y reflejar lecturas realizadas desde el telefono.
func (d *DB) MarkAllChatIncomingRead(chatJID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`UPDATE chats SET unread_count = 0 WHERE jid = ?`, chatJID)
	if err != nil {
		return err
	}
	_, _ = d.sql.Exec(`UPDATE messages SET status = 'read' WHERE chat_jid = ? AND from_me = 0 AND status != 'read'`, chatJID)
	return nil
}

// SetChatUnreadCount ajusta el contador de no leidos (usado por HistorySync y MarkChatAsRead desde el telefono).
func (d *DB) SetChatUnreadCount(chatJID string, count int) error {
	if count < 0 {
		count = 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`UPDATE chats SET unread_count = ? WHERE jid = ?`, count, chatJID)
	return err
}

// GetUnreadIncomingMessages devuelve solo los mensajes entrantes que aun no se han marcado como leidos.
func (d *DB) GetUnreadIncomingMessages(chatJID string, limit int) ([]Message, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.sql.Query(`
		SELECT id, chat_jid, sender_jid, sender_name, from_me, timestamp,
		       msg_type, body, status, edited, deleted, reactions_json,
		       quoted_id, quoted_sender, quoted_body,
		       media_mime, media_filename, media_size, media_duration,
		       media_local_path, media_meta_json
		FROM messages
		WHERE chat_jid = ? AND from_me = 0 AND deleted = 0 AND status != 'read'
		ORDER BY timestamp DESC
		LIMIT ?
	`, chatJID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	msgs := make([]Message, 0, 8)
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		msgs = append(msgs, m)
	}
	return msgs, rows.Err()
}

// GetLatestMessage devuelve el mensaje mas reciente de un chat (util para AppState).
func (d *DB) GetLatestMessage(chatJID string) (*Message, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	row := d.sql.QueryRow(`
		SELECT id, chat_jid, sender_jid, sender_name, from_me, timestamp,
		       msg_type, body, status, edited, deleted, reactions_json,
		       quoted_id, quoted_sender, quoted_body,
		       media_mime, media_filename, media_size, media_duration,
		       media_local_path, media_meta_json
		FROM messages
		WHERE chat_jid = ?
		ORDER BY timestamp DESC
		LIMIT 1
	`, chatJID)
	m, err := scanMessage(row)
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// ClearChatMessages vacia los mensajes de un chat cuando el usuario lo vacia desde el telefono.
func (d *DB) ClearChatMessages(chatJID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`DELETE FROM messages WHERE chat_jid = ?`, chatJID)
	if err != nil {
		return err
	}
	_, _ = d.sql.Exec(`DELETE FROM messages_fts WHERE chat_jid = ?`, chatJID)
	_, _ = d.sql.Exec(`UPDATE chats SET last_msg_text = '', unread_count = 0 WHERE jid = ?`, chatJID)
	return nil
}

// DeleteChat elimina un chat y sus mensajes cuando el usuario lo borra desde el telefono.
func (d *DB) DeleteChat(chatJID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, _ = d.sql.Exec(`DELETE FROM messages WHERE chat_jid = ?`, chatJID)
	_, _ = d.sql.Exec(`DELETE FROM messages_fts WHERE chat_jid = ?`, chatJID)
	_, err := d.sql.Exec(`DELETE FROM chats WHERE jid = ?`, chatJID)
	return err
}

func (d *DB) ListChats(query string, archivedOnly bool, limit int) ([]Chat, error) {
	if limit <= 0 {
		limit = 200
	}
	d.mu.RLock()
	defer d.mu.RUnlock()

	archVal := boolInt(archivedOnly)
	var rows *sql.Rows
	var err error
	q := strings.TrimSpace(query)
	if q == "" {
		rows, err = d.sql.Query(`
			SELECT c.jid,
				CASE WHEN c.is_group = 1
					THEN COALESCE(NULLIF(c.name, ''), '')
					ELSE COALESCE(NULLIF(ct.name, ''), NULLIF(c.name, ''), NULLIF(ct.push_name, ''), '')
				END,
				c.is_group, c.last_msg_text, c.last_msg_time, c.unread_count,
				c.pinned, c.archived, c.muted
			FROM chats c
			LEFT JOIN contacts ct ON ct.jid = c.jid
			WHERE c.jid NOT LIKE '%@broadcast' AND c.jid != 'status@broadcast'
			  AND c.archived = ?
			ORDER BY c.pinned DESC, c.last_msg_time DESC
			LIMIT ?
		`, archVal, limit)
	} else {
		like := "%" + q + "%"
		rows, err = d.sql.Query(`
			SELECT c.jid,
				CASE WHEN c.is_group = 1
					THEN COALESCE(NULLIF(c.name, ''), '')
					ELSE COALESCE(NULLIF(ct.name, ''), NULLIF(c.name, ''), NULLIF(ct.push_name, ''), '')
				END,
				c.is_group, c.last_msg_text, c.last_msg_time, c.unread_count,
				c.pinned, c.archived, c.muted
			FROM chats c
			LEFT JOIN contacts ct ON ct.jid = c.jid
			WHERE c.jid NOT LIKE '%@broadcast' AND c.jid != 'status@broadcast'
			  AND (c.name LIKE ? OR ct.name LIKE ? OR ct.push_name LIKE ? OR c.jid LIKE ? OR c.last_msg_text LIKE ?)
			ORDER BY c.pinned DESC, c.last_msg_time DESC
			LIMIT ?
		`, like, like, like, like, like, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	chats := make([]Chat, 0, 32)
	for rows.Next() {
		var c Chat
		var isGroup, pinned, archived, muted int
		if err := rows.Scan(&c.JID, &c.Name, &isGroup, &c.LastMsgText, &c.LastMsgTime, &c.UnreadCount, &pinned, &archived, &muted); err != nil {
			return nil, err
		}
		c.IsGroup = isGroup == 1
		c.Pinned = pinned == 1
		c.Archived = archived == 1
		c.Muted = muted == 1
		c.Phone = PhoneFromJID(c.JID)
		if IsRedactedPhone(c.Name) {
			c.Name = ""
		}
		if c.Name == "" {
			c.Name = FormatJIDFallback(c.JID)
		}
		chats = append(chats, c)
	}
	return chats, rows.Err()
}

func buildFTSQuery(q string) string {
	fields := strings.Fields(q)
	if len(fields) == 0 {
		return ""
	}
	parts := make([]string, 0, len(fields))
	for _, f := range fields {
		cleaned := strings.ReplaceAll(f, `"`, "")
		if cleaned != "" {
			parts = append(parts, `"`+cleaned+`"*`)
		}
	}
	return strings.Join(parts, " ")
}

func (d *DB) SearchMessages(query string, limit int) ([]SearchHit, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return []SearchHit{}, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 40
	}
	d.mu.RLock()
	defer d.mu.RUnlock()

	var rows *sql.Rows
	var err error
	if ftsQ := buildFTSQuery(q); ftsQ != "" {
		rows, err = d.sql.Query(`
			SELECT m.id, m.chat_jid,
				CASE WHEN c.is_group = 1
					THEN COALESCE(NULLIF(c.name, ''), '')
					ELSE COALESCE(NULLIF(ct.name, ''), NULLIF(c.name, ''), NULLIF(ct.push_name, ''), '')
				END,
				m.sender_name, m.from_me, m.body, m.timestamp
			FROM messages_fts f
			JOIN messages m ON m.chat_jid = f.chat_jid AND m.id = f.msg_id
			LEFT JOIN chats c ON c.jid = m.chat_jid
			LEFT JOIN contacts ct ON ct.jid = m.chat_jid
			WHERE messages_fts MATCH ? AND m.deleted = 0
			ORDER BY m.timestamp DESC
			LIMIT ?
		`, ftsQ, limit)
	}
	if err != nil || rows == nil {
		like := "%" + q + "%"
		rows, err = d.sql.Query(`
			SELECT m.id, m.chat_jid,
				CASE WHEN c.is_group = 1
					THEN COALESCE(NULLIF(c.name, ''), '')
					ELSE COALESCE(NULLIF(ct.name, ''), NULLIF(c.name, ''), NULLIF(ct.push_name, ''), '')
				END,
				m.sender_name, m.from_me, m.body, m.timestamp
			FROM messages m
			LEFT JOIN chats c ON c.jid = m.chat_jid
			LEFT JOIN contacts ct ON ct.jid = m.chat_jid
			WHERE m.deleted = 0 AND (m.body LIKE ? OR m.media_filename LIKE ?)
			ORDER BY m.timestamp DESC
			LIMIT ?
		`, like, like, limit)
		if err != nil {
			return nil, err
		}
	}
	defer rows.Close()

	hits := make([]SearchHit, 0, 16)
	for rows.Next() {
		var h SearchHit
		var fromMe int
		if err := rows.Scan(&h.MessageID, &h.ChatJID, &h.ChatName, &h.SenderName, &fromMe, &h.Body, &h.Timestamp); err != nil {
			return nil, err
		}
		h.FromMe = fromMe == 1
		if h.ChatName == "" {
			h.ChatName = FormatJIDFallback(h.ChatJID)
		}
		hits = append(hits, h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Si FTS5 no encontro coincidencias de subcadena interna (ej. parte media de una palabra), intenta LIKE
	if len(hits) == 0 {
		like := "%" + q + "%"
		rows2, err2 := d.sql.Query(`
			SELECT m.id, m.chat_jid,
				CASE WHEN c.is_group = 1
					THEN COALESCE(NULLIF(c.name, ''), '')
					ELSE COALESCE(NULLIF(ct.name, ''), NULLIF(c.name, ''), NULLIF(ct.push_name, ''), '')
				END,
				m.sender_name, m.from_me, m.body, m.timestamp
			FROM messages m
			LEFT JOIN chats c ON c.jid = m.chat_jid
			LEFT JOIN contacts ct ON ct.jid = m.chat_jid
			WHERE m.deleted = 0 AND (m.body LIKE ? OR m.media_filename LIKE ?)
			ORDER BY m.timestamp DESC
			LIMIT ?
		`, like, like, limit)
		if err2 == nil {
			defer rows2.Close()
			for rows2.Next() {
				var h SearchHit
				var fromMe int
				if err := rows2.Scan(&h.MessageID, &h.ChatJID, &h.ChatName, &h.SenderName, &fromMe, &h.Body, &h.Timestamp); err == nil {
					h.FromMe = fromMe == 1
					if h.ChatName == "" {
						h.ChatName = FormatJIDFallback(h.ChatJID)
					}
					hits = append(hits, h)
				}
			}
		}
	}
	return hits, nil
}

func (d *DB) GetMessages(chatJID string, beforeTs int64, limit int) ([]Message, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	d.mu.RLock()
	defer d.mu.RUnlock()

	var rows *sql.Rows
	var err error
	if beforeTs > 0 {
		rows, err = d.sql.Query(`
			SELECT id, chat_jid, sender_jid, sender_name, from_me, timestamp,
			       msg_type, body, status, edited, deleted, reactions_json,
			       quoted_id, quoted_sender, quoted_body,
			       media_mime, media_filename, media_size, media_duration,
			       media_local_path, media_meta_json
			FROM messages
			WHERE chat_jid = ? AND timestamp < ?
			ORDER BY timestamp DESC
			LIMIT ?
		`, chatJID, beforeTs, limit)
	} else {
		rows, err = d.sql.Query(`
			SELECT id, chat_jid, sender_jid, sender_name, from_me, timestamp,
			       msg_type, body, status, edited, deleted, reactions_json,
			       quoted_id, quoted_sender, quoted_body,
			       media_mime, media_filename, media_size, media_duration,
			       media_local_path, media_meta_json
			FROM messages
			WHERE chat_jid = ?
			ORDER BY timestamp DESC
			LIMIT ?
		`, chatJID, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	msgs := make([]Message, 0, limit)
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		msgs = append(msgs, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 {
		msgs[i], msgs[j] = msgs[j], msgs[i]
	}
	return msgs, nil
}

func (d *DB) GetMessage(chatJID, msgID string) (*Message, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	row := d.sql.QueryRow(`
		SELECT id, chat_jid, sender_jid, sender_name, from_me, timestamp,
		       msg_type, body, status, edited, deleted, reactions_json,
		       quoted_id, quoted_sender, quoted_body,
		       media_mime, media_filename, media_size, media_duration,
		       media_local_path, media_meta_json
		FROM messages
		WHERE chat_jid = ? AND id = ?
	`, chatJID, msgID)
	m, err := scanMessage(row)
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (d *DB) SetMediaLocalPath(chatJID, msgID, localPath string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`UPDATE messages SET media_local_path = ? WHERE chat_jid = ? AND id = ?`, localPath, chatJID, msgID)
	return err
}

func (d *DB) ClearMediaPaths() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`UPDATE messages SET media_local_path = '' WHERE media_meta_json != ''`)
	return err
}

func (d *DB) ClearAll() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`DELETE FROM messages; DELETE FROM messages_fts; DELETE FROM chats; DELETE FROM contacts; VACUUM;`)
	return err
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanMessage(s rowScanner) (Message, error) {
	var m Message
	var fromMe, edited, deleted int
	var reactJSON string
	err := s.Scan(
		&m.ID, &m.ChatJID, &m.SenderJID, &m.SenderName, &fromMe, &m.Timestamp,
		&m.MsgType, &m.Body, &m.Status, &edited, &deleted, &reactJSON,
		&m.QuotedID, &m.QuotedSender, &m.QuotedBody,
		&m.MediaMime, &m.MediaFilename, &m.MediaSize, &m.MediaDuration,
		&m.MediaLocalPath, &m.MediaMetaJSON,
	)
	if err != nil {
		return m, err
	}
	m.FromMe = fromMe == 1
	m.Edited = edited == 1
	m.Deleted = deleted == 1
	if reactJSON != "" && reactJSON != "{}" {
		var r map[string]string
		if json.Unmarshal([]byte(reactJSON), &r) == nil && len(r) > 0 {
			m.Reactions = r
		}
	}
	m.HasMedia = !m.Deleted && (m.MediaLocalPath != "" || m.MediaMetaJSON != "")
	return m, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func EncodeMediaMeta(meta MediaMeta) string {
	b, _ := json.Marshal(meta)
	return string(b)
}

func DecodeMediaMeta(raw string) (*MediaMeta, error) {
	if raw == "" {
		return nil, fmt.Errorf("empty media metadata")
	}
	var m MediaMeta
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil, err
	}
	return &m, nil
}
