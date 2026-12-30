// Changing what is inside a function block: its resources, its programs and the lists of
// values. Each function takes the document (vis.js) first, and each is one step to undo.
//
// No page code in here: logic.test.mjs runs it in Node.

import { Vis, VisError, PARTNER } from './vis.js';
import { method, methods, operandFits, valueOf, KINDS, CASES } from './methods.js';

export const PARTS = ['inputs', 'outputs', 'settings', 'internalsettings'];
const LINES = { event: '_0xc', condition: '_0x1a', action: '_0x9' };
const HOLDS = {
  programs: ['program_simple'], events: ['event', 'event_power'], conditions: ['condition', 'conditions'], program_case: ['case_action'],
  actions: ['action', 'program_sub', 'program_case'], case_action: ['action', 'program_sub', 'program_case'], enum_definition: ['enum_value'],
};

export const isLine = n => n?.tag in LINES;
export const isRes = n => !!n && n.tag.startsWith('resource_') && PARTS.includes(n.up?.tag);
export const blockOf = (doc, n) => doc.up(n, x => x.tag === 'functionblock');
export const programOf = (doc, n) => doc.up(n, x => x.tag === 'program_simple');
export const locked = (doc, n) => { const b = blockOf(doc, n); return !!b && doc.attr(b, 'locked') === 'yes'; };
// holds tells which things can be in an element of a program.
export const holds = n => HOLDS[n?.tag] || [];

const label = (doc, n) => { const p = programOf(doc, n), b = blockOf(doc, n); return p ? { op: 'prog', id: p.id, name: doc.name(p), in: b.id } : { op: 'set', id: (isRes(n) ? n : b).id }; };
const kids = (doc, n, tag) => n ? n.kids.filter(k => k.tag === tag) : [];
const typedef = (doc, n) => doc.raw(n, 'typedef');
const like = (doc, a, b) => operandFits(a.tag, b.tag) && typedef(doc, a) === typedef(doc, b);
const change = (doc, n, fn) => { if (locked(doc, n)) throw new VisError('locked'); return doc.tx(label(doc, n), fn); };

// ---- reading ----

// resources lists the inputs, outputs, settings and internal values of a block.
export const resources = (doc, block) => PARTS.flatMap(p => (doc.kid(block, p)?.kids || []).filter(isRes));

// line describes an event, condition or action: what it is about, the method, and what it is
// compared with: own is a value that belongs to the line.
export function line(doc, n) {
  const res = doc.get(doc.raw(n, 'link1')), op = doc.get(doc.raw(n, 'link2')), num = parseInt((doc.raw(n, 'method') || '').replace('_0x', ''), 16) || 0;
  return { res, op, own: !!op && op.up === n, num, m: res && method(n.tag, res.tag, num) };
}

// subjects lists the resources that can have an event, a condition or an action, or that a
// "case" can choose by.
export const subjects = (doc, block, what) => resources(doc, block).filter(r => what === 'case' ? CASES.includes(r.tag) : methods(what, r.tag).some(m => m.offered));
export const operands = (doc, block, r) => resources(doc, block).filter(x => x !== r && like(doc, r, x));

// used lists the places in the programs that have to do with a resource.
export function used(doc, r) {
  const out = new Set();
  for (const x of doc.refs.get(r.id) || []) if (isLine(x) || x.tag === 'program_case') out.add(x); else if (x.tag === 'case_action') out.add(x.up);
  return [...out];
}

// ---- resources ----

export function addRes(doc, block, part, tag, name, list, at) {
  const p = doc.kid(block, part); if (!KINDS.some(k => k.tag === tag && k.in.includes(part))) throw new VisError('tag', tag);
  if (locked(doc, block)) throw new VisError('locked');
  return doc.tx({ op: 'add', name }, () => doc._add(p, doc._make(tag, { name, ...valueOf(tag, tag === 'resource_enum' ? first(doc, list) : undefined) }), at));
}

function first(doc, list) {
  const v = list && doc.kid(list, 'enum_value'); if (!v) throw new VisError('enum', list ? doc.name(list) : '');
  return { typedef: list.id, inivalue: v.id };
}

// removeRes also takes the lines of the programs that use it.
export function removeRes(doc, r) {
  if (locked(doc, r)) throw new VisError('locked');
  doc.tx({ op: 'remove', id: r.id, name: doc.name(r) }, () => {
    for (const x of used(doc, r)) if (doc.get(x.id) === x) doc.remove(x);
    doc.remove(r);
  });
}

// setList gives a value from a list another list.
export function setList(doc, r, list) {
  if (used(doc, r).length || doc.links(r).length) throw new VisError('used', doc.name(r));
  change(doc, r, () => doc.set(r, first(doc, list)));
}

// ---- programs ----

const make = (doc, tag, name, icon, more, kids) => doc._make(tag, { name, icon, ...more }, kids);

export function addProgram(doc, block, name, pick, at) {
  if (locked(doc, block)) throw new VisError('locked');
  return doc.tx({ op: 'add', name }, () => doc._add(doc.kid(block, 'programs'), make(doc, 'program_simple', name, '_0x7', {}, [
    make(doc, 'events', pick(['H\u00e6ndelser', 'Events']), '_0xb'), make(doc, 'actions', pick(['Kommandoer', 'Actions']), '_0x8', { type: '_0x2' })]), at));
}

const constant = (doc, r, pick) => doc._make(r.tag, { name: pick(KINDS.find(k => k.tag === r.tag).name), ...valueOf(r.tag, r.tag === 'resource_enum' ? { typedef: typedef(doc, r), inivalue: doc.raw(r, 'inivalue') } : undefined) });
const code = n => '_0x' + n.toString(16);

// addLine puts an event, a condition or an action in a program.
export function addLine(doc, up, what, r, num, pick, at) {
  const m = method(what, r.tag, num); if (!m || !holds(up).includes(what)) throw new VisError('method');
  return change(doc, up, () => {
    const c = m.op ? constant(doc, r, pick) : null, id = c && /id="([^"]*)"/.exec(c.open)[1];
    return doc._add(up, make(doc, what, pick(m.text), LINES[what], { link1: r.id, link2: id, method: code(num) }, c ? [c] : []), at);
  });
}

// setLine changes a line. op is another resource, or null for a value of its own. A method
// that the new resource does not have becomes its first one.
export function setLine(doc, n, { res, num, op }, pick) {
  const was = line(doc, n), r = res || was.res, list = methods(n.tag, r.tag);
  const m = list.find(x => x.num === (num ?? was.num)) || list.find(x => x.offered); if (!m) throw new VisError('method');
  if (op === undefined) op = was.op && !was.own ? was.op : null;
  if (op && (!like(doc, r, op) || op === r)) op = null;
  change(doc, n, () => {
    let own = was.own ? was.op : null;
    if (own && (!m.op || op || own.tag !== r.tag || typedef(doc, own) !== typedef(doc, r))) { doc._del(own); own = null; }
    if (m.op && !op && !own) own = doc._add(n, constant(doc, r, pick));
    doc._set(n, { name: doc._encode(pick(m.text)), note: null, link1: r.id, link2: m.op ? (op || own).id : null, method: code(m.num) });
  });
}

export const canPower = (doc, events) => events.tag === 'events' && !doc.kid(events, 'event_power');
export const addPower = (doc, events, pick, at) => change(doc, events, () => doc._add(events, make(doc, 'event_power', pick(['Ved start', 'At start']), '_0xc'), at));

// addSub adds "if … then … otherwise …".
export const addSub = (doc, up, pick, at) => change(doc, up, () => doc._add(up, make(doc, 'program_sub', pick(['Hvis', 'If']), '_0x7', {}, [
  make(doc, 'conditions', pick(['Betingelser', 'Conditions']), '_0x16'), make(doc, 'actions', pick(['S\u00e5', 'Then']), '_0x8', { type: '_0x1' }),
  make(doc, 'actions', pick(['Ellers', 'Otherwise']), '_0x8')]), at));
export const addGroup = (doc, up, pick, at) => change(doc, up, () => doc._add(up, make(doc, 'conditions', pick(['Betingelser', 'Conditions']), '_0x16', { type: 'or' }), at));

// addCase adds a choice by a value. A list of values gets a branch for each.
export const addCase = (doc, up, r, pick, at) => change(doc, up, () => {
  const c = doc._add(up, make(doc, 'program_case', 'Case (%LT)', '_0x7', { link: r.id }, [make(doc, 'actions', pick(['Ellers', 'Otherwise']), '_0x8', { type: '_0x1' })]), at);
  if (r.tag === 'resource_enum') for (const v of kids(doc, doc.get(typedef(doc, r)), 'enum_value').slice(0, 16)) branch(doc, c, r, v.id, pick);
  return c;
});
function branch(doc, c, r, value, pick) {
  const k = constant(doc, r, pick), a = make(doc, 'case_action', 'Case', '_0x8', { variable: r.id, value: /id="([^"]*)"/.exec(k.open)[1] }, [k]);
  doc._add(c, a, kids(doc, c, 'case_action').length);
  if (value !== undefined) doc._set(k, { inivalue: value });
  return a;
}

export const branchValue = (doc, a) => doc.get(doc.raw(a, 'value'));
const DAYS = ['monday', 'tuesday', 'wednesday', 'thursday', 'friday', 'saturday', 'sunday'];
const taken1 = (doc, c) => kids(doc, c, 'case_action').map(a => doc.attr(branchValue(doc, a), 'inivalue'));
// left lists the values that have no branch yet, or is null when they can't be counted.
function left(doc, c) {
  const r = doc.get(doc.raw(c, 'link')), all = r?.tag === 'resource_enum' ? kids(doc, doc.get(typedef(doc, r)), 'enum_value').map(v => v.id) : r?.tag === 'resource_weekday' ? DAYS : null, t = taken1(doc, c);
  return all && all.filter(v => !t.includes(v));
}
export const canBranch = (doc, c) => !!doc.get(doc.raw(c, 'link')) && left(doc, c)?.length !== 0;
// addBranch adds a branch for the first value that has none.
export const addBranch = (doc, c, pick) => change(doc, c, () => {
  if (!canBranch(doc, c)) throw new VisError('place');
  const r = doc.get(doc.raw(c, 'link')), some = left(doc, c), taken = taken1(doc, c);
  if (some) return branch(doc, c, r, some[0], pick);
  let v = taken.length ? Math.max(...taken.map(Number)) + 1 : 1; if (!Number.isInteger(v)) v = 1;
  return branch(doc, c, r, String(v), pick);
});

// setCase lets a choice go by another value. Branches of another type begin anew.
export const setCase = (doc, c, r, pick) => change(doc, c, () => {
  const was = doc.get(doc.raw(c, 'link')); doc._set(c, { link: r.id });
  const list = r.tag === 'resource_enum' ? kids(doc, doc.get(typedef(doc, r)), 'enum_value') : [];
  kids(doc, c, 'case_action').forEach((a, i) => {
    let k = branchValue(doc, a);
    if (!was || !k || k.tag !== r.tag || typedef(doc, k) !== typedef(doc, r)) {
      const n = doc._add(a, constant(doc, r, pick), 0); if (list[i]) doc._set(n, { inivalue: list[i].id });
      if (k && k.up === a) doc._del(k);
      k = n;
    }
    doc._set(a, { variable: r.id, value: k.id });
  });
});

// ---- moving, copying, deleting ----

// canMove tells whether something can go into another element of the same block.
export function canMove(doc, n, up) {
  if (!n || !up || blockOf(doc, n) !== blockOf(doc, up) || doc.up(up, x => x === n)) return false;
  if (n.tag === 'case_action' && up.tag === 'program_case' && doc.raw(up, 'link') !== doc.raw(n, 'variable')) return false; // it goes by something else
  if (!isRes(n)) return holds(up).includes(n.tag) && !(n.tag === 'event_power' && n.up !== up && !canPower(doc, up));
  return PARTS.includes(up.tag) && (up === n.up || !doc.links(n).length && KINDS.some(k => k.tag === n.tag && k.in.includes(up.tag)));
}
export function move(doc, n, up, at) {
  if (!canMove(doc, n, up)) throw new VisError('place');
  if (up.tag === 'program_case') at = Math.min(at ?? Infinity, kids(doc, up, 'case_action').length); // the branches stay before "otherwise"
  if (up.tag === 'case_action') at = Math.max(at ?? Infinity, 1); // after its value
  const l = isRes(n) || n.tag === 'program_simple' ? { op: 'move', id: n.id, name: doc.name(n) } : label(doc, n);
  if (locked(doc, n)) throw new VisError('locked');
  doc.move(n, up, Math.min(at, up.kids.length), l);
}

// duplicate puts a copy after something. What is inside gets new ids, links stay behind.
export function duplicate(doc, n, name) {
  if (locked(doc, n)) throw new VisError('locked');
  return doc.tx(name ? { op: 'add', name } : label(doc, n), () => {
    const map = new Map(); for (const x of doc.walk(n)) if (x.id && !PARTNER.has(x.tag)) map.set(x.id, doc.newId(x.tag));
    const copy = x => {
      const k = x.kids.filter(y => !PARTNER.has(y.tag)).map(copy);
      let open = x.open.replace(/(\s[\w.:-]+=")(_0x[0-9a-f]+)"/gi, (all, a, id) => map.has(id) ? a + map.get(id) + '"' : all);
      if (x.kids.length && !k.length) open = open.replace(/\s*>$/, '/>');
      const c = { tag: x.tag, open, pre: '', end: k.length ? `</${x.tag}>` : null, kids: k, up: null, id: '' }; for (const y of k) y.up = c;
      return c;
    };
    const c = doc._add(n.up, copy(n), n.up.kids.indexOf(n) + 1);
    if (name) doc._set(c, { name: doc._encode(name) });
    return c;
  });
}

export function removeLine(doc, n) {
  if (locked(doc, n)) throw new VisError('locked');
  doc.remove(n, n.tag === 'program_simple' ? undefined : label(doc, n));
}
export const setPart = (doc, n, values) => change(doc, n, () => doc.set(n, values));

// ---- whole blocks ----

export function newBlock(doc, room, name, pick, at, today = new Date()) {
  const part = (tag, icon, da, en) => make(doc, tag, pick([da, en]), icon);
  return doc.tx({ op: 'add', name }, () => doc._add(room, make(doc, 'functionblock', name, '_0xf', {
    master_name: name, master_date_year: String(today.getFullYear()), master_date_month: String(today.getMonth() + 1), master_date_day: String(today.getDate()),
  }, [part('inputs', '_0x4', 'Indgange', 'Inputs'), part('outputs', '_0x14', 'Udgange', 'Outputs'), part('settings', '_0xd', 'Indstillinger', 'Settings'),
    part('internalsettings', '_0x13', 'Interne', 'Internal'), part('programs', '_0x19', 'Programmer', 'Programs')]), at));
}

// setLock locks a block or opens it. An opened one is no longer its maker's: IHC Visual takes
// that mark away too.
export const setLock = (doc, b, on) => doc.set(b, on ? { locked: 'yes', icon: '_0x10' } : { locked: null, master_schneider_electric: null, icon: '_0xf' }, { op: 'set', id: b.id });

// file gives a block as the text of an .ifb: without links to the outside, and with only the
// types it has.
export function file(doc, b) {
  const v = new Vis(doc.clip(b)), nl = v.nl;
  v.tx({}, () => { for (const x of [...v.walk()]) if (PARTNER.has(x.tag) && !v.get(v.raw(x, 'link'))) v._del(x); });
  const tags = new Set([...v.walk()].map(x => x.tag));
  v.head = v.head.replace(/[ \t]*<!(?:ELEMENT|ATTLIST)\s+([\w.-]+)(?:[^>"]|"[^"]*")*>\s*?\r?\n/g, (all, tag) => tags.has(tag) ? all : '');
  const lay = (x, d) => { x.pre = d ? nl + '   '.repeat(d) : ''; if (x.end !== null) x.end = nl + '   '.repeat(d) + `</${x.tag}>`; for (const k of x.kids) lay(k, d + 1); };
  lay(v.root, 0); v.tail = nl;
  return v;
}

// ---- lists of values ----

export const lists = doc => kids(doc, doc.kid(doc.root, 'enum_definitions'), 'enum_definition');
export const values = (doc, list) => kids(doc, list, 'enum_value');
export const listUsed = (doc, x) => (doc.refs.get(x.id) || new Set()).size;
// Lists with a type of their own belong to IHC Visual.
export const listFixed = (doc, list) => (doc.attr(list, 'typeid') || '_0x0') !== '_0x0';

export function addList(doc, name, names) {
  names = names.map(x => x.trim()).filter(Boolean); if (!name.trim()) throw new VisError('name'); if (!names.length) throw new VisError('enum', name);
  return doc.tx({ op: 'add', name }, () => {
    const root = doc.root, defs = doc.kid(root, 'enum_definitions') ||
      doc._add(root, doc._make('enum_definitions', { name: 'Enumerator definitioner' }), root.kids.indexOf(doc.kid(root, 'groups')));
    return doc._add(defs, doc._make('enum_definition', { name: name.trim() }, names.map((x, i) => doc._make('enum_value', { name: x, index: String(i) }))));
  });
}
export const addValue = (doc, list, name) => doc.tx({ op: 'set', id: list.id, name: doc.name(list) }, () =>
  doc._add(list, doc._make('enum_value', { name, index: String(1 + Math.max(-1, ...values(doc, list).map(v => Number(doc.attr(v, 'index')) || 0))) })));
export function removeList(doc, x) { // a list, or one of its values
  if (listUsed(doc, x) || values(doc, x).some(v => listUsed(doc, v))) throw new VisError('used', doc.name(x));
  if (x.tag === 'enum_value' && values(doc, x.up).length < 2) throw new VisError('enum', doc.name(x.up));
  doc.remove(x);
}
