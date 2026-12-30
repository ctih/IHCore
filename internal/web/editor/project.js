// The project editor. index.html loads it when the project page is opened, and calls show().
// What it does to the project is in vis.js; this file is the page around it.
//
// From index.html it uses: LANG, esc, escAttr, plain, locale, fmtBytes, JH, getJSON, goTo, TAB,
// the restart (restartDaemon, projDirty), and the dialogs that connect Philips Hue.

import { Vis, VisError, num, hex } from './vis.js';
import { PRODUCTS, GROUPS } from './products.js';
import { BLOCKS, BLOCK_GROUPS } from './blocks.js';
import { blockOf, setPart } from './logic.js';
import * as inner from './program.js';
import * as L from './live.js';
import * as tools from './tools.js';
import { PICTURES, pictureOf } from './icons.js';
import { S } from './texts.js';

const da = () => LANG === 'da';
const pick = x => x[da() ? 0 : 1];
const T = (k, o = {}) => { let s = pick(S[k] || [k, k]); for (const [n, v] of Object.entries(o)) s = s.replaceAll('%' + n, () => v); return s; };
const words = q => plain(q).split(/\s+/).filter(Boolean);
const $1 = s => box.querySelector(s);

let box, doc = null, rev = '', busy = false;
let sel = '', side = 'p', query = '', copied = null; // side: p products, b function blocks, l library
let sheet = true; // on a phone the properties cover half the tree: a room shows them only when asked
const open = new Set();
let lib = { tab: 'products', q: '', shown: false, mine: null, open: new Set() };
let missing = false; // there is no project
let inside = '', back0 = null; // the function block that is open, and what was selected before
let big = false, trail = []; // the properties fill the screen, and the way that led to them
let small = false, peek = false; // the properties are only a line, and are open just for what is selected now
try { small = localStorage.getItem('pe_small') === '1'; } catch (e) { /* the browser keeps nothing */ }

// what program.js uses
export { doc, sel, inside, T, pick, F, act, say, ask, askText, choose, col, note, nameField, valueField, valueText, nameOf, place, select, item, openMenu1, svg, linkProps, linkSub, put, draw, isOpen, setOpen, toField, paint, enumOf, rev, terminal, addr, isOut, wired, serial, isRes, isThing, isRoom, hueEnds, picture, setSerial, setDoc, saveFile, leave };
export const visible = () => !!box?.offsetParent;
export const progName = p => inner.name(p);
// setDoc shows another project that is not in the controller yet.
function setDoc(d) { if (inside) goOut(false); doc = d; missing = false; sel = ''; big = false; query = ''; frame(); open.clear(); for (const r of d.rooms()) open.add(r.id); paint(); }

// ---- what the elements are ----------------------------------------------------

const isRoom = n => n?.tag === 'group';
const isBlock = n => n?.tag === 'functionblock';
const isProduct = n => !!n && n.tag.startsWith('product_');
const isRes = n => !!n && /^(resource_|dataline_(in|out)put$|airlink_|light_indication$|rs485_led_dimmer_error_)/.test(n.tag);
const isThing = n => isBlock(n) || isProduct(n);
const id10 = n => num(n.id);
const sideOf = n => inside ? inner.sideOf(n) : isRoom(n) ? side : isBlock(doc.owner(n)) ? 'b' : 'p';

function kids(n, s) {
  if (isRoom(n)) return n.kids.filter(k => s === 'b' ? isBlock(k) : isProduct(k));
  if (isBlock(n)) return ['inputs', 'outputs', 'settings'].flatMap(p => (doc.kid(n, p)?.kids || []).filter(isRes));
  if (isRes(n)) return [];
  return n.kids.flatMap(k => isRes(k) || k.tag === 'rs485_led_dimmer_channel' ? [k] : k.tag === 'settings' ? k.kids.filter(isRes) : []);
}

// The terminals of an input module are marked 1 to 8 and 11 to 18.
const terminal = (a, out) => out ? `${(a - 1 >> 3) + 1}.${(a - 1) % 8 + 1}` : `${(a - 1 >> 4) + 1}.${(a - 1) % 16 + ((a - 1) % 16 < 8 ? 1 : 3)}`;
const isOut = n => n.tag === 'dataline_output';
const wired = n => n.tag === 'dataline_input' || isOut(n);
const addr = n => wired(n) ? num(doc.raw(n, 'address_dataline')) : 0;
const serial = n => n.tag === 'product_airlink' ? (doc.raw(n, 'serialnumber') || '').replace(/^_0x0*/, '') : '';
const nameOf = n => !n ? '\u2014' : (isRes(n) ? doc.name(n) : doc.title(n)) || T('unnamed');

// place names something from the outside: room / product or block \u00b7 resource.
function place(n, from) {
  if (!n) return '\u2014';
  const o = doc.owner(n), room = doc.room(n), out = [];
  if (room && room !== n && (!from || doc.room(from) !== room)) out.push(nameOf(room) + ' /');
  if (o && o !== n) out.push(nameOf(o) + ' \u00b7');
  return [...out, nameOf(n)].join(' ');
}

// ---- small helpers for the page ----------------------------------------------

const ICONS = {
  room: '<path d="M3 11 12 4l9 7v9H3z"/>', wired: '<rect x="4" y="4" width="16" height="16" rx="3"/><path d="M9 10v4M15 10v4"/>',
  radio: '<circle cx="12" cy="14" r="2"/><path d="M8 10a6 6 0 0 1 8 0M5 7a10 10 0 0 1 14 0"/>',
  press: '<path d="M9 13.5V6a1.7 1.7 0 0 1 3.4 0v5l4.6 1.2a2.5 2.5 0 0 1 1.9 2.8L18 21h-7l-4-5a1.5 1.5 0 0 1 2-2.5z"/><path d="M6.5 8a4.3 4.3 0 1 1 8.4 0"/>',
  power: '<path d="M12 3v8M7 6a7.5 7.5 0 1 0 10 0"/>', pulse: '<path d="M2.5 12H7l3-7 4 14 3-7h4.5"/>', block: '<rect x="6" y="4" width="12" height="16" rx="1"/><path d="M2 8h4M2 16h4M18 12h4"/>',
  in: '<path d="M4 12h11M11 8l4 4-4 4M20 5v14"/>', out: '<path d="M4 5v14M9 12h11M16 8l4 4-4 4"/>',
  scene: '<path d="m12 4 2.4 5 5.6.7-4 3.8 1 5.5-5-2.7L7 19l1-5.5-4-3.8 5.600-.7z"/>',
  time: '<circle cx="12" cy="12" r="8"/><path d="M12 8v4l3 2"/>', value: '<path d="M5 7h14M5 12h14M5 17h14"/><circle cx="9" cy="7" r="1.6"/><circle cx="15" cy="12" r="1.600"/><circle cx="8" cy="17" r="1.6"/>',
  hue: '<path d="M4 13a8 8 0 0 1 16 0z"/><path d="M8 17v2M12 17v4M16 17v2"/>',
  more: '<circle cx="5" cy="12" r="1.300"/><circle cx="12" cy="12" r="1.3"/><circle cx="19" cy="12" r="1.3"/>',
  undo: '<path d="M8 5 4 9l4 4"/><path d="M4 9h10a5 5 0 0 1 0 10h-4"/>', redo: '<path d="m16 5 4 4-4 4"/><path d="M20 9H10a5 5 0 0 0 0 10h4"/>',
  prog: '<path d="M4 6h10M4 12h16M4 18h12"/>', bolt: '<path d="M13 3 6 13h5l-1 8 8-11h-6z"/>', ask: '<path d="M12 3 21 12 12 21 3 12z"/>', play: '<path d="M7 5v14l11-7z"/>',
  split: '<path d="M4 12h6l6-6h4M10 12l6 6h4"/>', back: '<path d="M19 12H5M11 6l-6 6 6 6"/>', lock: '<rect x="5" y="11" width="14" height="9" rx="1"/><path d="M8 11V8a4 4 0 0 1 8 0v3"/>',
  down: '<path d="m6 9 6 6 6-6"/>', up: '<path d="m6 15 6-6 6 6"/>',
  grow: '<path d="M14 4h6v6M10 20H4v-6M20 4l-7 7M4 20l7-7"/>', add: '<path d="M12 5v14M5 12h14"/>', close: '<path d="m6 6 12 12M18 6 6 18"/>',
};
// svg draws an icon, or with x: the picture of a product.
const svg = n => n.startsWith('x:') ? `<svg class="ic pr" viewBox="0 0 24 24" aria-hidden="true">${PICTURES[n.slice(2)]}</svg>` : `<svg class="ic" viewBox="0 0 24 24" aria-hidden="true">${ICONS[n]}</svg>`;
const picture = (id, like, radio) => { const p = pictureOf(id, like, radio); return p ? 'x:' + p : radio ? 'radio' : 'wired'; };
function iconOf(n) {
  if (isRoom(n)) return 'room';
  if (isBlock(n)) return 'block';
  if (n.tag === 'rs485_led_dimmer_channel') return 'x:dimmer';
  if (isProduct(n)) return picture(doc.raw(n, 'product_identifier'), doc.raw(n, 'icon'), n.tag === 'product_airlink');
  if (n.tag === 'resource_scene') return 'scene';
  const r = doc.role(n);
  return r === 'in' ? 'in' : r === 'out' ? 'out' : /timer|_time$|_date$|weekday/.test(n.tag) ? 'time' : 'value';
}

// litIcon is the icon in the tree: in the live view it lights up.
function litIcon(n) {
  const ic = svg(iconOf(n)); if (!L.live.up) return ic;
  return L.glow(n, ic, isRoom(n) ? [...doc.walk(n)].filter(x => isRes(x) && isProduct(doc.owner(x)) && !x.tag.endsWith('_input')) : isRes(n) ? [n] : isBlock(n) ? (doc.kid(n, 'outputs')?.kids || []).filter(isRes) : [...doc.walk(n)].filter(isRes));
}

let sayTimer = 0;
function say(text, cls = '') {
  const m = $1('.pe-say'); m.className = 'pe-say msg ' + cls; m.textContent = text;
  clearTimeout(sayTimer);
  if (text && cls !== 'err') sayTimer = setTimeout(() => { m.textContent = ''; }, 6000);
}
const errText = e => e instanceof VisError ? T('e_' + e.code, { w: e.what }) : String(e.message || e);

// act runs a change and shows it. Nothing has changed if it fails.
function act(fn, text) {
  try { const r = fn(); draw(); if (text || $1('.pe-say.err')) say(text || '', 'ok'); return r ?? true; } catch (e) { draw(); say(errText(e), 'err'); return null; }
}

// ---- the page -----------------------------------------------------------------

export async function show(el) {
  if (!box) {
    box = el;
    const css = document.createElement('link'); css.rel = 'stylesheet'; css.href = 'assets/project.css';
    const ready = new Promise(r => { css.onload = css.onerror = r; }); document.head.appendChild(css); await ready;
    frame(); listen();
    const o = new ResizeObserver(size); o.observe(document.querySelector('header')); o.observe($('proj_page'));
  }
  if (hueData === null) loadHue(); L.resume();
  await load();
}

// changed is called when the language or the Hue devices are others.
export function changed(lang) {
  if (!box) return;
  if (lang) frame();
  draw();
}

export const unsaved = () => !!doc && doc.dirty;

// The editor fills what is left of the window below the header and the notices.
function size() { if (box.offsetParent) box.style.setProperty('--head', Math.ceil(box.getBoundingClientRect().top + scrollY) + 'px'); guard(); }

// guard keeps the keyboard out of what is behind a window: an open function block, or the
// properties in large. Another page may have been opened meanwhile.
let shut = [];
function guard() {
  for (const e of shut) e.inert = false;
  shut = [];
  if (!inside && !big || !box.offsetParent) return;
  for (let e = box; e !== document.body; e = e.parentElement) for (const x of e.parentElement.children)
    if (x !== e && !x.inert && !x.matches('dialog,script,style,.pe-menu,#guide') && !x.querySelector('dialog')) { x.inert = true; shut.push(x); }
}

async function load(force) {
  if (busy || !force && unsaved()) return;
  busy = true;
  try {
    const r = await fetch('api/project/download', { headers: rev && !force ? { 'If-None-Match': `"${rev}"` } : {} });
    if (r.status === 304) { draw(); return; }
    missing = r.status === 404; doc = null; rev = '';
    if (missing) { draw(); return; }
    if (!r.ok) throw new Error(await r.text());
    const d = Vis.fromBytes(await r.arrayBuffer());
    rev = r.headers.get('X-Project-Rev') || ''; doc = d;
    if (!doc.get(sel)) sel = '';
    draw();
  } catch (e) { draw(); say(T('load_fail') + errText(e), 'err'); } finally { busy = false; }
}

function frame() {
  const btn = (act, ic, key) => `<button class="sec pe-ib" data-act="${act}" title="${escAttr(T(act) + (key ? ` (${key})` : ''))}" aria-label="${escAttr(T(act))}">${svg(ic)}</button>`;
  const pane = (s, h) => `<section class="pe-pane" data-pane="${s}" aria-label="${escAttr(T(h))}"><h3>${T(h)}</h3><div class="pe-tree" role="tree" data-tree="${s}" aria-label="${escAttr(T(h))}"></div></section>`;
  const two = inside ? [['v', 'vars'], ['g', 'progs']] : [['p', 'products'], ['b', 'blocks']];
  box.innerHTML = `<div class="pe" data-side="${side}">
    <div class="pe-bar"><button data-act="save" title="${escAttr(T('save'))} (Ctrl+S)">${T('save')}</button>${btn('undo', 'undo', 'Ctrl+Z')}${btn('redo', 'redo', 'Ctrl+Y')}
      <input type="text" class="pe-q" placeholder="${escAttr(T('search'))}" aria-label="${escAttr(T('search'))}" value="${escAttr(query)}">
      <button class="sec pe-lb" data-act="library" aria-expanded="false">${svg('add')}<span>${T('library')}</span></button><button class="sec pe-lv" data-act="live" aria-pressed="false" title="${escAttr(T('live_title'))}">${svg('pulse')}<span>${T('live')}</span></button>${btn('more', 'more')}
      <span class="pe-say msg" role="status"></span></div>
    <div class="pe-tabs" role="tablist">${[...two, ...(inside ? [] : [['l', 'library']])].map(([s, k]) => `<button role="tab" data-side="${s}">${T(k)}</button>`).join('')}</div>
    <div class="pe-in" hidden></div><div class="pe-live" role="status" hidden></div>
    <div class="pe-main">${two.map(([s, k]) => pane(s, k)).join('')}
      <section class="pe-pane pe-lib" data-pane="l" aria-label="${escAttr(T('library'))}"></section></div>
    <section class="pe-prop" tabindex="-1" aria-label="${escAttr(T('props'))}"></section>
    <div class="pe-none" hidden><p>${T('no_project')}</p><div class="actions"><button data-act="other">${T('first')}</button><button class="sec" data-act="newproject">${T('new_project')}…</button></div></div></div>`;
}

let drawing = 0;
// draw shows the present state, after the event that is being handled: a click on the next
// field must find it where it was.
function draw() { if (!drawing) drawing = setTimeout(() => { drawing = 0; paint(); }); }

function paint() {
  if (inside && !doc?.get(inside)) { inside = ''; side = 'b'; frame(); } // it is gone, by an undo for example
  if (big && !(doc && (sel || inside))) big = false;
  const root = $1('.pe'), a = document.activeElement, key = a && box.contains(a) && a.dataset.f;
  const inTree = a?.closest?.('.pe-tree')?.dataset.tree;
  root.dataset.side = side; root.classList.toggle('lib', lib.shown && !inside); root.classList.toggle('in', !!inside); root.classList.toggle('sel', !!sel && sheet || L.live.showLog); root.classList.toggle('big', big); root.classList.toggle('small', small && !peek);
  windowed(root, !!inside, inside && nameOf(doc.get(inside))); windowed($1('.pe-prop'), big, T('props'));
  $1('.pe-lv').setAttribute('aria-pressed', L.live.on); $1('.pe-lv').disabled = !doc; root.classList.toggle('live', L.live.up); L.bar();
  for (const c of ['.pe-bar', '.pe-tabs', '.pe-in', '.pe-live', '.pe-main']) $1(c).inert = big;
  const m = $1('.pe-say'), home = big ? root : $1('.pe-bar'); if (m.parentNode !== home) home.append(m); // it must be seen
  root.classList.toggle('empty', !doc); $1('.pe-none').hidden = !missing;
  $1('[data-act=save]').disabled = !unsaved(); $1('[data-act=undo]').disabled = !doc?.done.length; $1('[data-act=redo]').disabled = !doc?.undone.length;
  $1('.pe-lb').setAttribute('aria-expanded', lib.shown); $1('.pe-lb').disabled = !doc;
  box.querySelectorAll('.pe-tabs button').forEach(b => b.setAttribute('aria-selected', b.dataset.side === side));
  if (sel && doc && !doc.get(sel) && !hueNode(sel) && !linkRow(sel)) sel = '';
  if (inside) {
    const b = doc.get(inside), shut = inner.isLocked(b), bar = $1('.pe-in'); bar.hidden = false;
    bar.innerHTML = `<span class="pe-tt"><small>${T('block')}</small><b>${esc(place(b))}</b></span>${shut ? `<span class="pe-lock">${svg('lock')}${T('is_locked_info')}</span><button class="sec" data-act="unlock" data-f="unlock">${T('unlock')}</button>` : `<button class="sec" data-act="newprogram" data-f="newprogram" title="${escAttr(T('new_program'))}" aria-label="${escAttr(T('new_program'))}">${svg('add')}<span>${T('new_program')}</span></button>`}<button class="sec pe-ib" data-act="leave" data-f="leave" title="${escAttr(T('close'))} (Esc)" aria-label="${escAttr(T('close'))}">${svg('close')}</button>`;
  }
  for (const s of inside ? ['v', 'g'] : ['p', 'b']) {
    const el = $1(`[data-tree=${s}]`), top = el.scrollTop;
    el.innerHTML = doc ? tree(s) : ''; el.scrollTop = top;
  }
  library(); props(); markDrag(); guard();
  if (key) { const f = box.querySelector(`[data-f="${CSS.escape(key)}"]`); if (f && f !== document.activeElement) f.focus({ preventScroll: true }); }
  else if (inTree && !box.contains(document.activeElement)) focusRow(inTree);
}

function windowed(e, on, name) {
  if (on) { e.setAttribute('role', 'dialog'); e.setAttribute('aria-modal', 'true'); e.setAttribute('aria-label', name); } else { e.removeAttribute('role'); e.removeAttribute('aria-modal'); }
}

const rowOf = (id, s = side) => $1(`[data-tree=${s}] [data-id="${CSS.escape(id)}"]`);
function focusRow(s) { ((sel && rowOf(sel, s)) || $1(`[data-tree=${s}] [role=treeitem]`))?.focus({ preventScroll: true }); }

// ---- the trees ----------------------------------------------------------------

function text(n) { return plain([doc.name(n), isThing(n) ? doc.title(n) : '', doc.attr(n, 'note') || '', serial(n), addr(n) ? `#${addr(n)} ${terminal(addr(n), isOut(n))}` : ''].join(' ')); }

function tree(s) {
  const q = words(query), out = [], first = { done: false };
  const list = inside ? inner.roots(s) : doc.rooms(), kidsOf = inside ? inner.kids : n => kids(n, s), textOf = inside ? inner.text : text;
  const at1 = linkRow(sel)?.l, linked = at1 ? new Set([at1.other?.id]) : inside ? inner.near() : new Set(sel && isRes(doc.get(sel)) ? doc.links(doc.get(sel)).map(l => l.other?.id) : []);
  // A search shows what has all words in its path, and the way to it.
  const visit = (n, lv, path) => {
    const mine = q.length ? path + ' ' + textOf(n) : '', hit = !q.length || q.every(w => mine.includes(w));
    const at = out.length; out.push('');
    let some = false, part = '';
    const ks = kidsOf(n), ends = isRes(n) ? doc.links(n).length + hueEnds(n).length : 0, shut = hit && !isOpen(n);
    if (!shut || !hit) for (const k of ks) {
      if (!inside && isBlock(n) && k.up.tag !== part) { part = k.up.tag; if (!q.length || hit) out.push(`<div class="pe-part" role="presentation">${T(part)}</div>`); }
      some = visit(k, lv + 1, mine) || some;
    }
    if (!hit && !some) { out.length = at; return false; }
    const exp = ks.length || ends ? !shut : null;
    out[at] = inside ? inner.row(n, lv, exp, linked, first, iconOf) : row(n, lv, exp, linked, first, ks.length);
    if (ends && hit && !shut) out.push(linkRows(n, lv + 1, first));
    return true;
  };
  for (const r of list) visit(r, 1, '');
  if (s === 'p') out.push(hueTree(q, first));
  return out.join('') || `<p class="pe-empty">${T(query ? 'nothing' : s === 'g' ? 'no_programs' : 'no_rooms')}</p>`;
}

function item(id, lv, exp, ic, name, sub, right, cls, first) {
  const on = id === sel, tab = on || !sel && !first.done; first.done = first.done || tab;
  return `<div role="treeitem" class="pe-row ${cls}" data-id="${escAttr(id)}" style="--lv:${lv}" aria-level="${lv}"${exp === null ? '' : ` aria-expanded="${exp}"`} aria-selected="${on}" tabindex="${tab ? 0 : -1}"${fine.matches && cls !== 'lk' ? ' draggable="true"' : ''}>`
    + `<span class="tw"></span>${!ic || ic[0] === '<' ? ic : svg(ic)}<span class="nm">${name}</span>${sub ? `<span class="sub">${sub}</span>` : ''}${right || ''}</div>`;
}
const fine = matchMedia('(pointer:fine)');

function row(n, lv, exp, linked, first, count) {
  let sub = '', right = '';
  const name = esc(nameOf(n));
  if (isProduct(n) && doc.title(n) !== doc.name(n)) sub = esc(doc.name(n));
  if (isBlock(n)) { // the notes of many blocks begin with their name
    sub = doc.attr(n, 'note') || '';
    for (const x of [doc.attr(n, 'master_name'), doc.name(n)]) if (x && sub.startsWith(x)) sub = sub.slice(x.length);
    sub = esc(sub.trim());
  }
  if (n.tag === 'product_airlink' && !serial(n)) right = `<span class="ad none" title="${escAttr(T('no_serial'))}">!</span>`;
  if (isRes(n)) {
    sub = linkSub(n, n);
    if (!sub && doc.up(n, x => x.tag === 'settings') && isBlock(doc.owner(n))) right = `<span class="ad">${esc(valueText(n))}</span>`;
    if (wired(n)) right = addr(n) ? `<span class="ad" title="${escAttr(T(isOut(n) ? 'out_n' : 'in_n', { n: addr(n) }))}">${terminal(addr(n), isOut(n))}</span>` : `<span class="ad none" title="${escAttr(T('no_addr'))}">!</span>`;
  }
  if (isRes(n) && L.live.up) { if (!wired(n)) right = ''; right = L.quick(n) + right + L.chip(n); }
  if (isRes(n) && exp) sub = ''; // its links are in the rows below
  if (isRoom(n)) right = `<span class="cnt">${count || ''}</span>`;
  return item(n.id, lv, exp, litIcon(n), name, sub, right, (isRoom(n) ? 'room' : '') + (linked.has(n.id) ? ' linked' : ''), first);
}

// ---- links in the tree ----
// Each link has a row below its input or output. The id of that row is 'ln:' and the id of the
// half of the link that is here, or for Philips Hue 'lh:', the resource and a number.

function linkRow(id) {
  const [k, a, i] = (id || '').split(':'), x = doc && (k === 'ln' || k === 'lh') ? doc.get(a) : null; if (!x) return null;
  if (k === 'lh') { const hue = hueEnds(x)[i]; return hue ? { n: x, hue } : null; }
  const n = x.up.tag === 'scenes' ? doc.get(doc.raw(x.up, 'scene_resource')) : x.up, l = n && doc.links(n).find(y => y.here === x);
  return l ? { n, l } : null;
}
const arrow = l => l.out ? '\u2192 ' : '\u2190 ';
const sceneOf = l => l.scene ? l.here.tag === 'scene_link' ? l.there : l.here : null; // has the value of the scene
function sceneText(l) {
  const v = sceneOf(l); if (!v) return '';
  return v.tag === 'scene_dimmer' ? `${Number(doc.attr(v, 'dimming_value')) || 0} %` : T(doc.attr(v, 'relay_value') === 'on' ? 'on' : 'off');
}
// linkSub tells of the links in the row of a resource that is closed: the first, and how many more.
function linkSub(n, from) {
  const l = doc.links(n).map(x => arrow(x) + place(x.other, from)), h = hueEnds(n).map(x => x.text);
  return [l, h].filter(x => x.length).map(x => esc(x[0]) + (x.length > 1 ? ` <b>+${x.length - 1}</b>` : '')).join(', ');
}
function linkRows(n, lv, first) {
  return doc.links(n).map(l => { const v = sceneText(l); return item('ln:' + l.here.id, lv, null, '', esc(arrow(l) + place(l.other, inside ? null : n)), '', (v && `<span class="ad">${esc(v)}</span>`) + L.chip(l.other), 'lk', first); }).join('')
    + hueEnds(n).map((h, i) => item(`lh:${n.id}:${i}`, lv, null, '', esc(h.text), '', '', 'lk', first)).join('');
}
const withLinks = n => [...doc.walk(n)].filter(x => isRes(x) && (doc.links(x).length || hueEnds(x).length));
// showLinks unfolds everything in n that has links, or folds it when it is open already.
function showLinks(n) {
  const list = withLinks(n), on = list.some(x => !isOpen(x));
  for (const x of list) { setOpen(x, on); if (on) for (let y = x.up; y && y !== n.up; y = y.up) if (y.id) setOpen(y, true); }
  draw();
}
function unlink(here) {
  const r = here && linkRow('ln:' + here.id); if (!r || inside && inner.isLocked(doc.get(inside))) return;
  const text = T('c_unlink', { a: place(r.n), b: place(r.l.other) });
  if (act(() => { doc.unlink(here); }, text) && sel === 'ln:' + here.id) sel = r.n.id;
}

// ---- opening ----

// openIt opens what a row stands for: a function block, the other end of a link, or the
// properties in a window. What has no such window gets the focus in its first field.
function openIt(id) {
  const n = doc.get(id), r = linkRow(id), h = hueNode(id);
  if (r) { if (r.hue) goHue(r.hue.id); else if (r.l.other) goEnd(r.l.other, endRow(r.l)); return; }
  if (!inside && n && isBlock(n)) { enter(id); return; }
  if (hasWindow(n) || h && h.kind !== 'top') { grow(id); return; }
  select(id); toField();
}
// toField puts the cursor in a field of the properties, and opens them for it.
function toField(q = '[data-f]') {
  if (small && !peek) { peek = true; paint(); }
  $1('.pe-prop ' + q)?.focus();
}
const hasWindow = n => isRes(n) || isProduct(n) || n?.tag === 'rs485_led_dimmer_channel';
function grow(id = sel) { sel = id; big = true; trail = []; paint(); $1('.pe-prop').focus(); }
function shrink() { document.activeElement?.blur?.(); big = false; trail = []; paint(); focusRow(side); rowOf(sel)?.scrollIntoView({ block: 'nearest' }); } // blur takes over what is in the field

// foldProps makes the properties a line at the bottom, or opens them again. The browser remembers it.
function foldProps() {
  small = !(small && !peek); peek = false;
  try { localStorage.setItem('pe_small', small ? '1' : '0'); } catch (e) { /* then only until the page is loaded again */ }
  paint(); $1('.pe-prop [data-act=small]')?.focus();
}

// goEnd goes to the other end of a link: to the row of that link there, if it is given. An open
// window goes along, and knows the way back.
const endRow = l => l.there ? 'ln:' + l.there.id : '';
function goEnd(o, row) {
  const keep = big && (hasWindow(o) || isBlock(o)); if (keep) trail.push(sel);
  select(!keep && linkRow(row) ? row : o.id, { reveal: true, focus: !keep, keep }); if (keep) $1('.pe-prop').focus();
}
function goHue(id) {
  const h = hueNode(id), keep = big; if (!h) return;
  if (keep) trail.push(sel);
  if (inside) goOut(false);
  query = ''; $1('.pe-q').value = ''; open.add('hue'); if (h.kind === 'p') open.add('hue:d:' + h.d.id);
  select(id, { s: 'p', focus: !keep, keep }); rowOf(id)?.scrollIntoView({ block: 'center' }); if (keep) $1('.pe-prop').focus();
}
function goPrev() { const id = trail.pop(); if (id && (doc.get(id) || linkRow(id))) select(id, { reveal: true, keep: true }); else if (hueNode(id || '')) select(id, { s: 'p', keep: true }); else paint(); $1('.pe-prop').focus(); }

function select(id, { reveal = false, focus = false, keep = false, s } = {}) {
  if (!keep) { big = false; trail = []; }
  if (sel !== id) peek = false;
  if (id) L.live.showLog = false;
  sel = id;
  const link = reveal && linkRow(id), n = link ? link.n : doc.get(id); sheet = !isRoom(n) && id !== 'hue';
  if (reveal && n) {
    const b = blockOf(doc, n), deep = b && n !== b && doc.up(n, x => x.tag === 'programs' || x.tag === 'internalsettings');
    if (inside && (b?.id !== inside || n === b)) goOut(false); else if (!inside && deep) enter(b.id, false);
  }
  if (s) side = s;
  if (reveal && n) {
    if (!isRoom(n)) side = sideOf(n);
    for (let x = link ? n : n.up; x; x = x.up) if (x.id) setOpen(x, true);
    if (query && !rowOf(id)) { query = ''; $1('.pe-q').value = ''; }
  }
  paint();
  const r = rowOf(id); if (reveal) r?.scrollIntoView({ block: 'center' });
  if (focus) r?.focus({ preventScroll: true });
}

// What is in a program is open from the start, everything else is closed.
const FROM_START = new Set(['inputs', 'outputs', 'settings', 'internalsettings', 'events', 'actions', 'program_sub', 'program_case', 'case_action', 'conditions']);
const isOpen = n => FROM_START.has(n.tag) ? !open.has('!' + n.id) : open.has(n.id);
function setOpen(n, on) { if (FROM_START.has(n.tag)) open[on ? 'delete' : 'add']('!' + n.id); else open[on ? 'add' : 'delete'](n.id); }
function toggle(id, on) { const n = doc.get(id); if (n) setOpen(n, on ?? !isOpen(n)); else open[on ?? !open.has(id) ? 'add' : 'delete'](id); draw(); }

// enter opens a function block, leave goes back to the rooms.
function enter(id, show = true) {
  if (show) { big = false; trail = []; }
  const b = doc.get(id), list = doc.kid(b, 'programs')?.kids || []; back0 = { side, query };
  inside = id; side = narrow1.matches ? 'g' : 'v'; query = ''; if (show) { sel = ''; sheet = false; } if (list.length <= 6) for (const p of list) open.add(p.id);
  frame(); if (show) { paint(); focusRow(side); }
}
function goOut(show = true) {
  const id = inside; inside = ''; side = back0?.side || 'b'; query = back0?.query || ''; frame();
  if (show) { sel = id; side = 'b'; for (let x = doc.get(id).up; x; x = x.up) if (x.id) setOpen(x, true); select(id, { focus: true }); rowOf(id)?.scrollIntoView({ block: 'center' }); }
}

// ---- Philips Hue in the tree ----------------------------------------------------
// The devices of the bridge are not in the project file. Connecting them opens the same
// dialogs as the Hue page.

const hueOn = () => !!hueData && hueData.paired;
function hueNode(id) {
  if (!hueOn() || !id.startsWith('hue')) return null;
  const [, kind, ...rest] = id.split(':'), key = rest.join(':');
  if (!kind) return { kind: 'top' };
  if (kind === 'd') { const d = hueData.devices.find(x => x.id === key); return d && { kind, d }; }
  if (kind === 'p') { const f = huePoint(key); return f && { kind, ...f }; }
  const l = hueData.lamps.find(x => x.id === key); return l && { kind, l };
}
// hueEnds lists what of the bridge is connected with a resource: { text, id } of its row.
const hueEnds = n => !hueOn() ? [] : [
  ...hueData.inputs.filter(x => x.to === id10(n)).flatMap(x => x.from.map(p => { const f = huePoint(p); return { text: '\u2190 Hue: ' + (f ? f.d.name : T('gone')), id: f ? 'hue:p:' + p : '' }; })),
  ...hueData.uses.filter(u => u.from === id10(n)).map(u => { const l = hueLamp(u.lamp); return { text: '\u2192 Hue: ' + (l ? hueLName(l) : T('gone')), id: l ? 'hue:l:' + u.lamp : '' }; })];

// hueDevPic goes by what a device can do.
const hueDevPic = d => { const has = k => d.points.some(p => p.kind === k), b = d.points.filter(p => p.kind === 'button').length; return has('motion') ? 'pir' : has('contact') ? 'contact' : has('turn') ? 'puck' : b > 1 ? 'remote8' : b ? 'push' : has('light') ? 'dusk' : has('temperature') ? 'temp' : 'relay'; };

function hueTree(q, first) {
  if (!hueOn()) return '';
  const out = [], fits = s => q.every(w => plain('hue ' + s).includes(w)), add = (id, lv, exp, name, sub, ic = 'hue', on = null, sensor) => out.push(item(id, lv, exp, on === null ? ic : L.hueGlow(id, svg(ic), on, sensor), esc(name), sub ? esc(sub) : '', '', lv === 1 ? 'room' : '', first));
  const isOpen = open.has('hue') || q.length > 0;
  if (isOpen) {
    for (const d of hueData.devices) if (d.points.length && fits(d.name + ' ' + d.room)) {
      add('hue:d:' + d.id, 2, open.has('hue:d:' + d.id), d.name, d.room, 'x:' + hueDevPic(d), d.points.some(p => p.on), true);
      if (open.has('hue:d:' + d.id)) for (const p of d.points) add('hue:p:' + p.id, 3, null, hueName(d, p), '', 'in', !!p.on, true);
    }
    for (const l of hueData.lamps) if (fits(hueLName(l) + ' ' + (l.room || ''))) add('hue:l:' + l.id, 2, null, hueLName(l), l.kind === 'lamp' || l.kind === 'plug' ? l.room : T('hue_group'), l.kind === 'plug' ? 'x:plug' : l.kind === 'lamp' ? 'x:lamp' : 'x:lamps', !!l.on);
  }
  if (!out.length && q.length) return '';
  const list = out.splice(0); add('hue', 1, isOpen, 'Philips Hue', '');
  return out.concat(list).join('');
}

// connectHue joins a Hue device with something in the project that is running.
async function connectHue(h, n) {
  if (!await known(n)) return;
  if (h.kind === 'p') hueOpen(id10(n), [...new Set([...(hueData.inputs.find(x => x.to === id10(n))?.from || []), h.p.id])]);
  else lampOpen({ id: 0, lamp: h.l.id, mode: isBlock(n) ? 'block' : n.tag === 'resource_scene' ? 'start' : isButton(n) ? 'button' : 'follow', from: id10(n) });
}
async function known(n) {
  if (!await hueLoadPts()) return false;
  if ([...huePts.inputs, ...huePts.sources, ...huePts.blocks].some(x => x.id === id10(n))) return true;
  say(T('hue_later'), 'warn'); return false;
}
const isButton = n => n.tag === 'dataline_input' || n.tag === 'airlink_input';
function fitsHue(h, n) {
  if (h.kind === 'p') return isBlock(doc.owner(n)) && doc.role(n) === 'in' && doc.kind(n) === ({ temperature: 'resource_temperature', light: 'resource_light' }[h.p.kind] || 'on');
  if (h.kind !== 'l') return false;
  return isBlock(n) || isButton(n) || n.tag === 'resource_scene' || isRes(n) && doc.role(n) === 'out' && ['on', 'level'].includes(doc.kind(n)) || isOut(n) || n.tag === 'airlink_relay';
}

// ---- properties ----------------------------------------------------------------

let fields = new Map(); // what a changed field does, by its key

const F = {
  text(k, label, v, set, { max = 120, hint = '', ph = '', list = '' } = {}) {
    fields.set(k, el => set(el.value.trim()));
    return wrap(k, label, `<input type="text" data-f="${k}" id="pe-${k}" maxlength="${max}" value="${escAttr(v || '')}" placeholder="${escAttr(ph)}"${list ? ` list="${list}"` : ''}>`, hint);
  },
  area(k, label, v, set) {
    fields.set(k, el => set(el.value));
    return wrap(k, label, `<textarea data-f="${k}" id="pe-${k}" rows="2" maxlength="2000">${esc(v || '')}</textarea>`);
  },
  num(k, label, v, set, { min, max, step = 1, unit = '', hint = '' } = {}) {
    fields.set(k, el => { const x = Number(el.value); if (el.value === '' || !Number.isFinite(x) || x < min || x > max) { say(T('range', { a: min, b: max }), 'err'); draw(); } else set(x); });
    return wrap(k, label, `<span class="pe-un"><input type="number" data-f="${k}" id="pe-${k}" value="${v}" min="${min}" max="${max}" step="${step}">${unit}</span>`, hint);
  },
  pick(k, label, v, opts, set, hint = '') { // opts: [value, text, disabled, group]
    fields.set(k, el => set(el.value)); let was = '';
    const group = g => { if ((g || '') === was) return ''; const s = (was ? '</optgroup>' : '') + (g ? `<optgroup label="${escAttr(g)}">` : ''); was = g || ''; return s; };
    return wrap(k, label, `<select data-f="${k}" id="pe-${k}">${opts.map(([x, name, off, g]) => `${group(g)}<option value="${escAttr(x)}"${x === v ? ' selected' : ''}${off ? ' disabled' : ''}>${esc(name)}</option>`).join('')}${group('')}</select>`, hint);
  },
  check(k, label, v, set) {
    fields.set(k, el => set(el.checked));
    return `<div class="pe-f pe-ck"><label><input type="checkbox" data-f="${k}"${v ? ' checked' : ''}><span>${esc(label)}</span></label></div>`;
  },
  // several numbers that are attributes of one element: [attribute, unit, largest, smallest]
  parts(k, label, n, list) {
    return wrap(k + list[0][0], label, `<span class="pe-parts">${list.map(([a, unit, max, min = 0]) => {
      fields.set(k + a, el => { const x = Number(el.value); if (el.value === '' || !Number.isInteger(x) || x < min || x > max) { say(T('range', { a: min, b: max }), 'err'); draw(); } else put(n, { [a]: String(x) }); });
      return `<span class="pe-un"><input type="number" data-f="${k + a}" id="pe-${k + a}" value="${Number(doc.attr(n, a)) || 0}" min="${min}" max="${max}" aria-label="${escAttr(label + ' ' + unit)}">${unit}</span>`;
    }).join('')}</span>`);
  },
};
const wrap = (k, label, html, hint) => `<div class="pe-f"><label for="pe-${k}">${esc(label)}</label><div>${html}${hint ? `<small>${esc(hint)}</small>` : ''}</div></div>`;
const put = (n, v) => act(() => { if (inside) setPart(doc, n, v); else doc.set(n, v); });
const attrText = (k, label, n, a, o) => F.text(k, label, doc.attr(n, a), v => put(n, { [a]: v || null }), o);

const DAYS = ['monday', 'tuesday', 'wednesday', 'thursday', 'friday', 'saturday', 'sunday'];
const UNITS = { h: ['hour', () => T('u_h'), 99], m: ['minute', () => 'min', 59], s: ['second', () => 's', 59], ms: ['millisecond', () => 'ms', 999] };
const enumOf = n => { const d = doc.get(doc.raw(n, 'typedef')); return d ? d.kids.filter(k => k.tag === 'enum_value') : []; };

// valueField edits the start value of a resource, whatever its type.
function valueField(n, label) {
  const k = 'v' + n.id, unit = u => UNITS[u].map(x => typeof x === 'function' ? x() : x);
  switch (n.tag) {
    case 'resource_timer': case 'resource_timertime': return F.parts(k, label, n, ['h', 'm', 's', 'ms'].map(unit));
    case 'resource_time': return F.parts(k, label, n, [['hour', T('u_h'), 23], unit('m'), unit('s')]);
    case 'resource_date': return F.parts(k, label, n, [['day', T('u_day'), 31, 1], ['month', T('u_month'), 12, 1], ['year', T('u_year'), 2099, 2000]]);
    case 'resource_weekday': return F.pick(k, label, doc.attr(n, 'inivalue'), DAYS.map((d, i) => [d, new Date(2024, 0, 1 + i).toLocaleDateString(locale(), { weekday: 'long' })]), v => put(n, { inivalue: v }));
    case 'resource_enum': return F.pick(k, label, doc.raw(n, 'inivalue'), enumOf(n).map(v => [v.id, doc.name(v)]), v => put(n, { inivalue: v }));
    case 'resource_counter': case 'resource_integer': return F.num(k, label, Number(doc.attr(n, 'inivalue')) || 0, v => put(n, { inivalue: String(Math.round(v)) }), { min: -2147483648, max: 2147483647 });
    case 'resource_light_level': return F.num(k, label, Number(doc.attr(n, 'inivalue')) || 0, v => put(n, { inivalue: String(Math.round(v)) }), { min: 0, max: 100, unit: '%' });
    case 'resource_temperature': case 'resource_humidity_level': case 'resource_light': {
      const [min, max, u] = { resource_temperature: [-50, 150, '\u00b0C'], resource_humidity_level: [0, 100, '%'], resource_light: [0, 200000, 'lux'] }[n.tag];
      return F.num(k, label, Number(doc.attr(n, 'inivalue')) || 0, v => put(n, { inivalue: v.toFixed(2) }), { min, max, unit: u, step: 'any' });
    }
  }
  if (doc.kind(n) !== 'on' || !doc.def(n.tag, 'inivalue')) return '';
  return F.pick(k, label, doc.attr(n, 'inivalue'), [['off', T('off')], ['on', T('on')]], v => put(n, { inivalue: v }));
}

function valueText(n) {
  const a = x => Number(doc.attr(n, x)) || 0, two = x => String(x).padStart(2, '0');
  switch (n.tag) {
    case 'resource_timer': case 'resource_timertime': return `${a('hour') ? a('hour') + ':' : ''}${a('hour') ? two(a('minute')) : a('minute')}:${two(a('second'))}${a('millisecond') ? '.' + String(a('millisecond')).padStart(3, '0') : ''}`;
    case 'resource_time': return `${two(a('hour'))}:${two(a('minute'))}${a('second') ? ':' + two(a('second')) : ''}`;
    case 'resource_date': return `${a('day')}/${a('month')}`;
    case 'resource_weekday': return new Date(2024, 0, 1 + DAYS.indexOf(doc.attr(n, 'inivalue'))).toLocaleDateString(locale(), { weekday: 'long' });
    case 'resource_enum': return doc.name(doc.get(doc.raw(n, 'inivalue')) || n);
    case 'resource_scene': return '';
  }
  const v = doc.attr(n, 'inivalue') ?? '';
  return v === 'on' ? T('on') : v === 'off' ? T('off') : v;
}

function props() {
  const el = $1('.pe-prop'), top = el.scrollTop; fields = new Map();
  const n = doc && (sel || inside) ? doc.get(sel || inside) : null, h = doc && sel && !n ? hueNode(sel) : null, k = doc && sel && !n && !h ? linkRow(sel) : null;
  const ib = (a, ic, key, more = '') => `<button class="sec pe-ib" data-act="${a}" title="${escAttr(T(key))}" aria-label="${escAttr(T(key))}"${more}>${svg(ic)}</button>`;
  const fold = small && !peek ? ib('small', 'up', 'unfold') : ib('small', 'down', 'fold');
  if (L.live.showLog && !big) { el.innerHTML = `<div class="pe-ph"><span class="pe-tt"><b>${T('live_log')}</b></span>${fold}${ib('livelog', 'close', 'close')}</div>${L.logBox()}`; el.dataset.for = ''; return; }
  if (!n && !h && !k) { el.innerHTML = doc ? `<div class="pe-ph"><span class="pe-tt pe-info">${T('pick_one')}</span>${fold}</div>` : ''; el.dataset.for = ''; return; }
  const head = (kind, title) => `<div class="pe-ph">${big && trail.length ? ib('prev', 'back', 'back', ' data-f="prev"') : ''}<span class="pe-tt"><small>${esc(kind)}</small><b>${esc(title)}</b></span>${n && isRes(n) ? L.controls(n) : ''}${big ? ib('undo', 'undo', 'undo', doc.done.length ? '' : ' disabled') + ib('redo', 'redo', 'redo', doc.undone.length ? '' : ' disabled') : ''}${h ? '' : ib('menu', 'more', 'actions', ' aria-haspopup="menu"')}${big ? '' : fold + ib('grow', 'grow', 'open_win')}${big || sel ? ib('unsel', 'close', 'close') : ''}</div>`;
  el.innerHTML = h ? hueProps(h, head) : k ? endProps(k, head) : isRoom(n) ? roomProps(n, head) : inside && n.id !== inside ? inner.props(n, head) : isBlock(n) ? blockProps(n, head) : isRes(n) ? resProps(n, head) : productProps(n, head);
  if (inside && inner.isLocked(doc.get(inside))) el.querySelectorAll('[data-f],[data-unlink],[data-act=linkto],[data-act=hueto]').forEach(f => { f.disabled = true; });
  if (el.dataset.for === sel) el.scrollTop = top; else { el.dataset.for = sel; el.scrollTop = 0; }
}

const col = (title, ...f) => { const s = f.join(''); return s ? `<div class="pe-col">${title ? `<h4>${esc(title)}</h4>` : ''}${s}</div>` : ''; };
const nameField = n => F.text('name', T('name'), doc.name(n), v => act(() => doc.rename(n, v)));
const note = n => F.area('note', T('note'), doc.attr(n, 'note'), v => put(n, { note: v || null }));

function roomProps(n, head) {
  return head(T('room'), nameOf(n)) + `<div class="pe-cols">${col('', nameField(n), note(n))}${col('', `<p class="pe-info">${T('room_has', { p: kids(n, 'p').length, b: kids(n, 'b').length })}</p>`,
    `<div class="actions"><button class="sec" data-act="addproduct">${T('add_product')}</button><button class="sec" data-act="addblock">${T('add_block')}</button></div>`)}</div>`;
}

function blockProps(n, head) {
  const settings = inside ? [] : (doc.kid(n, 'settings')?.kids || []).filter(isRes);
  const v = ['master_type', 'master_name'].map(a => doc.attr(n, a)).filter(Boolean)[0] || '';
  const about = [v && T('based_on', { n: v }), doc.attr(n, 'master_version') && T('version', { v: doc.attr(n, 'master_version') }), doc.attr(n, 'master_programmer'),
    T('programs', { n: doc.kid(n, 'programs')?.kids.length || 0 }), doc.attr(n, 'locked') === 'yes' && T('locked')].filter(Boolean).join(' \u00b7 ');
  return head(T('block'), nameOf(n)) + (inside ? '' : allLinks(n, 'b')) + `<div class="pe-cols">${col('', nameField(n), note(n), `<p class="pe-info">${esc(about)}</p>`, inside ? '' : `<div class="actions pe-adds"><button class="sec" data-act="enter">${T('open_block')}</button></div>`)}
    ${col(settings.length ? T('settings') : '', ...settings.map(s => valueField(s, nameOf(s)) + (doc.attr(s, 'note') ? `<p class="pe-hint">${esc(doc.attr(s, 'note'))}</p>` : '')))}</div>`;
}

let radios = null; // the wireless products that the controller knows
async function loadRadios() {
  radios = [];
  try { radios = ((await getJSON('api/wireless')).devices || []).sort((a, b) => a.last_seen < b.last_seen ? 1 : -1); draw(); } catch (e) { /* there is no radio */ }
}

function setSerial(n, v) {
  v = v.replace(/[\s:.-]/g, '').replace(/^_?0x/i, '').toLowerCase();
  if (!/^[0-9a-f]{0,12}$/.test(v)) { say(T('bad_serial'), 'err'); draw(); return; }
  const other = v && [...doc.walk()].find(x => x !== n && x.tag === 'product_airlink' && serial(x) === v.replace(/^0+/, ''));
  if (other) { say(T('serial_used', { n: place(other) }), 'err'); draw(); return; }
  put(n, { serialnumber: '_0x' + (v.replace(/^0+/, '') || '0') });
}

function dimmerFields(n) {
  const s = n.kids.find(k => k.tag === 'dimmer_settings'); if (!s) return '';
  const part = name => s.kids.find(k => k.tag === 'dimmer_setting_' + name);
  const f = (name, scale, unit) => {
    const x = part(name); if (!x) return '';
    const a = y => Number(doc.attr(x, y)) || 0;
    return F.num('d_' + name, T('d_' + name), a('value') / scale, v => put(x, { value: String(Math.round(v * scale)) }), { min: a('minimum') / scale, max: a('maximum') / scale, step: scale > 1 ? 0.1 : 1, unit });
  };
  const load = part('load_mode');
  return f('minimum_value', 1, '%') + f('maximum_value', 1, '%') + f('fade_rate_up', 1000, 's') + f('fade_rate_down', 1000, 's') + f('dimming_rate', 1000, 's')
    + (load ? F.pick('d_load', T('d_load'), doc.attr(load, 'value'), ['auto', 'rc', 'rl'].map(x => [x, T('load_' + x)]), v => put(load, { value: v })) : '');
}

function productProps(n, head) {
  const wire = n.tag === 'product_dataline', radio = n.tag === 'product_airlink', chan = n.tag === 'rs485_led_dimmer_channel';
  const main = [F.text('position', T('position'), doc.attr(n, 'position'), v => put(n, { position: v || null }), { ph: T('position_ph') }), nameField(n), note(n)];
  const tech = [];
  if (radio) {
    if (!radios) loadRadios();
    tech.push(F.text('serial', T('serial'), serial(n), v => setSerial(n, v), { max: 20, hint: T('serial_hint') }));
    const used = new Set([...doc.walk()].filter(x => x.tag === 'product_airlink').map(serial)), free = (radios || []).filter(r => !used.has(r.serial.toLowerCase().replace(/^0+/, '')));
    tech.push(`<div class="actions pe-adds"><button class="sec" data-act="findradio" data-f="findradio">${svg('radio')}${T('radio_find')}\u2026</button></div>`);
    if (free.length) tech.push(F.pick('serial2', T('serial_pick'), '', [['', T('choose')], ...free.map(r => [r.serial, `${r.serial} ${r.name || ''} (${T('channels', { n: r.channels })})`])], v => v && setSerial(n, v)));
  }
  if (n.tag === 'product_rs485_led_dimmer') tech.push(attrText('serial', T('serial'), n, 'serialnumber', { max: 20 }));
  if (chan) tech.push(attrText('chan', T('channel_id'), n, 'channel_id', { max: 8, hint: T('channel_hint') }));
  const wires = kids(n, 'p').filter(wired).map(r => addrField(r, nameOf(r)));
  const cable = wire ? [attrText('cabletype', T('cabletype'), n, 'cabletype'), attrText('cablenumber', T('cablenumber'), n, 'cablenumber')] : [];
  const docs = [attrText('tag', T('doc_tag'), n, 'documentation_tag'), ...(n.tag === 'product_rs485_led_dimmer' ? [] : [attrText('power', T('power_group'), n, 'power_group')])];
  return head(doc.name(n) || T('product'), nameOf(n)) + allLinks(n, 'p') + `<div class="pe-cols">${col('', ...main)}${col(wires.length ? T('terminals') : tech.length ? T('device') : '', ...wires, ...tech)}
    ${col(n.kids.some(k => k.tag === 'dimmer_settings') ? T('dimmer') : '', dimmerFields(n))}${col(T('papers'), ...cable, ...docs)}</div>`;
}
// allLinks has every input and output of a product or block with its links, before its
// properties. There is only room for that in the window.
function allLinks(n, s) {
  const list = big ? kids(n, s).map(r => linkProps(r, nameOf(r) + (addr(r) ? ` \u00b7 ${terminal(addr(r), isOut(r))}` : ''))).join('') : '';
  return list && `<h3 class="pe-h">${T('ends')}</h3><div class="pe-cols">${list}</div><h3 class="pe-h">${T('props')}</h3>`;
}

function addrField(n, label) {
  const out = isOut(n), at = addr(n), used = new Map();
  for (const x of doc.walk()) if (x !== n && x.tag === n.tag && addr(x)) used.set(addr(x), x);
  return F.pick('a' + n.id, label, String(at), [['0', T('no_addr')], ...Array.from({ length: 128 }, (_, i) => {
    const a = i + 1, u = used.get(a);
    return [String(a), `${terminal(a, out)}  (${a})${u ? ' \u2013 ' + place(u) : ''}`, u && out && a !== at];
  })], v => put(n, { address_dataline: v === '0' ? null : hex(Number(v)) }));
}

function resProps(n, head) {
  const block = isBlock(doc.owner(n)), main = [nameField(n), note(n)], tech = [];
  if (wired(n)) tech.push(addrField(n, T(isOut(n) ? 'output' : 'input')), attrText('colour', T('cable_colour'), n, 'cable_colour'));
  if (doc.attr(n, 'accessibility') !== 'read' && n.tag !== 'dataline_input') tech.push(valueField(n, T(doc.up(n, x => x.tag === 'settings') ? 'value' : 'start')));
  if (doc.def(n.tag, 'backup') && !/timer$/.test(n.tag) && doc.attr(n, 'accessibility') !== 'read')
    tech.push(F.check('backup', T('backup'), doc.attr(n, 'backup') === 'yes', v => put(n, { backup: v ? 'yes' : 'no' })));
  return head(T(kindName(n)), place(n)) + `<div class="pe-cols">${col('', ...main)}${col('', ...tech)}${linkProps(n)}${big && block ? inner.usedProps(n) : ''}</div>`;
}
const kindName = n => n.tag === 'resource_scene' ? 'scene' : { in: isThing(doc.owner(n)) && !isBlock(doc.owner(n)) ? 'output' : 'input', out: isBlock(doc.owner(n)) ? 'output' : 'input' }[doc.role(n)] || 'setting';

const goBtn = (o, row = '') => o ? `<button class="sec" data-go-id="${o.id}"${row && ` data-go-row="${row}"`} aria-label="${escAttr(T('goto_n', { n: place(o) }))}">${T('goto')}</button>` : '';
const goHueBtn = h => h.id ? `<button class="sec" data-go-hue="${escAttr(h.id)}">${T('goto')}</button>` : '';
// sceneFields are what a scene does with the output at the other end.
function sceneFields(l) {
  const v = sceneOf(l), k = l.here.id;
  if (v?.tag === 'scene_relay') return F.pick('s' + k, T('scene_value'), doc.attr(v, 'relay_value'), [['on', T('on')], ['off', T('off')]], x => put(v, { relay_value: x }));
  if (v?.tag === 'scene_dimmer') return F.num('s' + k, T('scene_value'), Number(doc.attr(v, 'dimming_value')) || 0, x => put(v, { dimming_value: String(Math.round(x)) }), { min: 0, max: 100, unit: '%' })
    + F.num('r' + k, T('ramp'), (Number(doc.attr(v, 'ramptime_ms')) || 0) / 1000, x => put(v, { ramptime_ms: String(Math.round(x * 1000)) }), { min: 0, max: 3600, step: 0.1, unit: 's' });
  return '';
}

function linkProps(n, title) {
  const list = doc.links(n), can = doc.role(n) !== null, hue = hueEnds(n);
  const now = title ? L.controls(n) : ''; // or it is in the heading
  if (!can && !list.length && !hue.length && !now) return '';
  const rows = list.map(l => `<li><div><span>${arrow(l)}${esc(place(l.other))}</span>${goBtn(l.other, endRow(l))}<button class="sec" data-unlink="${l.here.id}" aria-label="${escAttr(T('unlink') + ': ' + place(l.other))}">${T('unlink')}</button></div>${sceneFields(l)}</li>`).join('')
    + hue.map(h => `<li><div><span>${esc(h.text)}</span>${goHueBtn(h)}</div></li>`).join('');
  return `<div class="pe-col"><h4>${esc(title || T('links'))}</h4>${now}<ul class="pe-links">${rows || `<li class="pe-info">${T('no_links')}</li>`}</ul><div class="actions">${can ? `<button class="sec" data-act="linkto" data-res="${n.id}">${T('linkto')}</button>` : ''}${hueOn() && fitsHueAny(n) ? `<button class="sec" data-act="hueto" data-res="${n.id}">${T('hueto')}</button>` : ''}</div></div>`;
}

// endProps is for the row of a link: both of its ends.
function endProps({ n, l, hue }, head) {
  const end = (k, text, btn) => `<li><div><span><small>${T(k)}</small>${esc(text)}</span>${btn}</div></li>`, here = end(l ? l.out ? 'from' : 'to' : 'ends_here', place(n), goBtn(n));
  if (hue) return head(T('link'), `${nameOf(n)} ${hue.text}`) + `<div class="pe-cols"><div class="pe-col"><ul class="pe-links">${here}${end('ends_there', hue.text.slice(2), goHueBtn(hue))}</ul></div><div class="pe-col"><p class="pe-info">${T('hue_info')}</p></div></div>`;
  const there = end(l.out ? 'to' : 'from', place(l.other), goBtn(l.other, endRow(l))), [a, b] = l.out ? [n, l.other] : [l.other, n];
  return head(T('link'), `${nameOf(a)} \u2192 ${nameOf(b)}`) + `<div class="pe-cols"><div class="pe-col"><ul class="pe-links">${l.out ? here + there : there + here}</ul></div><div class="pe-col">${sceneFields(l)}<div class="actions"><button class="sec" data-unlink="${l.here.id}">${T('unlink_1')}</button></div></div></div>`;
}
const fitsHueAny = n => ['motion', 'temperature', 'light'].some(k => fitsHue({ kind: 'p', p: { kind: k } }, n));

function hueProps(h, head) {
  if (h.kind === 'top') return head('Philips Hue', hueData.name || 'Hue Bridge') + `<p class="pe-info">${T('hue_info')}</p><div class="actions"><button class="sec" data-go="hue">${T('hue_page')}</button></div>`;
  if (h.kind === 'd') return head('Philips Hue', h.d.name) + `<p class="pe-info">${esc([h.d.product, h.d.room].filter(Boolean).join(' \u00b7 '))}</p><p class="pe-info">${T('hue_drag')}</p>`;
  const to = h.kind === 'p' ? hueData.inputs.filter(x => x.from.includes(h.p.id)).map(x => x.to) : hueData.uses.filter(u => u.lamp === h.l.id).map(u => u.from);
  const names = to.map(i => [...doc.ids.values()].find(x => id10(x) === i)).map(x => `<li><div><span>${esc(place(x))}</span>${x ? `${goBtn(x, `lh:${x.id}:${hueEnds(x).findIndex(y => y.id === sel)}`)}` : ''}</div></li>`).join('');
  return head('Philips Hue', h.kind === 'p' ? `${h.d.name} \u00b7 ${hueName(h.d, h.p)}` : hueLName(h.l))
    + `<div class="pe-cols"><div class="pe-col"><h4>${T('links')}</h4><ul class="pe-links">${names || `<li class="pe-info">${T('no_links')}</li>`}</ul><div class="actions"><button class="sec" data-act="hueconnect">${T('connect')}</button></div></div><div class="pe-col"><p class="pe-info">${T('hue_info')}</p></div></div>`;
}

// ---- the library ----------------------------------------------------------------

async function loadMine() {
  lib.mine = lib.mine || [];
  try { lib.mine = await getJSON('api/blocks'); } catch (e) { say(T('load_fail') + errText(e), 'err'); }
  draw();
}

// used lists the different function blocks of the project, the first of each kind.
function used() {
  const seen = new Map();
  for (const r of doc.rooms()) for (const b of kids(r, 'b')) {
    const k = [doc.attr(b, 'master_type'), doc.attr(b, 'master_name'), doc.attr(b, 'master_version')].join('|');
    const key = k === '||' ? doc.name(b) : k; if (!seen.has(key)) seen.set(key, b);
  }
  return [...seen.values()];
}

// entries of the library: { key, group, name, sub, add(room, at) }
function entries() {
  if (lib.tab === 'products') return PRODUCTS.map((p, i) => ({ key: 'p' + i, group: pick(GROUPS.find(g => g[0] === p.group).slice(1)), name: pick(p.name), ic: picture(p.set.product_identifier, p.set.icon, p.tag === 'product_airlink'), add: (room, at) => doc.addProduct(room, p, pick, {}, at) }));
  const none = { key: 'new', group: 'IHCore', name: T('empty_block'), sub: T('empty_block_sub'), add: inner.newBlock };
  const own = Object.keys(BLOCK_GROUPS).flatMap(g => BLOCKS.filter(b => b.group === g)).map((b, i) => ({ key: 'o' + i, group: 'IHCore: ' + pick(BLOCK_GROUPS[b.group]), name: pick(b.name), sub: pick(b.note), add: (room, at) => doc.addBlock(room, b, pick, at) }));
  const mine = (lib.mine || []).map(b => ({ key: 'm' + b.id, id: b.id, group: b.folder ? `${T('imported')}: ${b.folder}` : T('imported'), name: b.name + (b.version ? ` (${b.version})` : ''), sub: b.note,
    add: async (room, at) => { const r = await fetch('api/blocks/file?id=' + encodeURIComponent(b.id)); if (!r.ok) throw new Error(await r.text()); return doc.insert(room, Vis.fromBytes(await r.arrayBuffer()).text(), { at }); } }));
  const here = used().map(b => ({ key: 'u' + b.id, group: T('from_project'), name: nameOf(b), sub: place(b), add: (room, at) => doc.insert(room, doc.clip(b), { copy: true, at }) }));
  return [none, ...own, ...mine, ...here];
}

const target = () => { const n = sel && (doc.get(sel) || linkRow(sel)?.n); return n ? doc.room(n) : null; };

function library() {
  const el = $1('.pe-lib');
  if (!doc || inside || !lib.shown && side !== 'l') { el.innerHTML = ''; el._h = ''; return; }
  if (lib.tab === 'blocks' && !lib.mine) loadMine();
  if (!el.querySelector('.pe-lq') || el._l !== LANG) {
    el._l = LANG; el._h = '';
    el.innerHTML = `<div class="pe-seg" role="tablist"><button role="tab" data-lib="products">${T('products')}</button><button role="tab" data-lib="blocks">${T('blocks')}</button></div>
      <input type="text" class="pe-lq" placeholder="${escAttr(T('search_lib'))}" aria-label="${escAttr(T('search_lib'))}" value="${escAttr(lib.q)}"><p class="pe-info pe-to"></p><div class="pe-ll"></div>
      <div class="pe-imp"><button class="sec" data-act="import">${T('import')}</button><input type="file" class="pe-files" accept=".ifb" multiple hidden><input type="file" class="pe-folder" webkitdirectory hidden></div>`;
  }
  el.querySelectorAll('[data-lib]').forEach(b => b.setAttribute('aria-selected', b.dataset.lib === lib.tab));
  el.querySelector('.pe-imp').hidden = lib.tab !== 'blocks';
  const room = target();
  el.querySelector('.pe-to').textContent = room ? T('adds_to', { r: nameOf(room) }) : T('adds_ask');
  const q = words(lib.q), groups = new Map();
  for (const e of entries()) if (q.every(w => plain(e.name + ' ' + e.group + ' ' + (e.sub || '')).includes(w))) { if (!groups.has(e.group)) groups.set(e.group, []); groups.get(e.group).push(e); }
  const html = [...groups].map(([g, list]) => `<details data-g="${escAttr(g)}"${q.length || lib.open.has(g) || g === 'IHCore' && !lib.open.has('-IHCore') ? ' open' : ''}><summary>${esc(g)} <span class="cnt">${list.length}</span></summary>${list.map(e =>
    `<div class="pe-li"><button data-add="${escAttr(e.key)}"${fine.matches ? ' draggable="true"' : ''}>${e.ic ? svg(e.ic) : ''}<span><b>${esc(e.name)}</b>${e.sub ? `<small>${esc(e.sub)}</small>` : ''}</span></button>${e.id ? `<button class="sec pe-ib" data-forget="${escAttr(e.id)}" title="${escAttr(T('forget'))}" aria-label="${escAttr(T('forget') + ': ' + e.name)}">${svg('close')}</button>` : ''}</div>`).join('')}</details>`).join('')
    || `<p class="pe-empty">${T('nothing')}</p>`;
  if (el._h !== html) { el._h = html; const l = el.querySelector('.pe-ll'), top = l.scrollTop; l.innerHTML = html; l.scrollTop = top; }
}

async function add(entry, room = target(), at) {
  room = room || await pickRoom(T('add_where', { n: entry.name })); if (!room) return;
  try {
    const n = await entry.add(room, at); if (!n) return;
    if (entry.key === 'new') { select(n.id, { reveal: true }); enter(n.id); return; }
    open.add(room.id); open.add(n.id);
    select(n.id, { reveal: true }); say(T('added', { n: nameOf(n), r: nameOf(room) }), 'ok');
    if (isProduct(n) && fine.matches && !small) toField('[data-f=position]');
  } catch (e) { draw(); say(errText(e), 'err'); }
}

async function importFiles(files) {
  const list = [...files].filter(f => /\.ifb$/i.test(f.name)), bad = []; let n = 0;
  if (!list.length) { say(T('imp_none'), 'warn'); return; }
  for (const f of list) {
    say(T('importing', { n: ++n, m: list.length }));
    const path = (f.webkitRelativePath || f.name).split('/'), name = (path.length > 2 ? path.slice(1) : path).join('/');
    try { const r = await fetch('api/blocks?name=' + encodeURIComponent(name), { method: 'POST', body: f }); if (!r.ok) throw new Error(await r.text()); } catch (e) { bad.push(f.name + ': ' + errText(e)); }
  }
  await loadMine();
  say(T('imported_n', { n: list.length - bad.length }) + (bad.length ? ' ' + T('imp_bad', { n: bad.length }) + ' ' + bad.slice(0, 3).join('; ') : ''), bad.length ? 'err' : 'ok');
}

// ---- dialogs ---------------------------------------------------------------------

// ask shows a dialog and gives the value of the button that closed it, '' for none. ready
// gets the dialog and what closes it with a value.
function ask(title, html, buttons, ready) {
  return new Promise(done => {
    const d = document.createElement('dialog'), end = v => { d.close(); d.remove(); done(v === 'no' ? '' : v); }; d.className = 'pe-dlg'; d.setAttribute('aria-label', title);
    d.innerHTML = `<h2>${esc(title)}</h2><div class="pe-db">${html}</div><div class="actions">${buttons.map(([v, text, cls]) => `<button value="${v}" class="${cls || ''}">${esc(text)}</button>`).join('')}</div>`;
    document.body.appendChild(d);
    d.addEventListener('click', e => { const b = e.target.closest('.actions button[value]'); if (b) end(b.value); });
    d.addEventListener('close', () => { if (d.isConnected) end(''); }); // the Esc key
    d.showModal(); ready?.(d, end);
  });
}

async function askText(title, value, ok) {
  let v = value;
  const r = await ask(title, `<input type="text" maxlength="120" value="${escAttr(value)}" aria-label="${escAttr(title)}">`, [['yes', ok], ['no', T('cancel'), 'sec']], (d, end) => {
    const i = d.querySelector('input'); i.select();
    i.oninput = () => { v = i.value; }; i.onkeydown = e => { if (e.key === 'Enter') { e.preventDefault(); end('yes'); } };
  });
  return r ? v.trim() : '';
}

// choose lets the user pick one of a list: { value, name, sub, group }.
function choose(title, list) {
  let res = null;
  return ask(title, `<input type="text" placeholder="${escAttr(T('search'))}" aria-label="${escAttr(T('search'))}"><div class="pe-choice"></div>`, [['no', T('cancel'), 'sec']], (d, end) => {
    const q = d.querySelector('input'), box2 = d.querySelector('.pe-choice'), all = list.map(x => plain([x.group, x.name, x.sub].join(' ')));
    const show = () => {
      const w = words(q.value); let g = null, n = 0;
      box2.innerHTML = list.map((x, i) => { if (!w.every(y => all[i].includes(y)) || ++n > 400) return ''; const h = x.group !== g && x.group ? `<div class="pe-part">${esc(x.group)}</div>` : ''; g = x.group;
        return h + `<button data-i="${i}"><b>${esc(x.name)}</b>${x.sub ? `<small>${esc(x.sub)}</small>` : ''}</button>`; }).join('') || `<p class="pe-empty">${T('nothing')}</p>`;
    };
    q.oninput = show; show(); q.focus();
    d.addEventListener('keydown', e => {
      const b = [...box2.querySelectorAll('button')], i = b.indexOf(document.activeElement);
      if (e.key === 'ArrowDown') { e.preventDefault(); (b[i + 1] || b[0])?.focus(); }
      if (e.key === 'ArrowUp') { e.preventDefault(); (i > 0 ? b[i - 1] : q).focus(); }
      if (e.key === 'Enter' && document.activeElement === q && b.length) { e.preventDefault(); b[0].click(); }
    });
    box2.addEventListener('click', e => { const b = e.target.closest('[data-i]'); if (b) { res = list[b.dataset.i].value; end('yes'); } });
  }).then(r => r ? res : null);
}

const pickRoom = (title, not) => !doc.rooms().length ? newRoom() /* the first one */ : choose(title, doc.rooms().filter(r => r !== not).map(r => ({ value: r, name: nameOf(r) })));

// ---- what can be done with an element ----------------------------------------------

async function connect(a, b) {
  const pair = doc.canLink(a, b); if (!pair) { say(T('e_link'), 'err'); return; }
  let v;
  if (doc.role(pair[0]) === 'scene' && doc.scenesOf(pair[1])) {
    const dim = pair[1].tag === 'airlink_dimming'; let x = dim ? '100' : 'on';
    const r = await ask(T('scene_q', { s: nameOf(pair[0]), o: place(pair[1]) }), dim ? `<label class="pe-un"><input type="number" min="0" max="100" value="100" aria-label="%">%</label>`
      : `<select aria-label="${escAttr(T('scene_value'))}"><option value="on">${T('on')}</option><option value="off">${T('off')}</option></select>`, [['yes', T('connect')], ['no', T('cancel'), 'sec']],
    (d, end) => { const i = d.querySelector('input,select'); i.focus(); i.oninput = () => { x = i.value; }; i.onkeydown = e => { if (e.key === 'Enter') { e.preventDefault(); end('yes'); } }; });
    if (!r) return;
    v = dim ? Math.min(100, Math.max(0, Math.round(Number(x) || 0))) : x === 'on';
  }
  if (act(() => { doc.link(pair[0], pair[1], v); }, T('linked', { a: place(pair[0]), b: place(pair[1]) })))
    for (const x of pair) if (doc.links(x).length > 1) setOpen(x, true); // or the new one is only a number
}

async function linkTo(n) {
  const here = doc.room(n), list = [];
  const rooms = doc.rooms(); for (const r of [here, ...rooms.filter(x => x !== here)]) for (const x of doc.walk(r))
    if (isRes(x) && doc.canLink(n, x)) list.push({ value: x, group: nameOf(r), name: `${nameOf(doc.owner(x))} \u00b7 ${nameOf(x)}`, sub: [addr(x) ? terminal(addr(x), isOut(x)) : '', doc.links(x).length ? T('has_links', { n: doc.links(x).length }) : ''].filter(Boolean).join(' \u00b7 ') });
  if (!list.length) { say(T('link_none'), 'warn'); return; }
  const to = await choose(T('link_title', { n: nameOf(n) }), list);
  if (to) await connect(n, to);
}

async function remove(n) {
  const gone = doc.affected(n), p = isRoom(n) ? kids(n, 'p').length : 0, b = isRoom(n) ? kids(n, 'b').length : 0;
  const hue = hueOn() ? [...doc.walk(n)].filter(x => x.id && hueEnds(x).length).length : 0;
  if (gone.length || p + b || hue) {
    const ends = gone.map(l => place(doc.up(l, x => isRes(x)) || doc.get(doc.raw(l.up, 'scene_resource'))));
    const r = await ask(T('del_title', { n: nameOf(n) }), `${p + b ? `<p>${T('del_room', { p, b })}</p>` : ''}${gone.length ? `<p>${T(gone.length === 1 ? 'del_link' : 'del_links', { n: gone.length })}</p><ul>${[...new Set(ends)].slice(0, 8).map(x => `<li>${esc(x)}</li>`).join('')}${ends.length > 8 ? '<li>\u2026</li>' : ''}</ul>` : ''}${hue ? `<p>${T('del_hue')}</p>` : ''}`,
      [['yes', T('delete'), 'danger'], ['no', T('cancel'), 'sec']]);
    if (!r) return;
  }
  const s = sideOf(n), up = isRes(n) ? doc.owner(n) : n.up, name = nameOf(n);
  if (act(() => { doc.remove(n); }, T('deleted', { n: name }))) { big = false; trail = []; sel = isRoom(up) || isThing(up) ? up.id : ''; paint(); focusRow(s); }
}

function duplicate(n) {
  const r = act(() => doc.insert(n.up, doc.clip(n), { copy: true, name: nameOf(n) + ' 2', at: n.up.kids.indexOf(n) + 1 }));
  if (r) { select(r.id, { reveal: true, focus: true }); if (isProduct(r)) say(T('copy_empty'), 'ok'); }
}
function copy(n) { copied = { text: doc.clip(n), name: nameOf(n) }; say(T('copied', { n: nameOf(n) }), 'ok'); }
async function paste(room) {
  if (!copied) return;
  room = room || await pickRoom(T('add_where', { n: copied.name })); if (!room) return;
  const r = act(() => doc.insert(room, copied.text, { copy: true })); if (r) { select(r.id, { reveal: true, focus: true }); say(T('copy_empty'), 'ok'); }
}
async function moveTo(n) { const r = await pickRoom(T('move_title', { n: nameOf(n) }), n.up); if (r && act(() => { doc.move(n, r); }, T('moved', { n: nameOf(n), r: nameOf(r) }))) select(n.id, { reveal: true, focus: true }); }
async function newRoom(after) {
  const name = await askText(T('new_room'), '', T('add')); if (!name) return;
  const g = after?.up, r = act(() => doc.addRoom(name, g ? g.kids.indexOf(after) + 1 : undefined)); if (r) { open.add(r.id); select(r.id, { reveal: true, focus: true }); }
  return r;
}
function shift(n, by) {
  const same = n.up.kids.filter(k => isRoom(n) ? isRoom(k) : isBlock(k) === isBlock(n) && isThing(k)), other = same[same.indexOf(n) + by];
  if (other) act(() => { doc.move(n, n.up, n.up.kids.indexOf(other) + (by > 0 ? 1 : 0)); });
}

// startRename turns the name in the tree into a field.
function startRename(n) {
  if (big) { const f = $1('.pe-prop [data-f=position],.pe-prop [data-f=name]'); f?.focus(); f?.select(); return; }
  const r = rowOf(n.id); if (!r) return;
  const s = side, el = r.querySelector('.nm'), i = document.createElement('input'), old = isRes(n) || !isProduct(n) ? doc.name(n) : doc.title(n);
  i.type = 'text'; i.className = 'pe-rn'; i.value = old; i.maxLength = 120; i.setAttribute('aria-label', T('rename')); r.draggable = false; el.replaceWith(i); i.focus(); i.select();
  let done = false;
  const end = ok => {
    if (done) return; done = true; const v = i.value.trim();
    if (ok && v !== old) act(() => { if (isProduct(n)) doc.set(n, { position: v || null }, { op: 'rename', id: n.id, name: old, to: v }); else doc.rename(n, v); });
    paint(); focusRow(s);
  };
  i.onblur = () => end(true);
  i.onkeydown = e => { e.stopPropagation(); if (e.key === 'Enter') { e.preventDefault(); end(true); } if (e.key === 'Escape') { e.preventDefault(); end(false); } };
}

// menuFor lists what fits an element: [text, what to do, key, danger], null for a line.
function menuFor(id) {
  const h = hueNode(id), n = doc.get(id);
  if (h) return [h.kind === 'p' || h.kind === 'l' ? [T('connect'), hueConnect] : [T('hue_page'), () => goTo('hue')]];
  const k = linkRow(id);
  if (k) {
    const to = k.hue ? k.hue.id && [k.hue.text.slice(2), () => goHue(k.hue.id)] : k.l.other && [place(k.l.other, inside ? null : k.n), () => goEnd(k.l.other, endRow(k.l))];
    return [...(to ? [[T('goto_n', { n: to[0] }), to[1], 'Enter']] : []), ...(k.hue || inside && inner.isLocked(doc.get(inside)) ? [] : [null, [T('unlink_1'), () => unlink(k.l.here), 'Del', true]])];
  }
  const now = n && isRes(n) ? L.menu(n) : []; if (now.length) now.push(null);
  const own = !big && hasWindow(n) ? [[T('open'), () => grow(id), 'Enter'], null] : [];
  if (inside) return [...now, ...own, ...inner.menu(n)].map(i => i && i[1] === 'rename' ? [i[0], () => startRename(n), i[2]] : i);
  if (!n) return [[T('new_room'), () => newRoom()]];
  const m = [];
  if (isRoom(n)) {
    m.push([T('add_product'), () => toLibrary('products')], [T('add_block'), () => toLibrary('blocks')], [T('radio_add') + '\u2026', () => tools.findRadio(n)], [T('new_block'), () => add(entries().find(e => e.key === 'new') || { key: 'new', add: inner.newBlock }, n)], [T('new_room'), () => newRoom(n)], null, [T('rename'), () => startRename(n), 'F2']);
    if (narrow1.matches) m.push([T('props'), () => { sheet = true; draw(); }]);
    if (copied) m.push([T('paste_n', { n: copied.name }), () => paste(n), 'Ctrl+V']);
    m.push([T('up'), () => shift(n, -1)], [T('down'), () => shift(n, 1)]);
    if (withLinks(n).length) m.push([T('show_links'), () => showLinks(n)]);
  } else if (isThing(n)) {
    if (isBlock(n)) m.push([T('open_block'), () => enter(n.id), 'Enter'], null); else m.push(...own);
    if (!big && withLinks(n).length) m.push([T('show_links'), () => showLinks(n)], null);
    if (n.tag === 'product_airlink') m.push([T('radio_find') + '\u2026', () => tools.findRadio(n)], null);
    m.push([T('rename'), () => startRename(n), 'F2'], [T('copy'), () => copy(n), 'Ctrl+C'], [T('duplicate'), () => duplicate(n), 'Ctrl+D']);
    if (copied) m.push([T('paste_n', { n: copied.name }), () => paste(n.up), 'Ctrl+V']);
    m.push([T('moveto'), () => moveTo(n)], [T('up'), () => shift(n, -1)], [T('down'), () => shift(n, 1)]);
    if (isBlock(n)) m.push(null, [T('save_ifb'), () => { const f = ifb(n); saveFile(f.bytes, f.name); }], [T('to_library'), () => intoLibrary(n)], inner.isLocked(n) ? [T('unlock') + '\u2026', () => inner.setLock(n, false)] : [T('lock'), () => inner.setLock(n, true)]);
  } else {
    const l = isRes(n) ? doc.links(n) : []; let some = false;
    if (isRes(n) && doc.role(n)) m.push([T('linkto'), () => linkTo(n)]);
    if (isRes(n) && hueOn() && fitsHueAny(n)) m.push([T('hueto'), () => hueTo1(n)]);
    for (const x of l.slice(0, 6)) if (x.other) m.push([T('goto_n', { n: place(x.other, n) }), () => goEnd(x.other, endRow(x))]);
    if (l.length === 1) m.push([T('unlink_1'), () => act(() => { doc.unlink(l[0].here); })]);
    if (l.length > 1) m.push([T('unlink_all', { n: l.length }), () => act(() => { doc.tx({ op: 'unlinkall', id: n.id }, () => { for (const x of l) doc.unlink(x.here); }); })]);
    some = m.length > 0; if (some) m.push(null);
    m.push([T('rename'), () => startRename(n), 'F2']);
    return [...now, ...own, ...m];
  }
  m.push(null, [T('delete'), () => remove(n), 'Del', true]);
  return m;
}

const hueConnect = () => { const h = hueNode(sel); if (h?.kind === 'p') hueOpen(null, [h.p.id]); if (h?.kind === 'l') lampOpen({ id: 0, lamp: h.l.id, mode: 'follow', from: 0 }); };
async function hueTo1(n) { if (await known(n)) hueOpen(id10(n), hueData.inputs.find(x => x.to === id10(n))?.from || []); }

function toLibrary(tab) {
  lib.tab = tab; lib.shown = true; if (narrow1.matches) side = 'l'; paint();
  $1('.pe-lq')?.focus();
}
const narrow1 = matchMedia('(max-width:860px)');

// ---- the menu on an element -----------------------------------------------------------

let menuEl = null, menuBack = null, menuAt = [];
const scrolled = () => [...box.querySelectorAll('.pe-tree')].map(e => e.scrollTop);
function closeMenu(back) { if (!menuEl) return; menuEl.remove(); menuEl = null; if (!back) return; if (menuBack?.isConnected) menuBack.focus({ preventScroll: true }); else focusRow(side); }
function openMenu1(list, x, y, back) {
  closeMenu(); if (!list.length) return; menuBack = back;
  const m = menuEl = document.createElement('div'); m.className = 'pe-menu'; m.setAttribute('role', 'menu');
  m.innerHTML = list.map((i, k) => i ? `<button role="menuitem" tabindex="-1" data-i="${k}"${i[3] ? ' class="danger"' : ''}><span>${esc(i[0])}</span>${i[2] && fine.matches ? `<kbd>${i[2]}</kbd>` : ''}</button>` : '<hr>').join('');
  document.body.appendChild(m);
  const r = m.getBoundingClientRect();
  m.style.left = Math.max(6, Math.min(x, innerWidth - r.width - 6)) + 'px'; m.style.top = Math.max(6, Math.min(y, innerHeight - r.height - 6)) + 'px';
  const b = [...m.querySelectorAll('button')]; b[0]?.focus();
  menuAt = scrolled();
  m.addEventListener('click', e => { const i = e.target.closest('[data-i]'); if (i) { const f = list[i.dataset.i][1]; closeMenu(true); f(); } });
  m.addEventListener('keydown', e => {
    const at = b.indexOf(document.activeElement), to = { ArrowDown: (at + 1) % b.length, ArrowUp: (at - 1 + b.length) % b.length, Home: 0, End: b.length - 1 }[e.key];
    if (to !== undefined) { e.preventDefault(); b[to].focus(); }
    if (e.key === 'Escape' || e.key === 'Tab') { e.preventDefault(); closeMenu(true); }
    e.stopPropagation();
  });
}
function rowMenu(r, x, y) {
  const s = r.closest('[data-tree]').dataset.tree; select(r.dataset.id, { s });
  const now = rowOf(sel, s), b = now.getBoundingClientRect();
  openMenu1(menuFor(sel), x ?? b.left + 40, y ?? b.bottom, now);
}

// ---- drag and drop ----------------------------------------------------------------------

let drag = null, dragOpen = 0, dragAt = ''; // drag: { n } an element, { entry } of the library, { hue }

function markDrag() {
  if (!drag) return;
  $1('.pe').classList.add('dragging');
  box.querySelectorAll('.pe-tree [role=treeitem]').forEach(r => { const n = doc.get(r.dataset.id); r.classList.toggle('can', !!n && fits(n)); });
}
// fits reports whether the thing that is being dragged can be dropped right on n.
function fits(n) {
  if (inside) return !!inner.spot(drag.n, n, false);
  if (drag.hue) return fitsHue(drag.hue, n);
  if (drag.n && isRes(drag.n)) return isRes(n) && !!doc.canLink(drag.n, n);
  if (drag.n && isRoom(drag.n)) return isRoom(n) && n !== drag.n;
  return isRoom(n);
}
// spot tells what dropping here would do, or null.
function spot(r, y) {
  const n = r && doc.get(r.dataset.id); if (!n) return null;
  if (inside) return inner.spot(drag.n, n, low(r, y));
  if (fits(n)) return isRoom(n) && drag.n && isRoom(drag.n) ? { room: n.up, near: n, after: low(r, y) } : isRoom(n) ? { room: n } : { on: n };
  if (drag.hue || drag.n && isRes(drag.n)) { // on a closed product or block: the user picks what in it
    const o = isThing(n) ? n : null, list = o ? [...doc.walk(o)].filter(x => isRes(x) && fits(x)) : [];
    return list.length ? { some: list } : null;
  }
  if (drag.n && isRoom(drag.n)) return null;
  const o = isRes(n) || !isThing(n) ? doc.owner(n) : n; if (!o || o === drag.n) return null;
  return { room: o.up, near: o, after: low(r, y) };
}
const low = (r, y) => { const b = r.getBoundingClientRect(); return y > b.top + b.height / 2; };
const atOf = p => p.near ? p.room.kids.indexOf(p.near) + (p.after ? 1 : 0) : undefined;

function clearDrop() { box.querySelectorAll('.drop,.before,.after').forEach(x => x.classList.remove('drop', 'before', 'after')); }
function endDrag() { drag = null; clearTimeout(dragOpen); clearDrop(); $1('.pe').classList.remove('dragging'); box.querySelectorAll('.can').forEach(x => x.classList.remove('can')); }

async function drop(p, d) {
  if (p.in) { inner.drop(p, d.n); return; }
  if (p.some) { const x = p.some.length === 1 ? p.some[0] : await choose(T('which'), p.some.map(v => ({ value: v, name: nameOf(v), sub: T(kindName(v)) }))); if (!x) return; p = { on: x }; }
  if (p.on) { if (d.hue) connectHue(d.hue, p.on); else await connect(d.n, p.on); return; }
  if (d.entry) { add(d.entry, p.room, atOf(p)); return; }
  act(() => { doc.move(d.n, p.room, atOf(p)); }); open.add(p.room.id); select(d.n.id, { reveal: true });
}

// ---- saving ---------------------------------------------------------------------------------

function describe(c) {
  const n = i => esc(place(doc.get(i))), q = s => `\u201c${esc(s || T('unnamed'))}\u201d`;
  switch (c.op) {
    case 'rename': return T('c_rename', { a: q(c.name), b: q(c.to) });
    case 'add': return T('c_add', { a: q(c.name) });
    case 'remove': return T('c_remove', { a: q(c.name) });
    case 'move': return T('c_move', { a: q(c.name) });
    case 'link': return T('c_link', { a: n(c.a), b: n(c.b) });
    case 'unlink': return T('c_unlink', { a: n(c.a), b: n(c.b) });
    case 'unlinkall': return T('c_unlinkall', { a: n(c.id) });
    case 'details': return T('c_details');
    case 'prog': return T('c_prog', { a: q(c.name), b: n(c.in) });
  }
  if (c.name) return T('c_set', { a: q(c.name) });
  const x = doc.get(c.id), r = x && (isRes(x) || isRoom(x) || isThing(x) ? x : doc.up(x, y => isRes(y) || isThing(y)));
  return T('c_set', { a: esc(place(r)) });
}

// worth leaves out what was done inside something that is new itself.
function worth(list) {
  const fresh = new Set(list.filter(c => c.op === 'add').map(c => c.id));
  return list.filter(c => {
    if (!c.id || c.op === 'remove') return true;
    for (let x = doc.get(c.id), y = c.op === 'add' ? x?.up : x; y; y = y.up) if (fresh.has(y.id)) return false;
    return true;
  });
}

async function save() {
  if (!unsaved()) return;
  document.activeElement?.blur?.(); // takes over what is in the field
  if (![...doc.walk()].some(isRes)) { say(T('save_nothing'), 'err'); return; }
  const list = doc.changes(), lines = [...new Set(worth(list || []).map(describe))];
  const ok = await ask(T('save_title'), (list ? `<ul class="pe-changes">${lines.map(l => `<li>${l}</li>`).join('')}</ul>` : `<p>${T(doc.fresh ? 'save_fresh' : 'changes_unknown')}</p>`) + `<p class="pe-info">${T('save_note')}</p>`, [['yes', T('save')], ['no', T('cancel'), 'sec']]);
  if (ok) await send(rev);
}

// pack compresses the project here: the controller would take seconds for that.
async function pack(bytes) {
  return self.CompressionStream ? new Response(new Blob([bytes]).stream().pipeThrough(new CompressionStream('gzip'))).arrayBuffer() : bytes;
}

async function send(base) {
  const b = $1('[data-act=save]'); b.disabled = true; say(T('saving'));
  try {
    const at = doc.done.length, body = await pack(doc.toBytes()), r = await fetch('api/project/save', { method: 'POST', headers: { 'Content-Type': self.CompressionStream ? 'application/gzip' : 'application/xml', 'X-Project-Rev': base }, body });
    if (!r.ok) throw new Error(await r.text());
    const res = await r.json();
    if (res.conflict) { say(''); await conflict(); return; }
    if (!res.ok) { say(''); await refused(res.problems || []); return; }
    rev = res.rev; doc.saved = at; doc.fresh = false; projDirty(); loadStatus(); say(T('saved'), 'ok');
  } catch (e) { say(T('save_fail') + errText(e), 'err'); } finally { draw(); }
}

async function refused(list) {
  const by = i => [...doc.ids.values()].find(x => id10(x) === i);
  const show = x => { for (; x; x = x.up) if (isThing(x) || isRoom(x) || inner.belongs(x) || isRes(x) && isProduct(doc.owner(x))) return x; return null; };
  let go = null;
  await ask(T('refused'), `<ul class="pe-links">${list.slice(0, 20).map((p, i) => `<li><div><span>${esc(T('p_' + p.code, { w: p.what || '' }))}<small>${esc(p.where || '')}</small></span>${show(by(p.id)) ? `<button class="sec" data-p="${i}">${T('goto')}</button>` : ''}</div></li>`).join('')}</ul>`, [['no', T('close'), 'sec']],
    (d, end) => d.addEventListener('click', e => { const b = e.target.closest('[data-p]'); if (b) { go = show(by(list[b.dataset.p].id)); end(''); } }));
  if (go) goEnd(go);
}

async function conflict() {
  const r = await ask(T('conflict'), `<p>${T('conflict_text')}</p>`, [['mine', T('conflict_mine')], ['file', T('conflict_file'), 'sec'], ['theirs', T('conflict_theirs'), 'sec']]);
  if (r === 'file') { downloadMine(); }
  if (r === 'theirs') { rev = ''; await load(true); }
  if (r === 'mine') { const h = await fetch('api/project/download'); await send(h.headers.get('X-Project-Rev') || ''); }
}

const ifb = b => ({ name: nameOf(b).replace(/[\\/:*?"<>|\s]+/g, ' ').trim() + '.ifb', bytes: inner.blockFile(b).toBytes() });
async function intoLibrary(b) {
  const f = ifb(b);
  try { const r = await fetch('api/blocks?name=' + encodeURIComponent(f.name), { method: 'POST', body: f.bytes }); if (!r.ok) throw new Error(await r.text()); if (lib.mine) await loadMine(); say(T('in_library', { n: nameOf(b) }), 'ok'); } catch (e) { say(errText(e), 'err'); }
}

const downloadMine = () => saveFile(doc.toBytes(), 'ihcproject.vis');
function saveFile(bytes, name, type = 'application/xml') {
  const a = document.createElement('a'); a.href = URL.createObjectURL(new Blob([bytes], { type })); a.download = name;
  a.click(); setTimeout(() => URL.revokeObjectURL(a.href), 60000);
}

const leave = async () => !unsaved() || !!await ask(T('leave_title'), `<p>${T('leave_text')}</p>`, [['yes', T('leave_yes'), 'danger'], ['no', T('cancel'), 'sec']]);

async function versions() {
  let list; try { list = await getJSON('api/project/versions'); } catch (e) { say(errText(e), 'err'); return; }
  const r = await ask(T('versions'), `<p class="pe-info">${T('versions_note')}</p>${list.length ? `<ul class="pe-links">${list.map(v => `<li><div><span>${esc(new Date(v.time).toLocaleString(locale(), { dateStyle: 'medium', timeStyle: 'short' }))}<small>${fmtBytes(v.size)}</small></span><a class="pe-dl" href="api/project/version?id=${v.id}">${T('download')}</a><button class="sec" data-v="${v.id}">${T('restore')}</button></div></li>`).join('')}</ul>` : `<p>${T('versions_none')}</p>`}`,
    [['no', T('close'), 'sec']], (d, end) => d.addEventListener('click', e => { const b = e.target.closest('[data-v]'); if (b) end('v' + b.dataset.v); }));
  if (!r || !await leave()) return;
  try {
    const x = await fetch('api/project/version', { method: 'POST', headers: JH, body: JSON.stringify({ id: r.slice(1) }) }); if (!x.ok) throw new Error(await x.text());
    rev = ''; await load(true); projDirty(); loadStatus(); say(T('restored'), 'ok');
  } catch (e) { say(errText(e), 'err'); }
}

function moreMenu(b) {
  const r = b.getBoundingClientRect(), all = (on) => () => { open.clear(); if (on) for (const n of inside ? inner.roots('g') : doc.rooms()) open.add(n.id); draw(); };
  openMenu1([...(doc ? [...(inside ? [] : [[T('new_room'), () => newRoom()]]), [T(inside ? 'open_progs' : 'open_all'), all(true)], ...(inside && withLinks(doc.get(inside)).length ? [[T('show_links'), () => showLinks(doc.get(inside))]] : []), [T('close_all'), all(false)], null, [T('lists') + '\u2026', inner.lists], [T('details') + '\u2026', tools.projectDetails], [T('print_lists'), tools.printLists], null, [T('download_vis'), downloadMine]] : []),
    [T('versions'), versions], [T('other'), other], [T('new_project') + '\u2026', tools.newProject]], r.right - 240, r.bottom + 4, b);
}
async function other() { if (await leave()) { $('proj_src_home').appendChild($('proj_src')); $('proj_src_dlg').showModal(); loadSources(); } }

// ---- events ------------------------------------------------------------------------------------

const ACTS = {
  newproject: tools.newProject, findradio: () => tools.findRadio(doc.get(sel)),
  save, undo: () => back('undo'), redo: () => back('redo'),
  library: () => { lib.shown = !lib.shown; paint(); if (lib.shown) $1('.pe-lq')?.focus(); }, more: b => moreMenu(b), other, unsel: () => { if (big) shrink(); else { sel = ''; draw(); } }, grow: () => grow(), prev: goPrev, small: foldProps, live: () => L.toggle(),
  livelog: () => { L.live.showLog = !L.live.showLog; if (L.live.showLog && small) peek = true; paint(); },
  menu: b => { const r = b.getBoundingClientRect(); openMenu1(menuFor(sel || inside), r.left - 180, r.bottom + 4, b); },
  enter: () => enter(sel), leave: () => goOut(), unlock: () => inner.setLock(doc.get(inside), false), lists: () => inner.lists(), newprogram: () => inner.newProgram(),
  addproduct: () => toLibrary('products'), addblock: () => toLibrary('blocks'), linkto: b => linkTo(doc.get(b.dataset.res)), hueto: b => hueTo1(doc.get(b.dataset.res)), hueconnect: hueConnect,
  import: b => { const r = b.getBoundingClientRect(); openMenu1([[T('imp_files'), () => $1('.pe-files').click()], [T('imp_folder'), () => $1('.pe-folder').click()]], r.left, r.top - 90, b); },
};
// back undoes or redoes. What it was is told while its elements are there: they come or go with it.
function back(which) {
  const list = which === 'undo' ? doc?.done : doc?.undone; if (!list?.length) return;
  const l = list.at(-1).label, was = doc.get(l.id || l.a), before = strip(describe(l));
  doc[which](); draw(); say(T(which === 'undo' ? 'undone' : 'redone', { c: was ? before : strip(describe(l)) }));
}
const strip = html => { const d = document.createElement('div'); d.innerHTML = html; return d.textContent; };

function listen() {
  L.listen(box);
  let last = null; // the click before: the second of two counts for its row, whatever has come up under the pointer
  box.addEventListener('click', async e => {
    const el = e.target, b = el.closest('button'), was = last; last = null;
    if (e.detail === 2 && was) { if (was.fold) toggle(was.id); twice(was.id); return; }
    if (!b && small && !peek && el.closest('.pe-prop')) { foldProps(); return; }
    if (b?.dataset.act) { ACTS[b.dataset.act](b); return; }
    if (b?.dataset.plus) { const id = b.dataset.plus, p = b.getBoundingClientRect(); select(id, { s: b.closest('[data-tree]').dataset.tree }); openMenu1(inner.addMenu(doc.get(id)), p.right - 200, p.bottom + 2, rowOf(id)); return; }
    if (b?.dataset.new) { inner.pressNew(b.dataset.new); return; }
    if (b?.dataset.side) { side = b.dataset.side; if (side === 'l' && !lib.q) lib.shown = true; paint(); return; }
    if (b?.dataset.lib) { lib.tab = b.dataset.lib; draw(); return; }
    if (b?.dataset.add) { const x = entries().find(i => i.key === b.dataset.add); if (x) add(x); return; }
    if (b?.dataset.forget) {
      if (!await ask(T('forget'), `<p>${T('forget_text')}</p>`, [['yes', T('delete'), 'danger'], ['no', T('cancel'), 'sec']])) return;
      try { const r = await fetch('api/blocks?id=' + encodeURIComponent(b.dataset.forget), { method: 'DELETE' }); if (!r.ok) throw new Error(await r.text()); } catch (x) { say(errText(x), 'err'); }
      loadMine(); return;
    }
    if (b?.dataset.goId) { const n = doc.get(b.dataset.goId); if (n) goEnd(n, b.dataset.goRow); return; }
    if (b?.dataset.goHue) { goHue(b.dataset.goHue); return; }
    if (b?.dataset.unlink) { unlink(doc.get(b.dataset.unlink)); return; }
    const r = el.closest('[role=treeitem]');
    if (r && !el.closest('input')) {
      const id = r.dataset.id, s = r.closest('[data-tree]').dataset.tree;
      if (el.closest('.tw') && r.hasAttribute('aria-expanded')) { sel = id; side = s; toggle(id); paint(); rowOf(id, s)?.focus({ preventScroll: true }); return; }
      const again = id === sel && s === side, fold = r.hasAttribute('aria-expanded') && (isRoom(doc.get(id)) || id === 'hue' || again || inside && doc.get(id)?.tag === 'program_simple'); side = s;
      if (fold) toggle(id);
      select(id, { s, focus: true }); rowOf(id, s)?.scrollIntoView({ block: 'nearest' }); if (!isRoom(doc.get(id)) && id !== 'hue') last = { id, fold };
    }
  });
  box.addEventListener('change', e => {
    const f = e.target.dataset.f;
    if (f) { fields.get(f)?.(e.target); return; }
    if (e.target.matches('.pe-files,.pe-folder')) { importFiles(e.target.files).finally(() => { e.target.value = ''; }); }
  });
  box.addEventListener('input', e => {
    if (e.target.matches('.pe-q')) { query = e.target.value; draw(); }
    if (e.target.matches('.pe-lq')) { lib.q = e.target.value; draw(); }
  });
  box.addEventListener('toggle', e => { const g = e.target.dataset?.g; if (!g || lib.q) return; lib.open[e.target.open ? 'add' : 'delete'](g); if (g === 'IHCore') lib.open[e.target.open ? 'delete' : 'add']('-IHCore'); }, true);

  // menus: right click, menu key, and a long press where there is no right click
  let press = 0, held = 0, x0 = 0, y0 = 0;
  box.addEventListener('contextmenu', e => { const r = e.target.closest('[role=treeitem]'), tr = e.target.closest('.pe-tree'); if (!r && !tr || e.target.closest('input')) return; e.preventDefault();
    if (Date.now() - held < 1000) return; if (r) rowMenu(r, e.clientX || undefined, e.clientY || undefined); else openMenu1(menuFor(''), e.clientX, e.clientY, tr); });
  box.addEventListener('pointerdown', e => { const r = e.target.closest('[role=treeitem]'); clearTimeout(press); if (e.pointerType === 'mouse' || !r || e.target.closest('[data-do]')) return; x0 = e.clientX; y0 = e.clientY; press = setTimeout(() => { held = Date.now(); rowMenu(r, x0, y0); }, 550); });
  box.addEventListener('pointermove', e => { if (Math.hypot(e.clientX - x0, e.clientY - y0) > 10) clearTimeout(press); });
  for (const t1 of ['pointerup', 'pointercancel']) box.addEventListener(t1, () => clearTimeout(press));
  box.addEventListener('click', e => { if (Date.now() - held < 700) { e.stopPropagation(); e.preventDefault(); } }, true);
  document.addEventListener('pointerdown', e => { if (menuEl && !menuEl.contains(e.target)) closeMenu(); }, true);
  addEventListener('resize', () => closeMenu());
  box.addEventListener('scroll', () => { if (menuEl && scrolled().some((y, i) => y !== menuAt[i])) closeMenu(); }, true); // drawing the rows anew also tells of scrolling

  box.addEventListener('dragstart', e => {
    const r = e.target.closest?.('[role=treeitem],[data-add]'); if (!r || e.target.closest('input')) return;
    if (L.pressing()) { e.preventDefault(); return; }
    const entry = r.dataset.add && entries().find(i => i.key === r.dataset.add), h = hueNode(r.dataset.id || ''), n = r.dataset.id && doc.get(r.dataset.id);
    if (!entry && !h && !n || inside && !inner.canDrag(n)) { e.preventDefault(); return; }
    if (inside) ; else if (h && h.kind !== 'p' && h.kind !== 'l' || n && isRes(n) && !doc.role(n) || n && !isRes(n) && !isThing(n) && !isRoom(n)) { e.preventDefault(); return; }
    drag = entry ? { entry } : h ? { hue: h } : { n };
    e.dataTransfer.effectAllowed = 'all'; e.dataTransfer.setData('text/plain', entry ? entry.name : n ? nameOf(n) : 'Hue');
    setTimeout(markDrag); // the picture under the pointer is taken before the page changes
  });
  box.addEventListener('dragover', e => {
    if (!drag) return;
    const r = e.target.closest('[role=treeitem]'), p = spot(r, e.clientY), id = r?.dataset.id || '';
    if (id !== dragAt) { dragAt = id; clearTimeout(dragOpen); if (r?.getAttribute('aria-expanded') === 'false' && !isRes(doc.get(id))) dragOpen = setTimeout(() => { if (drag) { const n = doc.get(id); if (n) setOpen(n, true); else open.add(id); paint(); } }, 650); }
    clearDrop(); if (!p) return;
    e.preventDefault(); e.dataTransfer.dropEffect = p.on || p.some ? 'link' : drag.entry ? 'copy' : 'move';
    r.classList.add(p.near ? p.after ? 'after' : 'before' : 'drop');
  });
  box.addEventListener('dragleave', e => { if (!box.contains(e.relatedTarget)) clearDrop(); });
  box.addEventListener('drop', e => { if (!drag) return; const p = spot(e.target.closest('[role=treeitem]'), e.clientY), d = drag; e.preventDefault(); endDrag(); if (p) drop(p, d); });
  box.addEventListener('dragend', endDrag);

  box.addEventListener('keydown', treeKey);
  document.addEventListener('keydown', e => {
    if (TAB !== 'project' || !doc || document.querySelector('dialog[open]')) return;
    if (e.key === 'Escape' && !e.defaultPrevented && !menuEl && (big || inside)) { escape(e.target); e.preventDefault(); return; }
    if (!(e.ctrlKey || e.metaKey) || e.altKey) return;
    const k = e.key.toLowerCase(), typing = e.target.matches?.('input[type=text],textarea');
    if (k === 's') { e.preventDefault(); save(); }
    if (typing) return; // the field has its own undo
    if (k === 'z') { e.preventDefault(); ACTS[e.shiftKey ? 'redo' : 'undo'](); }
    if (k === 'y') { e.preventDefault(); ACTS.redo(); }
  });
  addEventListener('beforeunload', e => { if (unsaved()) e.preventDefault(); });
}

// twice is a double-click. The browser has no event for it here: the first click draws the rows anew.
function twice(id) {
  const n = doc.get(id); if (!n && !linkRow(id) && !hueNode(id)) return;
  if (n && inside && !isRes(n)) { if (inner.canRename(n)) startRename(n); } else openIt(id);
}

// escape closes the window in front. In a function block it first leaves the field or the search.
function escape(at) {
  if (big) { shrink(); return; }
  if (at.matches?.('.pe-q') && query) { query = at.value = ''; draw(); return; }
  if (at.matches?.('.pe-prop *')) { at.blur(); focusRow(side); return; }
  goOut();
}

function treeKey(e) {
  const r = e.target.closest('[role=treeitem]'); if (!r || e.target !== r) return;
  const s = r.closest('[data-tree]').dataset.tree, all = [...r.closest('.pe-tree').querySelectorAll('[role=treeitem]')], at = all.indexOf(r), id = r.dataset.id, n = doc.get(id);
  const exp = r.getAttribute('aria-expanded'), to = x => { if (x) { select(x.dataset.id, { s }); const y = rowOf(x.dataset.id, s); y.focus({ preventScroll: true }); y.scrollIntoView({ block: 'nearest' }); } };
  const lv = Number(r.getAttribute('aria-level'));
  let used1 = true;
  if (e.ctrlKey || e.metaKey) {
    const k = e.key.toLowerCase();
    if (inside) { if (k === 'd' && n) inner.duplicate(n); else used1 = false; } else if (k === 'c' && n && isThing(n)) copy(n); else if (k === 'd' && n && isThing(n)) duplicate(n); else if (k === 'v') paste(n && doc.room(n)); else used1 = false;
  } else switch (e.key) {
    case 'ArrowDown': to(all[at + 1]); break;
    case 'ArrowUp': to(all[at - 1]); break;
    case 'Home': to(all[0]); break;
    case 'End': to(all.at(-1)); break;
    case 'ArrowRight': if (exp === 'false') { side = s; toggle(id, true); } else if (exp === 'true') to(all[at + 1]); break;
    case 'ArrowLeft': if (exp === 'true') { side = s; toggle(id, false); } else to(all.slice(0, at).reverse().find(x => Number(x.getAttribute('aria-level')) < lv)); break;
    case 'Enter': side = s; openIt(id); break;
    case ' ': select(id, { s }); if (exp !== null) toggle(id); else toField(); break;
    case 'F2': if (n && (!inside || inner.canRename(n))) { side = s; startRename(n); } break;
    case 'F3': if (!inside && n && isBlock(n)) enter(id); break;
    case 'Insert': if (inside && n) { const b = r.getBoundingClientRect(); side = s; openMenu1(inner.insertMenu(n), b.left + 40, b.bottom, r); } break;
    case 'Delete': if (linkRow(id)) { side = s; unlink(linkRow(id).l?.here); } else if (inside) { side = s; if (n) inner.remove(n); } else if (n && (isThing(n) || isRoom(n))) { side = s; remove(n); } break;
    case 'ContextMenu': rowMenu(r); break;
    case 'F10': if (e.shiftKey) rowMenu(r); else used1 = false; break;
    default: used1 = false;
  }
  if (used1) e.preventDefault();
}
