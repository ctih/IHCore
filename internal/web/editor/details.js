// A new empty project, and what a project tells about itself: customer, installer and drawing.

import { Vis } from './vis.js';

const HEAD = `<?xml version="1.0" encoding="ISO-8859-1"?>
<!DOCTYPE utcs_project [
   <!ELEMENT utcs_project ANY>
   <!ATTLIST utcs_project version_major CDATA #REQUIRED
               version_minor CDATA #REQUIRED
               id1 CDATA #REQUIRED
               id2 CDATA #REQUIRED
               icon CDATA "_0x0"
               last_unique_id CDATA #REQUIRED>
]>
`;

// emptyProject makes a project with only its rooms. last is the highest number that the project
// before it has used: what Philips Hue and Home Assistant know by number must not find
// something else there.
export function emptyProject({ rooms = [], last = 0, now = new Date(), id1 = random(), id2 = random() } = {}) {
  const v = new Vis((HEAD + `<utcs_project version_major="4" version_minor="0" id1="_0x${id1.toString(16)}" id2="_0x${id2.toString(16)}" last_unique_id="_0x${last.toString(16)}"/>\n`).replace(/\n/g, '\r\n'));
  v.tx({ op: 'new' }, () => {
    const add = (tag, values, kids) => v._add(v.root, v._make(tag, values, kids));
    add('modified', { year: String(now.getFullYear()), month: String(now.getMonth() + 1), day: String(now.getDate()), hour: String(now.getHours()), minute: String(now.getMinutes()) });
    for (const p of PARTS) add(p.tag);
    add('enum_definitions'); add('groups', { icon: '_0x16' });
    add('documentation_modules', {}, [v._make('dataline_input_modules'), v._make('dataline_output_modules')]);
    for (const r of new Set(rooms.map(r => r.replace(/\s+/g, ' ').trim()).filter(Boolean))) v.addRoom(r);
  });
  v.done = []; v.saved = -1; v.fresh = true;
  return v;
}
const random = () => 1 + Math.floor(Math.random() * 0x7ffffffe);

const WHO = ['name', 'address', 'zipcode', 'city', 'country', 'phone', 'mobilephone', 'email'];
export const PARTS = [
  { tag: 'customer_info', key: 'customer', fields: WHO }, { tag: 'installer_info', key: 'installer', fields: WHO },
  { tag: 'project_info', key: 'project', fields: ['number', 'drawing', 'type', 'programmer', 'description'] },
];

// details reads them as { customer: { name: ... }, ... }.
export function details(doc) {
  return Object.fromEntries(PARTS.map(p => { const n = doc.kid(doc.root, p.tag); return [p.key, Object.fromEntries(p.fields.map(f => [f, n && doc.attr(n, f) || '']))]; }));
}

// setDetails writes what is different.
export function setDetails(doc, all) {
  const was = details(doc);
  return doc.tx({ op: 'details' }, () => {
    PARTS.forEach((p, i) => {
      const list = p.fields.map(f => [f, (all[p.key]?.[f] ?? was[p.key][f]).trim()]).filter(([f, v]) => v !== was[p.key][f]); if (!list.length) return;
      const n = doc.kid(doc.root, p.tag);
      if (n) { doc.set(n, Object.fromEntries(list.map(([f, v]) => [f, v || null]))); return; }
      const before = ['modified', ...PARTS.slice(0, i).map(x => x.tag)], at = doc.root.kids.filter(k => before.includes(k.tag)).length;
      doc._add(doc.root, doc._make(p.tag, Object.fromEntries(list)), at);
    });
  });
}
