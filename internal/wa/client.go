// El paquete wa conecta WhatLITLLE directamente con WhatsApp usando el protocolo Multi-Device (whatsmeow).
// Gestiona el codigo QR, historial inicial, mensajes, reacciones, ediciones, notas de voz y descarga de archivos.
package wa

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waE2E"
	waStore "go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
	_ "modernc.org/sqlite"

	"github.com/jl1359/WhatLITLLE/internal/audio"
	"github.com/jl1359/WhatLITLLE/internal/store"
)

type Status struct {
	State     string `json:"state"` // disconnected, qr, connecting, connected
	QRDataURL string `json:"qr_data_url,omitempty"`
	Phone     string `json:"phone,omitempty"`
	PushName  string `json:"push_name,omitempty"`
	SelfJID   string `json:"self_jid,omitempty"`
	LastError string `json:"last_error,omitempty"`
}

type EventCallback func(eventType string, payload any)

type Manager struct {
	dataDir       string
	mediaDir      string
	avatarDir     string
	maxCacheBytes int64
	db            *store.DB
	sessionDB     *sql.DB
	container     *sqlstore.Container
	client        *whatsmeow.Client

	mu           sync.RWMutex
	status       Status
	onEvent      EventCallback
	dlLocks      sync.Map
	avatarMisses sync.Map // jid -> time.Time (negative cache to avoid repeated lookups)
	httpClient   *http.Client
}

func NewManager(dataDir string, maxCacheMB int, db *store.DB, onEvent EventCallback) (*Manager, error) {
	mediaDir := filepath.Join(dataDir, "media")
	avatarDir := filepath.Join(dataDir, "avatars")
	if err := os.MkdirAll(mediaDir, 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(avatarDir, 0o755); err != nil {
		return nil, err
	}
	if maxCacheMB <= 0 {
		maxCacheMB = 300
	}

	waStore.SetOSInfo("WhatLITLLE", [3]uint32{0, 2, 0})

	m := &Manager{
		dataDir:       dataDir,
		mediaDir:      mediaDir,
		avatarDir:     avatarDir,
		maxCacheBytes: int64(maxCacheMB) << 20,
		db:            db,
		status:        Status{State: "disconnected"},
		onEvent:       onEvent,
		httpClient:    &http.Client{Timeout: 12 * time.Second},
	}

	if err := m.initClient(context.Background()); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Manager) initClient(ctx context.Context) error {
	sessionPath := filepath.Join(m.dataDir, "session.db")
	dsn := fmt.Sprintf("file:%s?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=cache_size(-2000)", filepath.ToSlash(sessionPath))
	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return fmt.Errorf("open session sqlite: %w", err)
	}
	sqlDB.SetMaxOpenConns(1)

	logger := waLog.Noop
	container := sqlstore.NewWithDB(sqlDB, "sqlite3", logger)
	if err := container.Upgrade(ctx); err != nil {
		sqlDB.Close()
		return fmt.Errorf("upgrade whatsmeow store: %w", err)
	}

	deviceStore, err := container.GetFirstDevice(ctx)
	if err != nil {
		sqlDB.Close()
		return fmt.Errorf("get device: %w", err)
	}

	client := whatsmeow.NewClient(deviceStore, logger)
	client.AddEventHandler(m.handleEvent)

	m.mu.Lock()
	m.sessionDB = sqlDB
	m.container = container
	m.client = client
	m.mu.Unlock()
	return nil
}

func (m *Manager) Start(ctx context.Context) error {
	m.mu.RLock()
	cli := m.client
	m.mu.RUnlock()
	if cli == nil {
		return fmt.Errorf("client not initialized")
	}

	if cli.Store.ID == nil {
		m.setStatus(Status{State: "connecting"})
		qrChan, err := cli.GetQRChannel(ctx)
		if err != nil {
			m.setStatus(Status{State: "disconnected", LastError: err.Error()})
			return err
		}
		if err := cli.Connect(); err != nil {
			m.setStatus(Status{State: "disconnected", LastError: err.Error()})
			return err
		}
		go m.watchQR(qrChan)
		return nil
	}

	m.setStatus(Status{State: "connecting"})
	if err := cli.Connect(); err != nil {
		m.setStatus(Status{State: "disconnected", LastError: err.Error()})
		return err
	}
	return nil
}

func (m *Manager) watchQR(qrChan <-chan whatsmeow.QRChannelItem) {
	for evt := range qrChan {
		switch evt.Event {
		case "code":
			pngBytes, err := qrcode.Encode(evt.Code, qrcode.Medium, 280)
			if err == nil {
				dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
				m.setStatus(Status{State: "qr", QRDataURL: dataURL})
			}
		case "success":
			m.setStatus(Status{State: "connecting"})
		case "timeout":
			m.setStatus(Status{State: "disconnected", LastError: "El código QR expiró. Presiona Reconectar para generar uno nuevo."})
		default:
			if evt.Error != nil {
				m.setStatus(Status{State: "disconnected", LastError: evt.Error.Error()})
			}
		}
	}
}

func (m *Manager) Reconnect(ctx context.Context) error {
	m.mu.RLock()
	cli := m.client
	m.mu.RUnlock()
	if cli != nil && cli.IsConnected() {
		cli.Disconnect()
	}
	return m.Start(ctx)
}

func (m *Manager) Logout(ctx context.Context) error {
	m.mu.Lock()
	cli := m.client
	sessDB := m.sessionDB
	m.mu.Unlock()

	if cli != nil {
		_ = cli.Logout(ctx)
		cli.Disconnect()
	}
	if sessDB != nil {
		_ = sessDB.Close()
	}

	sessionPath := filepath.Join(m.dataDir, "session.db")
	_ = os.Remove(sessionPath)
	_ = os.Remove(sessionPath + "-wal")
	_ = os.Remove(sessionPath + "-shm")

	_ = m.db.ClearAll()
	_ = m.ClearMediaCache()
	m.clearAvatarDir()

	if err := m.initClient(ctx); err != nil {
		return err
	}
	m.setStatus(Status{State: "disconnected"})
	m.emit("chats_updated", nil)
	return m.Start(ctx)
}

func (m *Manager) Close() {
	m.mu.RLock()
	cli := m.client
	sessDB := m.sessionDB
	m.mu.RUnlock()
	if cli != nil {
		cli.Disconnect()
	}
	if sessDB != nil {
		_ = sessDB.Close()
	}
}

func (m *Manager) GetStatus() Status {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.status
}

func (m *Manager) SelfJID() string {
	m.mu.RLock()
	cli := m.client
	m.mu.RUnlock()
	if cli != nil && cli.Store != nil && cli.Store.ID != nil {
		return cli.Store.ID.ToNonAD().String()
	}
	return ""
}

func (m *Manager) setStatus(st Status) {
	m.mu.Lock()
	m.status = st
	m.mu.Unlock()
	m.emit("status", st)
}

func (m *Manager) emit(eventType string, payload any) {
	if m.onEvent != nil {
		m.onEvent(eventType, payload)
	}
}

func (m *Manager) handleEvent(rawEvt any) {
	switch evt := rawEvt.(type) {
	case *events.Connected:
		m.mu.RLock()
		cli := m.client
		m.mu.RUnlock()
		phone := ""
		pushName := ""
		selfJID := ""
		if cli != nil && cli.Store != nil {
			if cli.Store.ID != nil {
				phone = "+" + cli.Store.ID.User
				selfJID = cli.Store.ID.ToNonAD().String()
			}
			pushName = cli.Store.PushName
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = cli.SendPresence(ctx, types.PresenceAvailable)
			}()
		}
		m.setStatus(Status{State: "connected", Phone: phone, PushName: pushName, SelfJID: selfJID})
		go m.SyncContactsAndGroups(false)

	case *events.AppStateSyncComplete:
		if evt.Name == appstate.WAPatchCriticalUnblockLow || evt.Name == appstate.WAPatchCriticalBlock {
			go m.SyncContactsAndGroups(false)
		}

	case *events.OfflineSyncCompleted:
		go m.SyncContactsAndGroups(false)

	case *events.Disconnected:
		m.setStatus(Status{State: "connecting"})

	case *events.LoggedOut:
		m.setStatus(Status{State: "disconnected", LastError: "Sesión cerrada desde el teléfono."})

	case *events.PushName:
		if evt.NewPushName != "" {
			canon := m.resolveCanonicalJID(context.Background(), evt.JID)
			m.db.UpsertContact(canon.String(), "", evt.NewPushName)
			m.emit("chats_updated", nil)
		}

	case *events.Contact:
		if evt.Action != nil {
			name := evt.Action.GetFullName()
			if name == "" {
				name = evt.Action.GetFirstName()
			}
			pnStr := evt.Action.GetPnJID()
			lidStr := evt.Action.GetLidJID()
			baseJID := evt.JID.ToNonAD()

			var pnJID, lidJID types.JID
			if pnStr != "" {
				if parsed, err := types.ParseJID(pnStr); err == nil {
					pnJID = parsed.ToNonAD()
				}
			}
			if lidStr != "" {
				if parsed, err := types.ParseJID(lidStr); err == nil {
					lidJID = parsed.ToNonAD()
				}
			}
			if pnJID.IsEmpty() && baseJID.Server == types.DefaultUserServer {
				pnJID = baseJID
			}
			if lidJID.IsEmpty() && baseJID.Server == types.HiddenUserServer {
				lidJID = baseJID
			}

			if !pnJID.IsEmpty() && !lidJID.IsEmpty() {
				m.storeLIDMapping(context.Background(), lidJID, pnJID)
				_ = m.db.MergeChatJID(lidJID.String(), pnJID.String())
			}

			if !pnJID.IsEmpty() {
				m.db.UpsertContact(pnJID.String(), name, "")
			} else {
				canon := m.resolveCanonicalJID(context.Background(), baseJID)
				m.db.UpsertContact(canon.String(), name, "")
			}
			m.emit("chats_updated", nil)
		}

	case *events.Receipt:
		chatJID := m.resolveCanonicalJID(context.Background(), evt.Chat).String()
		var status string
		switch evt.Type {
		case types.ReceiptTypeRead, types.ReceiptTypeReadSelf, types.ReceiptTypePlayed, types.ReceiptTypePlayedSelf:
			status = "read"
		case types.ReceiptTypeDelivered, types.ReceiptTypeSender:
			status = "delivered"
		}
		if status != "" && len(evt.MessageIDs) > 0 {
			ids := make([]string, len(evt.MessageIDs))
			for i, id := range evt.MessageIDs {
				ids[i] = string(id)
			}
			_ = m.db.UpdateMessageStatus(chatJID, ids, status)
			m.emit("receipt", map[string]any{
				"chat_jid": chatJID,
				"ids":      ids,
				"status":   status,
			})
		}

	case *events.ChatPresence:
		chatJID := m.resolveCanonicalJID(context.Background(), evt.Chat).String()
		senderCanon := m.resolveCanonicalJID(context.Background(), evt.Sender).String()
		senderName := m.db.GetContactName(senderCanon)
		m.emit("presence", map[string]any{
			"chat_jid":    chatJID,
			"sender_name": senderName,
			"state":       string(evt.State),
			"media":       string(evt.Media),
		})

	case *events.Message:
		m.processIncomingMessage(evt, true)

	case *events.HistorySync:
		m.processHistorySync(evt)
	}
}

func (m *Manager) storeLIDMapping(ctx context.Context, lid, pn types.JID) {
	if lid.IsEmpty() || pn.IsEmpty() || lid.Server != types.HiddenUserServer || pn.Server != types.DefaultUserServer {
		return
	}
	m.mu.RLock()
	cli := m.client
	m.mu.RUnlock()
	if cli != nil && cli.Store != nil && cli.Store.LIDs != nil {
		_ = cli.Store.LIDs.PutLIDMapping(ctx, lid.ToNonAD(), pn.ToNonAD())
	}
}

// resolveCanonicalJID convierte un JID privado (@lid) a su numero real (@s.whatsapp.net) si existe mapeo.
func (m *Manager) resolveCanonicalJID(ctx context.Context, jid types.JID) types.JID {
	jid = jid.ToNonAD()
	if jid.Server != types.HiddenUserServer {
		return jid
	}
	m.mu.RLock()
	cli := m.client
	m.mu.RUnlock()
	if cli != nil && cli.Store != nil && cli.Store.LIDs != nil {
		if pn, err := cli.Store.LIDs.GetPNForLID(ctx, jid); err == nil && !pn.IsEmpty() {
			return pn.ToNonAD()
		}
	}
	return jid
}

// SyncContactsAndGroups sincroniza la agenda de contactos de WhatsApp, los grupos y migra chats @lid a numeros completos.
func (m *Manager) SyncContactsAndGroups(forceAppState bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	m.mu.RLock()
	cli := m.client
	m.mu.RUnlock()
	if cli == nil || cli.Store == nil {
		return
	}

	// Limpia cualquier numero enmascarado guardado previamente
	m.db.CleanRedactedNames()

	// Pide la lista de contactos de WhatsApp si se solicito manualmente o si aun esta vacia
	contacts, err := cli.Store.Contacts.GetAllContacts(ctx)
	if forceAppState || err != nil || len(contacts) == 0 {
		_ = cli.FetchAppState(ctx, appstate.WAPatchCriticalUnblockLow, false, false)
		contacts, err = cli.Store.Contacts.GetAllContacts(ctx)
	}

	if err == nil {
		for rawJID, info := range contacts {
			jid := rawJID.ToNonAD()
			name := info.FullName
			if name == "" {
				name = info.FirstName
			}
			if name == "" {
				name = info.BusinessName
			}
			canon := m.resolveCanonicalJID(ctx, jid)
			if jid.Server == types.HiddenUserServer && canon.Server == types.DefaultUserServer {
				_ = m.db.MergeChatJID(jid.String(), canon.String())
			} else if jid.Server == types.DefaultUserServer && cli.Store.LIDs != nil {
				if lid, err := cli.Store.LIDs.GetLIDForPN(ctx, jid); err == nil && !lid.IsEmpty() {
					_ = m.db.MergeChatJID(lid.ToNonAD().String(), jid.String())
				}
			}
			m.db.UpsertContact(canon.String(), name, info.PushName)
		}
	}

	// Migra cualquier chat que siga guardado bajo @lid si ya conocemos su numero real
	if lidChats, err := m.db.ListLIDChatJIDs(); err == nil {
		for _, lidStr := range lidChats {
			if parsed, err := types.ParseJID(lidStr); err == nil {
				canon := m.resolveCanonicalJID(ctx, parsed)
				if canon.Server == types.DefaultUserServer {
					_ = m.db.MergeChatJID(lidStr, canon.String())
				}
			}
		}
	}

	if groups, err := cli.GetJoinedGroups(ctx); err == nil {
		for _, g := range groups {
			if g != nil {
				_ = m.db.UpsertChat(g.JID.ToNonAD().String(), g.Name, true)
			}
		}
	}

	// Libera los buffers temporales usados durante la sincronizacion
	runtime.GC()
	debug.FreeOSMemory()
	m.emit("chats_updated", nil)
}

func (m *Manager) processHistorySync(evt *events.HistorySync) {
	if evt == nil || evt.Data == nil {
		return
	}
	m.mu.RLock()
	cli := m.client
	m.mu.RUnlock()
	if cli == nil {
		return
	}

	ctx := context.Background()

	// 1. Guarda primero todos los mapeos de LID <-> numero de telefono enviados por WhatsApp
	for _, mapping := range evt.Data.GetPhoneNumberToLidMappings() {
		if mapping == nil {
			continue
		}
		pnStr := mapping.GetPnJID()
		lidStr := mapping.GetLidJID()
		if pnStr == "" || lidStr == "" {
			continue
		}
		pnJID, err1 := types.ParseJID(pnStr)
		lidJID, err2 := types.ParseJID(lidStr)
		if err1 == nil && err2 == nil {
			m.storeLIDMapping(ctx, lidJID, pnJID)
			_ = m.db.MergeChatJID(lidJID.ToNonAD().String(), pnJID.ToNonAD().String())
		}
	}

	// 2. Guarda los push names resolviendo cualquier @lid a su numero real
	for _, pn := range evt.Data.GetPushnames() {
		if pn.GetID() != "" && pn.GetPushname() != "" {
			if jid, err := types.ParseJID(pn.GetID()); err == nil {
				canon := m.resolveCanonicalJID(ctx, jid)
				m.db.UpsertContact(canon.String(), "", pn.GetPushname())
			}
		}
	}

	// 3. Procesa las conversaciones usando siempre el numero real (PnJID) cuando existe
	for _, conv := range evt.Data.GetConversations() {
		rawID := conv.GetID()
		if rawID == "" || rawID == "status@broadcast" || strings.HasSuffix(rawID, "@broadcast") || strings.HasSuffix(rawID, "@newsletter") {
			continue
		}
		chatJID, err := types.ParseJID(rawID)
		if err != nil {
			continue
		}
		chatJID = chatJID.ToNonAD()

		// Si la conversacion trae PnJID y LidJID, registra el mapeo y prioriza el numero real
		var pnJID, lidJID types.JID
		if s := conv.GetPnJID(); s != "" {
			if parsed, err := types.ParseJID(s); err == nil {
				pnJID = parsed.ToNonAD()
			}
		}
		if s := conv.GetLidJID(); s != "" {
			if parsed, err := types.ParseJID(s); err == nil {
				lidJID = parsed.ToNonAD()
			}
		}
		if !pnJID.IsEmpty() && !lidJID.IsEmpty() {
			m.storeLIDMapping(ctx, lidJID, pnJID)
			_ = m.db.MergeChatJID(lidJID.String(), pnJID.String())
		}
		if !pnJID.IsEmpty() {
			if chatJID.Server == types.HiddenUserServer {
				m.storeLIDMapping(ctx, chatJID, pnJID)
				_ = m.db.MergeChatJID(chatJID.String(), pnJID.String())
			}
			chatJID = pnJID
		} else {
			chatJID = m.resolveCanonicalJID(ctx, chatJID)
		}

		convName := conv.GetName()
		if convName == "" {
			convName = conv.GetDisplayName()
		}
		if store.IsRedactedPhone(convName) {
			convName = ""
		}
		_ = m.db.UpsertChat(chatJID.String(), convName, chatJID.Server == types.GroupServer)

		for _, histMsg := range conv.GetMessages() {
			if histMsg == nil || histMsg.GetMessage() == nil {
				continue
			}
			parsed, err := cli.ParseWebMessage(chatJID, histMsg.GetMessage())
			if err != nil || parsed == nil {
				continue
			}
			m.processIncomingMessage(parsed, false)
		}
	}

	go m.SyncContactsAndGroups(false)
	runtime.GC()
	debug.FreeOSMemory()
	m.emit("chats_updated", nil)
}

func (m *Manager) processIncomingMessage(evt *events.Message, live bool) {
	if evt == nil || evt.Message == nil {
		return
	}
	ctx := context.Background()
	chatJID := evt.Info.Chat.ToNonAD()
	if chatJID.String() == "status@broadcast" || chatJID.Server == types.BroadcastServer || chatJID.Server == types.NewsletterServer {
		return
	}

	// Resuelve @lid al numero real usando RecipientAlt / SenderAlt o el mapa LIDStore
	if chatJID.Server == types.HiddenUserServer {
		var alt types.JID
		if evt.Info.IsFromMe && !evt.Info.RecipientAlt.IsEmpty() {
			alt = evt.Info.RecipientAlt.ToNonAD()
		} else if !evt.Info.IsFromMe && !evt.Info.SenderAlt.IsEmpty() {
			alt = evt.Info.SenderAlt.ToNonAD()
		}
		if !alt.IsEmpty() && alt.Server == types.DefaultUserServer {
			m.storeLIDMapping(ctx, chatJID, alt)
			_ = m.db.MergeChatJID(chatJID.String(), alt.String())
			chatJID = alt
		} else {
			chatJID = m.resolveCanonicalJID(ctx, chatJID)
		}
		evt.Info.Chat = chatJID
	}

	senderJID := evt.Info.Sender.ToNonAD()
	if senderJID.Server == types.HiddenUserServer {
		if !evt.Info.SenderAlt.IsEmpty() && evt.Info.SenderAlt.Server == types.DefaultUserServer {
			alt := evt.Info.SenderAlt.ToNonAD()
			m.storeLIDMapping(ctx, senderJID, alt)
			senderJID = alt
		} else {
			senderJID = m.resolveCanonicalJID(ctx, senderJID)
		}
		evt.Info.Sender = senderJID
	}

	if evt.Info.PushName != "" && !evt.Info.IsFromMe {
		m.db.UpsertContact(senderJID.String(), "", evt.Info.PushName)
	}

	unwrapped := unwrapMessage(evt.Message)
	if unwrapped == nil {
		return
	}

	// Handle incoming Reactions
	if rm := unwrapped.GetReactionMessage(); rm != nil && rm.GetKey() != nil {
		targetID := rm.GetKey().GetID()
		if targetID != "" {
			reacts, err := m.db.SetReaction(chatJID.String(), targetID, senderJID.String(), rm.GetText())
			if err == nil && live {
				m.emit("reaction", map[string]any{
					"chat_jid":  chatJID.String(),
					"id":        targetID,
					"reactions": reacts,
				})
			}
		}
		return
	}

	// Handle incoming Revoke & Message Edit protocol messages
	if pm := unwrapped.GetProtocolMessage(); pm != nil {
		switch pm.GetType() {
		case waE2E.ProtocolMessage_REVOKE:
			if pm.GetKey() != nil && pm.GetKey().GetID() != "" {
				targetID := pm.GetKey().GetID()
				if err := m.db.RevokeMessage(chatJID.String(), targetID); err == nil && live {
					m.emit("message_revoked", map[string]any{
						"chat_jid": chatJID.String(),
						"id":       targetID,
					})
					m.emit("chats_updated", nil)
				}
			}
			return
		case waE2E.ProtocolMessage_MESSAGE_EDIT:
			if pm.GetKey() != nil && pm.GetKey().GetID() != "" && pm.GetEditedMessage() != nil {
				targetID := pm.GetKey().GetID()
				newBody := extractPlainText(unwrapMessage(pm.GetEditedMessage()))
				if newBody != "" {
					if err := m.db.EditMessage(chatJID.String(), targetID, newBody); err == nil && live {
						m.emit("message_edited", map[string]any{
							"chat_jid": chatJID.String(),
							"id":       targetID,
							"body":     newBody,
						})
						m.emit("chats_updated", nil)
					}
				}
			}
			return
		}
	}

	msg, ok := extractMessageRecord(evt, unwrapped, m.db)
	if !ok {
		return
	}

	inserted, err := m.db.SaveMessage(msg, live)
	if err != nil {
		return
	}

	if live && inserted {
		m.emit("message", msg)
		m.emit("chats_updated", nil)
	}
}

func extractPlainText(m *waE2E.Message) string {
	if m == nil {
		return ""
	}
	if m.GetConversation() != "" {
		return m.GetConversation()
	}
	if etm := m.GetExtendedTextMessage(); etm != nil {
		return etm.GetText()
	}
	if im := m.GetImageMessage(); im != nil {
		return im.GetCaption()
	}
	if vm := m.GetVideoMessage(); vm != nil {
		return vm.GetCaption()
	}
	return ""
}

func unwrapMessage(m *waE2E.Message) *waE2E.Message {
	for i := 0; i < 6 && m != nil; i++ {
		if dsm := m.GetDeviceSentMessage(); dsm != nil && dsm.GetMessage() != nil {
			m = dsm.GetMessage()
			continue
		}
		if eph := m.GetEphemeralMessage(); eph != nil && eph.GetMessage() != nil {
			m = eph.GetMessage()
			continue
		}
		if vo := m.GetViewOnceMessage(); vo != nil && vo.GetMessage() != nil {
			m = vo.GetMessage()
			continue
		}
		if vo2 := m.GetViewOnceMessageV2(); vo2 != nil && vo2.GetMessage() != nil {
			m = vo2.GetMessage()
			continue
		}
		if dwc := m.GetDocumentWithCaptionMessage(); dwc != nil && dwc.GetMessage() != nil {
			m = dwc.GetMessage()
			continue
		}
		if edited := m.GetEditedMessage(); edited != nil && edited.GetMessage() != nil {
			m = edited.GetMessage()
			continue
		}
		break
	}
	return m
}

func extractQuoted(ctxInfo *waE2E.ContextInfo, db *store.DB) (id, sender, body string) {
	if ctxInfo == nil || ctxInfo.GetStanzaID() == "" {
		return "", "", ""
	}
	id = ctxInfo.GetStanzaID()
	if p := ctxInfo.GetParticipant(); p != "" {
		if jid, err := types.ParseJID(p); err == nil {
			sender = db.GetContactName(jid.ToNonAD().String())
		} else {
			sender = store.FormatJIDFallback(p)
		}
	}
	if qm := unwrapMessage(ctxInfo.GetQuotedMessage()); qm != nil {
		switch {
		case qm.GetConversation() != "":
			body = qm.GetConversation()
		case qm.GetExtendedTextMessage() != nil:
			body = qm.GetExtendedTextMessage().GetText()
		case qm.GetImageMessage() != nil:
			body = strings.TrimSpace("[Foto] " + qm.GetImageMessage().GetCaption())
		case qm.GetStickerMessage() != nil:
			body = "[Sticker]"
		case qm.GetAudioMessage() != nil:
			body = "[Nota de voz]"
		case qm.GetVideoMessage() != nil:
			body = strings.TrimSpace("[Video] " + qm.GetVideoMessage().GetCaption())
		case qm.GetDocumentMessage() != nil:
			body = strings.TrimSpace("[Archivo] " + qm.GetDocumentMessage().GetFileName())
		}
	}
	return id, sender, strings.TrimSpace(body)
}

func extractMessageRecord(evt *events.Message, msg *waE2E.Message, db *store.DB) (store.Message, bool) {
	chatJID := evt.Info.Chat.ToNonAD().String()
	senderJID := evt.Info.Sender.ToNonAD().String()
	senderName := evt.Info.PushName
	if senderName == "" {
		senderName = db.GetContactName(senderJID)
	}
	if evt.Info.IsFromMe {
		senderName = "Tú"
	}

	ts := evt.Info.Timestamp.Unix()
	if ts <= 0 {
		ts = time.Now().Unix()
	}

	rec := store.Message{
		ID:         evt.Info.ID,
		ChatJID:    chatJID,
		SenderJID:  senderJID,
		SenderName: senderName,
		FromMe:     evt.Info.IsFromMe,
		Timestamp:  ts,
		Status:     "sent",
	}

	switch {
	case msg.GetConversation() != "":
		rec.MsgType = "text"
		rec.Body = msg.GetConversation()
		return rec, true

	case msg.GetExtendedTextMessage() != nil:
		etm := msg.GetExtendedTextMessage()
		rec.MsgType = "text"
		rec.Body = etm.GetText()
		rec.QuotedID, rec.QuotedSender, rec.QuotedBody = extractQuoted(etm.GetContextInfo(), db)
		return rec, true

	case msg.GetImageMessage() != nil:
		im := msg.GetImageMessage()
		rec.MsgType = "image"
		rec.Body = im.GetCaption()
		rec.MediaMime = im.GetMimetype()
		if rec.MediaMime == "" {
			rec.MediaMime = "image/jpeg"
		}
		rec.MediaSize = int64(im.GetFileLength())
		rec.QuotedID, rec.QuotedSender, rec.QuotedBody = extractQuoted(im.GetContextInfo(), db)
		rec.MediaMetaJSON = store.EncodeMediaMeta(store.MediaMeta{
			URL:           im.GetURL(),
			DirectPath:    im.GetDirectPath(),
			MediaKey:      im.GetMediaKey(),
			FileEncSHA256: im.GetFileEncSHA256(),
			FileSHA256:    im.GetFileSHA256(),
			FileLength:    im.GetFileLength(),
			MediaType:     "image",
		})
		rec.HasMedia = true
		return rec, true

	case msg.GetStickerMessage() != nil:
		sm := msg.GetStickerMessage()
		rec.MsgType = "sticker"
		rec.MediaMime = sm.GetMimetype()
		if rec.MediaMime == "" {
			rec.MediaMime = "image/webp"
		}
		rec.MediaSize = int64(sm.GetFileLength())
		rec.QuotedID, rec.QuotedSender, rec.QuotedBody = extractQuoted(sm.GetContextInfo(), db)
		rec.MediaMetaJSON = store.EncodeMediaMeta(store.MediaMeta{
			URL:           sm.GetURL(),
			DirectPath:    sm.GetDirectPath(),
			MediaKey:      sm.GetMediaKey(),
			FileEncSHA256: sm.GetFileEncSHA256(),
			FileSHA256:    sm.GetFileSHA256(),
			FileLength:    sm.GetFileLength(),
			MediaType:     "sticker",
		})
		rec.HasMedia = true
		return rec, true

	case msg.GetAudioMessage() != nil:
		am := msg.GetAudioMessage()
		if am.GetPTT() {
			rec.MsgType = "ptt"
		} else {
			rec.MsgType = "audio"
		}
		rec.MediaMime = am.GetMimetype()
		if rec.MediaMime == "" {
			rec.MediaMime = "audio/ogg; codecs=opus"
		}
		rec.MediaSize = int64(am.GetFileLength())
		rec.MediaDuration = int(am.GetSeconds())
		rec.QuotedID, rec.QuotedSender, rec.QuotedBody = extractQuoted(am.GetContextInfo(), db)
		rec.MediaMetaJSON = store.EncodeMediaMeta(store.MediaMeta{
			URL:           am.GetURL(),
			DirectPath:    am.GetDirectPath(),
			MediaKey:      am.GetMediaKey(),
			FileEncSHA256: am.GetFileEncSHA256(),
			FileSHA256:    am.GetFileSHA256(),
			FileLength:    am.GetFileLength(),
			MediaType:     "audio",
		})
		rec.HasMedia = true
		return rec, true

	case msg.GetVideoMessage() != nil:
		vm := msg.GetVideoMessage()
		rec.MsgType = "video"
		rec.Body = vm.GetCaption()
		rec.MediaMime = vm.GetMimetype()
		if rec.MediaMime == "" {
			rec.MediaMime = "video/mp4"
		}
		rec.MediaSize = int64(vm.GetFileLength())
		rec.MediaDuration = int(vm.GetSeconds())
		rec.QuotedID, rec.QuotedSender, rec.QuotedBody = extractQuoted(vm.GetContextInfo(), db)
		rec.MediaMetaJSON = store.EncodeMediaMeta(store.MediaMeta{
			URL:           vm.GetURL(),
			DirectPath:    vm.GetDirectPath(),
			MediaKey:      vm.GetMediaKey(),
			FileEncSHA256: vm.GetFileEncSHA256(),
			FileSHA256:    vm.GetFileSHA256(),
			FileLength:    vm.GetFileLength(),
			MediaType:     "video",
		})
		rec.HasMedia = true
		return rec, true

	case msg.GetDocumentMessage() != nil:
		dm := msg.GetDocumentMessage()
		rec.MsgType = "document"
		rec.Body = dm.GetCaption()
		rec.MediaMime = dm.GetMimetype()
		if rec.MediaMime == "" {
			rec.MediaMime = "application/octet-stream"
		}
		rec.MediaFilename = dm.GetFileName()
		if rec.MediaFilename == "" {
			rec.MediaFilename = dm.GetTitle()
		}
		if rec.MediaFilename == "" {
			rec.MediaFilename = "archivo"
		}
		rec.MediaSize = int64(dm.GetFileLength())
		rec.QuotedID, rec.QuotedSender, rec.QuotedBody = extractQuoted(dm.GetContextInfo(), db)
		rec.MediaMetaJSON = store.EncodeMediaMeta(store.MediaMeta{
			URL:           dm.GetURL(),
			DirectPath:    dm.GetDirectPath(),
			MediaKey:      dm.GetMediaKey(),
			FileEncSHA256: dm.GetFileEncSHA256(),
			FileSHA256:    dm.GetFileSHA256(),
			FileLength:    dm.GetFileLength(),
			MediaType:     "document",
		})
		rec.HasMedia = true
		return rec, true

	default:
		return rec, false
	}
}

func (m *Manager) GetAvatarFile(ctx context.Context, jidStr string) (string, error) {
	h := sha256.Sum256([]byte(jidStr))
	localPath := filepath.Join(m.avatarDir, fmt.Sprintf("%x.jpg", h[:10]))

	// Serve fresh cached avatar (24h TTL)
	if info, err := os.Stat(localPath); err == nil {
		if time.Since(info.ModTime()) < 24*time.Hour {
			return localPath, nil
		}
	}

	// Negative cache (avoid hitting WhatsApp repeatedly for contacts without avatar)
	if tsVal, ok := m.avatarMisses.Load(jidStr); ok {
		if time.Since(tsVal.(time.Time)) < 30*time.Minute {
			return "", os.ErrNotExist
		}
	}

	cli, jid, err := m.requireConnectedJID(jidStr)
	if err != nil {
		return "", err
	}

	pic, err := cli.GetProfilePictureInfo(ctx, jid, &whatsmeow.GetProfilePictureParams{Preview: true})
	if err != nil || pic == nil || pic.URL == "" {
		m.avatarMisses.Store(jidStr, time.Now())
		return "", os.ErrNotExist
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pic.URL, nil)
	if err != nil {
		return "", err
	}
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		m.avatarMisses.Store(jidStr, time.Now())
		return "", os.ErrNotExist
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil || len(data) == 0 {
		return "", os.ErrNotExist
	}
	if err := os.WriteFile(localPath, data, 0o644); err != nil {
		return "", err
	}
	return localPath, nil
}

func (m *Manager) EnsureMediaDownloaded(ctx context.Context, chatJID, msgID string) (filePath, mimeType, filename string, err error) {
	msg, err := m.db.GetMessage(chatJID, msgID)
	if err != nil {
		return "", "", "", err
	}

	if msg.MediaLocalPath != "" {
		if _, statErr := os.Stat(msg.MediaLocalPath); statErr == nil {
			now := time.Now()
			_ = os.Chtimes(msg.MediaLocalPath, now, now)
			return msg.MediaLocalPath, msg.MediaMime, msg.MediaFilename, nil
		}
	}

	lockKey := chatJID + "::" + msgID
	lockIface, _ := m.dlLocks.LoadOrStore(lockKey, &sync.Mutex{})
	mu := lockIface.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()

	msg, err = m.db.GetMessage(chatJID, msgID)
	if err != nil {
		return "", "", "", err
	}
	if msg.MediaLocalPath != "" {
		if _, statErr := os.Stat(msg.MediaLocalPath); statErr == nil {
			return msg.MediaLocalPath, msg.MediaMime, msg.MediaFilename, nil
		}
	}

	meta, err := store.DecodeMediaMeta(msg.MediaMetaJSON)
	if err != nil {
		return "", "", "", err
	}

	m.mu.RLock()
	cli := m.client
	m.mu.RUnlock()
	if cli == nil || !cli.IsConnected() {
		return "", "", "", fmt.Errorf("WhatsApp no está conectado")
	}

	var waMediaType whatsmeow.MediaType
	mmsType := meta.MediaType
	switch meta.MediaType {
	case "image", "sticker":
		waMediaType = whatsmeow.MediaImage
		if meta.MediaType == "sticker" {
			mmsType = "sticker"
		}
	case "audio":
		waMediaType = whatsmeow.MediaAudio
	case "video":
		waMediaType = whatsmeow.MediaVideo
	default:
		waMediaType = whatsmeow.MediaDocument
		mmsType = "document"
	}

	data, err := cli.DownloadMediaWithPath(
		ctx,
		meta.DirectPath,
		meta.FileEncSHA256,
		meta.FileSHA256,
		meta.MediaKey,
		waMediaType,
		mmsType,
		false,
	)
	if err != nil {
		return "", "", "", fmt.Errorf("download media: %w", err)
	}

	ext := extForMime(msg.MediaMime, msg.MediaFilename, msg.MsgType)
	localPath := m.mediaFilePath(chatJID, msgID, ext)
	if err := os.WriteFile(localPath, data, 0o644); err != nil {
		return "", "", "", err
	}
	_ = m.db.SetMediaLocalPath(chatJID, msgID, localPath)
	go m.enforceMediaCacheLimit()

	return localPath, msg.MediaMime, msg.MediaFilename, nil
}

func (m *Manager) enforceMediaCacheLimit() {
	if m.maxCacheBytes <= 0 {
		return
	}
	entries, err := os.ReadDir(m.mediaDir)
	if err != nil {
		return
	}
	type fileEntry struct {
		path    string
		size    int64
		modTime time.Time
	}
	var files []fileEntry
	var total int64
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if info, err := e.Info(); err == nil {
			total += info.Size()
			files = append(files, fileEntry{
				path:    filepath.Join(m.mediaDir, e.Name()),
				size:    info.Size(),
				modTime: info.ModTime(),
			})
		}
	}
	if total <= m.maxCacheBytes {
		return
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].modTime.Before(files[j].modTime)
	})
	target := (m.maxCacheBytes * 80) / 100
	for _, f := range files {
		if total <= target {
			break
		}
		if os.Remove(f.path) == nil {
			total -= f.size
		}
	}
}

func (m *Manager) mediaFilePath(chatJID, msgID, ext string) string {
	h := sha256.Sum256([]byte(chatJID + "|" + msgID))
	name := fmt.Sprintf("%x%s", h[:12], ext)
	return filepath.Join(m.mediaDir, name)
}

func extForMime(mimeType, filename, msgType string) string {
	if ext := filepath.Ext(filename); ext != "" && len(ext) <= 10 {
		return strings.ToLower(ext)
	}
	cleanMime := strings.Split(mimeType, ";")[0]
	cleanMime = strings.TrimSpace(strings.ToLower(cleanMime))
	switch cleanMime {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "audio/ogg":
		return ".ogg"
	case "audio/mpeg":
		return ".mp3"
	case "audio/mp4":
		return ".m4a"
	case "video/mp4":
		return ".mp4"
	case "application/pdf":
		return ".pdf"
	}
	if exts, err := mime.ExtensionsByType(cleanMime); err == nil && len(exts) > 0 {
		return exts[0]
	}
	switch msgType {
	case "image":
		return ".jpg"
	case "sticker":
		return ".webp"
	case "ptt", "audio":
		return ".ogg"
	case "video":
		return ".mp4"
	default:
		return ".bin"
	}
}

func (m *Manager) buildReplyContext(chatJID, quotedID string) *waE2E.ContextInfo {
	if quotedID == "" {
		return nil
	}
	orig, err := m.db.GetMessage(chatJID, quotedID)
	if err != nil || orig == nil {
		return nil
	}
	participant := orig.SenderJID
	if orig.FromMe {
		if self := m.SelfJID(); self != "" {
			participant = self
		}
	}
	quotedMsg := &waE2E.Message{Conversation: proto.String(orig.Body)}
	return &waE2E.ContextInfo{
		StanzaID:      proto.String(orig.ID),
		Participant:   proto.String(participant),
		QuotedMessage: quotedMsg,
	}
}

func (m *Manager) SendText(ctx context.Context, chatJIDStr, text, quotedID string) (store.Message, error) {
	cli, jid, err := m.requireConnectedJID(chatJIDStr)
	if err != nil {
		return store.Message{}, err
	}

	var waMsg *waE2E.Message
	var qSender, qBody string
	if ctxInfo := m.buildReplyContext(chatJIDStr, quotedID); ctxInfo != nil {
		waMsg = &waE2E.Message{
			ExtendedTextMessage: &waE2E.ExtendedTextMessage{
				Text:        proto.String(text),
				ContextInfo: ctxInfo,
			},
		}
		if orig, err := m.db.GetMessage(chatJIDStr, quotedID); err == nil && orig != nil {
			qSender = orig.SenderName
			qBody = store.PreviewText(*orig)
		}
	} else {
		waMsg = &waE2E.Message{
			Conversation: proto.String(text),
		}
	}

	resp, err := cli.SendMessage(ctx, jid, waMsg)
	if err != nil {
		return store.Message{}, err
	}

	rec := store.Message{
		ID:           resp.ID,
		ChatJID:      jid.ToNonAD().String(),
		SenderJID:    cli.Store.ID.ToNonAD().String(),
		SenderName:   "Tú",
		FromMe:       true,
		Timestamp:    resp.Timestamp.Unix(),
		MsgType:      "text",
		Body:         text,
		Status:       "sent",
		QuotedID:     quotedID,
		QuotedSender: qSender,
		QuotedBody:   qBody,
	}
	_, _ = m.db.SaveMessage(rec, false)
	m.emit("message", rec)
	m.emit("chats_updated", nil)
	return rec, nil
}

func (m *Manager) SendReaction(ctx context.Context, chatJIDStr, msgID, emoji string) (map[string]string, error) {
	cli, chatJID, err := m.requireConnectedJID(chatJIDStr)
	if err != nil {
		return nil, err
	}
	orig, err := m.db.GetMessage(chatJIDStr, msgID)
	if err != nil {
		return nil, err
	}
	var senderJID types.JID
	if orig.FromMe {
		senderJID = types.EmptyJID
	} else {
		senderJID, _ = types.ParseJID(orig.SenderJID)
	}

	waMsg := cli.BuildReaction(chatJID, senderJID, types.MessageID(msgID), emoji)
	if _, err := cli.SendMessage(ctx, chatJID, waMsg); err != nil {
		return nil, err
	}
	self := cli.Store.ID.ToNonAD().String()
	reacts, err := m.db.SetReaction(chatJID.ToNonAD().String(), msgID, self, emoji)
	if err != nil {
		return nil, err
	}
	m.emit("reaction", map[string]any{
		"chat_jid":  chatJID.ToNonAD().String(),
		"id":        msgID,
		"reactions": reacts,
	})
	return reacts, nil
}

func (m *Manager) EditMessage(ctx context.Context, chatJIDStr, msgID, newText string) error {
	cli, chatJID, err := m.requireConnectedJID(chatJIDStr)
	if err != nil {
		return err
	}
	waMsg := cli.BuildEdit(chatJID, types.MessageID(msgID), &waE2E.Message{
		Conversation: proto.String(newText),
	})
	if _, err := cli.SendMessage(ctx, chatJID, waMsg); err != nil {
		return err
	}
	if err := m.db.EditMessage(chatJID.ToNonAD().String(), msgID, newText); err != nil {
		return err
	}
	m.emit("message_edited", map[string]any{
		"chat_jid": chatJID.ToNonAD().String(),
		"id":       msgID,
		"body":     newText,
	})
	m.emit("chats_updated", nil)
	return nil
}

func (m *Manager) RevokeMessage(ctx context.Context, chatJIDStr, msgID string) error {
	cli, chatJID, err := m.requireConnectedJID(chatJIDStr)
	if err != nil {
		return err
	}
	waMsg := cli.BuildRevoke(chatJID, types.EmptyJID, types.MessageID(msgID))
	if _, err := cli.SendMessage(ctx, chatJID, waMsg); err != nil {
		return err
	}
	if err := m.db.RevokeMessage(chatJID.ToNonAD().String(), msgID); err != nil {
		return err
	}
	m.emit("message_revoked", map[string]any{
		"chat_jid": chatJID.ToNonAD().String(),
		"id":       msgID,
	})
	m.emit("chats_updated", nil)
	return nil
}

func (m *Manager) SendTyping(ctx context.Context, chatJIDStr string, composing, isAudio bool) {
	cli, chatJID, err := m.requireConnectedJID(chatJIDStr)
	if err != nil {
		return
	}
	state := types.ChatPresencePaused
	if composing {
		state = types.ChatPresenceComposing
	}
	media := types.ChatPresenceMediaText
	if isAudio {
		media = types.ChatPresenceMediaAudio
	}
	_ = cli.SendChatPresence(ctx, chatJID, state, media)
}

func (m *Manager) SendMedia(ctx context.Context, chatJIDStr string, data []byte, filename, mimeType, caption, kind, quotedID string) (store.Message, error) {
	cli, jid, err := m.requireConnectedJID(chatJIDStr)
	if err != nil {
		return store.Message{}, err
	}

	if mimeType == "" {
		mimeType = http.DetectContentType(data)
	}
	cleanMime := strings.ToLower(strings.Split(mimeType, ";")[0])

	if kind == "" {
		switch {
		case cleanMime == "image/webp" && strings.HasSuffix(strings.ToLower(filename), ".webp"):
			kind = "sticker"
		case strings.HasPrefix(cleanMime, "image/"):
			kind = "image"
		case strings.HasPrefix(cleanMime, "video/"):
			kind = "video"
		case strings.HasPrefix(cleanMime, "audio/"):
			kind = "audio"
		default:
			kind = "document"
		}
	}

	ctxInfo := m.buildReplyContext(chatJIDStr, quotedID)
	var waMsg *waE2E.Message
	var mediaTypeStr string
	var msgType string
	var durationSec int

	switch kind {
	case "image":
		up, err := cli.Upload(ctx, data, whatsmeow.MediaImage)
		if err != nil {
			return store.Message{}, fmt.Errorf("upload image: %w", err)
		}
		waMsg = &waE2E.Message{
			ImageMessage: &waE2E.ImageMessage{
				Caption:       proto.String(caption),
				Mimetype:      proto.String(cleanMime),
				URL:           proto.String(up.URL),
				DirectPath:    proto.String(up.DirectPath),
				MediaKey:      up.MediaKey,
				FileEncSHA256: up.FileEncSHA256,
				FileSHA256:    up.FileSHA256,
				FileLength:    proto.Uint64(up.FileLength),
				ContextInfo:   ctxInfo,
			},
		}
		mediaTypeStr = "image"
		msgType = "image"

	case "sticker":
		up, err := cli.Upload(ctx, data, whatsmeow.MediaImage)
		if err != nil {
			return store.Message{}, fmt.Errorf("upload sticker: %w", err)
		}
		waMsg = &waE2E.Message{
			StickerMessage: &waE2E.StickerMessage{
				Mimetype:      proto.String("image/webp"),
				URL:           proto.String(up.URL),
				DirectPath:    proto.String(up.DirectPath),
				MediaKey:      up.MediaKey,
				FileEncSHA256: up.FileEncSHA256,
				FileSHA256:    up.FileSHA256,
				FileLength:    proto.Uint64(up.FileLength),
				ContextInfo:   ctxInfo,
			},
		}
		mediaTypeStr = "sticker"
		msgType = "sticker"
		mimeType = "image/webp"

	case "ptt":
		oggRes, err := audio.ConvertToOggOpus(data)
		if err != nil {
			return store.Message{}, fmt.Errorf("convert voice note: %w", err)
		}
		data = oggRes.OggBytes
		mimeType = "audio/ogg; codecs=opus"
		durationSec = int(oggRes.Seconds)
		up, err := cli.Upload(ctx, data, whatsmeow.MediaAudio)
		if err != nil {
			return store.Message{}, fmt.Errorf("upload voice note: %w", err)
		}
		waMsg = &waE2E.Message{
			AudioMessage: &waE2E.AudioMessage{
				Mimetype:      proto.String(mimeType),
				PTT:           proto.Bool(true),
				Seconds:       proto.Uint32(oggRes.Seconds),
				Waveform:      oggRes.Waveform,
				URL:           proto.String(up.URL),
				DirectPath:    proto.String(up.DirectPath),
				MediaKey:      up.MediaKey,
				FileEncSHA256: up.FileEncSHA256,
				FileSHA256:    up.FileSHA256,
				FileLength:    proto.Uint64(up.FileLength),
				ContextInfo:   ctxInfo,
			},
		}
		mediaTypeStr = "audio"
		msgType = "ptt"

	case "audio":
		up, err := cli.Upload(ctx, data, whatsmeow.MediaAudio)
		if err != nil {
			return store.Message{}, fmt.Errorf("upload audio: %w", err)
		}
		waMsg = &waE2E.Message{
			AudioMessage: &waE2E.AudioMessage{
				Mimetype:      proto.String(mimeType),
				PTT:           proto.Bool(false),
				URL:           proto.String(up.URL),
				DirectPath:    proto.String(up.DirectPath),
				MediaKey:      up.MediaKey,
				FileEncSHA256: up.FileEncSHA256,
				FileSHA256:    up.FileSHA256,
				FileLength:    proto.Uint64(up.FileLength),
				ContextInfo:   ctxInfo,
			},
		}
		mediaTypeStr = "audio"
		msgType = "audio"

	case "video":
		up, err := cli.Upload(ctx, data, whatsmeow.MediaVideo)
		if err != nil {
			return store.Message{}, fmt.Errorf("upload video: %w", err)
		}
		waMsg = &waE2E.Message{
			VideoMessage: &waE2E.VideoMessage{
				Caption:       proto.String(caption),
				Mimetype:      proto.String(cleanMime),
				URL:           proto.String(up.URL),
				DirectPath:    proto.String(up.DirectPath),
				MediaKey:      up.MediaKey,
				FileEncSHA256: up.FileEncSHA256,
				FileSHA256:    up.FileSHA256,
				FileLength:    proto.Uint64(up.FileLength),
				ContextInfo:   ctxInfo,
			},
		}
		mediaTypeStr = "video"
		msgType = "video"

	default:
		if filename == "" {
			filename = "archivo"
		}
		up, err := cli.Upload(ctx, data, whatsmeow.MediaDocument)
		if err != nil {
			return store.Message{}, fmt.Errorf("upload document: %w", err)
		}
		waMsg = &waE2E.Message{
			DocumentMessage: &waE2E.DocumentMessage{
				Caption:       proto.String(caption),
				FileName:      proto.String(filename),
				Title:         proto.String(filename),
				Mimetype:      proto.String(cleanMime),
				URL:           proto.String(up.URL),
				DirectPath:    proto.String(up.DirectPath),
				MediaKey:      up.MediaKey,
				FileEncSHA256: up.FileEncSHA256,
				FileSHA256:    up.FileSHA256,
				FileLength:    proto.Uint64(up.FileLength),
				ContextInfo:   ctxInfo,
			},
		}
		mediaTypeStr = "document"
		msgType = "document"
	}

	resp, err := cli.SendMessage(ctx, jid, waMsg)
	if err != nil {
		return store.Message{}, err
	}

	ext := extForMime(mimeType, filename, msgType)
	localPath := m.mediaFilePath(jid.ToNonAD().String(), resp.ID, ext)
	_ = os.WriteFile(localPath, data, 0o644)
	go m.enforceMediaCacheLimit()

	var qSender, qBody string
	if quotedID != "" {
		if orig, err := m.db.GetMessage(chatJIDStr, quotedID); err == nil && orig != nil {
			qSender = orig.SenderName
			qBody = store.PreviewText(*orig)
		}
	}

	rec := store.Message{
		ID:             resp.ID,
		ChatJID:        jid.ToNonAD().String(),
		SenderJID:      cli.Store.ID.ToNonAD().String(),
		SenderName:     "Tú",
		FromMe:         true,
		Timestamp:      resp.Timestamp.Unix(),
		MsgType:        msgType,
		Body:           caption,
		Status:         "sent",
		QuotedID:       quotedID,
		QuotedSender:   qSender,
		QuotedBody:     qBody,
		MediaMime:      mimeType,
		MediaFilename:  filename,
		MediaSize:      int64(len(data)),
		MediaDuration:  durationSec,
		HasMedia:       true,
		MediaLocalPath: localPath,
		MediaMetaJSON:  store.EncodeMediaMeta(store.MediaMeta{MediaType: mediaTypeStr}),
	}
	_, _ = m.db.SaveMessage(rec, false)
	m.emit("message", rec)
	m.emit("chats_updated", nil)
	return rec, nil
}

func (m *Manager) MarkChatRead(ctx context.Context, chatJIDStr string) error {
	_ = m.db.MarkChatRead(chatJIDStr)

	m.mu.RLock()
	cli := m.client
	m.mu.RUnlock()
	if cli == nil || !cli.IsConnected() {
		return nil
	}

	chatJID, err := types.ParseJID(chatJIDStr)
	if err != nil {
		return nil
	}

	msgs, err := m.db.GetMessages(chatJIDStr, 0, 15)
	if err != nil {
		return nil
	}
	bySender := make(map[string][]types.MessageID)
	for _, msg := range msgs {
		if !msg.FromMe && msg.ID != "" && !msg.Deleted {
			bySender[msg.SenderJID] = append(bySender[msg.SenderJID], msg.ID)
		}
	}
	for senderStr, ids := range bySender {
		senderJID, err := types.ParseJID(senderStr)
		if err != nil {
			senderJID = chatJID
		}
		_ = cli.MarkRead(ctx, ids, time.Now(), chatJID, senderJID)
	}
	m.emit("chats_updated", nil)
	return nil
}

func (m *Manager) StartChatByPhone(phone string) (store.Chat, error) {
	var digits strings.Builder
	for _, r := range phone {
		if r >= '0' && r <= '9' {
			digits.WriteRune(r)
		}
	}
	clean := digits.String()
	if len(clean) < 7 {
		return store.Chat{}, fmt.Errorf("número inválido (incluye código de país, ej. 5215512345678)")
	}
	jid := clean + "@s.whatsapp.net"
	_ = m.db.UpsertChat(jid, "", false)
	name := m.db.GetContactName(jid)
	m.emit("chats_updated", nil)
	return store.Chat{
		JID:  jid,
		Name: name,
	}, nil
}

func (m *Manager) ClearMediaCache() error {
	entries, err := os.ReadDir(m.mediaDir)
	if err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				_ = os.Remove(filepath.Join(m.mediaDir, e.Name()))
			}
		}
	}
	return m.db.ClearMediaPaths()
}

func (m *Manager) clearAvatarDir() {
	entries, err := os.ReadDir(m.avatarDir)
	if err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				_ = os.Remove(filepath.Join(m.avatarDir, e.Name()))
			}
		}
	}
}

func (m *Manager) MediaCacheSizeBytes() int64 {
	var total int64
	entries, err := os.ReadDir(m.mediaDir)
	if err != nil {
		return 0
	}
	for _, e := range entries {
		if info, err := e.Info(); err == nil && !info.IsDir() {
			total += info.Size()
		}
	}
	return total
}

func (m *Manager) requireConnectedJID(chatJIDStr string) (*whatsmeow.Client, types.JID, error) {
	m.mu.RLock()
	cli := m.client
	m.mu.RUnlock()
	if cli == nil || !cli.IsConnected() || cli.Store == nil || cli.Store.ID == nil {
		return nil, types.EmptyJID, fmt.Errorf("WhatsApp no está conectado")
	}
	jid, err := types.ParseJID(chatJIDStr)
	if err != nil {
		return nil, types.EmptyJID, fmt.Errorf("chat inválido: %w", err)
	}
	return cli, jid.ToNonAD(), nil
}
