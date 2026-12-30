// The inside of a function block on the page: its inputs, outputs, settings and internal values
// on the left, its programs on the right. project.js opens it and has everything that the two
// views share; what is changed in the document is in logic.js.

import { doc, sel, inside, T, pick, F, act, say, ask, askText, choose, col, note, nameField, valueField, valueText, nameOf, place, select, item, openMenu1, svg, linkProps, linkSub,
  put, draw, isOpen, setOpen, toField } from './project.js';
import * as L from './logic.js';
import { chip, quick, live, glow } from './live.js';
import { KINDS, methods } from './methods.js';
import { VisError } from './vis.js';

const PARTS = L.PARTS;
export const isPart = n => PARTS.includes(n?.tag) && n.up?.tag === 'functionblock';
const block = () => doc.get(inside);
const free = () => !!block() && !L.locked(doc, block());
const conds = n => n.tag === 'program_sub' ? doc.kid(n, 'conditions') : n;
const whatIn = up => ({ events: 'event', conditions: 'condition', actions: 'action', case_action: 'action' }[up?.tag]);
const kindOf = n => pick(KINDS.find(k => k.tag === n.tag)?.name || [n.tag, n.tag]);

// belongs tells whether something has a row in here: not the value that belongs to a line.
export const belongs = n => !!n && (isPart(n) || L.isRes(n) || n.tag === 'program_simple' || n.tag === 'program_case' || n.tag === 'conditions' && n.up.tag !== 'program_sub' || L.holds(n.up).includes(n.tag) || ['events', 'actions'].includes(n.tag)) && n.tag !== 'enum_value';
export const sideOf = n => isPart(n) || L.isRes(n) ? 'v' : 'g';

// ---- the trees ----

export const roots = s => s === 'v' ? PARTS.map(p => doc.kid(block(), p)).filter(Boolean) : doc.kid(block(), 'programs')?.kids.filter(k => k.tag === 'program_simple') || [];

export function kids(n) {
  if (isPart(n)) return n.kids.filter(L.isRes);
  if (n.tag === 'program_simple') return n.kids.filter(k => k.tag === 'events' || k.tag === 'actions');
  if (n.tag === 'program_sub') return n.kids.flatMap(k => k.tag === 'conditions' ? kids(k) : k.tag === 'actions' ? [k] : []);
  if (n.tag === 'program_case') return n.kids.filter(k => k.tag === 'case_action' || k.tag === 'actions');
  return n.kids.filter(k => L.holds(n).includes(k.tag));
}

const sign = s => s.replaceAll('-&gt;', '\u2192').replaceAll('&gt;=', '\u2265').replaceAll('&lt;=', '\u2264');
const value = n => !n ? '?' : n.tag === 'resource_scene' ? nameOf(n) : valueText(n) + ({ resource_light_level: ' %', resource_humidity_level: ' %', resource_temperature: ' \u00b0C', resource_light: ' lux' }[n.tag] || '');
// fill puts names and values into the text of a method.
const fill = (text, p, s) => sign(esc(text)).replace(/%([PS])/g, (all, x) => `<span class="${x === 'P' ? 'rv' : 'rs'}">${x === 'P' ? p : s}</span>`);

// choice is the text of a method in a list to choose from.
const choice = (m, r) => unhtml(fill(pick(m.text), esc(nameOf(r)), '\u2026'));

function lineText(n) {
  const l = L.line(doc, n), p = esc(l.res ? nameOf(l.res) : T('gone')), s = esc(l.op ? (l.own ? value(l.op) : nameOf(l.op)) : '?');
  return fill(l.m ? pick(l.m.text) : doc.name(n) || '?', p, s);
}

// label is what a row says, as HTML.
export function label(n) {
  const or = () => doc.attr(conds(n), 'type') === 'or';
  switch (n.tag) {
    case 'event': case 'condition': case 'action': return lineText(n);
    case 'event_power': return T('at_start');
    case 'events': return T('when');
    case 'actions': return T(n.up.tag === 'program_simple' ? 'do' : n.up.tag === 'program_sub' && doc.attr(n, 'type') === '_0x1' ? 'then' : 'otherwise');
    case 'program_sub': return T(!conds(n)?.kids.length ? 'if_always' : conds(n).kids.length < 2 ? 'if' : or() ? 'if_or' : 'if_and');
    case 'conditions': return T(or() ? 'one_of' : 'all_of');
    case 'program_case': { const r = doc.get(doc.raw(n, 'link')); return T('by_value', { n: `<span class="rv">${esc(r ? nameOf(r) : T('gone'))}</span>` }); }
    case 'case_action': return `= <span class="rs">${esc(value(L.branchValue(doc, n)))}</span>`;
  }
  return esc(isPart(n) ? T(n.tag) : nameOf(n));
}
export const name = n => plainLabel(n);
const plainLabel = n => { const d = document.createElement('div'); d.innerHTML = label(n); return d.textContent; };

export const text = n => plain(plainLabel(n) + ' ' + (doc.attr(n, 'note') && (L.isRes(n) || n.tag === 'program_simple') ? doc.attr(n, 'note') : ''));

const ICON = { event: 'bolt', event_power: 'bolt', condition: 'ask', action: 'play', program_simple: 'prog', program_sub: 'split', program_case: 'split', conditions: 'ask' };
export function row(n, lv, exp, near, first, icon) {
  const holder = isPart(n) || ['events', 'actions', 'case_action'].includes(n.tag);
  let sub = '', right = '';
  if (L.isRes(n)) {
    const l = linkSub(n); if (!exp) sub = l;
    if (n.tag !== 'resource_scene' && (!l || !/^(in|out)puts$/.test(n.up.tag))) right = `<span class="ad">${esc(value(n))}</span>`;
    if (live.up) right = quick(n) + chip(n);
  }
  if (n.tag === 'condition') right = chip(L.line(doc, n).res); // what it looks at
  if (n.tag === 'program_case') right = chip(doc.get(doc.raw(n, 'link')));
  if (n.tag === 'program_simple') sub = esc((doc.attr(n, 'note') || '').trim());
  if (free() && adds(n).length && n.tag !== 'program_simple') right += `<button class="pe-plus" tabindex="-1" data-plus="${n.id}" title="${escAttr(T('add'))}" aria-label="${escAttr(T('add'))}">${svg('add')}</button>`;
  return item(n.id, lv, exp, holder ? '' : L.isRes(n) ? glow(n, svg(icon(n)), [n]) : ICON[n.tag] || icon(n), label(n), sub, right, (holder ? 'hold' : n.tag === 'program_simple' ? 'room' : '') + (near.has(n.id) ? ' linked' : ''), first);
}

// near is what is marked with a selection: where a resource is used, or what a line is about.
export function near() {
  const n = sel && doc.get(sel), out = new Set(); if (!n) return out;
  if (L.isRes(n)) for (const x of L.used(doc, n)) { out.add(x.id); for (let y = x.up; y && y.tag !== 'programs'; y = y.up) if (!isOpen(y)) out.add(y.id); }
  if (L.isLine(n)) { const l = L.line(doc, n); if (l.res) out.add(l.res.id); if (l.op) out.add(l.op.id); }
  return out;
}

// ---- adding ----

// adds lists what can be added to an element: [text, what it does].
export function adds(n, at) {
  if (isPart(n)) return KINDS.filter(k => k.in.includes(n.tag)).map(k => [pick(k.name) + '\u2026', () => newRes(n, k)]);
  const up = conds(n);
  switch (up?.tag) {
    case 'events': return [[T('add_event'), () => newLine(up, 'event', at)], ...(L.canPower(doc, up) ? [[T('at_start'), () => made(L.addPower(doc, up, pick, at))]] : [])];
    case 'conditions': return [[T('add_condition'), () => newLine(up, 'condition', at)], [T('add_group'), () => made(L.addGroup(doc, up, pick, at))]];
    case 'actions': case 'case_action': return [[T('add_action'), () => newLine(up, 'action', at)], [T('add_if'), () => made(L.addSub(doc, up, pick, at))], [T('add_case'), () => newCase(up, at)]];
    case 'program_case': return L.canBranch(doc, up) ? [[T('add_branch'), () => made(L.addBranch(doc, up, pick))]] : [];
  }
  return [];
}
// tried runs a step from a menu; what is refused is told.
const tried = f => async () => { try { await f(); } catch (e) { act(() => { throw e; }); } };
export const addMenu = n => adds(n).map(([t, f]) => [t, tried(f)]);
// insertMenu is for the Insert key: on a line, what can come after it.
export function insertMenu(n) {
  if (!free()) return [];
  const m = addMenu(n); if (m.length || !canGo(n)) return m;
  return adds(n.up, n.up.kids.indexOf(n) + 1).map(([t, f]) => [t, tried(f)]);
}

function made(n, field) {
  say(''); if (!isOpen(n)) setOpen(n, true);
  select(n.id, { reveal: true, focus: true });
  if (field) toField(document.querySelector('.pe-prop [data-f^="v"]') ? '[data-f^="v"]' : `[data-f="${field}"]`);
  return n;
}

const byPart = list => list.map(r => ({ value: r, group: T(r.up.tag), name: nameOf(r), sub: kindOf(r) }));

async function newLine(up, what, at, r) {
  r = r || await choose(T('q_' + what), byPart(L.subjects(doc, block(), what))); if (!r) return;
  const list = methods(what, r.tag).filter(m => m.offered); let num = list[0].num;
  if (list.length > 1) num = await choose(T('q_which'), list.map(m => ({ value: m.num, name: choice(m, r) })));
  if (num === null) return;
  const n = L.addLine(doc, up, what, r, num, pick, at); made(n, L.line(doc, n).own ? 'l_op' : '');
}

async function newCase(up, at) {
  const list = L.subjects(doc, block(), 'case'); if (!list.length) { say(T('case_none'), 'warn'); return; }
  const r = list.length === 1 ? list[0] : await choose(T('q_case'), byPart(list)); if (r) made(L.addCase(doc, up, r, pick, at));
}

async function newRes(part, k) {
  let list = null;
  if (k.tag === 'resource_enum') { list = await pickList(); if (!list) return; }
  const name = await askText(T('new_res', { n: pick(k.name) }), list ? doc.name(list) : pick(k.name).replace(/ \(.*/, ''), T('add')); if (name) made(L.addRes(doc, block(), part.tag, k.tag, name, list));
}

export const newProgram = tried(async () => { const name = await askText(T('new_program'), '', T('add')); if (name) made(L.addProgram(doc, block(), name, pick)); });

export async function newBlock(room) {
  const name = await askText(T('empty_block'), T('new_block_name'), T('add')); if (!name) return null;
  return act(() => L.newBlock(doc, room, name, pick));
}

// ---- the properties ----

const buttons = n => { const a = free() ? adds(n) : []; return a.length ? `<div class="actions pe-adds">${a.map(([t], i) => `<button class="sec" data-new="${i}">${esc(t)}</button>`).join('')}</div>` : ''; };
export const pressNew = i => { const a = addMenu(doc.get(sel))[i]; if (a) a[1](); };
const options = list => list.map(r => [r.id, nameOf(r), false, T(r.up.tag)]);
const set = f => v => act(() => { f(v); });

function lineFields(n) {
  const l = L.line(doc, n), b = block();
  if (n.tag === 'event_power') return `<p class="pe-info">${T('at_start_info')}</p>`;
  const to = L.subjects(doc, b, n.tag), known = !l.res || to.includes(l.res);
  const list = l.res ? methods(n.tag, l.res.tag).filter(m => m.offered || m.num === l.num) : [];
  const others = l.res ? L.operands(doc, b, l.res) : [];
  return F.pick('l_res', T('about'), l.res?.id || '', [...(known && l.res ? [] : [[l.res?.id || '', l.res ? nameOf(l.res) : T('choose')]]), ...options(to)], set(v => { if (v) L.setLine(doc, n, { res: doc.get(v) }, pick); }))
    + (l.res ? F.pick('l_num', T(n.tag), l.m ? String(l.num) : '', [...(l.m ? [] : [['', doc.name(n)]]), ...list.map(m => [String(m.num), choice(m, l.res)])], set(v => { if (v) L.setLine(doc, n, { num: Number(v) }, pick); })) : '')
    + (l.m?.op ? (l.own && !others.length ? '' : F.pick('l_op', T('with'), l.own || !l.op ? '' : l.op.id, [['', T('fixed')], ...options(others)], set(v => L.setLine(doc, n, { op: v ? doc.get(v) : null }, pick)))) + (l.own ? valueField(l.op, T('value')) : '') : '');
}
const unhtml = h => { const d = document.createElement('div'); d.innerHTML = h; return d.textContent; };

// usedProps lists the places in the programs that have to do with a resource of a block.
export const usedProps = n => `<div class="pe-col"><h4>${T('used_in')}</h4><ul class="pe-links">${L.used(doc, n).map(x => `<li><div><span>${label(x)}<small>${esc(nameOf(L.programOf(doc, x)))}</small></span><button class="sec" data-go-id="${x.id}">${T('goto')}</button></div></li>`).join('') || `<li class="pe-info">${T('not_used')}</li>`}</ul></div>`;

export function props(n, head) {
  const about = (kind, title, ...c) => head(kind, title) + `<div class="pe-cols">${c.join('')}</div>`;
  if (isPart(n)) return about(T('part'), T(n.tag), col('', `<p class="pe-info">${T('about_' + n.tag)}</p>`), col('', buttons(n)));
  if (L.isRes(n)) {
    const tech = [];
    if (n.tag === 'resource_enum') tech.push(F.pick('list', T('list'), doc.raw(n, 'typedef'), L.lists(doc).map(x => [x.id, doc.name(x) || T('unnamed')]), set(v => L.setList(doc, n, doc.get(v)))), `<div class="actions pe-adds"><button class="sec" data-act="lists">${T('edit_lists')}</button></div>`);
    if (n.tag !== 'resource_scene') tech.push(valueField(n, T(n.up.tag === 'settings' ? 'value' : 'start')));
    if (doc.def(n.tag, 'backup') && n.tag !== 'resource_timer' && n.tag !== 'resource_timertime') tech.push(F.check('backup', T('backup'), doc.attr(n, 'backup') === 'yes', v => put(n, { backup: v ? 'yes' : 'no' })));
    return about(`${T(n.up.tag)} \u00b7 ${kindOf(n)}`, nameOf(n), col('', nameField(n), note(n)), col('', ...tech), doc.role(n) ? linkProps(n) : '', usedProps(n));
  }
  const title = plainLabel(n), p = L.programOf(doc, n);
  if (n.tag === 'program_simple') return about(T('program'), title, col('', nameField(n), note(n)), col('', `<p class="pe-info">${T('about_program')}</p>`));
  const where = nameOf(p);
  if (L.isLine(n) || n.tag === 'event_power') return about(where, title, col('', lineFields(n)));
  if (n.tag === 'case_action') return about(where, title, col('', valueField(L.branchValue(doc, n), T('value'))), col('', buttons(n)));
  if (n.tag === 'program_case') return about(where, title, col('', F.pick('c_by', T('by'), doc.raw(n, 'link') || '', options(L.subjects(doc, block(), 'case')), set(v => L.setCase(doc, n, doc.get(v), pick))), `<p class="pe-info">${T('about_case')}</p>`), col('', buttons(n)));
  const c = conds(n);
  if (c.tag === 'conditions') return about(where, title, col('', F.pick('c_or', T('applies'), doc.attr(c, 'type'), [['and', T('all_of')], ['or', T('one_of')]], set(v => L.setPart(doc, c, { type: v })))), col('', buttons(n)));
  return about(where, title, col('', buttons(n)));
}

// ---- what can be done ----

const hasCopy = n => L.isRes(n) || L.isLine(n) || ['program_simple', 'program_sub', 'program_case'].includes(n.tag);
const canGo = n => L.isRes(n) || L.holds(n.up).includes(n.tag);
export const canRename = n => free() && (L.isRes(n) || n.tag === 'program_simple');
export const canDrag = n => free() && canGo(n);

export function menu(n) {
  if (!n) return free() ? [[T('new_program'), newProgram]] : [];
  if (!free()) return L.isRes(n) ? L.used(doc, n).slice(0, 8).map(x => [T('goto_n', { n: plainLabel(x) }), () => select(x.id, { reveal: true, focus: true })]) : [];
  const m = addMenu(n);
  if (m.length) m.push(null);
  if (n.tag === 'program_simple') m.push([T('new_program'), newProgram]);
  if (canRename(n)) m.push([T('rename'), 'rename', 'F2']);
  if (hasCopy(n)) m.push([T('duplicate'), () => duplicate(n), 'Ctrl+D']);
  if (canGo(n)) m.push([T('up'), () => shift(n, -1)], [T('down'), () => shift(n, 1)], null, [T('delete'), () => remove(n), 'Del', true]);
  while (m.at(-1) === null) m.pop();
  return m;
}

export function duplicate(n) {
  if (!free() || !hasCopy(n)) return;
  const r = act(() => L.duplicate(doc, n, L.isRes(n) || n.tag === 'program_simple' ? nameOf(n) + ' 2' : '')); if (r) made(r);
}
function shift(n, by) {
  const same = n.up.kids.filter(k => L.isRes(n) ? L.isRes(k) : L.holds(n.up).includes(k.tag)), other = same[same.indexOf(n) + by];
  if (other) act(() => L.move(doc, n, n.up, n.up.kids.indexOf(other) + (by > 0 ? 1 : 0)));
}
export async function remove(n) {
  if (!free() || !canGo(n)) return;
  const at = L.isRes(n) ? L.used(doc, n) : [], links = L.isRes(n) ? doc.links(n).length : 0;
  if (at.length || links) {
    const r = await ask(T('del_title', { n: nameOf(n) }), `${at.length ? `<p>${T('del_used', { n: at.length })}</p><ul>${at.slice(0, 8).map(x => `<li>${label(x)} <small>(${esc(nameOf(L.programOf(doc, x)))})</small></li>`).join('')}${at.length > 8 ? '<li>\u2026</li>' : ''}</ul>` : ''}${links ? `<p>${T('del_linked', { n: links })}</p>` : ''}`,
      [['yes', T('delete'), 'danger'], ['no', T('cancel'), 'sec']]);
    if (!r) return;
  }
  const list = kids(n.up.tag === 'conditions' && n.up.up.tag === 'program_sub' ? n.up.up : n.up), next = n.tag === 'program_simple' ? roots('g') : list, i = next.indexOf(n), name = plainLabel(n);
  const to = next[i + 1] || next[i - 1] || (n.up.tag === 'conditions' && n.up.up.tag === 'program_sub' ? n.up.up : n.up);
  if (act(() => { if (L.isRes(n)) L.removeRes(doc, n); else L.removeLine(doc, n); }, T('deleted', { n: name }))) select(belongs(to) && doc.get(to.id) === to ? to.id : '', { focus: true });
}

// ---- drag and drop ----

// spot tells what dropping d on the row of n would do, or null.
export function spot(d, n, after) {
  const what = up => whatIn(up), ok = up => L.isRes(d) && !isPart(up) ? !!what(up) && L.subjects(doc, block(), what(up)).includes(d) : L.canMove(doc, d, up);
  if (!n || n === d) return null;
  const c = conds(n);
  if (c && !L.isRes(n) && !L.isLine(n) && ok(c)) return { in: true, up: c };
  return n.up && canGo(n) && ok(n.up) ? { in: true, up: n.up, near: n, after } : null;
}
export function drop(p, d) {
  const at = p.near ? p.up.kids.indexOf(p.near) + (p.after ? 1 : 0) : undefined;
  if (L.isRes(d) && !isPart(p.up)) tried(() => newLine(p.up, whatIn(p.up), at, d))();
  else if (act(() => { L.move(doc, d, p.up, at); })) select(d.id, { reveal: true });
}

// ---- files and locks ----

export const blockFile = b => L.file(doc, b);
export const isLocked = b => L.locked(doc, b);
export async function setLock(b, on) {
  if (!on && !await ask(T('unlock'), `<p>${T('unlock_text')}</p>`, [['yes', T('unlock')], ['no', T('cancel'), 'sec']])) return;
  act(() => { L.setLock(doc, b, on); }, T(on ? 'is_locked' : 'is_unlocked', { n: nameOf(b) }));
}

// ---- lists of values ----

async function pickList() {
  const all = L.lists(doc), NEW = {}, r = !all.length ? NEW : await choose(T('q_list'), [{ value: NEW, name: T('new_list') }, ...all.map(x => ({ value: x, name: doc.name(x) || T('unnamed'), sub: L.values(doc, x).map(v => doc.name(v)).join(', ') }))]);
  return r === NEW ? newList() : r;
}

async function newList() {
  let name = '', text = '';
  const r = await ask(T('new_list'), `<label>${T('name')}<input type="text" maxlength="120" class="n"></label><label>${T('list_values')}<textarea rows="6" class="v"></textarea></label>`, [['yes', T('add')], ['no', T('cancel'), 'sec']],
    d => { const n = d.querySelector('.n'), v = d.querySelector('.v'); n.oninput = () => { name = n.value; }; v.oninput = () => { text = v.value; }; n.focus(); });
  return r ? act(() => L.addList(doc, name, text.split('\n'))) : null;
}

// lists shows all lists of values and lets them be changed.
export async function lists() {
  let d0 = null;
  const show = () => {
    d0.querySelector('.pe-lists').innerHTML = L.lists(doc).map(x => { const fixed = L.listFixed(doc, x), n = L.listUsed(doc, x);
      return `<details data-list="${x.id}"${d0._open?.has(x.id) ? ' open' : ''}><summary>${esc(doc.name(x) || T('unnamed'))} <small>${n ? T('used_n', { n }) : T('not_used')}</small></summary>${fixed ? `<p class="pe-info">${T('list_fixed')}</p>` : `<label>${T('name')}<input type="text" maxlength="120" data-name="${x.id}" value="${escAttr(doc.name(x))}"></label>`}
        <ul class="pe-links">${L.values(doc, x).map(v => `<li><div>${fixed ? `<span>${esc(doc.name(v))}</span>` : `<input type="text" maxlength="120" aria-label="${escAttr(T('value'))}" data-name="${v.id}" value="${escAttr(doc.name(v))}"><button class="sec pe-ib" data-del="${v.id}" title="${escAttr(T('delete'))}" aria-label="${escAttr(T('delete') + ': ' + doc.name(v))}">${svg('close')}</button>`}</div></li>`).join('')}</ul>
        ${fixed ? '' : `<div class="actions"><button class="sec" data-more="${x.id}">${T('add_value')}</button><button class="sec danger" data-del="${x.id}"${n ? ' disabled' : ''}>${T('del_list')}</button></div>`}</details>`; }).join('') || `<p class="pe-info">${T('no_lists')}</p>`;
  };
  const step = fn => { const p = d0.querySelector('.pe-err'); p.textContent = ''; try { fn(); } catch (e) { p.textContent = e instanceof VisError ? T('e_' + e.code, { w: e.what }) : String(e.message || e); } draw(); show(); };
  for (;;) {
    const r = await ask(T('lists'), `<p class="pe-info">${T('lists_info')}</p><p class="pe-err msg err" role="status"></p><div class="pe-lists"></div>`, [['new', T('new_list'), 'sec'], ['no', T('close')]], d => {
      const was = d0?._open; d0 = d; d._open = was || new Set(); show();
      d.addEventListener('toggle', e => { const id = e.target.dataset?.list; if (id) d._open[e.target.open ? 'add' : 'delete'](id); }, true);
      d.addEventListener('change', e => { const x = doc.get(e.target.dataset.name), v = e.target.value.trim(); if (x) step(() => { if (!v) throw new VisError('name'); doc.set(x, { name: v }, { op: 'set', id: x.id, name: v }); }); });
      d.addEventListener('click', e => {
        const b = e.target.closest('[data-del],[data-more]'); if (!b) return;
        if (b.dataset.del) step(() => L.removeList(doc, doc.get(b.dataset.del)));
        else { let v; step(() => { v = L.addValue(doc, doc.get(b.dataset.more), T('new_value')); }); const i = v && d.querySelector(`[data-name="${v.id}"]`); i?.focus(); i?.select(); }
      });
    });
    if (r !== 'new') return;
    const x = await newList(); if (x) (d0._open = d0._open || new Set()).add(x.id);
  }
}
