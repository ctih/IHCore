// node --test internal/web/editor/
import test from 'node:test';
import assert from 'node:assert/strict';
import { Vis } from './vis.js';
import * as L from './logic.js';
import { methods, method, KINDS } from './methods.js';
import { sample, EMPTY } from './sample.mjs';

const en = x => x[1];
const by = (v, tag, name) => [...v.walk()].find(n => n.tag === tag && v.name(n) === name);
const res = (v, b, name) => L.resources(v, b).find(r => v.name(r) === name);
const diff = (a, b) => { const A = a.split('\n'), B = b.split('\n'); return [A.filter(l => !B.includes(l)), B.filter(l => !A.includes(l))]; };

// sound checks what must be true of every document: ids once, nothing refers to nothing.
function sound(v) {
  const again = new Vis(v.text()); assert.equal(again.text(), v.text());
  const all = [...again.walk()].filter(n => n.id); assert.equal(new Set(all.map(n => n.id)).size, all.length);
  for (const n of again.walk()) {
    for (const r of n._r) assert.ok(again.get(r), `${n.tag} ${n.open} refers to nothing`);
    if (n.tag !== again.root.tag) assert.match(n.pre, new RegExp('^\\r\\n' + '   '.repeat([...function* () { for (let x = n.up; x; x = x.up) yield x; }()].length) + '$'), n.open);
    if (L.isLine(n)) { const l = L.line(again, n); assert.ok(l.m, n.open); assert.equal(!!l.op, l.m.op, n.open); }
  }
}

test('a block from nothing', () => {
  const v = new Vis(EMPTY), room = v.addRoom('Room'), before = v.text(), b = L.newBlock(v, room, 'Mine', en, undefined, new Date(2027, 0, 2));
  assert.equal(v.attr(b, 'master_date_year'), '2027'); assert.ok(!L.locked(v, b));
  const press = L.addRes(v, b, 'inputs', 'resource_input', 'Press'), light = L.addRes(v, b, 'outputs', 'resource_output', 'Light'), time = L.addRes(v, b, 'settings', 'resource_timer', 'Time');
  assert.throws(() => L.addRes(v, b, 'inputs', 'resource_scene', 'x'));
  assert.throws(() => L.addRes(v, b, 'settings', 'resource_enum', 'x'));
  const p = L.addProgram(v, b, 'Press', en), [events, actions] = p.kids;
  const e = L.addLine(v, events, 'event', press, 10, en); L.addPower(v, events, en); assert.ok(!L.canPower(v, events));
  L.addLine(v, actions, 'action', light, 35, en);
  const s = L.addSub(v, actions, en), [conds, then, other] = s.kids;
  L.addLine(v, conds, 'condition', light, 10, en); L.addLine(v, then, 'action', time, 190, en); L.addLine(v, other, 'action', time, 220, en);
  const g = L.addGroup(v, conds, en), c = L.addLine(v, g, 'condition', time, 50, en);
  assert.ok(L.line(v, c).own); assert.equal(v.attr(L.line(v, c).op, 'minute'), '1');
  assert.throws(() => L.addLine(v, events, 'action', light, 10, en));
  assert.throws(() => L.addLine(v, events, 'event', light, 77, en));
  sound(v);
  assert.match(v.text(), new RegExp(`<event id="${e.id}" name="%P -&gt; ON" icon="_0xc" link1="${press.id}" method="_0xa"/>`));
  while (v.text() !== before) assert.ok(v.undo());
  while (v.redo()); sound(v);
});

test('every method can be chosen, and changed to every other', () => {
  const v = new Vis(EMPTY), b = L.newBlock(v, v.addRoom('Room'), 'All', en), list = L.addList(v, 'Mode', ['Day', 'Night']), all = [];
  for (const k of KINDS) for (const n of [1, 2]) all.push(L.addRes(v, b, k.in[0], k.tag, k.tag + n, list));
  const p = L.addProgram(v, b, 'P', en), s = L.addSub(v, p.kids[1], en), at = { event: p.kids[0], condition: s.kids[0], action: s.kids[1] };
  for (const what of ['event', 'condition', 'action']) {
    const can = L.subjects(v, b, what); assert.equal(can.length, what === 'action' ? 32 : 30);
    let one;
    for (const r of can) for (const m of methods(what, r.tag)) {
      const n = L.addLine(v, at[what], what, r, m.num, en), l = L.line(v, n);
      assert.equal(l.own, m.op); assert.ok(m.text?.length === 2 && m.text.every(Boolean), what + r.tag + m.num); assert.equal(m.text[0].includes('%S'), m.op, m.text[0]);
      one = one || n;
      L.setLine(v, one, { res: r, num: m.num }, en);
      const x = L.line(v, one); assert.equal(x.res, r); assert.equal(x.num, m.num); assert.equal(one.kids.length, m.op ? 1 : 0);
      if (!m.op) continue;
      const others = L.operands(v, b, r); assert.ok(others.length && !others.includes(r));
      L.setLine(v, one, { op: others.at(-1) }, en); assert.equal(L.line(v, one).op, others.at(-1)); assert.equal(one.kids.length, 0);
      L.setLine(v, one, { op: null }, en); assert.ok(L.line(v, one).own);
    }
  }
  L.setLine(v, at.event.kids[0], { res: all[0], num: 10 }, en);
  L.setLine(v, at.event.kids[0], { res: L.subjects(v, b, 'event').find(r => r.tag === 'resource_weekday') }, en);
  assert.equal(L.line(v, at.event.kids[0]).num, 5); // it has no 10
  sound(v);
});

test('a case, and its branches', () => {
  const v = new Vis(EMPTY), b = L.newBlock(v, v.addRoom('Room'), 'B', en), list = L.addList(v, 'Mode', ['Day', 'Night', 'Away']);
  const mode = L.addRes(v, b, 'inputs', 'resource_enum', 'Mode', list), n = L.addRes(v, b, 'inputs', 'resource_integer', 'N'), day = L.addRes(v, b, 'inputs', 'resource_weekday', 'D'), light = L.addRes(v, b, 'outputs', 'resource_output', 'L');
  const p = L.addProgram(v, b, 'P', en), c = L.addCase(v, p.kids[1], mode, en);
  assert.deepEqual(c.kids.map(k => k.tag), ['case_action', 'case_action', 'case_action', 'actions']);
  assert.deepEqual(c.kids.slice(0, 3).map(a => v.name(v.get(v.attr(L.branchValue(v, a), 'inivalue')))), ['Day', 'Night', 'Away']);
  const line = L.addLine(v, c.kids[1], 'action', light, 10, en); assert.equal(c.kids[1].kids[1], line);
  L.setCase(v, c, n, en); assert.equal(L.branchValue(v, c.kids[0]).tag, 'resource_integer'); assert.equal(c.kids[1].kids[1], line); assert.equal(c.kids[1].kids[0], L.branchValue(v, c.kids[1]));
  L.addBranch(v, c, en); assert.equal(v.attr(L.branchValue(v, c.kids[3]), 'inivalue'), '1');
  L.setCase(v, c, day, en); L.addBranch(v, c, en); assert.equal(v.attr(L.branchValue(v, c.kids[4]), 'inivalue'), 'tuesday');
  L.move(v, c.kids[0], c, 6); assert.equal(c.kids.at(-1).tag, 'actions');
  L.move(v, line, c.kids[0], 0); assert.equal(c.kids[0].kids[1], line);
  assert.deepEqual(L.used(v, day), [c]);
  const other = L.addCase(v, p.kids[1], mode, en), same = L.addCase(v, p.kids[1], day, en); // a branch only fits where the same value decides
  assert.ok(!L.canMove(v, c.kids[0], other)); assert.throws(() => L.move(v, c.kids[0], other, 0)); assert.ok(L.canMove(v, c.kids[0], same));
  L.removeLine(v, other); L.removeLine(v, same);
  sound(v);
  L.removeRes(v, day); assert.equal(p.kids[1].kids.length, 0); sound(v);
});

test('moving, copying and deleting', () => {
  const v = sample(), b = by(v, 'functionblock', 'Light with motion'), before = v.text(), steps = v.done.length;
  const p = by(v, 'program_simple', 'Motion'), sub = p.kids[1].kids[2], stop = p.kids[1].kids[0];
  assert.ok(L.canMove(v, stop, sub.kids[1])); assert.ok(!L.canMove(v, sub, sub.kids[1])); assert.ok(!L.canMove(v, stop, sub.kids[0]));
  assert.ok(!L.canMove(v, stop, by(v, 'functionblock', 'Delay').kids.at(-1).kids[0].kids[1])); // in another block
  L.move(v, stop, sub.kids[1], 0); assert.equal(sub.kids[1].kids[0], stop); sound(v);
  const [gone, come] = diff(before, v.text()); assert.equal(gone.length, 1); assert.equal(come[0].trim(), gone[0].trim()); assert.equal(come.length, 1); // only further in
  const c = L.duplicate(v, sub); assert.equal([...v.walk(c)].length, [...v.walk(sub)].length); assert.equal(L.line(v, c.kids[0].kids[0]).res, L.line(v, sub.kids[0].kids[0]).res); sound(v);
  const q = L.duplicate(v, p, 'Motion 2'); assert.equal(v.name(q), 'Motion 2'); sound(v);
  const light = res(v, b, 'Light'), l2 = L.duplicate(v, light, 'Light 2'); assert.equal(v.links(l2).length, 0); assert.equal(l2.end, null); sound(v);
  assert.ok(L.used(v, light).length > 5); L.removeRes(v, light); assert.equal(v.get(light.id), null); sound(v);
  L.removeLine(v, q); sound(v);
  while (v.done.length > steps) v.undo();
  assert.equal(v.text(), before);
});

test('moving a resource to another part', () => {
  const v = sample(), b = by(v, 'functionblock', 'Light with motion'), t = res(v, b, 'Goes off after'), light = res(v, b, 'Light');
  assert.ok(L.canMove(v, t, v.kid(b, 'internalsettings'))); assert.ok(!L.canMove(v, light, v.kid(b, 'settings'))); assert.ok(L.canMove(v, light, light.up));
  L.move(v, t, v.kid(b, 'internalsettings')); assert.equal(t.up.tag, 'internalsettings'); sound(v);
});

test('a locked block stays as it is', () => {
  const v = sample(), b = by(v, 'functionblock', 'Timed light'); L.setLock(v, b, true);
  const before = v.text(), p = v.kid(b, 'programs').kids[0], r = L.resources(v, b)[0];
  for (const f of [() => L.addRes(v, b, 'inputs', 'resource_input', 'x'), () => L.removeRes(v, r), () => L.addProgram(v, b, 'x', en), () => L.removeLine(v, p), () => L.duplicate(v, p, 'x'), () => L.setPart(v, r, { note: 'x' }),
    () => L.setLine(v, p.kids[0].kids[0], { num: 20 }, en), () => L.addSub(v, p.kids[1], en), () => L.addPower(v, p.kids[0], en), () => L.move(v, p.kids[1].kids[1], p.kids[1], 0)]) assert.throws(f, /locked/);
  assert.equal(v.text(), before);
  v.set(b, { master_schneider_electric: 'yes' }); L.setLock(v, b, false);
  assert.ok(!/locked=|master_schneider/.test(b.open)); L.setLine(v, p.kids[0].kids[0], { num: 20 }, en);
});

test('lists of values', () => {
  const v = new Vis(EMPTY), b = L.newBlock(v, v.addRoom('Room'), 'B', en), a = L.addList(v, 'Mode', ['Day', '', ' Night ']), x = L.addList(v, 'Other', ['1']);
  assert.deepEqual(L.values(v, a).map(n => v.name(n)), ['Day', 'Night']);
  assert.throws(() => L.addList(v, 'Empty', [' ']));
  const r = L.addRes(v, b, 'settings', 'resource_enum', 'M', a), n = L.addValue(v, a, 'Away'); assert.equal(v.attr(n, 'index'), '2');
  L.setList(v, r, x); assert.equal(L.listUsed(v, a), 0); L.setList(v, r, a);
  const e = L.addLine(v, L.addProgram(v, b, 'P', en).kids[0], 'event', r, 30, en); assert.throws(() => L.setList(v, r, x), /used/);
  v.set(L.line(v, e).op, { inivalue: n.id });
  assert.throws(() => L.removeList(v, n), /used/); assert.throws(() => L.removeList(v, a), /used/); L.removeList(v, x); L.removeList(v, L.values(v, a)[1]);
  assert.throws(() => L.removeList(v, L.values(v, a)[0]));
  sound(v);
});

test('a block as a file, and back', () => {
  const v = sample(), room = v.rooms()[0];
  for (const b of [...v.walk()].filter(n => n.tag === 'functionblock')) {
    const f = L.file(v, b), text = f.text();
    assert.ok(!/link_to_resource|link_from_resource|scene_link|utcs_project/.test(text), v.name(b));
    assert.match(text, /^<\?xml [^\n]*\r\n<!DOCTYPE functionblock \[\r\n/); assert.match(text, /\r\n<functionblock [^\n]*>\r\n   <inputs /); assert.match(text, /\r\n<\/functionblock>\r\n$/);
    const n = v.insert(room, text); assert.deepEqual([...v.walk(n)].map(x => x.tag), [...f.walk()].map(x => x.tag));
  }
  sound(v);
});

test('the texts of the numbers', () => {
  assert.equal(en(method('condition', 'resource_time', 65).text), 'The time is %P or later'); assert.equal(en(method('event', 'resource_flag', 10).text), '%P -> ON');
  assert.equal(method('event', 'resource_scene', 10), null); assert.deepEqual(methods('event', 'dataline_input'), []);
});
