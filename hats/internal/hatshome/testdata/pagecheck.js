'use strict';
// Runs web/app.js against a minimal fake DOM and the real server over loopback.
// No browser. The fake DOM throws if the page ever sets innerHTML or outerHTML.
const vm = require('vm');
const fs = require('fs');
const path = require('path');
const cp = require('child_process');
const http = require('http');
function hfetch(srv, p, init) {
  return new Promise((resolve, reject) => {
    const h = Object.assign({}, init.headers, { Host: new URL(srv.url).host });
    const req = http.request({ host: '127.0.0.1', port: srv.port, path: p, method: init.method, headers: h }, (res) => {
      let d = ''; res.on('data', (c) => { d += c; });
      res.on('end', () => resolve({ status: res.statusCode, json: async () => JSON.parse(d) }));
    });
    req.on('error', reject);
    if (init.body) req.write(init.body);
    req.end();
  });
}

// Environment from the Go test: HATS_PORT, HATS_HOST (the page's name), HATS_TICKET,
// HATS_OPENER (path), HATS_CONTROL (base URL of the test's control server), HATS_WEB (web folder).
const WEB = process.env.HATS_WEB;
const SCENARIO = process.argv[2];

let failures = 0;
function check(name, cond, extra) {
  if (cond) console.log('ok   ' + name);
  else { failures++; console.log('FAIL ' + name + (extra !== undefined ? '  -> ' + JSON.stringify(extra) : '')); }
}
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
async function until(fn, ms = 4000) {
  const t0 = Date.now();
  while (Date.now() - t0 < ms) { if (fn()) return true; await sleep(20); }
  return false;
}

class Style { constructor() { this.props = {}; } setProperty(k, v) { this.props[k] = v; } }
class Node {
  constructor(tag, doc) {
    this.tagName = tag.toUpperCase(); this.doc = doc; this.children = []; this.parent = null;
    this._id = ''; this.className = ''; this.dataset = {}; this.attrs = {}; this.listeners = {};
    this._text = ''; this.hidden = false; this.disabled = false; this.value = ''; this.checked = false;
    this.style = new Style();
  }
  get id() { return this._id; }
  set id(v) { this._id = v; if (v) this.doc.registry.set(v, this); }
  get textContent() { return this._text + this.children.map((c) => c.textContent).join(''); }
  set textContent(v) { this.children = []; this._text = String(v); }
  set innerHTML(v) { throw new Error('innerHTML was set'); }
  set outerHTML(v) { throw new Error('outerHTML was set'); }
  appendChild(c) { c.parent = this; this.children.push(c); return c; }
  replaceChildren(...cs) { this.children = []; this._text = ''; cs.forEach((c) => this.appendChild(c)); }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  getAttribute(k) { return this.attrs[k]; }
  addEventListener(t, f) { (this.listeners[t] = this.listeners[t] || []).push(f); }
  async dispatch(t, ev = {}) {
    ev = Object.assign({ preventDefault() { ev.defaultPrevented = true; }, target: this, key: '' }, ev);
    for (const f of this.listeners[t] || []) await f(ev);
    return ev;
  }
  click() { return this.dispatch('click'); }
  focus() { this.doc.activeElement = this; }
  walk(fn) { fn(this); this.children.forEach((c) => c.walk(fn)); }
  find(pred) { let r = null; this.walk((n) => { if (!r && pred(n)) r = n; }); return r; }
  all(pred) { const r = []; this.walk((n) => { if (pred(n)) r.push(n); }); return r; }
}

function makeDoc() {
  const doc = { registry: new Map(), activeElement: null, listeners: {} };
  doc.body = new Node('body', doc);
  doc.createElement = (t) => new Node(t, doc);
  doc.createElementNS = (ns, t) => new Node(t, doc);
  doc.getElementById = (id) => doc.registry.get(id) || null;
  doc.addEventListener = (t, f) => { (doc.listeners[t] = doc.listeners[t] || []).push(f); };
  doc.createRange = () => ({ selectNodeContents() {} });
  doc.querySelectorAll = (sel) => {
    const cls = sel.replace('.', '');
    return doc.body.all((n) => n.className.split(' ').includes(cls));
  };
  const html = fs.readFileSync(path.join(WEB, 'index.html'), 'utf8');
  for (const m of html.matchAll(/<(\w+)([^>]*?)\sid="([^"]+)"([^>]*)>/g)) {
    const n = new Node(m[1], doc); n.id = m[3];
    if (/\shidden(\s|>|=|$)/.test(m[2] + m[4])) n.hidden = true;
    doc.body.appendChild(n);
  }
  doc.getElementById('add-form').elements = { class: { value: 'durable' } };
  doc.getElementById('add-color').value = '#7a4fd0';
  return doc;
}

function makeSrv() {
  const host = process.env.HATS_HOST, port = process.env.HATS_PORT;
  const ctl = (c) => new Promise((resolve, reject) => {
    http.get(process.env.HATS_CONTROL + '/' + c, (res) => { let d = ''; res.on('data', (x) => { d += x; }); res.on('end', () => resolve(d)); }).on('error', reject);
  });
  return {
    url: 'http://' + host + ':' + port, port, ticket: process.env.HATS_TICKET, opener: process.env.HATS_OPENER,
    say: (c) => ctl(c), openerExists: async () => (await ctl('opener')) === 'yes',
  };
}

function loadPage(srv, hash, storage, mutateState) {
  const doc = makeDoc();
  const store = storage || new Map();
  const replaced = [];
  const events = [];
  const cleared = [];
  const intervals = [];
  const sandbox = {
    document: doc, console,
    location: { hash, pathname: '/', search: '' },
    history: { replaceState(a, b, u) { events.push('replace'); replaced.push(u); sandbox.location.hash = ''; } },
    sessionStorage: { getItem: (k) => (store.has(k) ? store.get(k) : null), setItem: (k, v) => store.set(k, v), removeItem: (k) => store.delete(k) },
    navigator: { clipboard: { writeText: async (t) => { sandbox.copied = t; } } },
    window: { getSelection: () => ({ removeAllRanges() {}, addRange() {} }) },
    setInterval: (f, ms) => { intervals.push([f, ms]); return intervals.length; },
    clearInterval: (h) => { cleared.push(h); },
    setTimeout: (f, ms) => setTimeout(f, Math.min(ms, 5)),
    failPings: 0, failNext: 0,
    fetch: async (p, init) => {
      if (p === '/api/ping' && sandbox.failPings > 0) { sandbox.failPings--; sandbox.requests.push({ method: init.method, path: p, headers: {} }); throw new TypeError('fetch failed'); }
      if (sandbox.failNext > 0 && p !== '/api/ping') { sandbox.failNext--; sandbox.requests.push({ method: init.method, path: p, headers: {} }); throw new TypeError('fetch failed'); }
      const h = Object.assign({}, init.headers);
      if (init.method === 'POST') h['Origin'] = srv.url;
      h['Sec-Fetch-Site'] = 'same-origin';
      events.push('fetch:' + p);
      sandbox.requests.push({ method: init.method, path: p, headers: h, body: init.body });
      const resp = await hfetch(srv, p, { method: init.method, headers: h, body: init.body });
      if (mutateState && p === '/api/state' && resp.status === 200) {
        const data = mutateState(await resp.json());
        return { status: 200, json: async () => data };
      }
      return resp;
    },
    requests: [], copied: null, replaced, intervals, store, events, cleared,
  };
  sandbox.window.document = doc;
  vm.createContext(sandbox);
  vm.runInContext(fs.readFileSync(path.join(WEB, 'app.js'), 'utf8'), sandbox, { filename: 'app.js' });
  return { doc, sandbox, byId: (id) => doc.getElementById(id), text: (id) => doc.getElementById(id).textContent };
}

(async () => {
  const srv = makeSrv();
  let pg;

  if (SCENARIO === 'main') {
  pg = loadPage(srv, '#' + srv.ticket);
  check('ticket removed from the address bar', pg.sandbox.replaced.length === 1 && pg.sandbox.replaced[0] === '/');
  check('ticket removed before it was sent', pg.sandbox.events.indexOf('replace') >= 0 && pg.sandbox.events.indexOf('replace') < pg.sandbox.events.indexOf('fetch:/api/session'), pg.sandbox.events);
  check('landing renders', await until(() => pg.byId('hat-buttons').children.length === 6));
  check('brand says Blackbird and the hat count', pg.text('brand-sub') === 'hats · 6 hats', pg.text('brand-sub'));
  const hr = new Date().getHours();
  check('greeting follows the local time', pg.text('hats-title') === (hr < 12 ? 'Good morning' : hr < 18 ? 'Good afternoon' : 'Good evening'), pg.text('hats-title'));
  check('tabs are Hats then Configuration, built from the capabilities', pg.byId('tabs').children.length === 2 && pg.byId('tab-hats').textContent === 'Hats' && pg.byId('tab-manage').textContent === 'Configuration' && pg.byId('tab-hats').attrs['aria-pressed'] === 'true', pg.byId('tabs').textContent);
  check('the icons are SVG elements, not markup', pg.byId('tab-hats').children[0].tagName === 'SVG' && pg.byId('new-hat-icon').children.length === 1);
  const first = pg.byId('hat-buttons').children[0].children[0];
  check('first button text', first.textContent.includes('Work') && first.textContent.includes('durable'), first.textContent);
  check('default marked', first.textContent.includes('default'));
  const personal = pg.byId('hat-buttons').children[1].children[0];
  check('rgb colour converted and set through the CSSOM', personal.children[0].style.props['--hat'] === '#285ac8', personal.children[0].style.props);
  const xss = pg.byId('hat-buttons').children[3].children[0];
  check('script label is plain text', xss.textContent.includes("<script>alert('label ran as code')</script>"));
  check('no style attribute set', !pg.doc.body.find((n) => n.attrs && n.attrs.style !== undefined));
  check('session key stored in sessionStorage', pg.sandbox.store.size === 1);
  check('ping scheduled each minute', pg.sandbox.intervals.length === 1 && pg.sandbox.intervals[0][1] === 60000);
  const pings0 = pg.sandbox.requests.filter((r) => r.path === '/api/ping').length;
  await pg.sandbox.intervals[0][0]();
  check('a ping reaches the server', pg.sandbox.requests.filter((r) => r.path === '/api/ping').length === pings0 + 1);
  check('session key sent as header, no cookie header', pg.sandbox.requests.filter((r) => r.path === '/api/state').every((r) => r.headers['X-Blackbird-Session'] && !r.headers.Cookie));

  await personal.parent.children[0].click();
  check('launch ok status', await until(() => pg.text('status').includes('Personal is opening')), pg.text('status'));
  check('launch notices are shown at once, in the same line, as plain text', pg.text('status').includes('Kept-hat notice one <b>not markup</b>.') && pg.text('status').includes('Kept-hat notice two.') && pg.text('status').includes('Personal is opening'), pg.text('status'));
  const brokenBtn = pg.byId('hat-buttons').children[4].children[0];
  await brokenBtn.click();
  check('launch refused shows the reason', await until(() => pg.text('status').includes('already running')) && pg.byId('status').className.includes('err'), pg.text('status'));
  await pg.byId('hat-buttons').children[5].children[0].click();
  check('launch error shows the reason', await until(() => pg.text('status').includes('no such file')), pg.text('status'));
  await pg.doc.listeners.keydown[0]({ key: '1', target: { tagName: 'BODY' }, preventDefault() {} });
  check('key 1 opens the first hat', await until(() => pg.text('status').includes('Work is opening')), pg.text('status'));

  await pg.byId('tab-manage').click();
  check('manage view shown', pg.byId('view-manage').hidden === false && pg.byId('view-hats').hidden === true);
  check('the hat count is shown in the section heading', pg.text('hats-count') === '6', pg.text('hats-count'));
  check('the add form starts closed', pg.byId('add-form').hidden === true && pg.byId('add-toggle').attrs['aria-expanded'] === 'false');
  check('icon buttons have names', pg.byId('edit-btn-work').attrs['aria-label'] === 'Edit Work' && pg.byId('edit-btn-work').attrs.title === 'Edit Work');
  const rows = pg.byId('hat-rows').children;
  check('class badges are coloured by class', rows[0].all((n) => n.className === 'badge durable').length === 1 && rows[2].all((n) => n.className === 'badge throwaway').length === 1 && rows[0].all((n) => n.className === 'badge default').length === 1);
  check('six rows', rows.length === 6);
  check('row shows name, label, class', rows[0].textContent.includes('work') && rows[0].textContent.includes('Work') && rows[0].textContent.includes('durable'));
  const editBtn = pg.byId('edit-btn-work');
  await editBtn.click();
  check('edit panel opens with aria-expanded', pg.byId('edit-btn-work').attrs['aria-expanded'] === 'true' && !!pg.byId('edit-panel-work'));
  check('durable hat shows the terminal command', pg.byId('remove-cmd-work') && pg.byId('remove-cmd-work').textContent === 'blackbird hats remove work');
  await pg.byId('hat-rows').find((n) => n.textContent === 'Copy command').click();
  check('copy command', pg.sandbox.copied === 'blackbird hats remove work');
  await pg.byId('edit-btn-untrusted').click();
  check('throwaway hat shows no remove command', !pg.byId('remove-cmd-untrusted'));
  check('no delete button anywhere', !pg.doc.body.find((n) => /^delete/i.test(n.textContent) && n.tagName === 'BUTTON'));

  // Someone else changes the file; the user's typed text survives.
  const lab = pg.byId('edit-label-work');
  lab.value = 'Typed by me';
  await lab.dispatch('input');
  await srv.say('touch');
  await pg.byId('edit-panel-work').dispatch('submit');
  check('stale message shown', await until(() => pg.text('status').includes('changed by someone else')) && pg.byId('status').className.includes('err'), pg.text('status'));
  check('state reloaded', pg.byId('hat-rows').children[0].textContent.includes('Work (changed elsewhere)'), pg.byId('hat-rows').children[0].textContent);
  check('typed value kept', pg.byId('edit-label-work') && pg.byId('edit-label-work').value === 'Typed by me', pg.byId('edit-label-work') && pg.byId('edit-label-work').value);
  await pg.byId('edit-panel-work').dispatch('submit');
  check('retry saves', await until(() => pg.text('status').includes('Saved work')), pg.text('status'));
  check('label changed on the landing view', pg.byId('hat-buttons').children[0].textContent.includes('Typed by me'));

  // Add a hat.
  await pg.byId('add-toggle').click();
  check('Add a hat opens the form in place', pg.byId('add-form').hidden === false && pg.byId('add-toggle').attrs['aria-expanded'] === 'true');
  pg.byId('add-name').value = 'newhat'; pg.byId('add-label').value = 'New hat'; pg.byId('add-color').value = '#112233';
  await pg.byId('add-form').dispatch('submit');
  check('hat added', await until(() => pg.byId('hat-rows').children.length === 7) && pg.text('status').includes('Added newhat'), pg.text('status'));
  check('add form cleared and closed', pg.byId('add-name').value === '' && pg.byId('add-form').hidden === true);
  await pg.byId('new-hat').click();
  check('the New hat control opens the configuration view and the form', pg.byId('view-manage').hidden === false && pg.byId('add-form').hidden === false);
  await pg.byId('add-cancel').click();
  check('cancel closes the form', pg.byId('add-form').hidden === true);
  await pg.byId('add-toggle').click();
  pg.byId('add-name').value = 'Bad Name';
  await pg.byId('add-form').dispatch('submit');
  check('invalid name sentence shown, input kept', await until(() => pg.text('status').includes('lowercase')) && pg.byId('add-name').value === 'Bad Name', pg.text('status'));

  // Default hat and start page.
  pg.byId('default-select').value = 'personal';
  await pg.byId('default-form').dispatch('submit');
  check('default set', await until(() => pg.text('status').includes('Default hat set to personal')), pg.text('status'));
  pg.byId('default-select').value = 'untrusted';
  await pg.byId('default-form').dispatch('submit');
  check('refused default shows sentence', await until(() => pg.text('status').includes('must be a durable hat')), pg.text('status'));
  pg.byId('start-hats').checked = true; pg.byId('start-browser').checked = false;
  await pg.byId('start-form').dispatch('submit');
  check('start page saved', await until(() => pg.text('status').includes('Durable hats now start on this page')), pg.text('status'));
  check('start page radio reflects state', pg.byId('start-hats').checked === true && pg.byId('start-browser').checked === false);
  const posts = pg.sandbox.requests.filter((r) => r.method === 'POST');
  check('every POST carried JSON, Origin and the key', posts.every((r) => r.headers['Content-Type'] === 'application/json' && r.headers.Origin === srv.url && (r.path === '/api/session' || r.headers['X-Blackbird-Session'])));
  check('the ticket was sent once', posts.filter((r) => r.path === '/api/session').length === 1);

  // Messages are cleared when the view changes.
  pg.sandbox.__dummy = 0;
  await pg.byId('tab-hats').click();
  check('status cleared when switching views', pg.text('status') === '', pg.text('status'));
  // One request that fails does not end the page and does not forget the key.
  pg.sandbox.failNext = 1;
  await pg.byId('tab-hats').click();
  await pg.byId('hat-buttons').children[0].children[0].click();
  check('one failed click shows a message and keeps the page and the key', await until(() => pg.text('status').includes('did not answer')) && pg.byId('banner').hidden === true && pg.sandbox.store.size === 1, pg.text('status'));
  check('the check finds the server running', await until(() => pg.text('status').includes('still running')), pg.text('status'));
  pg.byId('add-name').value = 'keepme'; pg.byId('add-label').value = 'Keep me';
  pg.sandbox.failNext = 1;
  await pg.byId('add-form').dispatch('submit');
  check('a failed save keeps what was typed and the key', await until(() => pg.text('status').includes('did not answer')) && pg.byId('add-name').value === 'keepme' && pg.sandbox.store.size === 1 && pg.byId('banner').hidden === true);
  await until(() => pg.text('status').includes('still running'));
  pg.byId('add-name').value = ''; pg.byId('add-label').value = '';
  // Server stopped.
  await srv.say('stop');
  await pg.byId('tab-hats').click();
  await pg.byId('hat-buttons').children[0].children[0].click();
  // The server drops the session key before it closes its listeners, so a check that is
  // in flight at that moment is told that the session has ended. Both sentences are right
  // and both show the command that starts a new page.
  check('stopped banner', await until(() => pg.byId('banner').hidden === false) && /has stopped|session has ended/.test(pg.text('banner-text')) && pg.byId('banner-cmd').hidden === false && pg.byId('main').hidden === true, pg.text('banner-text'));

  const nreq = pg.sandbox.requests.length;
  await pg.byId('hat-buttons').children[0].children[0].click();
  await pg.byId('tab-manage').click();
  if (pg.sandbox.intervals[0]) await pg.sandbox.intervals[0][0]();
  check('a stopped page makes no more calls', pg.sandbox.requests.length === nreq, pg.sandbox.requests.length - nreq);
  check('a stopped page forgets its key', pg.sandbox.store.size === 0 && pg.sandbox.cleared.length === 1, [pg.sandbox.store.size, pg.sandbox.cleared.length]);
  }

  if (SCENARIO === 'usedticket') {
  const r1 = await hfetch(srv, '/api/session', { method: 'POST', headers: { 'Content-Type': 'application/json', Origin: srv.url }, body: JSON.stringify({ ticket: srv.ticket }) });
  check('the other party got the key', r1.status === 200);
  pg = loadPage(srv, '#' + srv.ticket);
  check('used ticket banner', await until(() => pg.byId('banner').hidden === false) && pg.text('banner-text').includes('already used or has expired'), pg.text('banner-text'));
  check('the opener file is gone once the ticket was used', !fs.existsSync(srv.opener) && !(await srv.openerExists()));
  check('the other party session still works (a replay does not stop the server)', (await hfetch(srv, '/api/state', { method: 'GET', headers: { 'X-Blackbird-Session': (await r1.json()).key } })).status === 200);
  await srv.say('stop');
  }

  if (SCENARIO === 'nolink') {
  pg = loadPage(srv, '');
  check('no ticket, no session banner', await until(() => pg.byId('banner').hidden === false) && pg.text('banner-text').includes('not opened from its link'), pg.text('banner-text'));
  // A reload in the same tab keeps working through sessionStorage.
  const st = new Map();
  pg = loadPage(srv, '#' + srv.ticket, st);
  await until(() => pg.byId('hat-buttons').children.length === 6);
  const pg2 = loadPage(srv, '', st);
  check('reload uses the stored key', await until(() => pg2.byId('hat-buttons').children.length === 6));
  const ended = new Map([['blackbird-hats-session', 'not-the-key']]);
  const pg3 = loadPage(srv, '', ended);
  check('a dead session key shows the ended banner', await until(() => pg3.byId('banner').hidden === false) && pg3.text('banner-text').includes('session has ended'), pg3.text('banner-text'));
  // A capability the page does not know is ignored; with none it knows the page shows Configuration.
  const pgD = loadPage(srv, '', st, (d) => { d.capabilities = [{ id: 'hats', title: 'Hats' }, { id: 'hats', title: 'Hats again' }]; d.hats[2].class = 'evil danger'; return d; });
  await until(() => pgD.byId('hat-buttons').children.length === 6);
  check('a repeated capability id makes one tab', pgD.byId('tabs').children.length === 2 && !pgD.byId('tabs').textContent.includes('again'), pgD.byId('tabs').textContent);
  check('the class text is never used as a CSS class', pgD.doc.body.all((n) => /evil|danger/.test(n.className)).length === 0 && pgD.byId('hat-rows').children[2].all((n) => n.className === 'badge throwaway').length === 1);
  check('the page makes no element that loads or links anything', pgD.doc.body.all((n) => ['IMG', 'IFRAME', 'SCRIPT', 'LINK', 'A', 'OBJECT', 'EMBED', 'SOURCE', 'VIDEO', 'AUDIO'].includes(n.tagName) || n.src !== undefined || n.href !== undefined || (n.attrs && (n.attrs.src !== undefined || n.attrs.href !== undefined))).length === 0);
  const pgU = loadPage(srv, '', st, (d) => { d.capabilities = [{ id: 'zzz', title: 'Zzz' }, { id: 'hats', title: 'Hats' }]; return d; });
  await until(() => pgU.byId('hat-buttons').children.length === 6);
  check('an unknown capability gets no tab', pgU.byId('tabs').children.length === 2 && !pgU.byId('tabs').textContent.includes('Zzz'), pgU.byId('tabs').textContent);
  const pgN = loadPage(srv, '', st, (d) => { d.capabilities = [{ id: 'zzz', title: 'Zzz' }]; return d; });
  await until(() => pgN.byId('tabs').children.length > 0);
  check('with no known capability the page opens on Configuration by itself', await until(() => pgN.byId('view-manage').hidden === false && pgN.byId('view-hats').hidden === true));
  check('no known capability leaves only Configuration', pgN.byId('tabs').children.length === 1 && pgN.byId('view-manage').hidden === false && !pgN.byId('tab-hats'), pgN.byId('tabs').textContent);
  const pg4 = loadPage(srv, '', st);
  await until(() => pg4.byId('hat-buttons').children.length === 6);
  // A failed ping is retried; three in a row end the page.
  pg4.sandbox.failPings = 2;
  await pg4.sandbox.intervals[0][0]();
  check('two failed pings do not end the page', pg4.byId('banner').hidden === true && pg4.sandbox.failPings === 0);
  check('a ping was retried', pg4.sandbox.requests.filter((r) => r.path === '/api/ping').length >= 3);
  pg4.sandbox.failPings = 3;
  await pg4.sandbox.intervals[0][0]();
  check('three failed pings show the stopped banner', pg4.byId('banner').hidden === false && pg4.text('banner-text').includes('has stopped'), pg4.text('banner-text'));
  await srv.say('stop');
  }

  if (SCENARIO === 'busy') {
  pg = loadPage(srv, '#' + srv.ticket);
  check('landing renders', await until(() => pg.byId('hat-buttons').children.length === 6));
  // Two launches asked for in the same instant (key 1 then key 2): the second must not vanish.
  const kd = pg.doc.listeners.keydown[0];
  const p1 = kd({ key: '1', target: { tagName: 'BODY' }, preventDefault() {} });
  await kd({ key: '2', target: { tagName: 'BODY' }, preventDefault() {} });
  const busyText = pg.text('status');
  check('a second launch while one runs says so, in the status line', /still opening/i.test(busyText), busyText);
  check('the message names the hat that is opening and the one that was asked for', /Work/.test(busyText) && /Personal/.test(busyText), busyText);
  const bigs = pg.byId('hat-buttons').all((n) => n.tagName === 'BUTTON');
  check('every hat button is disabled while a launch runs', bigs.length === 6 && bigs.every((b) => b.disabled === true), bigs.map((b) => b.disabled));
  await p1;
  await until(() => pg.text('status').includes('Work is opening'));
  check('only one launch request was made', pg.sandbox.requests.filter((r) => r.path === '/api/launch').length === 1, pg.sandbox.requests.filter((r) => r.path === '/api/launch').length);
  check('the first launch still finishes', pg.text('status').includes('Work is opening'), pg.text('status'));
  await until(() => pg.byId('hat-buttons').all((n) => n.tagName === 'BUTTON').every((b) => !b.disabled));
  check('the buttons are enabled again', pg.byId('hat-buttons').all((n) => n.tagName === 'BUTTON').every((b) => !b.disabled));
  await srv.say('stop');
  }

  if (SCENARIO === 'label') {
  pg = loadPage(srv, '#' + srv.ticket);
  check('landing renders', await until(() => pg.byId('hat-buttons').children.length === 6));
  const posts = () => pg.sandbox.requests.filter((r) => r.method === 'POST' && (r.path === '/api/hats' || r.path === '/api/hats/edit')).length;
  check('the add label input has no maxlength (it would count UTF-16 units and cut a paste silently)', pg.byId('add-label').maxLength === undefined && pg.byId('add-label').attrs.maxlength === undefined, pg.byId('add-label').maxLength);
  await pg.byId('tab-manage').click();
  await pg.byId('edit-btn-work').click();
  check('the edit label input has no maxlength either', pg.byId('edit-label-work').maxLength === undefined);
  // add form
  await pg.byId('add-toggle').click();
  pg.byId('add-name').value = 'longlabel'; pg.byId('add-label').value = 'a'.repeat(70); pg.byId('add-color').value = '#112233';
  let before = posts();
  await pg.byId('add-form').dispatch('submit');
  check('add: a label over the limit shows a clear message and keeps what was typed', /too long/.test(pg.text('status')) && /64/.test(pg.text('status')) && pg.byId('add-label').value.length === 70, pg.text('status'));
  check('add: and nothing was sent', posts() === before);
  // edit form
  pg.byId('edit-label-work').value = 'b'.repeat(65);
  await pg.byId('edit-label-work').dispatch('input');
  before = posts();
  await pg.byId('edit-panel-work').dispatch('submit');
  check('edit: a label over the limit shows a clear message', /too long/.test(pg.text('status')) && /64/.test(pg.text('status')) && pg.byId('status').className.includes('err'), pg.text('status'));
  check('edit: and nothing was sent', posts() === before);
  // code points, as the program counts them: 40 characters outside the basic plane are 80 UTF-16 units
  pg.byId('edit-label-work').value = '\u{1F600}'.repeat(40);
  await pg.byId('edit-label-work').dispatch('input');
  await pg.byId('edit-panel-work').dispatch('submit');
  check('edit: 40 astral characters (80 UTF-16 units) are within the limit and are sent', await until(() => posts() === before + 1), posts() - before);
  await pg.byId('edit-btn-personal').click();
  pg.byId('edit-label-personal').value = '\u{1F600}'.repeat(65);
  await pg.byId('edit-label-personal').dispatch('input');
  before = posts();
  await pg.byId('edit-panel-personal').dispatch('submit');
  check('edit: 65 astral characters are over the limit', /too long/.test(pg.text('status')) && posts() === before, pg.text('status'));
  await srv.say('stop');
  }

  if (SCENARIO === 'pagehat') {
  // The server was started for the hat "work" (page_node_test.go).
  pg = loadPage(srv, '#' + srv.ticket);
  check('landing renders', await until(() => pg.byId('hat-buttons').children.length === 6));
  const ph = pg.byId('page-hat');
  const want = 'Started for: Work (work)';
  check('the landing view names the hat the page was started for', ph.hidden === false && ph.textContent === want && pg.byId('view-hats').hidden === false, ph.textContent);
  check('control: that text is not another hat\'s', ph.textContent !== 'Started for: Personal (personal)');
  const disc = ph.children[0];
  check('with the hat colour, through the CSSOM, the disc hidden from screen readers', disc.className === 'disc' && disc.style.props['--hat'] === '#1f7a3a' && disc.attrs['aria-hidden'] === 'true', disc.style.props);
  check('the hat is real text, not only a colour', ph.children[1].tagName === 'SPAN' && ph.children[1].textContent === want);
  await pg.byId('tab-manage').click();
  check('the Configuration view shows it too', pg.byId('view-manage').hidden === false && pg.byId('view-hats').hidden === true && ph.hidden === false && ph.textContent === want, ph.textContent);
  // Requests that name another hat do not change it.
  await pg.byId('tab-hats').click();
  await pg.byId('hat-buttons').children[1].children[0].click();
  check('opening another hat from the page', await until(() => pg.text('status').includes('Personal is opening')), pg.text('status'));
  await pg.byId('tab-manage').click();
  pg.byId('default-select').value = 'personal';
  await pg.byId('default-form').dispatch('submit');
  check('setting another default hat', await until(() => pg.text('status').includes('Default hat set to personal')), pg.text('status'));
  check('neither changes the hat the page was started for', pg.byId('page-hat').textContent === want, pg.byId('page-hat').textContent);
  // Its own label, changed here, is shown; the name stays.
  await pg.byId('edit-btn-work').click();
  pg.byId('edit-label-work').value = 'Work two';
  await pg.byId('edit-label-work').dispatch('input');
  await pg.byId('edit-panel-work').dispatch('submit');
  check('a new label for that hat is shown with its name', await until(() => pg.byId('page-hat').textContent === 'Started for: Work two (work)'), pg.byId('page-hat').textContent);
  const st = pg.sandbox.store;
  // Markup in a label and a colour that is not one arrive as text and no colour.
  const pgX = loadPage(srv, '', st, (d) => { d.page_hat = { name: 'xss', label: '<img src=x onerror=alert(1)>', color: 'red;background:url(x)', listed: true }; return d; });
  await until(() => pgX.byId('hat-buttons').children.length === 6);
  const phX = pgX.byId('page-hat');
  check('a label with markup is plain text', phX.textContent === 'Started for: <img src=x onerror=alert(1)> (xss)' && phX.all((n) => n.tagName === 'IMG').length === 0, phX.textContent);
  check('a colour that is not one is not set', phX.children[0].style.props['--hat'] === undefined, phX.children[0].style.props);
  // A hat the configuration no longer lists is named, and said to be so.
  const pgG = loadPage(srv, '', st, (d) => { d.page_hat = { name: 'gone', label: '', color: '', listed: false }; return d; });
  await until(() => pgG.byId('hat-buttons').children.length === 6);
  check('a hat no longer listed is named by its name', pgG.byId('page-hat').textContent === 'Started for: gone, a hat the configuration no longer lists', pgG.byId('page-hat').textContent);
  // Control: with no page hat in the state the line is hidden, so the visible check above can fail.
  const pgN = loadPage(srv, '', st, (d) => { delete d.page_hat; return d; });
  await until(() => pgN.byId('hat-buttons').children.length === 6);
  check('control: no page hat from the server, no line', pgN.byId('page-hat').hidden === true && pgN.byId('page-hat').textContent === '', pgN.byId('page-hat').textContent);
  await srv.say('stop');
  }

  console.log(failures ? failures + ' FAILED' : 'ALL OK');
  process.exit(failures ? 1 : 0);
})().catch((e) => { console.error(e); process.exit(2); });
