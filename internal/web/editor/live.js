// The running logic, shown live in the project: the state of every input, output and value, which
// programs run, and buttons that press inputs and switch outputs. The controller sends what
// changes (internal/app/live.go). What is pressed here really happens.

import { doc, T, say, place, nameOf, svg, draw, paint, valueText, enumOf, unsaved, rev, visible, progName } from './project.js';
import { num, hex } from './vis.js';

export const live = { on: false, up: false, view: '', rev: '', held: new Set(), log: [], showLog: false };
let vals = new Map(), es = null, beat = 0, hueBeat = 0, chain = Promise.resolve();

export function toggle(on = !live.on) {
  if (on === live.on) return;
  live.on = on; live.showLog = false;
  if (on) start(); else stop();
  paint();
}
// resume and rest follow the page: nothing is held or sent while another one is open.
export function resume() { if (live.on && !es) start(); }
function rest() { if (!es) return; stop(); }

function start() {
  stop(); live.log = [];
  es = new EventSource('api/project/live');
  es.onmessage = e => { if (!visible()) { rest(); return; } got(JSON.parse(e.data)); };
  es.onerror = () => { if (!live.up) return; live.up = false; live.view = ''; live.held.clear(); draw(); };
  beat = setInterval(() => { if (!visible()) rest(); else if (live.view) post({ do: '' }).catch(() => {}); }, 20000);
  hueBeat = setInterval(() => { if (visible()) askHue(); }, 3000);
}
function stop() {
  letGo(); es?.close(); es = null; clearInterval(beat); clearInterval(hueBeat);
  live.up = false; live.view = ''; live.held.clear(); vals.clear();
}

function got(m) {
  if (m.view) { live.view = m.view; live.rev = m.rev || ''; live.up = true; vals = new Map(m.v || []); live.held.clear(); draw(); return; }
  for (const [i, v] of m.v || []) { const was = vals.get(i); vals.set(i, v); changed(i, v, was); }
  for (const i of m.ran || []) ran(i);
  if (m.held) { live.held = new Set(m.held); document.querySelectorAll('[data-free]').forEach(b => { b.hidden = !live.held.has(Number(b.dataset.free)); }); bar(); }
  if (live.showLog && (m.v || m.ran)) fillLog();
}

// ---- values ----

const TIMER = /timer/, KIND = n => n.tag === 'resource_scene' ? 'scene' : TIMER.test(n.tag) ? 'timer' : /_(time|date|weekday)$/.test(n.tag) ? 'clock' : n.tag === 'resource_enum' ? 'enum'
  : /light_level$|^airlink_dimming$/.test(n.tag) ? 'level' : /temperature|humidity|floating/.test(n.tag) ? 'decimal' : /counter|integer|resource_light$/.test(n.tag) ? 'number' : 'on';

function valText(n, v) {
  switch (KIND(n)) {
    case 'on': return T(v ? 'on' : 'off');
    case 'level': return v + ' %';
    case 'decimal': return (v / 100).toFixed(1) + (/humidity/.test(n.tag) ? ' %' : /temperature/.test(n.tag) ? ' \u00b0C' : '');
    case 'number': return v + (n.tag === 'resource_light' ? ' lux' : '');
    case 'enum': { const x = enumOf(n).find(y => num(y.id) === v); return x ? doc.name(x) : String(v); }
    case 'timer': { if (!v) return valueText(n); const s = Math.floor(v / 1000), h = Math.floor(s / 3600), two = x => String(x).padStart(2, '0'); return `${h ? h + ':' + two(Math.floor(s / 60) % 60) : Math.floor(s / 60)}:${two(s % 60)}`; }
    case 'clock': return valueText(n);
  }
  return '';
}

const inner = (n, v) => KIND(n) === 'on' ? `<i></i><span>${esc(valText(n, v))}</span>` : `<span>${esc(valText(n, v))}</span>`;
const lit = (n, v) => ['on', 'level', 'timer'].includes(KIND(n)) && v > 0;

// chip is the state of a resource in a row or a title.
export function chip(n, word) {
  if (!live.on || !n || KIND(n) === 'scene') return '';
  const i = num(n.id), v = vals.get(i);
  if (!live.up) return '';
  if (v === undefined) return `<span class="lv no" title="${escAttr(T('live_new'))}">\u2013</span>`;
  return `<span class="lv${lit(n, v) ? ' on' : ''}${KIND(n) === 'on' ? ' b' : ''}${word ? ' word' : ''}" data-live="${i}"${KIND(n) === 'on' ? ` title="${escAttr(valText(n, v))}"` : ''}>${inner(n, v)}</span>`;
}

// ---- icons that light up ----
// An icon shines while an output of the product or the block is on, and is blue while an input is.
// A push button with LEDs shows each of them: they are drawn in the order of its outputs.

const GIVES = n => KIND(n) === 'level' || /^(dataline_output|airlink_relay|light_indication)$/.test(n.tag);
const TAKES = n => n.tag === 'dataline_input' && n.up.tag !== 'settings' || n.tag === 'airlink_input';
const shines = n => ['on', 'level'].includes(KIND(n));
const isOn = i => vals.get(Number(i)) > 0, some = s => !!s && s.split(' ').some(isOn);

// glow puts the icon of n in something that can light up. ends are its inputs and outputs.
export function glow(n, icon, ends) {
  if (!live.up) return icon;
  const own = ends.length === 1 && ends[0] === n, block = doc.owner(ends[0])?.tag === 'functionblock';
  const at = f => ends.filter(n => shines(n) && f(n)).map(n => num(n.id)).join(' ');
  const out = at(block ? n => n.up.tag === 'outputs' : GIVES), take = at(block ? n => own && n.up.tag === 'inputs' : TAKES);
  if (!out && !take) return icon;
  const e = document.createElement('template');
  e.innerHTML = `<span class="gl" data-any="${out}" data-in="${take}">${icon}${own ? '' : `<span class="vh">${esc(T('on'))}</span>`}</span>`;
  const g = e.content.firstChild; if (take && out && g.querySelector('.d')) g.classList.add('leds');
  shine(g); return g.outerHTML;
}
function shine(g) {
  const outs = g.dataset.any, on = some(outs);
  g.classList.toggle('on', on); g.classList.toggle('act', some(g.dataset.in));
  if (g.classList.contains('leds')) { const l = outs.split(' '); g.querySelectorAll('.d').forEach((d, k) => d.classList.toggle('on', isOn(l[k]))); return; }
  const dim = on ? Math.max(...outs.split(' ').map(i => { const v = vals.get(Number(i)) || 0; return KIND(doc.get(hex(Number(i))) || {}) === 'level' ? v : v ? 100 : 0; })) : 0;
  if (dim > 0 && dim < 100) g.style.setProperty('--dim', 35 + dim * 0.65 + '%'); else g.style.removeProperty('--dim');
}
// The lamps and sensors of Philips Hue: their state is asked for while they are shown.
export function hueGlow(id, icon, on, sensor) { return live.up ? `<span class="gl${on ? sensor ? ' act' : ' on' : ''}" data-hue="${escAttr(id)}">${icon}<span class="vh">${esc(T('on'))}</span></span>` : icon; }
let asking = false;
async function askHue() {
  if (asking || !live.up || document.hidden || !document.querySelector('[data-hue]')) return;
  asking = true;
  try {
    hueData = await getJSON('api/hue');
    const on = new Map([...hueData.lamps.map(l => ['hue:l:' + l.id, l.on ? 'on' : '']), ...hueData.devices.flatMap(d => [['hue:d:' + d.id, d.points.some(p => p.on) ? 'act' : ''], ...d.points.map(p => ['hue:p:' + p.id, p.on ? 'act' : ''])])]);
    for (const g of document.querySelectorAll('[data-hue]')) { const s = on.get(g.dataset.hue); g.classList.toggle('on', s === 'on'); g.classList.toggle('act', s === 'act'); }
  } catch { /* the next time */ } finally { asking = false; }
}

const calm = matchMedia('(prefers-reduced-motion:reduce)');
function flash(e, ms, tone = '--ok') { if (e && !calm.matches) e.animate([{ backgroundColor: `color-mix(in srgb,var(${tone}) 45%,transparent)` }, {}], ms); }
const rowOf = id => document.querySelector(`.pe-tree [data-id="${CSS.escape(id)}"]`);
// near finds the row of an element, or of what it is in when that is closed.
function near(n) { for (; n; n = n.up) { const r = n.id && rowOf(n.id); if (r) return r; } return null; }

function changed(i, v, was) {
  const n = doc?.get(hex(i)); if (!n) return;
  for (const e of document.querySelectorAll(`[data-live="${i}"]`)) { e.classList.toggle('on', lit(n, v)); e.innerHTML = inner(n, v); if (e.title) e.title = valText(n, v); }
  document.querySelectorAll(`[data-any~="${i}"],[data-in~="${i}"]`).forEach(shine);
  const timer = KIND(n) === 'timer'; if (timer && v > 0 && was > 0) return; // it is counting
  flash(near(n), 900);
  if (doc.owner(n)) note(place(n), timer ? T(v ? 'live_runs' : 'live_done') : KIND(n) === 'scene' ? T('live_scene') : v !== was ? valText(n, v) : KIND(n) === 'on' ? `${valText(n, v ? 0 : 1)} (${T('live_short')})` : `${valText(n, v)} (${T('live_back')})`, n.id); // the same again: it was another for a moment
}

const lately = new Map();
function ran(i) {
  const n = doc?.get(hex(i)); if (!n) return;
  flash(rowOf(n.id), 2500, '--accent');
  const p = doc.up(n, x => x.tag === 'program_simple'); if (!p || n.tag !== 'event') return;
  flash(rowOf(p.id), 2500, '--accent');
  const now = Date.now(); if (now - (lately.get(p.id) || 0) < 3000) return; // some run all the time
  lately.set(p.id, now); note(`${place(doc.owner(p))} \u00b7 ${progName(p)}`, T('live_ran'), p.id);
}

function note(name, text, id) { live.log.unshift({ at: new Date(), name, text, id }); if (live.log.length > 150) live.log.length = 150; }
const lines = () => live.log.map(l => `<button data-go-id="${l.id}"><time>${l.at.toLocaleTimeString(locale())}</time><span>${esc(l.name)}</span><b>${esc(l.text)}</b></button>`).join('') || `<p class="pe-info">${T('live_nothing')}</p>`;
export const logBox = () => `<div class="pe-log">${lines()}</div>`;
function fillLog() { const e = document.querySelector('.pe-log'); if (e) e.innerHTML = lines(); }

// ---- the line that tells that it is live ----

export function bar() {
  const e = document.querySelector('.pe-live'); if (!e) return;
  e.hidden = !live.on; if (!live.on) { e.innerHTML = ''; return; }
  const other = live.up && (unsaved() || live.rev !== rev);
  const html = `<i class="${live.up ? 'up' : ''}"></i><span>${T(!live.up ? 'live_wait' : other ? 'live_other' : 'live_info')}</span>${live.held.size ? `<button class="sec" data-do="freeall" data-f="freeall">${T('live_free_all', { n: live.held.size })}</button>` : ''}<button class="sec" data-act="livelog" data-f="livelog" aria-pressed="${live.showLog}">${T('live_log')}</button>`;
  if (e._h !== html) { e._h = html; const f = e.contains(document.activeElement) && document.activeElement.dataset.f; e.innerHTML = html; if (f) e.querySelector(`[data-f=${f}]`)?.focus(); }
}

// ---- pressing ----

// can tells what can be done with a resource: 'hold' an input, 'set' a value, only 'press', or ''.
function can(n) {
  const o = doc.owner(n), k = KIND(n); if (!live.up || !o || k === 'timer' || k === 'clock' || !vals.has(num(n.id))) return '';
  if (o.tag === 'functionblock') return { inputs: 'hold', outputs: 'set', internalsettings: 'set' }[n.up.tag] || '';
  if (n.tag === 'dataline_input' && n.up.tag !== 'settings' || n.tag === 'airlink_input') return 'hold';
  if (n.tag === 'airlink_dimmer_increase' || n.tag === 'airlink_dimmer_decrease') return 'press';
  return /^(dataline_output|airlink_relay|airlink_dimming)$/.test(n.tag) ? 'set' : '';
}

const btn = (what, n, text, more = '') => `<button class="sec" data-do="${what}" data-res="${num(n.id)}"${more}>${text}</button>`;
// controls are the state of a resource and all that can be done with it.
export function controls(n) {
  if (!live.up) return '';
  const c = can(n), k = KIND(n), i = num(n.id), v = vals.get(i), name = escAttr(nameOf(n)); let s = '';
  if (c && k === 'on') s = (c !== 'set' ? btn('press', n, svg('press') + T('press'), ` title="${escAttr(T('press_info'))}"`) : '') + (c !== 'press' ? btn('on', n, T('turn_on')) + btn('off', n, T('turn_off')) : '');
  if (c && k === 'scene') s = btn('scene', n, svg('play') + T('live_run'));
  if (c && k === 'enum') s = `<select data-set="${i}" aria-label="${name}">${enumOf(n).map(x => `<option value="${num(x.id)}"${num(x.id) === v ? ' selected' : ''}>${esc(doc.name(x))}</option>`).join('')}</select>`;
  if (c && ['level', 'number', 'decimal'].includes(k)) s = `<input type="number" data-set="${i}" aria-label="${name}" value="${k === 'decimal' ? v / 100 : v}" step="${k === 'decimal' ? 0.1 : 1}"${k === 'level' ? ' min="0" max="100"' : ''}>`;
  if (c === 'hold') s = `<button class="sec" data-do="free" data-res="${i}" data-free="${i}" title="${escAttr(T('live_free_info'))}"${live.held.has(i) ? '' : ' hidden'}>${T('live_free')}</button>` + s; // first, so the others stay where they are
  return `<span class="pe-lc">${chip(n, true)}${s}</span>`;
}
// quick is the one button in a row.
export function quick(n) {
  const c = can(n), k = KIND(n), what = !c ? '' : k === 'scene' ? 'scene' : k !== 'on' ? '' : c === 'set' ? 'flip' : 'press'; if (!what) return '';
  const t = what === 'press' ? T('press_info') : T(what === 'flip' ? 'live_flip' : 'live_run');
  return `<button class="pe-do" tabindex="-1" data-do="${what}" data-res="${num(n.id)}" title="${escAttr(t)}" aria-label="${escAttr(t + ': ' + nameOf(n))}">${svg(what === 'press' ? 'press' : what === 'flip' ? 'power' : 'play')}</button>`;
}
// menu has the same for the right-click menu.
export function menu(n) {
  const c = can(n), k = KIND(n), i = num(n.id); if (!c || k !== 'on' && k !== 'scene') return [];
  if (k === 'scene') return [[T('live_run'), () => send('set', i, 10)]];
  return [...(c !== 'set' ? [[T('press_1'), () => { send('press', i, vals.get(i) ? 0 : 1); setTimeout(() => send('free', i), 300); }]] : []), ...(c !== 'press' ? [[T('turn_on'), () => send('set', i, 1)], [T('turn_off'), () => send('set', i, 0)]] : [])];
}

async function post(d) {
  const r = await fetch('api/project/live', { method: 'POST', headers: JH, body: JSON.stringify({ view: live.view, ...d }) });
  if (!r.ok) throw new Error(await r.text());
}
// send keeps the order: letting go must not overtake the press.
function send(what, id = 0, value = 0) { chain = chain.then(() => post({ do: what, id, value })).catch(e => say(T('live_fail') + e.message, 'err')); }

let down = 0, downAt = 0;
function press(i) { letGo(); down = i; downAt = Date.now(); send('press', i, vals.get(i) ? 0 : 1); }
function letGo() { if (!down) return; const i = down; down = 0; if (live.view) setTimeout(() => send('free', i), Math.max(0, 150 - (Date.now() - downAt))); }
export const pressing = () => down > 0;

function run(b) {
  const i = Number(b.dataset.res), v = { on: 1, off: 0, flip: vals.get(i) ? 0 : 1, scene: 10 }[b.dataset.do];
  if (v !== undefined) send('set', i, v); else if (b.dataset.do === 'free') send('free', i); else if (b.dataset.do === 'freeall') send('free');
}

export function listen(box) {
  const of = e => e.target.closest?.('[data-do]'), held = b => b?.dataset.do === 'press';
  box.addEventListener('pointerdown', e => { const b = of(e); if (held(b) && e.button === 0) { press(Number(b.dataset.res)); b.classList.add('down'); } });
  for (const t of ['pointerup', 'pointercancel', 'blur']) addEventListener(t, () => { letGo(); document.querySelectorAll('.down').forEach(b => b.classList.remove('down')); });
  addEventListener('hashchange', () => setTimeout(() => { if (!visible()) rest(); })); // another page
  box.addEventListener('keydown', e => { const b = of(e); if (!held(b) || e.key !== ' ' && e.key !== 'Enter') return; e.preventDefault(); if (!e.repeat) press(Number(b.dataset.res)); });
  box.addEventListener('keyup', e => { if (held(of(e))) letGo(); });
  box.addEventListener('focusout', letGo);
  box.addEventListener('contextmenu', e => { if (of(e)) { e.preventDefault(); e.stopPropagation(); } }, true); // a finger that holds the button
  box.addEventListener('click', e => { const b = of(e); if (!b) return; e.stopImmediatePropagation(); if (!held(b)) run(b); }, true);
  box.addEventListener('change', e => {
    const i = Number(e.target.dataset.set), n = i && doc.get(hex(i)); if (!n) return;
    const v = Number(e.target.value); if (e.target.value === '' || !Number.isFinite(v)) return;
    send('set', i, Math.round(KIND(n) === 'decimal' ? v * 100 : v));
  });
}
