'use strict';
// The hats page. All text from the configuration reaches the page through
// textContent or element properties, never as HTML. Colours are set through the
// CSSOM, which the page's content security policy allows.
(function () {
  const SESSION_KEY = 'blackbird-hats-session';
  const NAME_RE = /^[a-z0-9][a-z0-9_-]*$/;
  const TICKET_RE = /^[A-Za-z0-9_-]{32,128}$/;
  const PING_TRIES = 3;
  const PING_GAP_MS = 7500;

  let pingTimer = null;
  const S = { key: null, state: null, view: 'hats', open: Object.create(null), drafts: Object.create(null), stopped: false, busy: false, opening: '', checking: false };

  const $ = (id) => document.getElementById(id);

  // The capabilities this page knows. An id the server sends that is not here
  // is ignored.
  const KNOWN_CAPABILITIES = Object.assign(Object.create(null), { hats: { view: 'hats', icon: 'grid' } });

  function el(tag, props, kids) {
    const e = document.createElement(tag);
    if (props) {
      for (const k of Object.keys(props)) {
        if (k === 'text') e.textContent = props[k];
        else if (k === 'class') e.className = props[k];
        else if (k === 'dataset') Object.assign(e.dataset, props[k]);
        else if (k === 'attrs') for (const a of Object.keys(props[k])) e.setAttribute(a, props[k][a]);
        else e[k] = props[k];
      }
    }
    if (kids) for (const c of kids) if (c) e.appendChild(c);
    return e;
  }

  // ---- icons: small line icons built as SVG elements, never as markup ----

  const SVG_NS = 'http://www.w3.org/2000/svg';
  const ICONS = {
    grid: ['M4 4h6v6H4z', 'M14 4h6v6h-6z', 'M4 14h6v6H4z', 'M14 14h6v6h-6z'],
    sliders: ['M4 7h9', 'M17 7h3', 'M4 17h3', 'M11 17h9', 'M13 4v6', 'M7 14v6'],
    plus: ['M12 5v14', 'M5 12h14'],
    pencil: ['M4 20l1-4L16 5l3 3L8 19z', 'M14 7l3 3'],
    close: ['M6 6l12 12', 'M18 6L6 18'],
    layers: ['M12 4l8 4-8 4-8-4z', 'M4 12l8 4 8-4', 'M4 16l8 4 8-4'],
  };
  function icon(name) {
    const svg = document.createElementNS(SVG_NS, 'svg');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('class', 'ic');
    svg.setAttribute('aria-hidden', 'true');
    for (const d of ICONS[name] || []) {
      const p = document.createElementNS(SVG_NS, 'path');
      p.setAttribute('d', d);
      svg.appendChild(p);
    }
    return svg;
  }
  function putIcon(id, name) {
    const host = $(id);
    if (host) host.replaceChildren(icon(name));
  }

  // ---- colours -----------------------------------------------------------

  // The configuration holds "#RRGGBB", "RRGGBB" or "R,G,B". Anything else is
  // not coloured.
  function toHex(s) {
    s = String(s || '').trim();
    let m = /^#?([0-9a-fA-F]{6})$/.exec(s);
    if (m) return '#' + m[1].toLowerCase();
    m = /^(\d{1,3}),(\d{1,3}),(\d{1,3})$/.exec(s);
    if (m) {
      const parts = [m[1], m[2], m[3]].map(Number);
      if (parts.every((n) => n >= 0 && n <= 255)) {
        return '#' + parts.map((n) => n.toString(16).padStart(2, '0')).join('');
      }
    }
    return null;
  }

  function paint(node, color) {
    const hex = toHex(color);
    if (hex) node.style.setProperty('--hat', hex);
  }

  // ---- messages ----------------------------------------------------------

  function setStatus(text, kind) {
    const s = $('status');
    s.textContent = text || '';
    s.className = 'status' + (kind ? ' ' + kind : '');
  }

  // fatal ends the page: no further request is made and the key is forgotten,
  // so that a program that takes over the port cannot be sent a dead key.
  function fatal(text, showCommand) {
    S.stopped = true;
    S.key = null;
    sessionStorage.removeItem(SESSION_KEY);
    if (pingTimer !== null) { clearInterval(pingTimer); pingTimer = null; }
    $('banner-text').textContent = text;
    $('banner-cmd').hidden = !showCommand;
    $('banner').hidden = false;
    $('main').hidden = true;
    setStatus('');
  }

  const MSG_STOPPED = 'The hats page has stopped, so nothing here can open or change a hat. Run this in a terminal to start it again:';
  const MSG_USED = 'This link was already used or has expired, so this page cannot start. Run this in a terminal to get a new one:';
  const MSG_NOLINK = 'This page was not opened from its link. Run this in a terminal to open it:';
  const MSG_ENDED = 'This session has ended. Run this in a terminal to start a new one:';

  // ---- requests ----------------------------------------------------------

  async function api(method, path, body, withKey, quiet) {
    if (S.stopped) throw new Error('the page has stopped');
    const headers = {};
    if (withKey !== false && S.key) headers['X-Blackbird-Session'] = S.key;
    const init = { method: method, headers: headers, cache: 'no-store', credentials: 'omit', redirect: 'error' };
    if (body !== undefined) {
      headers['Content-Type'] = 'application/json';
      init.body = JSON.stringify(body);
    }
    let resp;
    try {
      resp = await fetch(path, init);
    } catch (e) {
      // One failed request is not the end: a Mac that has just woken often fails
      // once. Say so, keep the key, and let the retried ping decide.
      if (!quiet) checkAlive();
      throw e;
    }
    let data = null;
    if (resp.status !== 204) {
      try { data = await resp.json(); } catch (e) { data = null; }
    }
    if (resp.status === 401 && withKey !== false) {
      sessionStorage.removeItem(SESSION_KEY);
      S.key = null;
      fatal(MSG_ENDED, true);
    }
    return { status: resp.status, data: data || {} };
  }

  // checkAlive runs after a click or a save got no answer. The message stays
  // until the retried ping says the server is gone (then the page stops, like
  // any failed ping) or says it is still running.
  async function checkAlive() {
    if (S.stopped || S.checking) return;
    S.checking = true;
    setStatus('The hats page did not answer. Checking whether it is still running…', 'err');
    try {
      await ping();
      if (!S.stopped) setStatus('The hats page did not answer that request, but it is still running. Try again.', 'err');
    } finally {
      S.checking = false;
    }
  }

  // ---- rendering ---------------------------------------------------------

  function describe(hat) {
    return hat.class === 'durable' ? 'durable · keeps its data' : 'throwaway · emptied at each launch';
  }

  function greeting(now) {
    const h = now.getHours();
    return h < 12 ? 'Good morning' : h < 18 ? 'Good afternoon' : 'Good evening';
  }

  function knownCapabilities() {
    const caps = S.state && Array.isArray(S.state.capabilities) ? S.state.capabilities : [];
    const seen = Object.create(null);
    return caps.filter((c) => {
      if (!(c && typeof c.id === 'string' && KNOWN_CAPABILITIES[c.id] && typeof c.title === 'string' && c.title !== '')) return false;
      if (seen[c.id]) return false; // a repeated id gets no second tab
      seen[c.id] = true;
      return true;
    });
  }

  // The tabs come from the capabilities the server lists, then Configuration.
  function renderTabs() {
    const box = $('tabs');
    if (!box) return;
    box.replaceChildren();
    for (const c of knownCapabilities()) {
      const def = KNOWN_CAPABILITIES[c.id];
      const b = el('button', { type: 'button', class: 'tab', id: 'tab-' + def.view }, [icon(def.icon), el('span', { text: c.title })]);
      b.addEventListener('click', () => { showView(def.view); });
      box.appendChild(b);
    }
    const m = el('button', { type: 'button', class: 'tab', id: 'tab-manage' }, [icon('sliders'), el('span', { text: 'Configuration' })]);
    m.addEventListener('click', () => { showView('manage'); });
    box.appendChild(m);
    markTabs();
  }

  function markTabs() {
    const t1 = $('tab-hats'), t2 = $('tab-manage');
    if (t1) t1.setAttribute('aria-pressed', S.view === 'hats' ? 'true' : 'false');
    if (t2) t2.setAttribute('aria-pressed', S.view === 'manage' ? 'true' : 'false');
  }

  function renderBrand() {
    const n = S.state ? S.state.hats.length : 0;
    $('brand-sub').textContent = 'hats · ' + n + (n === 1 ? ' hat' : ' hats');
    $('hats-count').textContent = String(n);
  }

  function renderLanding() {
    $('hats-title').textContent = greeting(new Date());
    const list = $('hat-buttons');
    list.replaceChildren();
    const hats = S.state ? S.state.hats : [];
    hats.forEach((h, i) => {
      const disc = el('span', { class: 'disc', attrs: { 'aria-hidden': 'true' } });
      paint(disc, h.color);
      const name = el('span', { class: 'name', text: h.label || h.name });
      const subText = describe(h) + (S.state.default_hat === h.name ? ' · default' : '');
      const text = el('span', { class: 'text' }, [name, el('span', { class: 'sub', text: subText })]);
      const b = el('button', { type: 'button', class: 'hat-big', id: 'open-' + h.name, dataset: { hat: h.name } }, [disc, text]);
      b.setAttribute('aria-label', 'Open ' + (h.label || h.name) + ', ' + describe(h) + (i < 9 ? ', key ' + (i + 1) : ''));
      b.addEventListener('click', () => launch(h.name));
      list.appendChild(el('li', null, [b]));
    });
    if (hats.length === 0) list.appendChild(el('li', { class: 'hint', text: 'No hats are configured yet. Add one in Configuration.' }));
  }

  function renderRows() {
    const list = $('hat-rows');
    list.replaceChildren();
    const hats = S.state ? S.state.hats : [];
    for (const h of hats) {
      const open = !!S.open[h.name];
      const sw = el('span', { class: 'swatch', attrs: { 'aria-hidden': 'true' } });
      paint(sw, h.color);
      const editBtn = el('button', { type: 'button', class: 'iconbtn', id: 'edit-btn-' + h.name }, [icon(open ? 'close' : 'pencil')]);
      editBtn.setAttribute('aria-expanded', open ? 'true' : 'false');
      editBtn.setAttribute('aria-controls', 'edit-panel-' + h.name);
      const editName = (open ? 'Close editing ' : 'Edit ') + (h.label || h.name);
      editBtn.setAttribute('aria-label', editName);
      editBtn.setAttribute('title', editName);
      editBtn.addEventListener('click', () => {
        S.open[h.name] = !S.open[h.name];
        renderRows();
        const again = $(S.open[h.name] ? 'edit-label-' + h.name : 'edit-btn-' + h.name);
        if (again) again.focus();
      });
      // The edit button stays at the right end of the first line; the badges may wrap below.
      const main = el('div', { class: 'row-main' }, [
        el('code', { class: 'mono', text: h.name }),
        el('span', { class: 'label grow', text: h.label }),
        el('span', { class: 'badge ' + (h.class === 'durable' ? 'durable' : 'throwaway'), text: h.class }),
        S.state.default_hat === h.name ? el('span', { class: 'badge default', text: 'default' }) : null,
      ]);
      const head = el('div', { class: 'row-head' }, [sw, main, editBtn]);
      const row = el('li', { class: 'row' }, [head]);
      if (open) row.appendChild(editPanel(h));
      list.appendChild(row);
    }
  }

  function editPanel(h) {
    const d = S.drafts[h.name] || (S.drafts[h.name] = {});
    const labelId = 'edit-label-' + h.name;
    const colorId = 'edit-color-' + h.name;
    const label = el('input', { type: 'text', id: labelId, value: d.label !== undefined ? d.label : h.label, attrs: { spellcheck: 'false', autocomplete: 'off' } });
    label.addEventListener('input', () => { d.label = label.value; });
    const color = el('input', { type: 'color', id: colorId, value: d.color !== undefined ? d.color : (toHex(h.color) || '#888888') });
    color.addEventListener('input', () => { d.color = color.value; });
    const save = el('button', { type: 'submit', class: 'btn', text: 'Save' });
    const cancel = el('button', { type: 'button', class: 'btn', text: 'Cancel' });
    cancel.addEventListener('click', () => {
      delete S.drafts[h.name];
      S.open[h.name] = false;
      renderRows();
      const b = $('edit-btn-' + h.name);
      if (b) b.focus();
    });
    const form = el('form', { class: 'edit-panel', id: 'edit-panel-' + h.name, autocomplete: 'off' }, [
      el('div', { class: 'field' }, [el('label', { text: 'Label', htmlFor: labelId }), label]),
      el('div', { class: 'field' }, [el('label', { text: 'Color', htmlFor: colorId }), color]),
      el('div', { class: 'edit-actions' }, [save, cancel]),
    ]);
    form.addEventListener('submit', async (ev) => {
      ev.preventDefault();
      const payload = { hat: h.name };
      if (label.value !== h.label) {
        if (labelTooLong(label.value)) { setStatus(labelMessage(), 'err'); label.focus(); return; }
        payload.label = label.value;
      }
      if (color.value !== (toHex(h.color) || '#888888')) payload.color = color.value;
      if (payload.label === undefined && payload.color === undefined) {
        setStatus('Nothing to change for ' + h.name + '.');
        return;
      }
      const ok = await write('/api/hats/edit', payload, 'Saved ' + h.name + '.');
      if (ok) { delete S.drafts[h.name]; S.open[h.name] = false; renderRows(); const b = $('edit-btn-' + h.name); if (b) b.focus(); }
    });
    if (h.class === 'durable') {
      form.appendChild(removeHint(h));
    }
    return form;
  }

  // Deleting a hat's data is not offered here. The page shows the terminal
  // command and lets it be copied.
  function removeHint(h) {
    const box = el('div', { class: 'copybox' });
    box.appendChild(el('p', { class: 'note', text: 'To delete this hat’s data, run this in a terminal. The page cannot do it.' }));
    if (!NAME_RE.test(h.name)) {
      box.appendChild(el('p', { class: 'note', text: 'This hat’s name is not one the command accepts; edit the configuration file by hand.' }));
      return box;
    }
    const cmd = 'blackbird hats remove ' + h.name;
    const code = el('code', { text: cmd, id: 'remove-cmd-' + h.name });
    const copy = el('button', { type: 'button', class: 'btn', text: 'Copy command' });
    copy.addEventListener('click', async () => {
      try {
        await navigator.clipboard.writeText(cmd);
        setStatus('Copied: ' + cmd, 'ok');
      } catch (e) {
        const r = document.createRange();
        r.selectNodeContents(code);
        const sel = window.getSelection();
        sel.removeAllRanges();
        sel.addRange(r);
        setStatus('Select and copy the command shown.');
      }
    });
    box.appendChild(el('div', { class: 'copyrow' }, [code, copy]));
    return box;
  }

  function renderDefaults() {
    const sel = $('default-select');
    sel.replaceChildren();
    const hats = S.state ? S.state.hats : [];
    for (const h of hats) {
      const o = el('option', { value: h.name, text: (h.label || h.name) + ' (' + h.name + ')' });
      if (h.name === S.state.default_hat) o.selected = true;
      sel.appendChild(o);
    }
    const sp = S.state && S.state.start_page === 'hats' ? 'hats' : 'browser';
    $('start-browser').checked = sp === 'browser';
    $('start-hats').checked = sp === 'hats';
  }

  // The hat this page was started for. The name is the one the server was started
  // with; no request from the page can change it. Shown as text, before the buttons.
  function renderPageHat() {
    const box = $('page-hat');
    const ph = S.state && S.state.page_hat;
    if (!ph || typeof ph.name !== 'string' || ph.name === '') { box.replaceChildren(); box.hidden = true; return; }
    const label = typeof ph.label === 'string' && ph.label !== '' ? ph.label : ph.name;
    let text = 'Started for: ' + label + (label !== ph.name ? ' (' + ph.name + ')' : '');
    if (ph.listed === false) text += ', a hat the configuration no longer lists';
    const disc = el('span', { class: 'disc', attrs: { 'aria-hidden': 'true' } });
    paint(disc, ph.color);
    box.replaceChildren(disc, el('span', { text: text }));
    box.hidden = false;
  }

  function render() {
    const active = document.activeElement && document.activeElement.id;
    renderTabs();
    renderBrand();
    renderPageHat();
    renderLanding();
    renderRows();
    renderDefaults();
    if (active && $(active) && document.activeElement !== $(active)) $(active).focus();
  }

  function showView(v) {
    if (v === 'hats' && S.state && !knownCapabilities().some((c) => c.id === 'hats')) v = 'manage';
    if (S.view !== v) setStatus('');
    S.view = v;
    $('view-hats').hidden = v !== 'hats';
    $('view-manage').hidden = v !== 'manage';
    markTabs();
  }

  function showAdd(open) {
    $('add-form').hidden = !open;
    $('add-toggle').setAttribute('aria-expanded', open ? 'true' : 'false');
  }

  // ---- actions -----------------------------------------------------------

  // noticeText joins the state's notices, each of which arrives whole.
  // The longest label is told by the server in the state (its one limit); the page has
  // no number of its own. Characters are counted as code points, as the server does.
  function labelLimit() {
    const n = S.state && S.state.max_label;
    return Number.isInteger(n) && n > 0 ? n : undefined;
  }
  function labelTooLong(v) {
    const n = labelLimit();
    return n !== undefined && Array.from(v).length > n;
  }
  function labelMessage() {
    return 'The label is too long: use at most ' + labelLimit() + ' characters.';
  }

  function noticeText() {
    const n = S.state && Array.isArray(S.state.notices) ? S.state.notices : [];
    return n.filter((x) => typeof x === 'string' && x).join(' ');
  }

  async function loadState() {
    const r = await api('GET', '/api/state');
    if (r.status === 200) { S.state = r.data; render(); if (noticeText()) setStatus(noticeText()); return true; }
    setStatus(r.data.error || 'The hats could not be read.', 'err');
    return false;
  }

  async function launch(name) {
    if (S.stopped) return;
    const h = S.state && S.state.hats.find((x) => x.name === name);
    const shown = h ? (h.label || h.name) : name;
    if (S.busy) {
      // Never silent: say what is happening. The status line is the page's polite live
      // region, so a screen reader hears it; the hat buttons are already disabled.
      setStatus('Still opening ' + (S.opening || 'another hat') + '. Wait for it, then open ' + shown + '.');
      return;
    }
    S.busy = true;
    S.opening = shown;
    for (const b of document.querySelectorAll('.hat-big')) b.disabled = true;
    setStatus('Opening ' + shown + '…');
    try {
      const r = await api('POST', '/api/launch', { hat: name });
      if (r.status === 200) {
        const ns = Array.isArray(r.data.notices) ? r.data.notices.filter((x) => typeof x === 'string' && x) : [];
        setStatus([shown + ' is opening in its own Chrome window.'].concat(ns).join(' '), 'ok');
      }
      else setStatus(r.data.error || ('The hat did not open (status ' + r.status + ').'), 'err');
    } catch (e) {
      /* a failed request is reported by checkAlive; the page stops only when the ping says so */
    } finally {
      S.busy = false;
      S.opening = '';
      for (const b of document.querySelectorAll('.hat-big')) b.disabled = false;
    }
  }

  // write sends one change with the revision the page last saw. On a stale
  // answer it takes the current state from the answer and keeps whatever was
  // typed (the add form is never rebuilt; edit drafts live in S.drafts).
  async function write(path, payload, okText) {
    if (!S.state) return false;
    let r;
    try {
      r = await api('POST', path, Object.assign({ revision: S.state.revision }, payload));
    } catch (e) {
      return false;
    }
    if (r.status === 200) {
      S.state = r.data;
      render();
      setStatus(noticeText() ? okText + ' ' + noticeText() : okText, 'ok');
      return true;
    }
    if (r.status === 409 && r.data.kind === 'stale') {
      if (r.data.state) { S.state = r.data.state; render(); } else { await loadState(); }
      setStatus(r.data.error || 'The configuration changed. It was reloaded; check your entries and save again.', 'err');
      return false;
    }
    setStatus(r.data.error || ('That did not work (status ' + r.status + ').'), 'err');
    return false;
  }

  function wire() {
    putIcon('new-hat-icon', 'plus');
    putIcon('notice-icon', 'sliders');
    putIcon('hats-head-icon', 'layers');
    putIcon('defaults-head-icon', 'sliders');
    putIcon('add-toggle-icon', 'plus');
    showAdd(false);
    $('new-hat').addEventListener('click', () => { showView('manage'); showAdd(true); $('add-name').focus(); });
    $('add-toggle').addEventListener('click', () => {
      const open = $('add-form').hidden;
      showAdd(open);
      if (open) $('add-name').focus();
    });
    $('add-cancel').addEventListener('click', () => { showAdd(false); $('add-toggle').focus(); });

    $('add-form').addEventListener('submit', async (ev) => {
      ev.preventDefault();
      const f = ev.target;
      const cls = f.elements['class'].value;
      if (labelTooLong($('add-label').value)) { setStatus(labelMessage(), 'err'); $('add-label').focus(); return; }
      const ok = await write('/api/hats', {
        name: $('add-name').value.trim(),
        label: $('add-label').value,
        color: $('add-color').value,
        class: cls,
      }, 'Added ' + $('add-name').value.trim() + '.');
      if (ok) { $('add-name').value = ''; $('add-label').value = ''; showAdd(false); }
    });

    $('default-form').addEventListener('submit', async (ev) => {
      ev.preventDefault();
      await write('/api/default', { hat: $('default-select').value }, 'Default hat set to ' + $('default-select').value + '.');
    });

    $('start-form').addEventListener('submit', async (ev) => {
      ev.preventDefault();
      const v = $('start-hats').checked ? 'hats' : 'browser';
      await write('/api/startpage', { value: v }, v === 'hats' ? 'Durable hats now start on this page.' : 'Hats now start on Chrome’s own new tab.');
    });

    document.addEventListener('keydown', (ev) => {
      if (ev.defaultPrevented || ev.ctrlKey || ev.metaKey || ev.altKey || ev.shiftKey) return;
      if (S.view !== 'hats' || S.stopped || !S.state) return;
      const t = ev.target;
      if (t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.tagName === 'SELECT')) return;
      if (ev.key >= '1' && ev.key <= '9') {
        const h = S.state.hats[Number(ev.key) - 1];
        if (h) { ev.preventDefault(); launch(h.name); }
      }
    });
  }

  // ping keeps the server awake. One failed request is not the end: a Mac that
  // has just woken often fails once. Three tries over fifteen seconds, then the
  // page says the server has stopped.
  async function ping() {
    if (S.stopped) return;
    for (let i = 0; i < PING_TRIES; i++) {
      try {
        await api('POST', '/api/ping', {}, true, true);
        return;
      } catch (e) {
        if (S.stopped) return;
        if (i < PING_TRIES - 1) await new Promise((r) => setTimeout(r, PING_GAP_MS));
      }
    }
    fatal(MSG_STOPPED, true);
  }

  async function boot() {
    wire();
    const frag = location.hash.length > 1 ? location.hash.slice(1) : '';
    // The ticket leaves the address bar before anything else happens, and is
    // used exactly once.
    if (frag) history.replaceState(null, '', location.pathname + location.search);
    if (frag && TICKET_RE.test(frag)) {
      sessionStorage.removeItem(SESSION_KEY);
      let r;
      try {
        r = await api('POST', '/api/session', { ticket: frag }, false);
      } catch (e) {
        return;
      }
      if (r.status === 200 && r.data.key) {
        S.key = r.data.key;
        sessionStorage.setItem(SESSION_KEY, S.key);
      } else {
        fatal(MSG_USED, true);
        return;
      }
    } else {
      S.key = sessionStorage.getItem(SESSION_KEY);
    }
    if (!S.key) { fatal(MSG_NOLINK, true); return; }
    pingTimer = setInterval(ping, 60000);
    try {
      if (!(await loadState())) return;
    } catch (e) {
      return;
    }
    showView('hats');
  }

  boot();
})();
