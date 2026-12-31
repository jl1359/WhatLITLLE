//go:build windows || cgo

// Interfaz grafica 100% nativa en Go (Gio UI / Direct3D en Windows).
// No usa Edge, Chrome ni WebView2: todo corre en un solo proceso WhatLITLLE.exe.
package ui

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"mime"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"gioui.org/app"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/jl1359/WhatLITLLE/internal/store"
	"github.com/jl1359/WhatLITLLE/internal/wa"
)

type palette struct {
	bg         color.NRGBA
	panel      color.NRGBA
	panel2     color.NRGBA
	hover      color.NRGBA
	border     color.NRGBA
	text       color.NRGBA
	muted      color.NRGBA
	accent     color.NRGBA
	bubbleOut  color.NRGBA
	bubbleIn   color.NRGBA
	statusRead color.NRGBA
	danger     color.NRGBA
	white      color.NRGBA
}

var darkPalette = palette{
	bg:         color.NRGBA{R: 11, G: 20, B: 26, A: 255},
	panel:      color.NRGBA{R: 17, G: 27, B: 33, A: 255},
	panel2:     color.NRGBA{R: 32, G: 44, B: 51, A: 255},
	hover:      color.NRGBA{R: 42, G: 57, B: 66, A: 255},
	border:     color.NRGBA{R: 38, G: 52, B: 60, A: 255},
	text:       color.NRGBA{R: 233, G: 237, B: 239, A: 255},
	muted:      color.NRGBA{R: 134, G: 150, B: 160, A: 255},
	accent:     color.NRGBA{R: 0, G: 168, B: 132, A: 255},
	bubbleOut:  color.NRGBA{R: 0, G: 92, B: 75, A: 255},
	bubbleIn:   color.NRGBA{R: 32, G: 44, B: 51, A: 255},
	statusRead: color.NRGBA{R: 83, G: 189, B: 235, A: 255},
	danger:     color.NRGBA{R: 241, G: 92, B: 109, A: 255},
	white:      color.NRGBA{R: 255, G: 255, B: 255, A: 255},
}

var lightPalette = palette{
	bg:         color.NRGBA{R: 239, G: 234, B: 226, A: 255},
	panel:      color.NRGBA{R: 255, G: 255, B: 255, A: 255},
	panel2:     color.NRGBA{R: 240, G: 242, B: 245, A: 255},
	hover:      color.NRGBA{R: 230, G: 234, B: 238, A: 255},
	border:     color.NRGBA{R: 214, G: 220, B: 224, A: 255},
	text:       color.NRGBA{R: 17, G: 27, B: 33, A: 255},
	muted:      color.NRGBA{R: 102, G: 119, B: 129, A: 255},
	accent:     color.NRGBA{R: 0, G: 128, B: 105, A: 255},
	bubbleOut:  color.NRGBA{R: 217, G: 253, B: 211, A: 255},
	bubbleIn:   color.NRGBA{R: 255, G: 255, B: 255, A: 255},
	statusRead: color.NRGBA{R: 37, G: 150, B: 190, A: 255},
	danger:     color.NRGBA{R: 217, G: 48, B: 37, A: 255},
	white:      color.NRGBA{R: 255, G: 255, B: 255, A: 255},
}

type msgWidgets struct {
	openMedia widget.Clickable
	reply     widget.Clickable
	edit      widget.Clickable
	del       widget.Clickable
}

type App struct {
	db     *store.DB
	wa     *wa.Manager
	window *app.Window
	theme  *material.Theme

	mu          sync.Mutex
	lightMode   bool
	status      wa.Status
	qrOp        paint.ImageOp
	hasQR       bool
	lastQRStr   string
	ramMB       float64
	cacheMB     float64
	toastMsg    string
	toastUntil  time.Time
	activeTab   string // chats | contacts | archived | messages
	chats       []store.Chat
	contacts    []store.Contact
	searchHits  []store.SearchHit
	activeChat  *store.Chat
	messages    []store.Message
	hasMoreMsgs     bool
	oldestTs        int64
	presence        map[string]string
	userPresence    map[string]wa.UserPresence
	windowFocused   bool
	pendingReadChat string
	replyTo         *store.Message
	editingMsg  *store.Message
	pendingFile string
	showNewChat bool
	syncingCts  bool

	// Widgets persistentes entre frames
	searchEd     widget.Editor
	msgEd        widget.Editor
	newPhoneEd   widget.Editor
	sidebarList  widget.List
	msgList      widget.List
	btnNewChat   widget.Clickable
	btnClearRAM  widget.Clickable
	btnTheme     widget.Clickable
	btnLogout    widget.Clickable
	btnReconnect widget.Clickable
	btnSyncCts   widget.Clickable
	btnTabChats  widget.Clickable
	btnTabCts    widget.Clickable
	btnTabArch   widget.Clickable
	btnTabMsgs   widget.Clickable
	btnPin       widget.Clickable
	btnMute      widget.Clickable
	btnArchive   widget.Clickable
	btnBack      widget.Clickable
	btnLoadMore  widget.Clickable
	btnAttach    widget.Clickable
	btnSend      widget.Clickable
	btnCancelBar widget.Clickable
	btnCancelAtt widget.Clickable
	btnModalOk   widget.Clickable
	btnModalCan  widget.Clickable

	chatClicks    map[string]*widget.Clickable
	contactClicks map[string]*widget.Clickable
	hitClicks     map[string]*widget.Clickable
	msgBtns       map[string]*msgWidgets
	thumbs        *imgCache
	lastSearch    string
}

// New crea la aplicacion nativa conectada directamente al motor WhatsApp y SQLite.
func New(db *store.DB, waMgr *wa.Manager) *App {
	th := material.NewTheme()
	th.Shaper = buildSystemShaper()
	a := &App{
		db:            db,
		wa:            waMgr,
		theme:         th,
		activeTab:     "chats",
		presence:      make(map[string]string),
		userPresence:  make(map[string]wa.UserPresence),
		windowFocused: true,
		chatClicks:    make(map[string]*widget.Clickable),
		contactClicks: make(map[string]*widget.Clickable),
		hitClicks:     make(map[string]*widget.Clickable),
		msgBtns:       make(map[string]*msgWidgets),
		thumbs:        newImgCache(24),
	}
	a.searchEd.SingleLine = true
	a.msgEd.SingleLine = false
	a.msgEd.Submit = true
	a.newPhoneEd.SingleLine = true
	a.newPhoneEd.Submit = true
	a.sidebarList.Axis = layout.Vertical
	a.msgList.Axis = layout.Vertical
	a.msgList.ScrollToEnd = true
	return a
}

// OnWAEvent recibe eventos en tiempo real desde WhatsApp y redibuja la ventana nativa.
func (a *App) OnWAEvent(eventType string, payload any) {
	switch eventType {
	case "status":
		if st, ok := payload.(wa.Status); ok {
			a.mu.Lock()
			a.status = st
			if st.State == "qr" && st.QRDataURL != "" && st.QRDataURL != a.lastQRStr {
				if img, err := decodeDataURLImage(st.QRDataURL); err == nil {
					a.qrOp = paint.NewImageOp(img)
					a.hasQR = true
					a.lastQRStr = st.QRDataURL
				}
			} else if st.State == "connected" {
				a.hasQR = false
				a.lastQRStr = ""
			}
			a.mu.Unlock()
			if st.State == "connected" {
				a.reloadSidebarData()
			}
		}

	case "chats_updated", "chat_read":
		a.reloadSidebarData()

	case "user_presence":
		if up, ok := payload.(wa.UserPresence); ok && up.JID != "" {
			a.mu.Lock()
			a.userPresence[up.JID] = up
			a.mu.Unlock()
		}

	case "message":
		if msg, ok := payload.(store.Message); ok {
			a.mu.Lock()
			if !msg.FromMe {
				delete(a.presence, msg.ChatJID)
			}
			activeMatch := a.activeChat != nil && a.activeChat.JID == msg.ChatJID
			focused := a.windowFocused
			if activeMatch {
				exists := false
				for _, m := range a.messages {
					if m.ID == msg.ID {
						exists = true
						break
					}
				}
				if !exists {
					a.messages = append(a.messages, msg)
					if len(a.messages) > 200 {
						a.messages = a.messages[len(a.messages)-200:]
					}
				}
				if !msg.FromMe && !focused {
					a.pendingReadChat = msg.ChatJID
				}
			}
			a.mu.Unlock()
			if activeMatch && !msg.FromMe && focused {
				go func(jid string) {
					_ = a.wa.MarkChatRead(context.Background(), jid)
				}(msg.ChatJID)
			}
		}

	case "receipt", "reaction", "message_edited", "message_revoked":
		a.reloadActiveMessages()

	case "presence":
		if m, ok := payload.(map[string]any); ok {
			chatJID, _ := m["chat_jid"].(string)
			st, _ := m["state"].(string)
			media, _ := m["media"].(string)
			sender, _ := m["sender_name"].(string)
			a.mu.Lock()
			if st == "composing" {
				txt := "escribiendo..."
				if media == "audio" {
					txt = "grabando audio..."
				}
				if strings.HasSuffix(chatJID, "@g.us") && sender != "" {
					txt = sender + " esta " + txt
				}
				a.presence[chatJID] = txt
			} else {
				delete(a.presence, chatJID)
			}
			a.mu.Unlock()
		}
	}
	a.invalidate()
}

// Run inicia la ventana nativa de escritorio (bloquea hasta que el usuario la cierre).
func (a *App) Run(version string) {
	go func() {
		w := new(app.Window)
		w.Option(
			app.Title("WhatLITLLE v"+version+" — WhatsApp Ligero"),
			app.Size(unit.Dp(1100), unit.Dp(740)),
			app.MinSize(unit.Dp(760), unit.Dp(520)),
		)
		a.mu.Lock()
		a.window = w
		a.status = a.wa.GetStatus()
		a.mu.Unlock()

		a.refreshStats()
		a.reloadSidebarData()

		// Actualiza indicador de memoria cada 8 segundos
		go func() {
			t := time.NewTicker(8 * time.Second)
			defer t.Stop()
			for range t.C {
				a.refreshStats()
				a.invalidate()
			}
		}()

		var ops op.Ops
		for {
			switch e := w.Event().(type) {
			case app.DestroyEvent:
				a.wa.SetWindowFocus(context.Background(), false)
				os.Exit(0)
			case app.ConfigEvent:
				focused := e.Config.Focused && e.Config.Mode != app.Minimized
				a.mu.Lock()
				prev := a.windowFocused
				a.windowFocused = focused
				pendingJID := ""
				if focused && a.activeChat != nil && (a.pendingReadChat == a.activeChat.JID || a.activeChat.UnreadCount > 0) {
					pendingJID = a.activeChat.JID
					a.pendingReadChat = ""
				}
				a.mu.Unlock()
				if prev != focused {
					go a.wa.SetWindowFocus(context.Background(), focused)
				}
				if pendingJID != "" {
					go func(jid string) {
						_ = a.wa.MarkChatRead(context.Background(), jid)
					}(pendingJID)
				}
			case app.FrameEvent:
				gtx := app.NewContext(&ops, e)
				a.layoutFrame(gtx)
				e.Frame(gtx.Ops)
			}
		}
	}()
	app.Main()
}

func (a *App) invalidate() {
	a.mu.Lock()
	w := a.window
	a.mu.Unlock()
	if w != nil {
		w.Invalidate()
	}
}

func (a *App) refreshStats() {
	ram := currentProcessRAMMB()
	if ram <= 0 {
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		ram = float64(ms.Sys) / (1024 * 1024)
	}
	cacheBytes := a.wa.MediaCacheSizeBytes()
	a.mu.Lock()
	a.ramMB = ram
	a.cacheMB = float64(cacheBytes) / (1024 * 1024)
	a.mu.Unlock()
}

func (a *App) showToast(msg string) {
	a.mu.Lock()
	a.toastMsg = msg
	a.toastUntil = time.Now().Add(3 * time.Second)
	a.mu.Unlock()
	a.invalidate()
}

func (a *App) reloadSidebarData() {
	a.mu.Lock()
	tab := a.activeTab
	q := a.lastSearch
	activeJID := ""
	if a.activeChat != nil {
		activeJID = a.activeChat.JID
	}
	a.mu.Unlock()

	switch tab {
	case "contacts":
		cts, err := a.db.ListContacts(q, 300)
		if err == nil {
			a.mu.Lock()
			a.contacts = cts
			a.mu.Unlock()
		}
	case "messages":
		hits, err := a.db.SearchMessages(q, 50)
		if err == nil {
			a.mu.Lock()
			a.searchHits = hits
			a.mu.Unlock()
		}
	default:
		arch := tab == "archived"
		chats, err := a.db.ListChats(q, arch, 200)
		if err == nil {
			a.mu.Lock()
			a.chats = chats
			if activeJID != "" {
				for i := range chats {
					if chats[i].JID == activeJID {
						cp := chats[i]
						a.activeChat = &cp
						break
					}
				}
			}
			a.mu.Unlock()
		}
	}
	a.invalidate()
}

func (a *App) reloadActiveMessages() {
	a.mu.Lock()
	if a.activeChat == nil {
		a.mu.Unlock()
		return
	}
	jid := a.activeChat.JID
	a.mu.Unlock()

	msgs, err := a.db.GetMessages(jid, 0, 50)
	if err != nil {
		return
	}
	a.mu.Lock()
	if a.activeChat != nil && a.activeChat.JID == jid {
		a.messages = msgs
		a.hasMoreMsgs = len(msgs) >= 50
		if len(msgs) > 0 {
			a.oldestTs = msgs[0].Timestamp
		}
	}
	a.mu.Unlock()
	a.invalidate()
}

func (a *App) openChat(c store.Chat) {
	cp := c
	a.mu.Lock()
	a.activeChat = &cp
	a.messages = nil
	a.oldestTs = 0
	a.hasMoreMsgs = false
	a.replyTo = nil
	a.editingMsg = nil
	a.pendingFile = ""
	a.pendingReadChat = ""
	a.msgBtns = make(map[string]*msgWidgets)
	focused := a.windowFocused
	a.mu.Unlock()

	go func() {
		if up := a.wa.SetActiveChat(context.Background(), c.JID); up != nil {
			a.mu.Lock()
			a.userPresence[up.JID] = *up
			a.mu.Unlock()
			a.invalidate()
		}
		a.reloadActiveMessages()
		if c.UnreadCount > 0 {
			if focused {
				_ = a.wa.MarkChatRead(context.Background(), c.JID)
			} else {
				a.mu.Lock()
				a.pendingReadChat = c.JID
				a.mu.Unlock()
			}
		}
	}()
	a.invalidate()
}

func (a *App) loadOlderMessages() {
	a.mu.Lock()
	if a.activeChat == nil || a.oldestTs == 0 {
		a.mu.Unlock()
		return
	}
	jid := a.activeChat.JID
	before := a.oldestTs
	a.mu.Unlock()

	go func() {
		older, err := a.db.GetMessages(jid, before, 50)
		if err != nil || len(older) == 0 {
			a.mu.Lock()
			a.hasMoreMsgs = false
			a.mu.Unlock()
			a.invalidate()
			return
		}
		a.mu.Lock()
		if a.activeChat != nil && a.activeChat.JID == jid {
			a.messages = append(older, a.messages...)
			a.oldestTs = a.messages[0].Timestamp
			a.hasMoreMsgs = len(older) >= 50
		}
		a.mu.Unlock()
		a.invalidate()
	}()
}

func (a *App) currentPalette() palette {
	if a.lightMode {
		return lightPalette
	}
	return darkPalette
}

func (a *App) layoutFrame(gtx layout.Context) {
	a.handleEvents(gtx)
	p := a.currentPalette()

	// Fondo completo de la ventana
	paint.Fill(gtx.Ops, p.bg)

	a.mu.Lock()
	st := a.status
	showModal := a.showNewChat
	toast := ""
	if a.toastMsg != "" && time.Now().Before(a.toastUntil) {
		toast = a.toastMsg
	}
	a.mu.Unlock()

	layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			if st.State != "connected" {
				return a.layoutAuthScreen(gtx, p, st)
			}
			// Diseno responsivo: en ventanas angostas (< 720dp) muestra lista o chat con boton Volver
			compact := gtx.Constraints.Max.X < gtx.Dp(unit.Dp(720))
			a.mu.Lock()
			hasActive := a.activeChat != nil
			a.mu.Unlock()

			if compact {
				if hasActive {
					return a.layoutChatArea(gtx, p, true)
				}
				return a.layoutSidebar(gtx, p)
			}

			sideW := gtx.Constraints.Max.X * 33 / 100
			minW := gtx.Dp(unit.Dp(310))
			maxW := gtx.Dp(unit.Dp(400))
			if sideW < minW {
				sideW = minW
			}
			if sideW > maxW {
				sideW = maxW
			}

			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = sideW
					gtx.Constraints.Max.X = sideW
					return a.layoutSidebar(gtx, p)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					size := image.Pt(1, gtx.Constraints.Max.Y)
					paint.FillShape(gtx.Ops, p.border, clip.Rect{Max: size}.Op())
					return layout.Dimensions{Size: size}
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return a.layoutChatArea(gtx, p, false)
				}),
			)
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			if !showModal {
				return layout.Dimensions{}
			}
			return a.layoutNewChatModal(gtx, p)
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			if toast == "" {
				return layout.Dimensions{}
			}
			return layout.S.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: unit.Dp(18)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return drawCard(gtx, p.panel2, p.border, 16, func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: unit.Dp(7), Bottom: unit.Dp(7), Left: unit.Dp(14), Right: unit.Dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							lbl := material.Body2(a.theme, toast)
							lbl.Color = p.text
							return lbl.Layout(gtx)
						})
					})
				})
			})
		}),
	)
}

func (a *App) handleEvents(gtx layout.Context) {
	// Botones principales de la barra superior
	if a.btnNewChat.Clicked(gtx) {
		a.mu.Lock()
		a.showNewChat = true
		a.newPhoneEd.SetText("")
		a.mu.Unlock()
	}
	if a.btnTheme.Clicked(gtx) {
		a.mu.Lock()
		a.lightMode = !a.lightMode
		a.mu.Unlock()
	}
	if a.btnClearRAM.Clicked(gtx) {
		go func() {
			a.thumbs.Clear()
			_ = a.wa.ClearMediaCache()
			runtime.GC()
			debug.FreeOSMemory()
			a.refreshStats()
			a.showToast("Cache limpiada y memoria liberada.")
		}()
	}
	if a.btnLogout.Clicked(gtx) {
		go func() {
			a.thumbs.Clear()
			a.mu.Lock()
			a.activeChat = nil
			a.messages = nil
			a.chats = nil
			a.mu.Unlock()
			_ = a.wa.Logout(context.Background())
			a.showToast("Sesion cerrada.")
		}()
	}
	if a.btnReconnect.Clicked(gtx) {
		go func() {
			_ = a.wa.Reconnect(context.Background())
		}()
	}

	// Pestanas del panel izquierdo
	switchTab := func(tab string) {
		a.mu.Lock()
		changed := a.activeTab != tab
		a.activeTab = tab
		a.mu.Unlock()
		if changed {
			go a.reloadSidebarData()
		}
	}
	if a.btnTabChats.Clicked(gtx) {
		switchTab("chats")
	}
	if a.btnTabCts.Clicked(gtx) {
		switchTab("contacts")
	}
	if a.btnTabArch.Clicked(gtx) {
		switchTab("archived")
	}
	if a.btnTabMsgs.Clicked(gtx) {
		switchTab("messages")
	}
	if a.btnSyncCts.Clicked(gtx) {
		a.mu.Lock()
		already := a.syncingCts
		a.syncingCts = true
		a.mu.Unlock()
		if !already {
			go func() {
				a.wa.SyncContactsAndGroups(true)
				a.mu.Lock()
				a.syncingCts = false
				a.mu.Unlock()
				a.reloadSidebarData()
				a.showToast("Contactos y grupos sincronizados.")
			}()
		}
	}

	// Cambios en el buscador
	for {
		ev, ok := a.searchEd.Update(gtx)
		if !ok {
			break
		}
		if _, isChange := ev.(widget.ChangeEvent); isChange {
			q := strings.TrimSpace(a.searchEd.Text())
			a.mu.Lock()
			changed := q != a.lastSearch
			a.lastSearch = q
			a.mu.Unlock()
			if changed {
				go a.reloadSidebarData()
			}
		}
	}

	// Acciones del chat activo
	if a.btnBack.Clicked(gtx) {
		a.mu.Lock()
		a.activeChat = nil
		a.mu.Unlock()
	}
	if a.btnPin.Clicked(gtx) {
		a.toggleActiveFlag("pinned")
	}
	if a.btnMute.Clicked(gtx) {
		a.toggleActiveFlag("muted")
	}
	if a.btnArchive.Clicked(gtx) {
		a.toggleActiveFlag("archived")
	}
	if a.btnLoadMore.Clicked(gtx) {
		a.loadOlderMessages()
	}
	if a.btnCancelBar.Clicked(gtx) {
		a.mu.Lock()
		if a.editingMsg != nil {
			a.msgEd.SetText("")
		}
		a.replyTo = nil
		a.editingMsg = nil
		a.mu.Unlock()
	}
	if a.btnCancelAtt.Clicked(gtx) {
		a.mu.Lock()
		a.pendingFile = ""
		a.mu.Unlock()
	}
	if a.btnAttach.Clicked(gtx) {
		go func() {
			path, err := PickFileNative("Seleccionar foto, audio o archivo para enviar")
			if err == nil && path != "" {
				a.mu.Lock()
				a.pendingFile = path
				a.mu.Unlock()
				a.invalidate()
			}
		}()
	}

	// Envio de mensaje con Enter o boton Enviar
	submitMsg := a.btnSend.Clicked(gtx)
	for {
		ev, ok := a.msgEd.Update(gtx)
		if !ok {
			break
		}
		if _, isSubmit := ev.(widget.SubmitEvent); isSubmit {
			submitMsg = true
		}
	}
	if submitMsg {
		a.sendCurrentMessage()
	}

	// Modal Nuevo chat
	if a.btnModalCan.Clicked(gtx) {
		a.mu.Lock()
		a.showNewChat = false
		a.mu.Unlock()
	}
	submitNewChat := a.btnModalOk.Clicked(gtx)
	for {
		ev, ok := a.newPhoneEd.Update(gtx)
		if !ok {
			break
		}
		if _, isSubmit := ev.(widget.SubmitEvent); isSubmit {
			submitNewChat = true
		}
	}
	if submitNewChat {
		phone := strings.TrimSpace(a.newPhoneEd.Text())
		if phone != "" {
			go func() {
				chat, err := a.wa.StartChatByPhone(phone)
				if err != nil {
					a.showToast(err.Error())
					return
				}
				a.mu.Lock()
				a.showNewChat = false
				a.mu.Unlock()
				a.reloadSidebarData()
				a.openChat(chat)
			}()
		}
	}
}

func (a *App) toggleActiveFlag(field string) {
	a.mu.Lock()
	if a.activeChat == nil {
		a.mu.Unlock()
		return
	}
	c := *a.activeChat
	a.mu.Unlock()

	var pinned, archived, muted *bool
	switch field {
	case "pinned":
		v := !c.Pinned
		pinned = &v
	case "muted":
		v := !c.Muted
		muted = &v
	case "archived":
		v := !c.Archived
		archived = &v
	}
	go func() {
		_ = a.wa.SetChatFlags(context.Background(), c.JID, pinned, archived, muted)
		a.reloadSidebarData()
	}()
}

func (a *App) sendCurrentMessage() {
	txt := strings.TrimSpace(a.msgEd.Text())
	a.mu.Lock()
	if a.activeChat == nil {
		a.mu.Unlock()
		return
	}
	chatJID := a.activeChat.JID
	editing := a.editingMsg
	reply := a.replyTo
	filePath := a.pendingFile
	if txt == "" && filePath == "" {
		a.mu.Unlock()
		return
	}
	a.msgEd.SetText("")
	a.editingMsg = nil
	a.replyTo = nil
	a.pendingFile = ""
	a.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()

		if editing != nil {
			if err := a.wa.EditMessage(ctx, chatJID, editing.ID, txt); err != nil {
				a.showToast("Error editando: " + err.Error())
			}
			return
		}

		quotedID := ""
		if reply != nil {
			quotedID = reply.ID
		}

		if filePath != "" {
			data, err := os.ReadFile(filePath)
			if err != nil {
				a.showToast("No se pudo leer el archivo.")
				return
			}
			name := filepath.Base(filePath)
			mimeType := mime.TypeByExtension(filepath.Ext(name))
			a.showToast("Enviando archivo...")
			if _, err := a.wa.SendMedia(ctx, chatJID, data, name, mimeType, txt, "", quotedID); err != nil {
				a.showToast("Error enviando archivo: " + err.Error())
			}
			return
		}

		if _, err := a.wa.SendText(ctx, chatJID, txt, quotedID); err != nil {
			a.showToast("Error al enviar: " + err.Error())
		}
	}()
}

func (a *App) layoutAuthScreen(gtx layout.Context, p palette, st wa.Status) layout.Dimensions {
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X-gtx.Dp(32), gtx.Dp(430))
		return drawCard(gtx, p.panel, p.border, 12, func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(24)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.H6(a.theme, "Conectar WhatLITLLE")
						lbl.Color = p.text
						lbl.Font.Weight = font.Bold
						return lbl.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(a.theme, "Escanea este codigo desde WhatsApp -> Dispositivos vinculados -> Vincular un dispositivo.")
						lbl.Color = p.muted
						lbl.Alignment = text.Middle
						return lbl.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(18)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						size := gtx.Dp(unit.Dp(240))
						return drawCard(gtx, p.white, p.border, 10, func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min = image.Pt(size, size)
							gtx.Constraints.Max = image.Pt(size, size)
							a.mu.Lock()
							hasQR := a.hasQR
							qrOp := a.qrOp
							a.mu.Unlock()
							if hasQR {
								return layout.UniformInset(unit.Dp(10)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return widget.Image{Src: qrOp, Fit: widget.Contain}.Layout(gtx)
								})
							}
							return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								msg := "Conectando con WhatsApp..."
								if st.State == "disconnected" {
									msg = "Desconectado"
								}
								lbl := material.Body2(a.theme, msg)
								lbl.Color = color.NRGBA{R: 30, G: 30, B: 30, A: 255}
								return lbl.Layout(gtx)
							})
						})
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(14)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if st.LastError == "" {
							return layout.Dimensions{}
						}
						lbl := material.Body2(a.theme, st.LastError)
						lbl.Color = p.danger
						lbl.Alignment = text.Middle
						return lbl.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if st.State != "disconnected" {
							return layout.Dimensions{}
						}
						return a.solidButton(gtx, &a.btnReconnect, "Generar nuevo QR", p.accent, p.white)
					}),
				)
			})
		})
	})
}

func (a *App) layoutSidebar(gtx layout.Context, p palette) layout.Dimensions {
	a.mu.Lock()
	ram := a.ramMB
	cache := a.cacheMB
	tab := a.activeTab
	st := a.status
	chats := append([]store.Chat(nil), a.chats...)
	contacts := append([]store.Contact(nil), a.contacts...)
	hits := append([]store.SearchHit(nil), a.searchHits...)
	activeJID := ""
	if a.activeChat != nil {
		activeJID = a.activeChat.JID
	}
	presMap := make(map[string]string, len(a.presence))
	for k, v := range a.presence {
		presMap[k] = v
	}
	syncing := a.syncingCts
	a.mu.Unlock()

	return drawFilledBox(gtx, p.panel, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			// Cabecera
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return drawFilledBox(gtx, p.panel2, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(10), Bottom: unit.Dp(8), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										lbl := material.Body1(a.theme, "WhatLITLLE")
										lbl.Color = p.text
										lbl.Font.Weight = font.Bold
										return lbl.Layout(gtx)
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return drawCard(gtx, color.NRGBA{R: 0, G: 168, B: 132, A: 40}, p.accent, 10, func(gtx layout.Context) layout.Dimensions {
											return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
												lbl := material.Caption(a.theme, fmt.Sprintf("RAM: %.0f MB", ram))
												lbl.Color = p.accent
												lbl.Font.Weight = font.Bold
												return lbl.Layout(gtx)
											})
										})
									}),
								)
							}),
							layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return a.outlineButton(gtx, &a.btnNewChat, "Nuevo", false, p)
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(5)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return a.outlineButton(gtx, &a.btnClearRAM, "Limpiar", false, p)
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(5)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return a.outlineButton(gtx, &a.btnTheme, "Tema", false, p)
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(5)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return a.outlineButton(gtx, &a.btnLogout, "Salir", false, p)
									}),
								)
							}),
						)
					})
				})
			}),

			// Buscador y pestanas
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(6), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return drawCard(gtx, p.panel2, p.border, 8, func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Top: unit.Dp(7), Bottom: unit.Dp(7), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									ed := material.Editor(a.theme, &a.searchEd, "Buscar chats, contactos o mensajes...")
									ed.Color = p.text
									ed.HintColor = p.muted
									ed.TextSize = unit.Sp(13)
									return ed.Layout(gtx)
								})
							})
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return a.tabButton(gtx, &a.btnTabChats, "Chats", tab == "chats", p)
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(3)}.Layout),
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return a.tabButton(gtx, &a.btnTabCts, "Contactos", tab == "contacts", p)
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(3)}.Layout),
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return a.tabButton(gtx, &a.btnTabArch, "Archivados", tab == "archived", p)
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(3)}.Layout),
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return a.tabButton(gtx, &a.btnTabMsgs, "Mensajes", tab == "messages", p)
								}),
							)
						}),
					)
				})
			}),

			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return drawDivider(gtx, p.border)
			}),

			// Barra de sincronizacion solo en pestana Contactos
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if tab != "contacts" {
					return layout.Dimensions{}
				}
				return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := material.Caption(a.theme, fmt.Sprintf("%d contactos", len(contacts)))
							lbl.Color = p.muted
							return lbl.Layout(gtx)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							txt := "Sincronizar"
							if syncing {
								txt = "Sincronizando..."
							}
							return a.outlineButton(gtx, &a.btnSyncCts, txt, false, p)
						}),
					)
				})
			}),

			// Lista principal
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				switch tab {
				case "contacts":
					if len(contacts) == 0 {
						return a.emptyHint(gtx, "No hay contactos cargados. Pulsa Sincronizar.", p)
					}
					return material.List(a.theme, &a.sidebarList).Layout(gtx, len(contacts), func(gtx layout.Context, i int) layout.Dimensions {
						ct := contacts[i]
						btn := a.getClickable(a.contactClicks, ct.JID)
						if btn.Clicked(gtx) {
							a.openChat(store.Chat{JID: ct.JID, Name: ct.Name, Phone: ct.Phone})
						}
						bg := p.panel
						if btn.Hovered() {
							bg = p.hover
						}
						return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return drawFilledBox(gtx, bg, func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											return drawAvatarBadge(gtx, a.theme, ct.JID, ct.Name, 34)
										}),
										layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
										layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
											return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													lbl := material.Body2(a.theme, ct.Name)
													lbl.Color = p.text
													lbl.Font.Weight = font.SemiBold
													lbl.MaxLines = 1
													return lbl.Layout(gtx)
												}),
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													lbl := material.Caption(a.theme, ct.Phone)
													lbl.Color = p.muted
													lbl.MaxLines = 1
													return lbl.Layout(gtx)
												}),
											)
										}),
									)
								})
							})
						})
					})

				case "messages":
					if len(hits) == 0 {
						return a.emptyHint(gtx, "Escribe arriba para buscar en todos tus mensajes.", p)
					}
					return material.List(a.theme, &a.sidebarList).Layout(gtx, len(hits), func(gtx layout.Context, i int) layout.Dimensions {
						h := hits[i]
						btn := a.getClickable(a.hitClicks, h.ChatJID+"|"+h.MessageID)
						if btn.Clicked(gtx) {
							a.openChat(store.Chat{JID: h.ChatJID, Name: h.ChatName, IsGroup: strings.HasSuffix(h.ChatJID, "@g.us")})
						}
						return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										lbl := material.Caption(a.theme, h.ChatName+"  -  "+formatChatTime(h.Timestamp))
										lbl.Color = p.accent
										lbl.Font.Weight = font.Bold
										lbl.MaxLines = 1
										return lbl.Layout(gtx)
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										lbl := material.Body2(a.theme, h.Body)
										lbl.Color = p.text
										lbl.MaxLines = 1
										return lbl.Layout(gtx)
									}),
								)
							})
						})
					})

				default:
					if len(chats) == 0 {
						return a.emptyHint(gtx, "Sin conversaciones en esta vista.", p)
					}
					return material.List(a.theme, &a.sidebarList).Layout(gtx, len(chats), func(gtx layout.Context, i int) layout.Dimensions {
						c := chats[i]
						btn := a.getClickable(a.chatClicks, c.JID)
						if btn.Clicked(gtx) {
							a.openChat(c)
						}
						bg := p.panel
						if c.JID == activeJID {
							bg = p.panel2
						} else if btn.Hovered() {
							bg = p.hover
						}
						return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return drawFilledBox(gtx, bg, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return layout.Inset{Top: unit.Dp(9), Bottom: unit.Dp(9), Left: unit.Dp(10), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													return drawAvatarBadge(gtx, a.theme, c.JID, c.Name, 36)
												}),
												layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
												layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
													return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
														layout.Rigid(func(gtx layout.Context) layout.Dimensions {
															return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
																layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
																	lbl := material.Body2(a.theme, c.Name)
																	lbl.Color = p.text
																	lbl.Font.Weight = font.SemiBold
																	lbl.MaxLines = 1
																	return lbl.Layout(gtx)
																}),
																layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
																layout.Rigid(func(gtx layout.Context) layout.Dimensions {
																	lbl := material.Caption(a.theme, formatChatTime(c.LastMsgTime))
																	lbl.Color = p.muted
																	lbl.MaxLines = 1
																	return lbl.Layout(gtx)
																}),
															)
														}),
														layout.Rigid(layout.Spacer{Height: unit.Dp(2)}.Layout),
														layout.Rigid(func(gtx layout.Context) layout.Dimensions {
															preview := c.LastMsgText
															prevColor := p.muted
															if pr, ok := presMap[c.JID]; ok {
																preview = pr
																prevColor = p.accent
															} else if preview == "" {
																preview = "Sin mensajes"
															}
															return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
																layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
																	lbl := material.Caption(a.theme, preview)
																	lbl.Color = prevColor
																	lbl.MaxLines = 1
																	return lbl.Layout(gtx)
																}),
																layout.Rigid(func(gtx layout.Context) layout.Dimensions {
																	if c.UnreadCount <= 0 && !c.Pinned {
																		return layout.Dimensions{}
																	}
																	return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
																		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
																			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
																				if !c.Pinned {
																					return layout.Dimensions{}
																				}
																				lbl := material.Caption(a.theme, "Fijado ")
																				lbl.Color = p.muted
																				lbl.MaxLines = 1
																				return lbl.Layout(gtx)
																			}),
																			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
																				if c.UnreadCount <= 0 {
																					return layout.Dimensions{}
																				}
																				return drawCard(gtx, p.accent, p.accent, 10, func(gtx layout.Context) layout.Dimensions {
																					return layout.Inset{Top: unit.Dp(1), Bottom: unit.Dp(1), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
																						lbl := material.Caption(a.theme, fmt.Sprintf("%d", c.UnreadCount))
																						lbl.Color = p.white
																						lbl.Font.Weight = font.Bold
																						lbl.MaxLines = 1
																						return lbl.Layout(gtx)
																					})
																				})
																			}),
																		)
																	})
																}),
															)
														}),
													)
												}),
											)
										})
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return drawDivider(gtx, p.border)
									}),
								)
							})
						})
					})
				}
			}),

			// Pie de barra lateral
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return drawFilledBox(gtx, p.panel2, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						acct := st.Phone
						if st.PushName != "" {
							acct = st.PushName
						}
						if acct == "" {
							acct = "Conectado"
						}
						return layout.Flex{Axis: layout.Horizontal, Spacing: layout.SpaceBetween}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Caption(a.theme, acct)
								lbl.Color = p.muted
								return lbl.Layout(gtx)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Caption(a.theme, fmt.Sprintf("Cache: %.1f MB", cache))
								lbl.Color = p.muted
								return lbl.Layout(gtx)
							}),
						)
					})
				})
			}),
		)
	})
}

func (a *App) layoutChatArea(gtx layout.Context, p palette, compact bool) layout.Dimensions {
	a.mu.Lock()
	chat := a.activeChat
	msgs := append([]store.Message(nil), a.messages...)
	hasMore := a.hasMoreMsgs
	reply := a.replyTo
	editing := a.editingMsg
	pendingFile := a.pendingFile
	presText := ""
	var userPres wa.UserPresence
	hasUserPres := false
	if chat != nil {
		presText = a.presence[chat.JID]
		userPres, hasUserPres = a.userPresence[chat.JID]
	}
	a.mu.Unlock()

	if chat == nil {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(32), Right: unit.Dp(32)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.H5(a.theme, "WhatLITLLE")
						lbl.Color = p.text
						lbl.Font.Weight = font.Bold
						return lbl.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(a.theme, "Selecciona una conversacion a la izquierda o abre Contactos para ver tu agenda.")
						lbl.Color = p.muted
						lbl.Alignment = text.Middle
						return lbl.Layout(gtx)
					}),
				)
			})
		})
	}

	sub := "Grupo"
	if !chat.IsGroup {
		if chat.Phone != "" {
			sub = chat.Phone
		} else if strings.HasSuffix(chat.JID, "@s.whatsapp.net") {
			sub = "+" + strings.Split(chat.JID, "@")[0]
		} else {
			sub = "Cuenta privada de WhatsApp"
		}
	}
	subColor := p.muted
	if presText != "" {
		sub = presText
		subColor = p.accent
	} else if !chat.IsGroup && hasUserPres {
		if userPres.Online {
			sub = "en linea"
			subColor = p.accent
		} else if userPres.LastSeen > 0 {
			sub = formatLastSeenText(userPres.LastSeen)
		}
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		// Cabecera del chat activo
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return drawFilledBox(gtx, p.panel2, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(10), Bottom: unit.Dp(10), Left: unit.Dp(16), Right: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if !compact {
								return layout.Dimensions{}
							}
							return layout.Inset{Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return a.outlineButton(gtx, &a.btnBack, "Volver", false, p)
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return drawAvatarBadge(gtx, a.theme, chat.JID, chat.Name, 36)
							})
						}),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									lbl := material.Body1(a.theme, chat.Name)
									lbl.Color = p.text
									lbl.Font.Weight = font.Bold
									lbl.MaxLines = 1
									return lbl.Layout(gtx)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									lbl := material.Caption(a.theme, sub)
									lbl.Color = subColor
									lbl.MaxLines = 1
									return lbl.Layout(gtx)
								}),
							)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							pinTxt := "Fijar"
							if chat.Pinned {
								pinTxt = "Fijado"
							}
							muteTxt := "Silenciar"
							if chat.Muted {
								muteTxt = "Silenciado"
							}
							archTxt := "Archivar"
							if chat.Archived {
								archTxt = "Archivado"
							}
							return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return a.outlineButton(gtx, &a.btnPin, pinTxt, chat.Pinned, p)
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return a.outlineButton(gtx, &a.btnMute, muteTxt, chat.Muted, p)
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return a.outlineButton(gtx, &a.btnArchive, archTxt, chat.Archived, p)
								}),
							)
						}),
					)
				})
			})
		}),

		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return drawDivider(gtx, p.border)
		}),

		// Lista de mensajes
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			total := len(msgs)
			offset := 0
			if hasMore {
				total++
				offset = 1
			}
			return layout.Inset{Left: unit.Dp(18), Right: unit.Dp(18), Top: unit.Dp(10), Bottom: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return material.List(a.theme, &a.msgList).Layout(gtx, total, func(gtx layout.Context, idx int) layout.Dimensions {
					if hasMore && idx == 0 {
						return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Bottom: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return a.outlineButton(gtx, &a.btnLoadMore, "Cargar mensajes anteriores", false, p)
							})
						})
					}
					m := msgs[idx-offset]
					return a.layoutMessageRow(gtx, m, chat.IsGroup, p)
				})
			})
		}),

		// Barra de respuesta o edicion activa
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if reply == nil && editing == nil {
				return layout.Dimensions{}
			}
			title := "Respondiendo a "
			preview := ""
			if editing != nil {
				title = "Editando mensaje"
				preview = editing.Body
			} else {
				if reply.FromMe {
					title += "Tu"
				} else {
					title += reply.SenderName
				}
				preview = store.PreviewText(*reply)
			}
			return drawFilledBox(gtx, p.panel2, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(14), Right: unit.Dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									lbl := material.Caption(a.theme, title)
									lbl.Color = p.accent
									lbl.Font.Weight = font.Bold
									return lbl.Layout(gtx)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									lbl := material.Caption(a.theme, preview)
									lbl.Color = p.muted
									lbl.MaxLines = 1
									return lbl.Layout(gtx)
								}),
							)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.outlineButton(gtx, &a.btnCancelBar, "Cancelar", false, p)
						}),
					)
				})
			})
		}),

		// Barra de archivo pendiente por enviar
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if pendingFile == "" {
				return layout.Dimensions{}
			}
			return drawFilledBox(gtx, p.panel2, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(14), Right: unit.Dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							lbl := material.Caption(a.theme, "Archivo listo: "+filepath.Base(pendingFile))
							lbl.Color = p.text
							lbl.MaxLines = 1
							return lbl.Layout(gtx)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.outlineButton(gtx, &a.btnCancelAtt, "Quitar", false, p)
						}),
					)
				})
			})
		}),

		// Barra de escritura inferior
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return drawFilledBox(gtx, p.panel2, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(9), Bottom: unit.Dp(9), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.outlineButton(gtx, &a.btnAttach, "Adjuntar", false, p)
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return drawCard(gtx, p.panel, p.border, 8, func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									gtx.Constraints.Max.Y = gtx.Dp(unit.Dp(96))
									ed := material.Editor(a.theme, &a.msgEd, "Escribe un mensaje y presiona Enter...")
									ed.Color = p.text
									ed.HintColor = p.muted
									ed.TextSize = unit.Sp(14)
									return ed.Layout(gtx)
								})
							})
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.solidButton(gtx, &a.btnSend, "Enviar", p.accent, p.white)
						}),
					)
				})
			})
		}),
	)
}

func (a *App) layoutMessageRow(gtx layout.Context, m store.Message, isGroup bool, p palette) layout.Dimensions {
	btns := a.getMsgWidgets(m.ChatJID + "|" + m.ID)

	if btns.reply.Clicked(gtx) {
		cp := m
		a.mu.Lock()
		a.editingMsg = nil
		a.replyTo = &cp
		a.mu.Unlock()
	}
	if btns.edit.Clicked(gtx) && m.FromMe && m.MsgType == "text" {
		cp := m
		a.mu.Lock()
		a.replyTo = nil
		a.editingMsg = &cp
		a.msgEd.SetText(m.Body)
		a.mu.Unlock()
	}
	if btns.del.Clicked(gtx) && m.FromMe {
		go func(chatJID, id string) {
			if err := a.wa.RevokeMessage(context.Background(), chatJID, id); err != nil {
				a.showToast("Error eliminando: " + err.Error())
			}
		}(m.ChatJID, m.ID)
	}
	if btns.openMedia.Clicked(gtx) && m.HasMedia {
		go func(chatJID, id string) {
			a.showToast("Abriendo archivo...")
			path, _, _, err := a.wa.EnsureMediaDownloaded(context.Background(), chatJID, id)
			if err != nil {
				a.showToast("Error descargando medio: " + err.Error())
				return
			}
			_ = OpenWithDefaultApp(path)
		}(m.ChatJID, m.ID)
	}

	// Carga en segundo plano miniaturas de fotos y stickers
	thumbKey := m.ChatJID + "|" + m.ID
	var thumb cachedImg
	hasThumb := false
	if (m.MsgType == "image" || m.MsgType == "sticker") && m.HasMedia && !m.Deleted {
		thumb, hasThumb = a.thumbs.Get(thumbKey)
		if !hasThumb && a.thumbs.MarkLoading(thumbKey) {
			go func(chatJID, id, key, mType string) {
				path, _, _, err := a.wa.EnsureMediaDownloaded(context.Background(), chatJID, id)
				if err != nil {
					a.thumbs.MarkFailed(key)
					return
				}
				img, err := decodeImageFile(path)
				if err != nil {
					a.thumbs.MarkFailed(key)
					return
				}
				maxDim := 260
				if mType == "sticker" {
					maxDim = 136
				}
				a.thumbs.Put(key, img, maxDim)
				a.invalidate()
			}(m.ChatJID, m.ID, thumbKey, m.MsgType)
		}
	}

	bubbleBG := p.bubbleIn
	align := layout.W
	if m.FromMe {
		bubbleBG = p.bubbleOut
		align = layout.E
	}

	maxW := gtx.Constraints.Max.X * 72 / 100
	if maxW < gtx.Dp(unit.Dp(220)) {
		maxW = gtx.Constraints.Max.X
	}

	return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return align.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Max.X = maxW
			return drawCard(gtx, bubbleBG, p.border, 10, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(7), Bottom: unit.Dp(6), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						// Remitente en grupos
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if m.FromMe || !isGroup || m.SenderName == "" {
								return layout.Dimensions{}
							}
							lbl := material.Caption(a.theme, m.SenderName)
							lbl.Color = p.accent
							lbl.Font.Weight = font.Bold
							return layout.Inset{Bottom: unit.Dp(2)}.Layout(gtx, lbl.Layout)
						}),

						// Cita respondida
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if m.Deleted || m.QuotedID == "" || (m.QuotedBody == "" && m.QuotedSender == "") {
								return layout.Dimensions{}
							}
							return layout.Inset{Bottom: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return drawCard(gtx, color.NRGBA{A: 35}, p.accent, 6, func(gtx layout.Context) layout.Dimensions {
									return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										lbl := material.Caption(a.theme, m.QuotedSender+": "+m.QuotedBody)
										lbl.Color = p.muted
										lbl.MaxLines = 2
										return lbl.Layout(gtx)
									})
								})
							})
						}),

						// Miniatura de foto o sticker
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if !hasThumb || m.Deleted {
								return layout.Dimensions{}
							}
							return layout.Inset{Bottom: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return btns.openMedia.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									gtx.Constraints.Max = image.Pt(min(gtx.Constraints.Max.X, thumb.size.X), thumb.size.Y)
									return widget.Image{Src: thumb.op, Fit: widget.Contain}.Layout(gtx)
								})
							})
						}),

						// Boton para abrir audio, video, documento o foto aun cargando
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if !m.HasMedia || m.Deleted || hasThumb {
								return layout.Dimensions{}
							}
							label := "Abrir archivo"
							switch m.MsgType {
							case "ptt":
								label = fmt.Sprintf("Reproducir nota de voz (%s)", formatSec(m.MediaDuration))
							case "audio":
								label = "Reproducir audio"
							case "video":
								label = fmt.Sprintf("Abrir video (%s)", formatBytes(m.MediaSize))
							case "document":
								name := m.MediaFilename
								if name == "" {
									name = "archivo"
								}
								label = fmt.Sprintf("Abrir %s (%s)", name, formatBytes(m.MediaSize))
							case "image":
								label = "Abrir foto"
							case "sticker":
								label = "Cargando sticker..."
							}
							return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return a.outlineButton(gtx, &btns.openMedia, label, false, p)
							})
						}),

						// Texto del mensaje
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							body := m.Body
							col := p.text
							if m.Deleted || m.MsgType == "revoked" {
								body = "Mensaje eliminado"
								col = p.muted
							}
							if body == "" {
								return layout.Dimensions{}
							}
							lbl := material.Body2(a.theme, body)
							lbl.Color = col
							return lbl.Layout(gtx)
						}),

						// Reacciones
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if len(m.Reactions) == 0 || m.Deleted {
								return layout.Dimensions{}
							}
							var parts []string
							for _, em := range m.Reactions {
								if em != "" {
									parts = append(parts, em)
								}
							}
							if len(parts) == 0 {
								return layout.Dimensions{}
							}
							lbl := material.Caption(a.theme, "Reacciones: "+strings.Join(parts, " "))
							lbl.Color = p.muted
							return layout.Inset{Top: unit.Dp(3)}.Layout(gtx, lbl.Layout)
						}),

						// Pie de burbuja: hora, estado y acciones compactas
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							meta := formatMsgTime(m.Timestamp)
							if m.Edited {
								meta = "Editado  " + meta
							}
							statusStr := ""
							statusCol := p.muted
							if m.FromMe && !m.Deleted {
								switch m.Status {
								case "read":
									statusStr = "  Leido"
									statusCol = p.statusRead
								case "delivered":
									statusStr = "  Entregado"
								default:
									statusStr = "  Enviado"
								}
							}
							return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										lbl := material.Caption(a.theme, meta)
										lbl.Color = p.muted
										lbl.TextSize = unit.Sp(11)
										return lbl.Layout(gtx)
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										if statusStr == "" {
											return layout.Dimensions{}
										}
										lbl := material.Caption(a.theme, statusStr)
										lbl.Color = statusCol
										lbl.TextSize = unit.Sp(11)
										return lbl.Layout(gtx)
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										if m.Deleted || m.MsgType == "revoked" {
											return layout.Dimensions{}
										}
										return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
											layout.Rigid(func(gtx layout.Context) layout.Dimensions {
												return a.miniLink(gtx, &btns.reply, "Responder", p.muted)
											}),
											layout.Rigid(func(gtx layout.Context) layout.Dimensions {
												if !m.FromMe || m.MsgType != "text" {
													return layout.Dimensions{}
												}
												return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
													return a.miniLink(gtx, &btns.edit, "Editar", p.muted)
												})
											}),
											layout.Rigid(func(gtx layout.Context) layout.Dimensions {
												if !m.FromMe {
													return layout.Dimensions{}
												}
												return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
													return a.miniLink(gtx, &btns.del, "Eliminar", p.danger)
												})
											}),
										)
									}),
								)
							})
						}),
					)
				})
			})
		})
	})
}

func (a *App) layoutNewChatModal(gtx layout.Context, p palette) layout.Dimensions {
	paint.Fill(gtx.Ops, color.NRGBA{A: 170})
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = gtx.Dp(unit.Dp(380))
		return drawCard(gtx, p.panel, p.border, 12, func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(20)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.H6(a.theme, "Nuevo chat")
						lbl.Color = p.text
						lbl.Font.Weight = font.Bold
						return lbl.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Caption(a.theme, "Ingresa el numero completo con codigo de pais (ejemplo: 59171234567).")
						lbl.Color = p.muted
						return lbl.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return drawCard(gtx, p.panel2, p.border, 8, func(gtx layout.Context) layout.Dimensions {
							return layout.UniformInset(unit.Dp(10)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								ed := material.Editor(a.theme, &a.newPhoneEd, "Ejemplo: 59171234567")
								ed.Color = p.text
								ed.HintColor = p.muted
								return ed.Layout(gtx)
							})
						})
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(14)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Spacing: layout.SpaceStart}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return a.outlineButton(gtx, &a.btnModalCan, "Cancelar", false, p)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return a.solidButton(gtx, &a.btnModalOk, "Abrir chat", p.accent, p.white)
							}),
						)
					}),
				)
			})
		})
	})
}

func (a *App) getClickable(m map[string]*widget.Clickable, key string) *widget.Clickable {
	if c, ok := m[key]; ok {
		return c
	}
	c := new(widget.Clickable)
	m[key] = c
	return c
}

func (a *App) getMsgWidgets(key string) *msgWidgets {
	if w, ok := a.msgBtns[key]; ok {
		return w
	}
	w := new(msgWidgets)
	a.msgBtns[key] = w
	return w
}

func (a *App) emptyHint(gtx layout.Context, txt string, p palette) layout.Dimensions {
	return layout.Inset{Top: unit.Dp(24), Left: unit.Dp(16), Right: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		lbl := material.Caption(a.theme, txt)
		lbl.Color = p.muted
		lbl.Alignment = text.Middle
		return lbl.Layout(gtx)
	})
}

func (a *App) solidButton(gtx layout.Context, btn *widget.Clickable, label string, bg, fg color.NRGBA) layout.Dimensions {
	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return drawCard(gtx, bg, bg, 8, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(7), Bottom: unit.Dp(7), Left: unit.Dp(14), Right: unit.Dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Caption(a.theme, label)
				lbl.Color = fg
				lbl.Font.Weight = font.Bold
				return lbl.Layout(gtx)
			})
		})
	})
}

func (a *App) outlineButton(gtx layout.Context, btn *widget.Clickable, label string, active bool, p palette) layout.Dimensions {
	bg := color.NRGBA{}
	border := p.border
	fg := p.text
	if active {
		bg = color.NRGBA{R: 0, G: 168, B: 132, A: 40}
		border = p.accent
		fg = p.accent
	} else if btn.Hovered() {
		bg = p.hover
	}
	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return drawCard(gtx, bg, border, 6, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(9), Right: unit.Dp(9)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Caption(a.theme, label)
				lbl.Color = fg
				lbl.Font.Weight = font.SemiBold
				lbl.MaxLines = 1
				return lbl.Layout(gtx)
			})
		})
	})
}

func (a *App) tabButton(gtx layout.Context, btn *widget.Clickable, label string, active bool, p palette) layout.Dimensions {
	bg := color.NRGBA{}
	fg := p.muted
	if active {
		bg = color.NRGBA{R: 0, G: 168, B: 132, A: 45}
		fg = p.accent
	} else if btn.Hovered() {
		bg = p.hover
		fg = p.text
	}
	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return drawCard(gtx, bg, bg, 6, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(2), Right: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Caption(a.theme, label)
				lbl.Color = fg
				lbl.TextSize = unit.Sp(11.5)
				lbl.Font.Weight = font.SemiBold
				lbl.Alignment = text.Middle
				lbl.MaxLines = 1
				return lbl.Layout(gtx)
			})
		})
	})
}

func (a *App) miniLink(gtx layout.Context, btn *widget.Clickable, label string, col color.NRGBA) layout.Dimensions {
	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		lbl := material.Caption(a.theme, label)
		lbl.Color = col
		lbl.TextSize = unit.Sp(11)
		lbl.Font.Weight = font.SemiBold
		return lbl.Layout(gtx)
	})
}

func drawFilledBox(gtx layout.Context, bg color.NRGBA, w layout.Widget) layout.Dimensions {
	macro := op.Record(gtx.Ops)
	dims := w(gtx)
	call := macro.Stop()
	paint.FillShape(gtx.Ops, bg, clip.Rect{Max: dims.Size}.Op())
	call.Add(gtx.Ops)
	return dims
}

func drawCard(gtx layout.Context, bg, border color.NRGBA, radiusDp int, w layout.Widget) layout.Dimensions {
	macro := op.Record(gtx.Ops)
	dims := w(gtx)
	call := macro.Stop()
	rad := gtx.Dp(unit.Dp(radiusDp))
	// Limita el radio a la mitad del lado menor para evitar deformaciones en las esquinas
	maxRad := min(dims.Size.X, dims.Size.Y) / 2
	if rad > maxRad {
		rad = maxRad
	}
	if rad < 0 {
		rad = 0
	}
	rr := clip.UniformRRect(image.Rectangle{Max: dims.Size}, rad)
	if bg.A > 0 {
		paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
	}
	if border.A > 0 && border != bg {
		paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	}
	call.Add(gtx.Ops)
	return dims
}

func drawAvatarBadge(gtx layout.Context, th *material.Theme, jid, name string, sizeDp int) layout.Dimensions {
	sz := gtx.Dp(unit.Dp(sizeDp))
	colors := []color.NRGBA{
		{R: 0, G: 168, B: 132, A: 255},
		{R: 59, G: 130, B: 246, A: 255},
		{R: 139, G: 92, B: 246, A: 255},
		{R: 236, G: 72, B: 153, A: 255},
		{R: 245, G: 158, B: 11, A: 255},
		{R: 16, G: 185, B: 129, A: 255},
		{R: 6, G: 182, B: 212, A: 255},
		{R: 99, G: 102, B: 241, A: 255},
	}
	var h uint32
	for i := 0; i < len(jid); i++ {
		h = h*31 + uint32(jid[i])
	}
	bg := colors[int(h)%len(colors)]

	clean := strings.TrimSpace(strings.TrimPrefix(name, "+"))
	parts := strings.Fields(clean)
	ini := "?"
	if len(parts) >= 2 {
		r1 := []rune(parts[0])
		r2 := []rune(parts[1])
		if len(r1) > 0 && len(r2) > 0 {
			ini = strings.ToUpper(string(r1[0]) + string(r2[0]))
		}
	} else if r := []rune(clean); len(r) >= 2 {
		ini = strings.ToUpper(string(r[:2]))
	} else if len(r) == 1 {
		ini = strings.ToUpper(string(r[0]))
	}

	rr := clip.UniformRRect(image.Rectangle{Max: image.Pt(sz, sz)}, sz/2)
	paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
	gtx.Constraints.Min = image.Pt(sz, sz)
	gtx.Constraints.Max = image.Pt(sz, sz)
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		lbl := material.Caption(th, ini)
		lbl.Color = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
		lbl.Font.Weight = font.Bold
		return lbl.Layout(gtx)
	})
}

func drawDivider(gtx layout.Context, col color.NRGBA) layout.Dimensions {
	size := image.Pt(gtx.Constraints.Max.X, 1)
	paint.FillShape(gtx.Ops, col, clip.Rect{Max: size}.Op())
	return layout.Dimensions{Size: size}
}

func formatChatTime(unixSec int64) string {
	if unixSec <= 0 {
		return ""
	}
	t := time.Unix(unixSec, 0)
	now := time.Now()
	if t.Year() == now.Year() && t.YearDay() == now.YearDay() {
		return t.Format("15:04")
	}
	return t.Format("02/01")
}

func formatMsgTime(unixSec int64) string {
	if unixSec <= 0 {
		return ""
	}
	return time.Unix(unixSec, 0).Format("15:04")
}

func formatLastSeenText(unixSec int64) string {
	if unixSec <= 0 {
		return ""
	}
	t := time.Unix(unixSec, 0)
	now := time.Now()
	hm := t.Format("15:04")
	if t.Year() == now.Year() && t.YearDay() == now.YearDay() {
		return "ult. vez hoy a las " + hm
	}
	yest := now.AddDate(0, 0, -1)
	if t.Year() == yest.Year() && t.YearDay() == yest.YearDay() {
		return "ult. vez ayer a las " + hm
	}
	return "ult. vez el " + t.Format("02/01") + " a las " + hm
}

func formatSec(s int) string {
	if s <= 0 {
		return "0:00"
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

func formatBytes(b int64) string {
	if b <= 0 {
		return "archivo"
	}
	if b < 1024 {
		return fmt.Sprintf("%d B", b)
	}
	if b < 1024*1024 {
		return fmt.Sprintf("%.1f KB", float64(b)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(b)/(1024*1024))
}
