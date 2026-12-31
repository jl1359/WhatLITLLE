(() => {
  // Emojis opcionales solo para reacciones y escritura de mensajes (no se usan como iconos de interfaz)
  const QUICK_REACTIONS = ['👍', '❤️', '😂', '😮', '😢', '🙏'];
  const EMOJIS = [
    '😀','😁','😂','🤣','😊','😍','🥰','😘','😎','🤩','🤔','😅','😭','😡','🤯','🥳',
    '👍','👎','👏','🙌','🙏','🤝','💪','✌️','👌','❤️','🧡','💛','💚','💙','💜','🔥',
    '✨','🎉','💯','✅','❌','⚠️','🚀','💡','☕','🍕'
  ];

  // Estado principal en memoria del cliente web (solo mantiene la conversacion abierta)
  const state = {
    selfJID: '',
    tab: 'chats', // chats | archived | messages
    chats: [],
    activeChat: null,
    messages: [],
    oldestTs: 0,
    hasMore: false,
    replyTo: null,
    editingMsg: null,
    pendingFile: null,
    pendingFileURL: null,
    searchQuery: '',
    presence: {},
    userPresence: {},
    windowFocused: !document.hidden && (typeof document.hasFocus !== 'function' || document.hasFocus()),
    pendingReadChat: '',
    notifyEnabled: localStorage.getItem('whatlittle_notify') === '1',
    recorder: null,
    recChunks: [],
    recTimerId: null,
    recStart: 0,
    typingTimer: null,
    isTypingSent: false,
  };

  const $ = (id) => document.getElementById(id);

  // Referencias a elementos de la pantalla
  const appEl = $('app');
  const connDot = $('connDot');
  const ramPill = $('ramPill');
  const accountLabel = $('accountLabel');
  const cacheLabel = $('cacheLabel');
  const searchInput = $('searchInput');
  const chatListEl = $('chatList');
  const welcomeView = $('welcomeView');
  const chatView = $('chatView');
  const chatAvatar = $('chatAvatar');
  const chatTitle = $('chatTitle');
  const chatSub = $('chatSub');
  const btnPinChat = $('btnPinChat');
  const btnMuteChat = $('btnMuteChat');
  const btnArchiveChat = $('btnArchiveChat');
  const btnNotify = $('btnNotify');
  const messagesWrap = $('messagesWrap');
  const messagesList = $('messagesList');
  const btnLoadMore = $('btnLoadMore');
  const msgInput = $('msgInput');
  const replyBar = $('replyBar');
  const replySender = $('replySender');
  const replyText = $('replyText');
  const attachBar = $('attachBar');
  const attachThumb = $('attachThumb');
  const attachName = $('attachName');
  const attachMeta = $('attachMeta');
  const stickerToggleWrap = $('stickerToggleWrap');
  const chkAsSticker = $('chkAsSticker');
  const emojiPopover = $('emojiPopover');
  const dropOverlay = $('dropOverlay');
  const composerNormal = $('composerNormal');
  const composerRecording = $('composerRecording');
  const recTimer = $('recTimer');

  const authModal = $('authModal');
  const qrBox = $('qrBox');
  const authError = $('authError');
  const btnReconnect = $('btnReconnect');
  const newChatModal = $('newChatModal');
  const newChatPhone = $('newChatPhone');
  const lightboxModal = $('lightboxModal');
  const lightboxImg = $('lightboxImg');
  const lightboxDownload = $('lightboxDownload');
  const toastEl = $('toast');

  // Restaura el tema y la preferencia de notificaciones del usuario
  if (localStorage.getItem('whatlittle_theme') === 'light') {
    document.body.classList.add('light');
  }
  btnNotify.classList.toggle('active', state.notifyEnabled);

  // Crea los botones del selector rapido de emojis una sola vez
  for (const em of EMOJIS) {
    const b = document.createElement('button');
    b.type = 'button';
    b.textContent = em;
    b.addEventListener('click', () => {
      insertAtCursor(msgInput, em);
      emojiPopover.classList.add('hidden');
      msgInput.focus();
    });
    emojiPopover.appendChild(b);
  }

  function insertAtCursor(el, str) {
    const start = el.selectionStart || 0;
    const end = el.selectionEnd || 0;
    el.value = el.value.slice(0, start) + str + el.value.slice(end);
    el.selectionStart = el.selectionEnd = start + str.length;
    autoResizeInput();
  }

  let toastTimeout = null;
  function showToast(msg) {
    toastEl.textContent = msg;
    toastEl.classList.remove('hidden');
    clearTimeout(toastTimeout);
    toastTimeout = setTimeout(() => toastEl.classList.add('hidden'), 3200);
  }

  // Genera un color estable para el circulo de iniciales de cada contacto
  function avatarColor(str) {
    const palette = ['#00a884', '#3b82f6', '#8b5cf6', '#ec4899', '#f59e0b', '#10b981', '#06b6d4', '#6366f1'];
    let h = 0;
    for (let i = 0; i < str.length; i++) h = (h * 31 + str.charCodeAt(i)) >>> 0;
    return palette[h % palette.length];
  }

  function initials(name) {
    const clean = (name || '?').replace(/^\+/, '').trim();
    const parts = clean.split(/\s+/).filter(Boolean);
    if (parts.length >= 2) return (parts[0][0] + parts[1][0]).toUpperCase();
    return clean.slice(0, 2).toUpperCase() || '?';
  }

  // Muestra iniciales y carga la foto de perfil solo cuando esta disponible
  function fillAvatarEl(el, jid, name) {
    el.style.background = avatarColor(jid);
    el.textContent = initials(name);
    const img = document.createElement('img');
    img.loading = 'lazy';
    img.alt = '';
    img.src = `/api/avatar?jid=${encodeURIComponent(jid)}`;
    img.onerror = () => img.remove();
    el.appendChild(img);
  }

  function formatTime(unixSec) {
    if (!unixSec) return '';
    const d = new Date(unixSec * 1000);
    const now = new Date();
    if (d.toDateString() === now.toDateString()) {
      return d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
    }
    const yest = new Date(now);
    yest.setDate(now.getDate() - 1);
    if (d.toDateString() === yest.toDateString()) return 'Ayer';
    return d.toLocaleDateString([], { day: '2-digit', month: '2-digit' });
  }

  function formatMsgTime(unixSec) {
    if (!unixSec) return '';
    return new Date(unixSec * 1000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
  }

  function formatDateDayKey(unixSec) {
    if (!unixSec) return '';
    const d = new Date(unixSec * 1000);
    return `${d.getFullYear()}-${d.getMonth()}-${d.getDate()}`;
  }

  function formatDateHeader(unixSec) {
    if (!unixSec) return '';
    const d = new Date(unixSec * 1000);
    const now = new Date();
    if (d.toDateString() === now.toDateString()) return 'Hoy';
    const yest = new Date(now);
    yest.setDate(now.getDate() - 1);
    if (d.toDateString() === yest.toDateString()) return 'Ayer';
    return d.toLocaleDateString('es-ES', { day: 'numeric', month: 'short', year: d.getFullYear() !== now.getFullYear() ? 'numeric' : undefined });
  }

  function formatLastSeen(unixSec) {
    if (!unixSec) return '';
    const d = new Date(unixSec * 1000);
    const now = new Date();
    const hm = d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
    if (d.toDateString() === now.toDateString()) return `últ. vez hoy a las ${hm}`;
    const yest = new Date(now);
    yest.setDate(now.getDate() - 1);
    if (d.toDateString() === yest.toDateString()) return `últ. vez ayer a las ${hm}`;
    const dayStr = d.toLocaleDateString('es-ES', { day: '2-digit', month: '2-digit' });
    return `últ. vez el ${dayStr} a las ${hm}`;
  }

  function formatSize(bytes) {
    if (!bytes) return '';
    if (bytes < 1024) return bytes + ' B';
    if (bytes < 1024 * 1024) return (bytes / 1024).toFixed(1) + ' KB';
    return (bytes / (1024 * 1024)).toFixed(1) + ' MB';
  }

  function formatDuration(sec) {
    if (!sec) return '0:00';
    const m = Math.floor(sec / 60);
    const s = Math.floor(sec % 60);
    return `${m}:${s < 10 ? '0' : ''}${s}`;
  }

  function escapeHTML(str) {
    return (str || '').replace(/[&<>"']/g, (c) => ({
      '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;'
    }[c]));
  }

  function linkify(text) {
    let html = escapeHTML(text);
    // Formato estilo WhatsApp (*negrita*, _cursiva_, ~tachado~, `codigo`)
    html = html.replace(/`([^`\n]+)`/g, '<code>$1</code>');
    html = html.replace(/(^|[\s(])\*([^*\n]+)\*(?=$|[\s.,!?:;)])/g, '$1<strong>$2</strong>');
    html = html.replace(/(^|[\s(])_([^_\n]+)_(?=$|[\s.,!?:;)])/g, '$1<em>$2</em>');
    html = html.replace(/(^|[\s(])~([^~\n]+)~(?=$|[\s.,!?:;)])/g, '$1<del>$2</del>');
    html = html.replace(/(https?:\/\/[^\s<]+)/g, '<a href="$1" target="_blank" rel="noopener noreferrer">$1</a>');
    return html;
  }

  function mediaURL(chatJID, msgID, download = false) {
    const params = new URLSearchParams({ chat: chatJID, id: msgID });
    if (download) params.set('download', '1');
    return `/api/media?${params.toString()}`;
  }

  async function apiJSON(url, opts) {
    const res = await fetch(url, opts);
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(data.error || `Error ${res.status}`);
    return data;
  }

  // Actualiza el indicador de memoria y tamano de cache en pantalla
  function updateStats(stats) {
    if (!stats) return;
    const ram = Math.max(1, Math.round(stats.sys_mb || stats.alloc_mb || 0));
    ramPill.textContent = `RAM: ${ram} MB`;
    ramPill.title = `Memoria activa: ${(stats.alloc_mb || 0).toFixed(1)} MB | Reservada por el motor: ${(stats.sys_mb || 0).toFixed(1)} MB`;
    cacheLabel.textContent = `Cache: ${(stats.cache_mb || 0).toFixed(1)} MB`;
  }

  // Actualiza el estado de conexion y muestra el codigo QR cuando hace falta vincular
  function updateStatus(st) {
    if (!st) return;
    if (st.self_jid) state.selfJID = st.self_jid;
    connDot.className = 'brand-dot';
    if (st.state === 'connected') {
      connDot.classList.add('ok');
      authModal.classList.add('hidden');
      accountLabel.textContent = st.push_name ? `${st.push_name} (${st.phone || ''})` : (st.phone || 'Conectado');
      if (!document.hidden) sendWindowFocusState(true);
      refreshSidebar();
      return;
    }

    authModal.classList.remove('hidden');
    if (st.state === 'qr' && st.qr_data_url) {
      accountLabel.textContent = 'Esperando escaneo QR';
      qrBox.innerHTML = `<img src="${st.qr_data_url}" alt="Codigo QR de WhatsApp" />`;
      authError.classList.add('hidden');
      btnReconnect.classList.add('hidden');
    } else if (st.state === 'connecting') {
      accountLabel.textContent = 'Conectando...';
      qrBox.innerHTML = `<div class="spinner"></div><p>Conectando con WhatsApp...</p>`;
      authError.classList.add('hidden');
      btnReconnect.classList.add('hidden');
    } else {
      connDot.classList.add('err');
      accountLabel.textContent = 'Desconectado';
      qrBox.innerHTML = `<p style="padding:12px">Desconectado</p>`;
      if (st.last_error) {
        authError.textContent = st.last_error;
        authError.classList.remove('hidden');
      }
      btnReconnect.classList.remove('hidden');
    }
  }

  // Carga de la lista de chats o resultados de busqueda global
  let sidebarTimer = null;
  function scheduleRefreshSidebar() {
    clearTimeout(sidebarTimer);
    sidebarTimer = setTimeout(refreshSidebar, 150);
  }

  async function refreshSidebar() {
    if (state.tab === 'messages') {
      await runGlobalSearch();
      return;
    }
    if (state.tab === 'contacts') {
      await loadContactsList();
      return;
    }
    try {
      const q = encodeURIComponent(state.searchQuery);
      const arch = state.tab === 'archived' ? '1' : '0';
      const data = await apiJSON(`/api/chats?q=${q}&archived=${arch}`);
      state.chats = data.chats || [];
      if (state.activeChat) {
        const updated = state.chats.find((c) => c.jid === state.activeChat.jid);
        if (updated) {
          state.activeChat = updated;
          updateChatHeaderFlags();
        }
      }
      updateWindowTitle();
      renderChatList();
    } catch (e) {
      console.error(e);
    }
  }

  function updateWindowTitle() {
    const totalUnread = state.chats.reduce((acc, c) => acc + (c.muted ? 0 : (c.unread_count || 0)), 0);
    document.title = totalUnread > 0 ? `(${totalUnread}) WhatLITLLE` : 'WhatLITLLE — WhatsApp Ligero';
  }

  // Actualizacion quirurgica de una sola fila del sidebar (evita destruir 200 avatares en cada evento)
  function patchChatRow(jid) {
    if (state.tab !== 'chats' && state.tab !== 'archived') return;
    const row = chatListEl.querySelector(`.chat-item[data-jid="${CSS.escape(jid)}"]`);
    if (!row) return;
    const chat = state.chats.find((c) => c.jid === jid);
    if (!chat) return;

    const pres = state.presence[jid];
    const previewEl = row.querySelector('.chat-item-preview');
    if (previewEl) {
      previewEl.textContent = pres ? pres.text : (chat.last_msg_text || (chat.is_group ? 'Grupo' : 'Sin mensajes'));
      previewEl.classList.toggle('typing', !!pres);
    }
    const badgesEl = row.querySelector('.chat-badges');
    if (badgesEl) {
      badgesEl.innerHTML =
        (chat.pinned ? '<span class="mini-tag">Fijado</span>' : '') +
        (chat.muted ? '<span class="mini-tag">Silenciado</span>' : '') +
        (chat.unread_count > 0 ? `<span class="unread-badge">${chat.unread_count}</span>` : '');
    }
    updateWindowTitle();
  }

  async function loadContactsList() {
    try {
      const q = encodeURIComponent(state.searchQuery);
      const data = await apiJSON(`/api/contacts?q=${q}`);
      const contacts = data.contacts || [];
      chatListEl.innerHTML = '';

      const bar = document.createElement('div');
      bar.className = 'contacts-toolbar';
      bar.innerHTML = `<span>${contacts.length} contactos sincronizados</span>`;
      const syncBtn = document.createElement('button');
      syncBtn.className = 'text-btn';
      syncBtn.textContent = 'Sincronizar';
      syncBtn.addEventListener('click', async () => {
        syncBtn.disabled = true;
        syncBtn.textContent = 'Sincronizando...';
        try {
          const res = await apiJSON('/api/contacts/sync', { method: 'POST' });
          showToast(`Contactos actualizados (${res.count || 0}).`);
          await loadContactsList();
        } catch (e) {
          showToast('Error sincronizando: ' + e.message);
        } finally {
          syncBtn.disabled = false;
          syncBtn.textContent = 'Sincronizar';
        }
      });
      bar.appendChild(syncBtn);
      chatListEl.appendChild(bar);

      if (!contacts.length) {
        const empty = document.createElement('div');
        empty.className = 'empty-hint';
        empty.textContent = state.searchQuery
          ? 'No se encontraron contactos con ese filtro.'
          : 'Aun no hay contactos cargados. Pulsa "Sincronizar" para traer tu agenda desde WhatsApp.';
        chatListEl.appendChild(empty);
        return;
      }

      const frag = document.createDocumentFragment();
      for (const ct of contacts) {
        const el = document.createElement('div');
        el.className = 'chat-item';
        const av = document.createElement('div');
        av.className = 'avatar';
        fillAvatarEl(av, ct.jid, ct.name);

        const body = document.createElement('div');
        body.className = 'chat-item-body';
        body.innerHTML = `
          <div class="chat-item-top">
            <span class="chat-item-name">${escapeHTML(ct.name)}</span>
          </div>
          <div class="chat-item-bottom">
            <span class="chat-item-preview">${escapeHTML(ct.phone || ct.jid.split('@')[0])}</span>
          </div>
        `;
        el.appendChild(av);
        el.appendChild(body);
        el.addEventListener('click', () => {
          openChat({ jid: ct.jid, name: ct.name, phone: ct.phone, is_group: false });
        });
        frag.appendChild(el);
      }
      chatListEl.appendChild(frag);
    } catch (e) {
      chatListEl.innerHTML = `<div class="empty-hint">Error cargando contactos: ${escapeHTML(e.message)}</div>`;
    }
  }

  async function runGlobalSearch() {
    const q = state.searchQuery.trim();
    if (!q) {
      chatListEl.innerHTML = `<div class="empty-hint">Escribe arriba para buscar en todos tus mensajes.</div>`;
      return;
    }
    try {
      const data = await apiJSON(`/api/search?q=${encodeURIComponent(q)}`);
      const hits = data.hits || [];
      if (!hits.length) {
        chatListEl.innerHTML = `<div class="empty-hint">Sin mensajes que coincidan con "${escapeHTML(q)}".</div>`;
        return;
      }
      const frag = document.createDocumentFragment();
      for (const h of hits) {
        const el = document.createElement('div');
        el.className = 'search-hit';
        el.innerHTML = `
          <div class="search-hit-top">
            <span class="search-hit-chat">${escapeHTML(h.chat_name)}</span>
            <span class="search-hit-time">${escapeHTML(formatTime(h.timestamp))}</span>
          </div>
          <div class="search-hit-body">${h.from_me ? 'Tu: ' : ''}${escapeHTML(h.body)}</div>
        `;
        el.addEventListener('click', () => {
          openChat({ jid: h.chat_jid, name: h.chat_name, is_group: h.chat_jid.endsWith('@g.us') });
        });
        frag.appendChild(el);
      }
      chatListEl.innerHTML = '';
      chatListEl.appendChild(frag);
    } catch (e) {
      chatListEl.innerHTML = `<div class="empty-hint">Error en busqueda: ${escapeHTML(e.message)}</div>`;
    }
  }

  function renderChatList() {
    if (!state.chats.length) {
      const hint = state.tab === 'archived'
        ? 'No tienes chats archivados.'
        : (state.searchQuery ? 'Sin resultados.' : 'Aun no hay chats. Se cargan automaticamente al vincular.');
      chatListEl.innerHTML = `<div class="empty-hint">${hint}</div>`;
      return;
    }
    const frag = document.createDocumentFragment();
    for (const c of state.chats) {
      const el = document.createElement('div');
      el.className = 'chat-item' + (state.activeChat && state.activeChat.jid === c.jid ? ' active' : '');
      el.dataset.jid = c.jid;

      const av = document.createElement('div');
      av.className = 'avatar';
      fillAvatarEl(av, c.jid, c.name);

      const pres = state.presence[c.jid];
      const previewText = pres ? pres.text : (c.last_msg_text || (c.is_group ? 'Grupo' : 'Sin mensajes'));

      const body = document.createElement('div');
      body.className = 'chat-item-body';
      body.innerHTML = `
        <div class="chat-item-top">
          <span class="chat-item-name">${escapeHTML(c.name)}</span>
          <span class="chat-item-time">${escapeHTML(formatTime(c.last_msg_time))}</span>
        </div>
        <div class="chat-item-bottom">
          <span class="chat-item-preview ${pres ? 'typing' : ''}">${escapeHTML(previewText)}</span>
          <span class="chat-badges">
            ${c.pinned ? '<span class="mini-tag">Fijado</span>' : ''}
            ${c.muted ? '<span class="mini-tag">Silenciado</span>' : ''}
            ${c.unread_count > 0 ? `<span class="unread-badge">${c.unread_count}</span>` : ''}
          </span>
        </div>
      `;

      el.appendChild(av);
      el.appendChild(body);
      el.addEventListener('click', () => openChat(c));
      frag.appendChild(el);
    }
    chatListEl.innerHTML = '';
    chatListEl.appendChild(frag);
  }

  document.querySelectorAll('.tab-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      document.querySelectorAll('.tab-btn').forEach((b) => b.classList.remove('active'));
      btn.classList.add('active');
      state.tab = btn.dataset.tab;
      refreshSidebar();
    });
  });

  // Actualiza botones de fijar, silenciar y archivar en la cabecera del chat
  function updateChatHeaderFlags() {
    if (!state.activeChat) return;
    btnPinChat.classList.toggle('active', !!state.activeChat.pinned);
    btnPinChat.textContent = state.activeChat.pinned ? 'Fijado' : 'Fijar';
    btnMuteChat.classList.toggle('active', !!state.activeChat.muted);
    btnMuteChat.textContent = state.activeChat.muted ? 'Silenciado' : 'Silenciar';
    btnArchiveChat.classList.toggle('active', !!state.activeChat.archived);
    btnArchiveChat.textContent = state.activeChat.archived ? 'Archivado' : 'Archivar';
  }

  function updateChatHeaderSub() {
    if (!state.activeChat) return;
    const jid = state.activeChat.jid;
    const pres = state.presence[jid];
    const userPres = state.userPresence[jid];
    chatSub.classList.remove('typing', 'online');

    if (pres) {
      chatSub.textContent = pres.text;
      chatSub.classList.add('typing');
    } else if (!state.activeChat.is_group && userPres && userPres.online) {
      chatSub.textContent = 'en línea';
      chatSub.classList.add('online');
    } else if (!state.activeChat.is_group && userPres && userPres.last_seen) {
      chatSub.textContent = formatLastSeen(userPres.last_seen);
    } else if (state.activeChat.is_group) {
      chatSub.textContent = 'Grupo';
    } else if (state.activeChat.phone) {
      chatSub.textContent = state.activeChat.phone;
    } else if (jid.endsWith('@s.whatsapp.net')) {
      chatSub.textContent = '+' + jid.split('@')[0];
    } else {
      chatSub.textContent = 'Cuenta privada de WhatsApp';
    }
  }

  function isWindowActivelyFocused() {
    return !document.hidden && state.windowFocused;
  }

  function markChatReadNow(jid) {
    if (!jid) return;
    state.pendingReadChat = '';
    const chat = state.chats.find((c) => c.jid === jid);
    if (chat && chat.unread_count > 0) {
      chat.unread_count = 0;
      patchChatRow(jid);
    }
    apiJSON('/api/chats/read', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ chat: jid }),
    }).catch(() => {});
  }

  let blurPresenceTimer = null;
  function sendWindowFocusState(focused) {
    state.windowFocused = !!focused;
    clearTimeout(blurPresenceTimer);

    if (focused) {
      fetch('/api/presence/focus', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ focused: true }),
        keepalive: true,
      }).catch(() => {});

      if (!document.hidden && state.activeChat) {
        const jid = state.activeChat.jid;
        const shouldRead = state.pendingReadChat === jid || (state.activeChat.unread_count || 0) > 0;
        if (shouldRead) {
          markChatReadNow(jid);
        }
      }
    } else {
      // Auto-leido se detiene AL INSTANTE (state.windowFocused = false),
      // pero esperamos 5s antes de enviar PresenceUnavailable para no cancelar suscripciones de "en linea / ult. vez" en cambios breves de ventana
      blurPresenceTimer = setTimeout(() => {
        if (!state.windowFocused) {
          fetch('/api/presence/focus', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ focused: false }),
            keepalive: true,
          }).catch(() => {});
        }
      }, 5000);
    }
  }

  window.addEventListener('focus', () => sendWindowFocusState(true));
  window.addEventListener('blur', () => sendWindowFocusState(false));
  document.addEventListener('visibilitychange', () => {
    sendWindowFocusState(!document.hidden && document.hasFocus());
  });
  window.addEventListener('pagehide', () => {
    if (navigator.sendBeacon) {
      navigator.sendBeacon('/api/presence/focus', new Blob([JSON.stringify({ focused: false })], { type: 'application/json' }));
    }
  });

  function closeActiveChat() {
    state.activeChat = null;
    state.messages = [];
    state.pendingReadChat = '';
    clearReplyOrEdit();
    clearPendingFile();
    appEl.classList.remove('chat-open');
    chatView.classList.add('hidden');
    welcomeView.classList.remove('hidden');
    apiJSON('/api/presence/subscribe', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ chat: '' }),
    }).catch(() => {});
    if (state.tab === 'chats' || state.tab === 'archived') {
      chatListEl.querySelectorAll('.chat-item.active').forEach((el) => el.classList.remove('active'));
    }
  }

  async function openChat(chat) {
    state.activeChat = chat;
    state.messages = [];
    state.oldestTs = 0;
    state.hasMore = false;
    state.pendingReadChat = '';
    clearReplyOrEdit();
    clearPendingFile();
    emojiPopover.classList.add('hidden');

    appEl.classList.add('chat-open');
    welcomeView.classList.add('hidden');
    chatView.classList.remove('hidden');

    fillAvatarEl(chatAvatar, chat.jid, chat.name);
    chatTitle.textContent = chat.name;
    updateChatHeaderSub();
    updateChatHeaderFlags();

    if (state.tab === 'chats' || state.tab === 'archived') {
      chatListEl.querySelectorAll('.chat-item.active').forEach((el) => el.classList.remove('active'));
      const row = chatListEl.querySelector(`.chat-item[data-jid="${CSS.escape(chat.jid)}"]`);
      if (row) row.classList.add('active');
    }

    // Suscribirse a presencia ("en linea" / "ult. vez") en tiempo real
    apiJSON('/api/presence/subscribe', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ chat: chat.jid }),
    }).then((res) => {
      if (res && res.presence && res.presence.jid) {
        state.userPresence[res.presence.jid] = res.presence;
        if (state.activeChat && state.activeChat.jid === res.presence.jid) {
          updateChatHeaderSub();
        }
      }
    }).catch(() => {});

    await loadMessages(false);

    if (chat.unread_count > 0 && isWindowActivelyFocused()) {
      markChatReadNow(chat.jid);
    } else if (chat.unread_count > 0) {
      state.pendingReadChat = chat.jid;
    }
    msgInput.focus();
  }

  async function toggleChatFlag(field) {
    if (!state.activeChat) return;
    const nextVal = !state.activeChat[field];
    try {
      await apiJSON('/api/chats/flags', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ chat: state.activeChat.jid, [field]: nextVal }),
      });
      state.activeChat[field] = nextVal;
      updateChatHeaderFlags();
      showToast(
        field === 'pinned' ? (nextVal ? 'Chat fijado' : 'Chat desfijado') :
        field === 'muted' ? (nextVal ? 'Chat silenciado' : 'Notificaciones activadas') :
        (nextVal ? 'Chat archivado' : 'Chat movido a bandeja')
      );
    } catch (e) {
      showToast('Error: ' + e.message);
    }
  }
  btnPinChat.addEventListener('click', () => toggleChatFlag('pinned'));
  btnMuteChat.addEventListener('click', () => toggleChatFlag('muted'));
  btnArchiveChat.addEventListener('click', () => toggleChatFlag('archived'));

  async function loadMessages(older) {
    if (!state.activeChat) return;
    const chatJID = state.activeChat.jid;
    const before = older ? state.oldestTs : 0;
    try {
      const data = await apiJSON(`/api/messages?chat=${encodeURIComponent(chatJID)}&before=${before}&limit=50`);
      if (!state.activeChat || state.activeChat.jid !== chatJID) return;
      const batch = data.messages || [];
      state.hasMore = batch.length >= 50;
      btnLoadMore.classList.toggle('hidden', !state.hasMore);

      if (older) {
        const prevHeight = messagesWrap.scrollHeight;
        state.messages = [...batch, ...state.messages];
        if (state.messages.length) state.oldestTs = state.messages[0].timestamp;
        renderMessages();
        messagesWrap.scrollTop = messagesWrap.scrollHeight - prevHeight;
      } else {
        state.messages = batch;
        if (state.messages.length) state.oldestTs = state.messages[0].timestamp;
        renderMessages();
        scrollToBottom();
      }
    } catch (e) {
      showToast('Error cargando mensajes: ' + e.message);
    }
  }

  function scrollToBottom() { messagesWrap.scrollTop = messagesWrap.scrollHeight; }

  function createDateSeparator(ts) {
    const sep = document.createElement('div');
    sep.className = 'date-sep';
    sep.dataset.dayKey = formatDateDayKey(ts);
    sep.textContent = formatDateHeader(ts);
    return sep;
  }

  function renderMessages() {
    messagesList.innerHTML = '';
    const frag = document.createDocumentFragment();
    let lastDay = '';
    for (const m of state.messages) {
      const dayKey = formatDateDayKey(m.timestamp);
      if (dayKey && dayKey !== lastDay) {
        frag.appendChild(createDateSeparator(m.timestamp));
        lastDay = dayKey;
      }
      frag.appendChild(createMessageNode(m));
    }
    messagesList.appendChild(frag);
  }

  function replaceMessageNode(m) {
    const existing = messagesList.querySelector(`[data-msg-id="${CSS.escape(m.id)}"]`);
    if (existing) existing.replaceWith(createMessageNode(m));
  }

  function clearTypingForChat(jid) {
    if (!state.presence[jid]) return;
    if (state.presence[jid].timer) clearTimeout(state.presence[jid].timer);
    delete state.presence[jid];
    if (state.activeChat && state.activeChat.jid === jid) {
      updateChatHeaderSub();
    }
    patchChatRow(jid);
  }

  function appendMessageIfActive(m) {
    if (!m.from_me) {
      clearTypingForChat(m.chat_jid);
    }
    if (!state.activeChat || m.chat_jid !== state.activeChat.jid) return;
    if (state.messages.some((x) => x.id === m.id)) return;
    const nearBottom = messagesWrap.scrollHeight - messagesWrap.scrollTop - messagesWrap.clientHeight < 130;
    const prevMsg = state.messages.length ? state.messages[state.messages.length - 1] : null;
    state.messages.push(m);
    // Mantiene el numero de nodos en pantalla acotado para no subir la memoria
    if (state.messages.length > 250) {
      state.messages.shift();
      const firstMsg = messagesList.querySelector('.msg-row');
      if (firstMsg) firstMsg.remove();
    }
    const dayKey = formatDateDayKey(m.timestamp);
    if (dayKey && (!prevMsg || formatDateDayKey(prevMsg.timestamp) !== dayKey)) {
      messagesList.appendChild(createDateSeparator(m.timestamp));
    }
    messagesList.appendChild(createMessageNode(m));
    if (nearBottom || m.from_me) scrollToBottom();

    if (!m.from_me) {
      // SOLO marca como leido si la ventana esta enfocada y visible; asi no roba notificaciones al celular
      if (isWindowActivelyFocused()) {
        markChatReadNow(m.chat_jid);
      } else {
        state.pendingReadChat = m.chat_jid;
      }
    }
  }

  function renderStatusLabel(status) {
    if (status === 'read') return '<span class="msg-check read" title="Leído">✓✓</span>';
    if (status === 'delivered') return '<span class="msg-check" title="Entregado">✓✓</span>';
    return '<span class="msg-check" title="Enviado">✓</span>';
  }

  function createMessageNode(m) {
    const row = document.createElement('div');
    row.className = 'msg-row ' + (m.from_me ? 'out' : 'in');
    row.dataset.msgId = m.id;

    const col = document.createElement('div');
    col.className = 'bubble-col';

    const bubble = document.createElement('div');
    bubble.className = 'bubble' +
      (m.msg_type === 'sticker' ? ' sticker-bubble' : '') +
      (m.deleted || m.msg_type === 'revoked' ? ' revoked' : '');

    if (!m.from_me && state.activeChat && state.activeChat.is_group && m.sender_name) {
      const s = document.createElement('div');
      s.className = 'msg-sender';
      s.textContent = m.sender_name;
      bubble.appendChild(s);
    }

    if (m.deleted || m.msg_type === 'revoked') {
      const t = document.createElement('div');
      t.className = 'msg-text';
      t.textContent = 'Mensaje eliminado';
      bubble.appendChild(t);
    } else {
      if (m.quoted_id && (m.quoted_body || m.quoted_sender)) {
        const q = document.createElement('div');
        q.className = 'msg-quote';
        q.innerHTML = `
          <div class="msg-quote-sender">${escapeHTML(m.quoted_sender || 'Mensaje')}</div>
          <div class="msg-quote-body">${escapeHTML(m.quoted_body || '')}</div>
        `;
        bubble.appendChild(q);
      }

      const url = m.has_media ? mediaURL(m.chat_jid, m.id, false) : '';
      const dlUrl = m.has_media ? mediaURL(m.chat_jid, m.id, true) : '';

      if (m.msg_type === 'image' && m.has_media) {
        const img = document.createElement('img');
        img.className = 'media-img';
        img.loading = 'lazy';
        img.src = url;
        img.alt = m.body || 'Foto';
        img.addEventListener('click', () => openLightbox(url, dlUrl));
        bubble.appendChild(img);
      } else if (m.msg_type === 'sticker' && m.has_media) {
        const img = document.createElement('img');
        img.className = 'media-sticker';
        img.loading = 'lazy';
        img.src = url;
        img.alt = 'Sticker';
        bubble.appendChild(img);
      } else if ((m.msg_type === 'ptt' || m.msg_type === 'audio') && m.has_media) {
        bubble.appendChild(createAudioPlayer(url, m.media_duration, m.msg_type === 'ptt'));
      } else if (m.msg_type === 'video' && m.has_media) {
        const box = document.createElement('div');
        box.className = 'video-placeholder';
        box.textContent = `Ver video ${m.media_size ? '(' + formatSize(m.media_size) + ')' : ''}`;
        box.addEventListener('click', () => {
          const vid = document.createElement('video');
          vid.className = 'media-video';
          vid.controls = true;
          vid.autoplay = true;
          vid.src = url;
          box.replaceWith(vid);
        });
        bubble.appendChild(box);
      } else if (m.msg_type === 'document' && m.has_media) {
        const card = document.createElement('div');
        card.className = 'doc-card';
        card.innerHTML = `
          <div class="doc-info">
            <div class="doc-name" title="${escapeHTML(m.media_filename)}">${escapeHTML(m.media_filename || 'Archivo')}</div>
            <div class="doc-size">${escapeHTML(formatSize(m.media_size))}</div>
          </div>
          <a class="doc-dl" href="${dlUrl}" download>Descargar</a>
        `;
        bubble.appendChild(card);
      }

      if (m.body) {
        const t = document.createElement('div');
        t.className = 'msg-text';
        t.innerHTML = linkify(m.body);
        bubble.appendChild(t);
      }
    }

    const meta = document.createElement('div');
    meta.className = 'msg-meta';
    meta.innerHTML = `${m.edited ? '<span>Editado</span>' : ''}<span>${escapeHTML(formatMsgTime(m.timestamp))}</span>${m.from_me && !m.deleted ? renderStatusLabel(m.status) : ''}`;
    bubble.appendChild(meta);
    col.appendChild(bubble);

    // Reacciones debajo de la burbuja
    if (m.reactions && Object.keys(m.reactions).length > 0 && !m.deleted) {
      const grouped = {};
      for (const [sender, emoji] of Object.entries(m.reactions)) {
        if (!emoji) continue;
        if (!grouped[emoji]) grouped[emoji] = { count: 0, mine: false };
        grouped[emoji].count++;
        if (sender === state.selfJID) grouped[emoji].mine = true;
      }
      const rRow = document.createElement('div');
      rRow.className = 'reactions-row';
      for (const [emoji, info] of Object.entries(grouped)) {
        const pill = document.createElement('button');
        pill.className = 'reaction-pill' + (info.mine ? ' mine' : '');
        pill.textContent = info.count > 1 ? `${emoji} ${info.count}` : emoji;
        pill.title = info.mine ? 'Clic para quitar tu reaccion' : 'Reaccionar';
        pill.addEventListener('click', () => sendReaction(m, info.mine ? '' : emoji));
        rRow.appendChild(pill);
      }
      col.appendChild(rRow);
    }

    row.appendChild(col);

    // Botones de accion claros en texto al pasar el mouse
    if (!m.deleted && m.msg_type !== 'revoked') {
      const actions = document.createElement('div');
      actions.className = 'msg-actions';

      const reactBtn = document.createElement('button');
      reactBtn.className = 'msg-act-btn';
      reactBtn.textContent = 'Reaccionar';
      reactBtn.addEventListener('click', (e) => {
        e.stopPropagation();
        toggleReactPicker(row, m);
      });
      actions.appendChild(reactBtn);

      const replyBtn = document.createElement('button');
      replyBtn.className = 'msg-act-btn';
      replyBtn.textContent = 'Responder';
      replyBtn.addEventListener('click', () => setReply(m));
      actions.appendChild(replyBtn);

      if (m.from_me && m.msg_type === 'text') {
        const editBtn = document.createElement('button');
        editBtn.className = 'msg-act-btn';
        editBtn.textContent = 'Editar';
        editBtn.addEventListener('click', () => startEdit(m));
        actions.appendChild(editBtn);
      }

      if (m.from_me) {
        const delBtn = document.createElement('button');
        delBtn.className = 'msg-act-btn';
        delBtn.textContent = 'Eliminar';
        delBtn.addEventListener('click', () => deleteMessage(m));
        actions.appendChild(delBtn);
      }

      row.appendChild(actions);
    }

    return row;
  }

  function closeAllReactPickers() {
    document.querySelectorAll('.react-picker').forEach((p) => p.remove());
  }

  function toggleReactPicker(row, m) {
    const existing = row.querySelector('.react-picker');
    closeAllReactPickers();
    if (existing) return;
    const picker = document.createElement('div');
    picker.className = 'react-picker';
    for (const em of QUICK_REACTIONS) {
      const b = document.createElement('button');
      b.textContent = em;
      b.addEventListener('click', (e) => {
        e.stopPropagation();
        picker.remove();
        const mine = m.reactions && m.reactions[state.selfJID] === em;
        sendReaction(m, mine ? '' : em);
      });
      picker.appendChild(b);
    }
    row.appendChild(picker);
  }
  document.addEventListener('click', closeAllReactPickers);

  async function sendReaction(m, emoji) {
    try {
      await apiJSON('/api/react', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ chat: m.chat_jid, id: m.id, emoji }),
      });
    } catch (e) {
      showToast('Error al reaccionar: ' + e.message);
    }
  }

  async function deleteMessage(m) {
    if (!confirm('Eliminar este mensaje para todos?')) return;
    try {
      await apiJSON('/api/messages/delete', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ chat: m.chat_jid, id: m.id }),
      });
    } catch (e) {
      showToast('Error al eliminar: ' + e.message);
    }
  }

  function createAudioPlayer(src, durationSec, isPTT) {
    const wrap = document.createElement('div');
    wrap.className = 'audio-card';

    const tag = document.createElement('span');
    tag.className = 'audio-tag';
    tag.textContent = isPTT ? 'Voz' : 'Audio';
    if (durationSec) tag.title = formatDuration(durationSec);

    const audio = document.createElement('audio');
    audio.className = 'audio-native';
    audio.controls = true;
    audio.preload = 'none';
    audio.src = src;

    const speedBtn = document.createElement('button');
    speedBtn.className = 'audio-speed';
    speedBtn.textContent = '1x';
    const speeds = [1, 1.5, 2];
    let sIdx = 0;
    speedBtn.addEventListener('click', () => {
      sIdx = (sIdx + 1) % speeds.length;
      audio.playbackRate = speeds[sIdx];
      speedBtn.textContent = speeds[sIdx] + 'x';
    });

    wrap.appendChild(tag);
    wrap.appendChild(audio);
    wrap.appendChild(speedBtn);
    return wrap;
  }

  function openLightbox(src, dlSrc) {
    lightboxImg.src = src;
    lightboxDownload.href = dlSrc;
    lightboxModal.classList.remove('hidden');
  }
  function closeLightbox() {
    lightboxModal.classList.add('hidden');
    lightboxImg.src = '';
  }
  $('btnCloseLightbox').addEventListener('click', closeLightbox);
  lightboxModal.addEventListener('click', (e) => { if (e.target === lightboxModal) closeLightbox(); });

  function setReply(m) {
    state.editingMsg = null;
    state.replyTo = m;
    replySender.textContent = 'Respondiendo a ' + (m.from_me ? 'Tu' : (m.sender_name || 'Mensaje'));
    replyText.textContent = m.body || `[${m.msg_type}]`;
    replyBar.classList.remove('hidden');
    msgInput.focus();
  }

  function startEdit(m) {
    state.replyTo = null;
    state.editingMsg = m;
    replySender.textContent = 'Editando mensaje';
    replyText.textContent = m.body;
    replyBar.classList.remove('hidden');
    msgInput.value = m.body;
    autoResizeInput();
    msgInput.focus();
  }

  function clearReplyOrEdit() {
    if (state.editingMsg) {
      msgInput.value = '';
      autoResizeInput();
    }
    state.replyTo = null;
    state.editingMsg = null;
    replyBar.classList.add('hidden');
  }
  $('btnCancelReply').addEventListener('click', clearReplyOrEdit);

  function setPendingFile(file) {
    clearPendingFile();
    state.pendingFile = file;
    attachName.textContent = file.name || 'archivo';
    attachMeta.textContent = `${file.type || 'archivo'} - ${formatSize(file.size)}`;
    if (file.type && file.type.startsWith('image/')) {
      state.pendingFileURL = URL.createObjectURL(file);
      attachThumb.src = state.pendingFileURL;
      attachThumb.classList.remove('hidden');
      const isWebp = file.type === 'image/webp' || (file.name || '').toLowerCase().endsWith('.webp');
      stickerToggleWrap.classList.toggle('hidden', !isWebp);
      chkAsSticker.checked = isWebp;
    } else {
      attachThumb.classList.add('hidden');
      stickerToggleWrap.classList.add('hidden');
      chkAsSticker.checked = false;
    }
    attachBar.classList.remove('hidden');
    msgInput.focus();
  }

  function clearPendingFile() {
    if (state.pendingFileURL) {
      URL.revokeObjectURL(state.pendingFileURL);
      state.pendingFileURL = null;
    }
    state.pendingFile = null;
    attachThumb.src = '';
    attachBar.classList.add('hidden');
    $('filePhoto').value = '';
    $('fileDoc').value = '';
  }
  $('btnCancelAttach').addEventListener('click', clearPendingFile);

  function notifyTyping(composing, audio = false) {
    if (!state.activeChat) return;
    apiJSON('/api/typing', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ chat: state.activeChat.jid, composing, audio }),
    }).catch(() => {});
  }

  let sending = false;
  async function sendCurrent() {
    if (sending || !state.activeChat) return;
    const text = msgInput.value.trim();
    const file = state.pendingFile;
    if (!text && !file) return;

    sending = true;
    const chatJID = state.activeChat.jid;

    try {
      if (state.editingMsg) {
        const target = state.editingMsg;
        clearReplyOrEdit();
        await apiJSON('/api/messages/edit', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ chat: chatJID, id: target.id, text }),
        });
        return;
      }

      const quotedID = state.replyTo ? state.replyTo.id : '';
      if (state.isTypingSent) {
        state.isTypingSent = false;
        notifyTyping(false);
      }

      if (file) {
        const fd = new FormData();
        fd.append('chat', chatJID);
        fd.append('caption', text);
        fd.append('quoted_id', quotedID);
        if (chkAsSticker.checked) fd.append('kind', 'sticker');
        fd.append('file', file, file.name || 'archivo');

        msgInput.value = '';
        autoResizeInput();
        clearPendingFile();
        clearReplyOrEdit();

        const res = await apiJSON('/api/send/media', { method: 'POST', body: fd });
        if (res.message) appendMessageIfActive(res.message);
      } else {
        msgInput.value = '';
        autoResizeInput();
        clearReplyOrEdit();

        const res = await apiJSON('/api/send/text', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ chat: chatJID, text, quoted_id: quotedID }),
        });
        if (res.message) appendMessageIfActive(res.message);
      }
    } catch (e) {
      showToast('Error al enviar: ' + e.message);
    } finally {
      sending = false;
    }
  }

  function autoResizeInput() {
    msgInput.style.height = 'auto';
    msgInput.style.height = Math.min(msgInput.scrollHeight, 120) + 'px';
  }

  msgInput.addEventListener('input', () => {
    autoResizeInput();
    if (state.activeChat && !state.editingMsg) {
      if (!state.isTypingSent && msgInput.value.trim()) {
        state.isTypingSent = true;
        notifyTyping(true);
      }
      clearTimeout(state.typingTimer);
      state.typingTimer = setTimeout(() => {
        if (state.isTypingSent) {
          state.isTypingSent = false;
          notifyTyping(false);
        }
      }, 3000);
    }
  });

  msgInput.addEventListener('keydown', (e) => {
    if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault();
      sendCurrent();
    }
  });
  $('btnSend').addEventListener('click', sendCurrent);

  $('btnEmoji').addEventListener('click', (e) => {
    e.stopPropagation();
    emojiPopover.classList.toggle('hidden');
  });
  document.addEventListener('click', (e) => {
    if (!emojiPopover.contains(e.target) && e.target !== $('btnEmoji')) {
      emojiPopover.classList.add('hidden');
    }
  });

  msgInput.addEventListener('paste', (e) => {
    const items = e.clipboardData && e.clipboardData.items;
    if (!items) return;
    for (const item of items) {
      if (item.kind === 'file') {
        const f = item.getAsFile();
        if (f) {
          e.preventDefault();
          setPendingFile(f);
          break;
        }
      }
    }
  });

  $('btnAttachPhoto').addEventListener('click', () => $('filePhoto').click());
  $('btnAttachDoc').addEventListener('click', () => $('fileDoc').click());
  $('filePhoto').addEventListener('change', (e) => { if (e.target.files?.[0]) setPendingFile(e.target.files[0]); });
  $('fileDoc').addEventListener('change', (e) => { if (e.target.files?.[0]) setPendingFile(e.target.files[0]); });

  let dragDepth = 0;
  chatView.addEventListener('dragenter', (e) => { e.preventDefault(); dragDepth++; dropOverlay.classList.remove('hidden'); });
  chatView.addEventListener('dragover', (e) => e.preventDefault());
  chatView.addEventListener('dragleave', () => { dragDepth--; if (dragDepth <= 0) { dragDepth = 0; dropOverlay.classList.add('hidden'); } });
  chatView.addEventListener('drop', (e) => {
    e.preventDefault();
    dragDepth = 0;
    dropOverlay.classList.add('hidden');
    if (e.dataTransfer?.files?.[0]) setPendingFile(e.dataTransfer.files[0]);
  });

  // Grabacion de notas de voz desde el microfono
  async function startRecording() {
    if (!state.activeChat) return;
    if (!navigator.mediaDevices?.getUserMedia) {
      showToast('Tu navegador no permite grabar audio.');
      return;
    }
    try {
      const stream = await navigator.mediaDevices.getUserMedia({ audio: true });
      const preferredTypes = ['audio/ogg;codecs=opus', 'audio/webm;codecs=opus', 'audio/webm'];
      let mimeType = '';
      for (const t of preferredTypes) {
        if (window.MediaRecorder && MediaRecorder.isTypeSupported(t)) { mimeType = t; break; }
      }
      const recorder = mimeType ? new MediaRecorder(stream, { mimeType }) : new MediaRecorder(stream);
      state.recorder = recorder;
      state.recChunks = [];
      state.recStart = Date.now();
      recorder.ondataavailable = (ev) => { if (ev.data?.size > 0) state.recChunks.push(ev.data); };
      recorder.start();
      notifyTyping(true, true);

      composerNormal.classList.add('hidden');
      composerRecording.classList.remove('hidden');
      recTimer.textContent = '0:00';
      state.recTimerId = setInterval(() => {
        recTimer.textContent = formatDuration(Math.floor((Date.now() - state.recStart) / 1000));
      }, 300);
    } catch (e) {
      showToast('No se pudo acceder al microfono: ' + e.message);
    }
  }

  function stopRecording(send) {
    clearInterval(state.recTimerId);
    const recorder = state.recorder;
    state.recorder = null;
    composerRecording.classList.add('hidden');
    composerNormal.classList.remove('hidden');
    notifyTyping(false, true);

    if (!recorder) return;
    const chatJID = state.activeChat ? state.activeChat.jid : '';
    const quotedID = state.replyTo ? state.replyTo.id : '';

    recorder.onstop = async () => {
      recorder.stream.getTracks().forEach((t) => t.stop());
      if (!send || !chatJID || !state.recChunks.length) return;
      const mimeType = recorder.mimeType || 'audio/webm;codecs=opus';
      const blob = new Blob(state.recChunks, { type: mimeType });
      const ext = mimeType.includes('ogg') ? 'ogg' : 'webm';
      const fd = new FormData();
      fd.append('chat', chatJID);
      fd.append('kind', 'ptt');
      fd.append('quoted_id', quotedID);
      fd.append('file', blob, `nota_voz.${ext}`);
      clearReplyOrEdit();
      try {
        showToast('Enviando nota de voz...');
        const res = await apiJSON('/api/send/media', { method: 'POST', body: fd });
        if (res.message) appendMessageIfActive(res.message);
      } catch (e) {
        showToast('Error enviando nota de voz: ' + e.message);
      }
    };
    recorder.stop();
  }

  $('btnVoice').addEventListener('click', startRecording);
  $('btnCancelVoice').addEventListener('click', () => stopRecording(false));
  $('btnSendVoice').addEventListener('click', () => stopRecording(true));

  // Notificaciones de escritorio
  btnNotify.addEventListener('click', async () => {
    if (!('Notification' in window)) {
      showToast('Notificaciones no soportadas en este navegador.');
      return;
    }
    if (!state.notifyEnabled) {
      const perm = await Notification.requestPermission();
      if (perm !== 'granted') {
        showToast('Permiso de notificaciones denegado.');
        return;
      }
      state.notifyEnabled = true;
      localStorage.setItem('whatlittle_notify', '1');
      showToast('Avisos de escritorio activados.');
    } else {
      state.notifyEnabled = false;
      localStorage.setItem('whatlittle_notify', '0');
      showToast('Avisos desactivados.');
    }
    btnNotify.classList.toggle('active', state.notifyEnabled);
  });

  function maybeNotify(m) {
    if (!state.notifyEnabled || m.from_me || !('Notification' in window) || Notification.permission !== 'granted') return;
    if (!document.hidden && state.activeChat && state.activeChat.jid === m.chat_jid) return;
    const chat = state.chats.find((c) => c.jid === m.chat_jid);
    if (chat && chat.muted) return;
    const title = chat ? chat.name : (m.sender_name || 'Nuevo mensaje');
    const body = m.body || (
      m.msg_type === 'ptt' ? 'Nota de voz' :
      m.msg_type === 'image' ? 'Foto' :
      m.msg_type === 'sticker' ? 'Sticker' : 'Archivo'
    );
    const n = new Notification(title, { body, tag: m.chat_jid });
    n.onclick = () => {
      window.focus();
      if (chat) openChat(chat);
      n.close();
    };
  }

  // Atajos de teclado
  document.addEventListener('keydown', (e) => {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
      e.preventDefault();
      searchInput.focus();
      searchInput.select();
    } else if (e.key === 'Escape') {
      if (!lightboxModal.classList.contains('hidden')) closeLightbox();
      else if (!newChatModal.classList.contains('hidden')) newChatModal.classList.add('hidden');
      else if (!emojiPopover.classList.contains('hidden')) emojiPopover.classList.add('hidden');
      else if (state.replyTo || state.editingMsg) clearReplyOrEdit();
      else if (state.pendingFile) clearPendingFile();
      else if (state.activeChat) closeActiveChat();
    }
  });

  $('btnBack').addEventListener('click', () => appEl.classList.remove('chat-open'));
  btnLoadMore.addEventListener('click', () => loadMessages(true));
  searchInput.addEventListener('input', () => {
    state.searchQuery = searchInput.value;
    scheduleRefreshSidebar();
  });

  $('btnTheme').addEventListener('click', () => {
    const isLight = document.body.classList.toggle('light');
    localStorage.setItem('whatlittle_theme', isLight ? 'light' : 'dark');
  });

  $('btnClearCache').addEventListener('click', async () => {
    try {
      const res = await apiJSON('/api/cache/clear', { method: 'POST' });
      updateStats(res.stats);
      showToast('Cache limpiada y memoria liberada.');
    } catch (e) {
      showToast('Error: ' + e.message);
    }
  });

  $('btnReconnect').addEventListener('click', async () => {
    try { await apiJSON('/api/reconnect', { method: 'POST' }); }
    catch (e) { showToast('Error reconectando: ' + e.message); }
  });

  $('btnLogout').addEventListener('click', async () => {
    if (!confirm('Cerrar la sesion de WhatsApp y desvincular este equipo?')) return;
    try {
      await apiJSON('/api/logout', { method: 'POST' });
      state.activeChat = null;
      state.chats = [];
      chatView.classList.add('hidden');
      welcomeView.classList.remove('hidden');
      renderChatList();
      showToast('Sesion cerrada.');
    } catch (e) {
      showToast('Error: ' + e.message);
    }
  });

  $('btnNewChat').addEventListener('click', () => {
    newChatPhone.value = '';
    newChatModal.classList.remove('hidden');
    newChatPhone.focus();
  });
  $('btnCloseNewChat').addEventListener('click', () => newChatModal.classList.add('hidden'));
  async function createNewChat() {
    const phone = newChatPhone.value.trim();
    if (!phone) return;
    try {
      const res = await apiJSON('/api/chats/new', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ phone }),
      });
      newChatModal.classList.add('hidden');
      await refreshSidebar();
      if (res.chat) openChat(res.chat);
    } catch (e) {
      showToast(e.message);
    }
  }
  $('btnCreateChat').addEventListener('click', createNewChat);
  newChatPhone.addEventListener('keydown', (e) => { if (e.key === 'Enter') createNewChat(); });

  // Conexion en tiempo real con el motor local (Server-Sent Events)
  function connectSSE() {
    const es = new EventSource('/api/events');
    es.onmessage = (ev) => {
      try {
        const msg = JSON.parse(ev.data);
        const d = msg.data;
        switch (msg.type) {
          case 'init':
            if (d) { updateStatus(d.status); updateStats(d.stats); }
            break;
          case 'status':
            updateStatus(d);
            break;
          case 'stats':
            updateStats(d);
            break;
          case 'message':
            if (d) {
              appendMessageIfActive(d);
              maybeNotify(d);
            }
            break;
          case 'chats_updated':
            scheduleRefreshSidebar();
            break;
          case 'chat_read':
            if (d && d.chat_jid) {
              const chat = state.chats.find((c) => c.jid === d.chat_jid);
              if (chat) {
                chat.unread_count = 0;
                patchChatRow(d.chat_jid);
              }
              if (state.pendingReadChat === d.chat_jid) state.pendingReadChat = '';
            }
            break;
          case 'user_presence':
            if (d && d.jid) {
              state.userPresence[d.jid] = d;
              if (state.activeChat && state.activeChat.jid === d.jid) {
                updateChatHeaderSub();
              }
            }
            break;
          case 'receipt':
            if (d && state.activeChat && state.activeChat.jid === d.chat_jid) {
              const idSet = new Set(d.ids || []);
              for (const m of state.messages) {
                if (idSet.has(m.id)) {
                  if (d.status === 'read' || m.status === 'sent') {
                    m.status = d.status;
                    replaceMessageNode(m);
                  }
                }
              }
            }
            break;
          case 'reaction':
            if (d && state.activeChat && state.activeChat.jid === d.chat_jid) {
              const m = state.messages.find((x) => x.id === d.id);
              if (m) {
                m.reactions = d.reactions || {};
                replaceMessageNode(m);
              }
            }
            break;
          case 'message_edited':
            if (d && state.activeChat && state.activeChat.jid === d.chat_jid) {
              const m = state.messages.find((x) => x.id === d.id);
              if (m) {
                m.body = d.body;
                m.edited = true;
                replaceMessageNode(m);
              }
            }
            break;
          case 'message_revoked':
            if (d && state.activeChat && state.activeChat.jid === d.chat_jid) {
              const m = state.messages.find((x) => x.id === d.id);
              if (m) {
                m.body = '';
                m.deleted = true;
                m.msg_type = 'revoked';
                m.has_media = false;
                m.reactions = {};
                replaceMessageNode(m);
              }
            }
            break;
          case 'presence':
            if (d && d.chat_jid) {
              if (state.presence[d.chat_jid]?.timer) clearTimeout(state.presence[d.chat_jid].timer);
              if (d.state === 'composing') {
                const action = d.media === 'audio' ? 'grabando audio...' : 'escribiendo...';
                const label = d.chat_jid.endsWith('@g.us') && d.sender_name ? `${d.sender_name} está ${action}` : action;
                state.presence[d.chat_jid] = {
                  text: label,
                  timer: setTimeout(() => {
                    clearTypingForChat(d.chat_jid);
                  }, 9000),
                };
              } else {
                delete state.presence[d.chat_jid];
              }
              if (state.activeChat && state.activeChat.jid === d.chat_jid) {
                updateChatHeaderSub();
              }
              patchChatRow(d.chat_jid);
            }
            break;
        }
      } catch (e) {
        console.error('Error procesando evento:', e);
      }
    };
    es.onerror = () => {
      es.close();
      setTimeout(connectSSE, 3000);
    };
  }

  connectSSE();
})();
