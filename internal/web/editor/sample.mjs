// Writes internal/project/testdata/sample.xml, the invented project that the tests use: all
// own function blocks and some products, linked, and empty.xml, a new project. Run it after a change in this folder:
//
//   node internal/web/editor/sample.mjs
//
// vis.test.mjs checks that the file is up to date.
import { writeFileSync } from 'node:fs';
import { Vis } from './vis.js';
import { BLOCKS } from './blocks.js';
import { PRODUCTS } from './products.js';
import { emptyProject, setDetails } from './details.js';

const EMPTY = `<?xml version="1.0" encoding="ISO-8859-1"?>
<!DOCTYPE utcs_project [
   <!ELEMENT utcs_project ANY>
   <!ATTLIST utcs_project version_major CDATA #REQUIRED
               version_minor CDATA #REQUIRED
               id1 CDATA #REQUIRED
               id2 CDATA #REQUIRED
               icon CDATA "_0x0"
               last_unique_id CDATA #REQUIRED>
   <!ELEMENT groups ANY>
   <!ATTLIST groups id ID #REQUIRED
               name CDATA ""
               icon CDATA "_0x0"
               note CDATA ""
               udf CDATA "">
]>
<utcs_project version_major="4" version_minor="0" id1="_0x5a3c1e01" id2="_0x5a3c1e02" last_unique_id="_0x1">
   <groups id="_0x131" name="Rooms"/>
</utcs_project>
`.replace(/\n/g, '\r\n');

export function sample() {
  const v = new Vis(EMPTY), en = x => x[1];
  const find = (n, tag, i = 0) => [...v.walk(n)].filter(x => x.tag === tag)[i];
  const part = (n, name) => [...v.walk(n)].find(x => v.name(x) === name && x.tag.startsWith('resource_'));
  const product = (room, name, position) => v.addProduct(room, PRODUCTS.find(p => en(p.name) === name) || (() => { throw new Error(name); })(), en, { position });
  const hall = v.addRoom('Hall'), bath = v.addRoom('Bath \u00e6\u00f8\u00e5'), blocks = {};
  for (const b of BLOCKS) blocks[b.key] = v.addBlock(b.key === 'fan' || b.key === 'dim' ? bath : hall, b, en);

  let input = 0, output = 0;
  const wire = r => v.set(r, { address_dataline: '_0x' + (r.tag === 'dataline_input' ? ++input : ++output).toString(16) });
  const plug = (room, position, target, name) => {
    const p = product(room, 'Mini module, 1 button', position), r = find(p, 'dataline_input');
    wire(r); v.link(r, part(blocks[target], name));
  };
  const lamp = (room, position, target, name) => {
    const p = product(room, 'Lamp outlet', position), r = find(p, 'dataline_output');
    wire(r); v.link(part(blocks[target], name), r);
  };
  plug(hall, 'Door', 'onoff', 'Toggle'); lamp(hall, 'Ceiling', 'onoff', 'Light');
  plug(hall, 'Stairs', 'timed', 'Button'); lamp(hall, 'Stairs', 'timed', 'Light');
  plug(hall, 'Motion', 'motion', 'Motion'); lamp(hall, 'Wall', 'motion', 'Light');
  plug(bath, 'Door', 'fan', 'Light button'); lamp(bath, 'Ceiling', 'fan', 'Light'); lamp(bath, 'Fan', 'fan', 'Fan');

  const dimmer = v.addProduct(bath, PRODUCTS.find(p => p.tag === 'product_airlink' && p.kids.some(k => k.tag === 'airlink_dimming')), en, { position: 'Mirror', serialnumber: '_0x6f0000000001' });
  const level = find(dimmer, 'airlink_dimming');
  const scene = name => [...v.walk(blocks.dim)].find(x => x.tag === 'resource_scene' && v.name(x) === name);
  v.link(scene('On'), level, 80); v.link(scene('Off'), level, 0);
  v.link(level, part(blocks.dim, 'Light level'));
  return v;
}

export function empty() {
  const v = emptyProject({ rooms: ['Hall', 'Bath'], last: 300, now: new Date(2026, 0, 2, 3, 4), id1: 0x5a3c1e01, id2: 0x5a3c1e02 });
  setDetails(v, { customer: { name: 'Test', city: 'K\u00f8ge' } });
  v.addProduct(v.rooms()[0], PRODUCTS.find(p => p.name[1] === 'Lamp outlet'), x => x[1], { position: 'Ceiling' });
  v.done = []; return v;
}

export { EMPTY };
export const FILE0 = new URL('../../project/testdata/empty.xml', import.meta.url);
export const FILE = new URL('../../project/testdata/sample.xml', import.meta.url);
if (process.argv[1]?.endsWith('sample.mjs')) { writeFileSync(FILE, sample().toBytes()); writeFileSync(FILE0, empty().toBytes()); }
