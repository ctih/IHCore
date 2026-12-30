// node --test internal/web/editor/vis.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { Vis, hex, num } from './vis.js';
import { PRODUCTS } from './products.js';
import { BLOCKS } from './blocks.js';
import { S } from './texts.js';
import { sample, EMPTY, FILE, empty, FILE0 } from './sample.mjs';
import { emptyProject, details, setDetails, PARTS } from './details.js';
import { PICTURES, pictureOf } from './icons.js';

const en = x => x[1], da = x => x[0];
const by = (v, tag, name) => [...v.walk()].find(n => n.tag === tag && (name === undefined || v.name(n) === name || v.title(n) === name));
const lines = s => s.split('\n');
// diff: the lines that only one of two texts has.
const diff = (a, b) => { const A = lines(a), B = lines(b); return [A.filter(l => !B.includes(l)), B.filter(l => !A.includes(l))]; };

test('the sample in the repository is up to date', () => {
  assert.ok(Buffer.from(sample().toBytes()).equals(readFileSync(FILE)), 'run node internal/web/editor/sample.mjs');
});

test('a new empty project', () => {
  assert.ok(Buffer.from(empty().toBytes()).equals(readFileSync(FILE0)), 'run node internal/web/editor/sample.mjs');
  const v = emptyProject({ rooms: ['Hall', ' ', 'K\u00f8kken ', 'Hall'], last: 500 });
  assert.deepEqual(v.rooms().map(r => v.name(r)), ['Hall', 'K\u00f8kken']);
  assert.ok(v.dirty); assert.equal(v.changes(), null); assert.equal(v.done.length, 0);
  assert.ok([...v.ids.keys()].every(i => num(i) >> 8 > 500), 'a number of the project before it is used again');
  const again = Vis.fromBytes(v.toBytes()); assert.equal(again.text(), v.text());
  v.addProduct(v.rooms()[0], PRODUCTS[0], da); v.undo(); assert.equal(v.text(), again.text());
});

test('the details of a project', () => {
  for (const v of [empty(), sample()]) { // the sample has no place for them yet
    const before = v.text();
    setDetails(v, { customer: { name: ' \u00c6ble & Co. ', email: 'a@example.com' }, project: { number: '7' } });
    assert.equal(details(v).customer.name, '\u00c6ble & Co.'); assert.equal(details(v).project.number, '7'); assert.equal(details(v).installer.name, '');
    assert.deepEqual(v.root.kids.map(k => k.tag).filter(t => PARTS.some(p => p.tag === t)), v.kid(v.root, 'installer_info') ? PARTS.map(p => p.tag) : ['customer_info', 'project_info']);
    setDetails(v, { customer: { email: '' } }); assert.doesNotMatch(v.text(), /email="/); assert.equal(details(v).customer.name, '\u00c6ble & Co.');
    const n = v.done.length; setDetails(v, details(v)); assert.equal(v.done.length, n);
    v.undo(); v.undo(); assert.equal(v.text(), before);
  }
});

test('every product has a picture', () => {
  for (const p of PRODUCTS) assert.ok(PICTURES[pictureOf(p.set.product_identifier, p.set.icon, p.tag === 'product_airlink')], en(p.name));
});

test('reading and writing changes nothing', () => {
  const bytes = readFileSync(FILE);
  assert.ok(Buffer.from(Vis.fromBytes(bytes).toBytes()).equals(bytes));
  const odd = EMPTY.replace('<groups id', '<!-- a remark -->\t<groups  id').replace('"/>\r\n</utcs', '"  />\n\n</utcs') + '<!-- end -->\n';
  assert.equal(new Vis(odd).text(), odd);
  for (const bad of ['', 'hello', '<a><b></a>', '<a b=c/>', '<a/><b/>', '<a>']) assert.throws(() => new Vis(bad), bad);
});

test('a change alters only its own line', () => {
  const v = sample(), before = v.text(), lamp = by(v, 'product_dataline', 'Wall');
  v.set(lamp, { position: 'K\u00f8kken <1> & "2" \u20ac' });
  const [gone, come] = diff(before, v.text());
  assert.equal(gone.length, 1); assert.equal(come.length, 1);
  assert.match(come[0], /position="K\xf8kken &lt;1&gt; &amp; &quot;2&quot; &#8364;"/);
  assert.equal(v.title(lamp), 'K\u00f8kken <1> & "2" \u20ac');
  v.set(lamp, { position: null });
  assert.doesNotMatch(v.text(), /position=""/); // IHC Visual leaves out what is as usual
  v.undo(); v.undo();
  assert.equal(v.text(), before);
});

test('a room takes its note along', () => {
  const v = sample(), hall = v.rooms()[0];
  v.rename(hall, '  Entr\u00e9 \n'); assert.equal(v.attr(hall, 'note'), 'Entr\u00e9');
  v.set(hall, { note: 'mine' }); v.rename(hall, 'Hall'); assert.equal(v.attr(hall, 'note'), 'mine');
  assert.throws(() => v.rename(hall, ' '));
});

test('undo, redo and what has changed', () => {
  const v = sample(); v.done = []; v.markSaved();
  const steps = [v.text()], hall = v.rooms()[0], bath = v.rooms()[1];
  const step = fn => { fn(); assert.notEqual(v.text(), steps.at(-1)); steps.push(v.text()); };
  step(() => v.addRoom('Attic'));
  step(() => v.addProduct(v.rooms()[2], PRODUCTS[0], da, { position: 'D\u00f8r' }));
  step(() => v.move(by(v, 'product_dataline', 'Wall'), bath));
  step(() => v.remove(by(v, 'functionblock', 'Light with fan')));
  step(() => v.insert(v.rooms()[2], v.clip(by(v, 'functionblock', 'Dimming')), { copy: true }));
  step(() => v.remove(hall));
  assert.equal(v.changes().length, 6);
  for (let i = steps.length - 1; i > 0; i--) { assert.equal(v.text(), steps[i]); assert.ok(v.dirty); v.undo(); }
  assert.equal(v.text(), steps[0]); assert.ok(!v.dirty); assert.equal(v.undo(), null);
  for (let i = 1; i < steps.length; i++) { v.redo(); assert.equal(v.text(), steps[i]); }
  v.markSaved(); v.undo(); v.addRoom('Cellar');
  assert.equal(v.changes(), null); assert.ok(v.dirty);
});

test('a failed change leaves nothing behind', () => {
  const v = sample(), before = v.text(), n = v.done.length;
  assert.throws(() => v.tx({}, () => { v.addRoom('x'); throw new Error('no'); }));
  assert.throws(() => v.insert(v.rooms()[0], v.clip(v.rooms()[0].kids[0]).replaceAll('program_simple', 'program_other')));
  assert.equal(v.text(), before); assert.equal(v.done.length, n);
  assert.equal(new Vis(before).newId('group'), v.newId('group'));
});

test('links: what fits, both halves, and what goes with a deletion', () => {
  const v = sample(), lamp = by(v, 'product_dataline', 'Wall').kids[0], button = by(v, 'product_dataline', 'Door').kids[0];
  const block = by(v, 'functionblock', 'Timed light'), press = by(v, 'resource_input', 'Stay on');
  assert.equal(v.canLink(lamp, button)?.[0], button); // an input can drive an output without a block
  assert.equal(v.canLink(press, button)?.[1], press);
  assert.equal(v.canLink(press, press), null);
  assert.equal(v.canLink(press, by(v, 'airlink_dimming')), null);
  assert.equal(v.canLink(press, v.kid(block, 'outputs').kids[0]), null); // inside one block
  const n = v.links(button).length, a = v.link(press, button);
  assert.equal(v.links(button).length, n + 1); assert.equal(v.links(press)[0].other, button); assert.equal(v.canLink(press, button), null);
  assert.equal(v.affected(block).length, 3);
  v.unlink(a); assert.equal(v.links(press).length, 0); assert.equal(press.end, null);

  const dim = by(v, 'airlink_dimming'), scenes = v.links(dim).filter(l => l.scene);
  assert.deepEqual(scenes.map(l => v.name(l.other)), ['On', 'Off']);
  assert.equal(v.attr(scenes[0].here, 'dimming_value'), '80');
  v.remove(v.owner(dim));
  assert.ok(![...v.walk()].some(x => x.tag === 'scene_link'));
});

test('every product and block, and copies with ids of their own', () => {
  const v = new Vis(EMPTY), room = v.addRoom('All');
  for (const p of PRODUCTS) v.addProduct(room, p, en);
  for (const b of BLOCKS) v.addBlock(room, b, da);
  const ids = [...v.walk()].filter(n => n.id).map(n => n.id);
  assert.equal(new Set(ids).size, ids.length);
  assert.equal(num(v.raw(v.root, 'last_unique_id')), Math.max(...ids.map(i => num(i) >> 8)));
  const n = v.addRoom('Copies');
  for (const x of [...room.kids]) {
    const c = v.insert(n, v.clip(x), { copy: true, name: 'Copy' });
    assert.equal([...v.walk(c)].length, [...v.walk(x)].filter(k => k.tag !== 'link_to_resource').length);
    for (const k of v.walk(c)) for (const r of k._r) assert.ok([...v.walk(c)].some(y => y.id === r), k.tag + ' refers to something outside');
  }
  assert.equal(new Vis(v.text()).text(), v.text());
});

test('a list of values comes with a block, once', () => {
  const v = new Vis(EMPTY), room = v.addRoom('Room'), b = v.clip(v.addBlock(room, BLOCKS[0], en));
  const list = '<enum_definition id="_0x147" name="Mode"><enum_value id="_0x148" name="Day" index="0"/><enum_value id="_0x248" name="Night" index="1"/></enum_definition>';
  const block = b.replace(/<functionblock[^>]*>/, m => m + list).replace(/<settings ([^>]*)\/>/, '<settings $1><resource_enum id="_0x30f" name="Now" typedef="_0x147" inivalue="_0x248"/></settings>');
  for (let i = 0; i < 2; i++) {
    const n = v.kid(v.insert(room, block), 'settings').kids[0];
    assert.equal(v.name(v.get(v.raw(n, 'inivalue'))), 'Night'); assert.equal(v.get(v.raw(n, 'typedef')).up.tag, 'enum_definitions');
  }
  assert.equal([...v.walk()].filter(n => n.tag === 'enum_definition').length, 1);
  assert.deepEqual(v.root.kids.map(n => n.tag), ['enum_definitions', 'groups']);
});

test('every text of the page is there, in both languages', () => {
  const src = ['project.js', 'program.js', 'vis.js', 'logic.js', 'live.js', 'tools.js'].map(f => readFileSync(new URL(f, import.meta.url), 'utf8')).join('\n');
  const used = [...src.matchAll(/\bT\('([a-z0-9_]+)'/g)].map(m => m[1]).filter(k => !k.endsWith('_'));
  for (const m of src.matchAll(/new VisError\('(\w+)'/g)) used.push('e_' + m[1]);
  const go = readFileSync(new URL('../../project/check.go', import.meta.url), 'utf8');
  for (const m of go.matchAll(/^\t(?:Bad|Dup)\w+\s*= "(\w+)"/gm)) used.push('p_' + m[1]);
  for (const m of src.matchAll(/\bT\([^()']*\? '(\w+)' : '(\w+)'\)/g)) used.push(m[1], m[2]);
  for (const p of ['inputs', 'outputs', 'settings', 'internalsettings']) used.push(p, 'about_' + p);
  for (const p of ['event', 'condition', 'action']) used.push(p, 'q_' + p);
  assert.ok(used.length > 250);
  assert.deepEqual([...new Set(used)].filter(k => !S[k]), []);
  for (const [k, x] of Object.entries(S)) {
    assert.ok(x.length === 2 && x[0] && x[1], k);
    assert.deepEqual(x[0].match(/%\w\b/g)?.sort(), x[1].match(/%\w\b/g)?.sort(), k);
  }
});

test('addresses', () => { assert.equal(num('_0x21'), 33); assert.equal(num(undefined), 0); assert.equal(hex(33), '_0x21'); });
