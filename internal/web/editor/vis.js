// An IHC project (.vis) or function block (.ifb) as a document that can be edited.
//
// The text of the file is split into its elements, and each keeps the exact text it came
// with. Only elements that are changed are written anew, so everything this program does
// not know survives, and undoing all changes gives the same bytes again.
//
// No page code in here: vis.test.mjs runs it in Node.

import { block } from './blocks.js';

// The last two hex digits of an id tell the type of the element. internal/project/check.go
// has the same table.
export const TYPE = {
  action: 0xca, actions: 0x66, airlink_dimmer_decrease: 0x60, airlink_dimmer_increase: 0x5f,
  airlink_dimming: 0x5d, airlink_input: 0x5c, airlink_relay: 0x5e, case_action: 0x66,
  condition: 0xc9, conditions: 0x65, dataline_input: 0x5a, dataline_input_modules: 0x35,
  dataline_output: 0x5b, dataline_output_modules: 0x36, dimmer_setting_dimming_rate: 0x73,
  dimmer_setting_fade_rate_down: 0x70, dimmer_setting_fade_rate_up: 0x6f, dimmer_setting_load_mode: 0x74,
  dimmer_setting_maximum_value: 0x72, dimmer_setting_minimum_value: 0x71, dimmer_settings: 0x6e,
  documentation_modules: 0x34, enum_definition: 0x47, enum_definitions: 0x46, enum_value: 0x48,
  event: 0xc8, event_power: 0xc8, events: 0x64, functionblock: 0x28, group: 0x32, groups: 0x31,
  inputs: 0x23, internalsettings: 0x29, light_indication: 0x1d, link_from_resource: 0x2d,
  link_to_resource: 0x2c, outputs: 0x24, product_airlink: 0x54, product_dataline: 0x53,
  product_rs485_led_dimmer: 0x58, program_case: 0x21, program_simple: 0x1e, program_sub: 0x1f,
  programs: 0x26, resource_counter: 0x0c, resource_date: 0x0e, resource_enum: 0x0f, resource_flag: 0x0a,
  resource_humidity_level: 0x27, resource_input: 0x11, resource_integer: 0x0b, resource_light: 0x16,
  resource_light_level: 0x13, resource_output: 0x12, resource_scene: 0x4a, resource_temperature: 0x14,
  resource_time: 0x0d, resource_timer: 0x10, resource_timertime: 0x17, resource_weekday: 0x09,
  rs485_led_dimmer_channel: 0x7b, rs485_led_dimmer_error_state_loadfailure: 0x7f,
  rs485_led_dimmer_error_state_overcurrent: 0x7c, rs485_led_dimmer_error_state_overheating: 0x7e,
  rs485_led_dimmer_error_state_overvoltage: 0x7d, scene_dimmer: 0x4c, scene_link: 0x4b, scene_relay: 0x4d,
  scenes: 0x49, settings: 0x25,
};

// Every project carries a list of its element types (the DTD). This is what we add to it
// for a type that the project does not have yet:
// name=default, ! required, ? optional, @ refers to another element, (a|b) the only values.
const DECL = {
  action: 'id! name icon=_0x0 note link1@? link2@? method=_0x0 udf',
  actions: 'id! name icon=_0x0 note type=_0x0 udf',
  airlink_dimmer_decrease: 'id! name address_channel! note udf',
  airlink_dimmer_increase: 'id! name address_channel! note udf',
  airlink_dimming: 'id! name note address_channel! udf',
  airlink_input: 'id! name note address_channel! udf',
  airlink_relay: 'id! address_channel! name note inivalue(on|off)=off backup(yes|no)=no udf',
  case_action: 'id! name icon=_0x0 note variable@! value@! udf',
  condition: 'id! name icon=_0x0 note link1@? link2@? method=_0x0 udf',
  conditions: 'id! name icon=_0x0 note type(and|or)=and udf',
  customer_info: 'name address city zipcode country phone mobilephone email udf',
  dataline_input: 'id! name note inivalue(on|off)=off address_dataline=_0x0 cable_colour udf',
  dataline_input_modules: 'id! name icon=_0x0 note udf',
  dataline_output: 'id! name note inivalue(on|off)=off backup(yes|no)=no type(led|unspecified)=unspecified address_dataline=_0x0 cable_colour udf',
  dataline_output_modules: 'id! name icon=_0x0 note udf',
  dimmer_setting_dimming_rate: 'id! value=0 minimum=0 maximum=99999999 udf',
  dimmer_setting_fade_rate_down: 'id! value=0 minimum=0 maximum=99999999 udf',
  dimmer_setting_fade_rate_up: 'id! value=0 minimum=0 maximum=99999999 udf',
  dimmer_setting_load_mode: 'id! value(auto|rc|rl)=auto udf',
  dimmer_setting_maximum_value: 'id! value=0 minimum=0 maximum=99999999 udf',
  dimmer_setting_minimum_value: 'id! value=0 minimum=0 maximum=99999999 udf',
  dimmer_settings: 'id! name icon=_0x0 note udf',
  documentation_modules: 'id! name icon=_0x0 note udf',
  enum_definition: 'id! typeid=_0x0 name note udf',
  enum_definitions: 'id! name note udf',
  enum_value: 'id! typeid=_0x0 name note index=0 udf',
  event: 'id! name icon=_0x0 note link1@? link2@? method=_0x0 udf',
  event_power: 'id! name icon=_0x0 note type(up|down)=up udf',
  events: 'id! name icon=_0x0 note udf',
  functionblock: 'id! name master_schneider_electric(yes|no)=no master_type master_version master_name master_programmer master_date_year=0 master_date_month=0 master_date_day=0 locked(yes|no)=no icon=_0x0 note helpfile udf',
  group: 'id! name icon=_0x0 note udf',
  groups: 'id! name icon=_0x0 note udf',
  inputs: 'id! name icon=_0x0 note udf',
  installer_info: 'name address city zipcode country phone mobilephone email udf',
  internalsettings: 'id! name icon=_0x0 note udf',
  light_indication: 'id! name note note-2 udf',
  link_from_resource: 'id! name icon=_0x0 note link@! udf',
  link_to_resource: 'id! name icon=_0x0 note link@! udf',
  modified: 'year! month! day! hour! minute!',
  outputs: 'id! name icon=_0x0 note udf',
  product_airlink: 'id! product_identifier! device_type! name serialnumber! locked(yes|no)=no enduser_report(yes|no)=no position icon=_0x0 note helpfile documentation_tag power_group udf',
  product_dataline: 'id! product_identifier! name locked(yes|no)=no enduser_report(yes|no)=no icon=_0x0 note helpfile position cabletype cablenumber documentation_tag power_group udf',
  product_rs485_led_dimmer: 'id! product_identifier! name locked(yes|no)=no enduser_report(yes|no)=no position icon=_0x0 note documentation_tag serialnumber udf',
  program_case: 'id! name icon=_0x0 note link@? udf',
  program_simple: 'id! name icon=_0x0 note udf',
  program_sub: 'id! name icon=_0x0 note udf',
  programs: 'id! name icon=_0x0 note udf',
  project_info: 'programmer number drawing type description udf',
  resource_counter: 'id! name backup(yes|no)=no note inivalue=0 note-2 udf',
  resource_date: 'id! name backup(yes|no)=no icon=_0x0 note year! month! day! note-2 udf',
  resource_enum: 'id! name typedef@! inivalue@! backup(yes|no)=no icon=_0x0 note accessibility(read|write|read-write)=read-write note-2 udf',
  resource_flag: 'id! name backup(yes|no)=no icon=_0x0 note inivalue(on|off)=off accessibility(read|write|read-write)=read-write note-2 udf',
  resource_humidity_level: 'id! name backup(yes|no)=no note inivalue=0.00 accessibility(read|write|read-write)=read-write note-2 udf',
  resource_input: 'id! name backup(yes|no)=no icon=_0x0 note inivalue(on|off)=off accessibility(read|write|read-write)=read-write note-2 udf',
  resource_integer: 'id! name backup(yes|no)=no note inivalue=0 note-2 udf',
  resource_light: 'id! name backup(yes|no)=no note inivalue=0.00 accessibility(read|write|read-write)=read-write setting(yes|no)=no note-2 udf',
  resource_light_level: 'id! name backup(yes|no)=no note inivalue=0 accessibility(read|write|read-write)=read-write note-2 udf',
  resource_output: 'id! name backup(yes|no)=no icon=_0x0 note inivalue(on|off)=off accessibility(read|write|read-write)=read-write note-2 udf',
  resource_scene: 'id! name note icon=_0x89 hide_dialog(yes|no)=no note-2 udf',
  resource_temperature: 'id! name backup(yes|no)=no note inivalue=0.00 accessibility(read|write|read-write)=read-write setting(yes|no)=no note-2 udf',
  resource_time: 'id! name backup(yes|no)=no icon=_0x0 note hour! minute! second! note-2 udf',
  resource_timer: 'id! name backup(yes|no)=no icon=_0x0 note hour! minute! second! millisecond! note-2 udf',
  resource_timertime: 'id! name backup(yes|no)=no icon=_0x0 note hour! minute! second! millisecond! note-2 udf',
  resource_weekday: 'id! name backup(yes|no)=no icon=_0x0 note inivalue(monday|tuesday|wednesday|thursday|friday|saturday|sunday)=monday note-2 udf',
  rs485_led_dimmer_channel: 'id! product_identifier! name icon=_0x0 position note documentation_tag power_group udf channel! channel_id!',
  rs485_led_dimmer_error_state_loadfailure: 'id! name backup(yes|no)=no icon=_0x0 note inivalue(on|off)=off accessibility(read|write|read-write)=read-write note-2 udf',
  rs485_led_dimmer_error_state_overcurrent: 'id! name backup(yes|no)=no icon=_0x0 note inivalue(on|off)=off accessibility(read|write|read-write)=read-write note-2 udf',
  rs485_led_dimmer_error_state_overheating: 'id! name backup(yes|no)=no icon=_0x0 note inivalue(on|off)=off accessibility(read|write|read-write)=read-write note-2 udf',
  rs485_led_dimmer_error_state_overvoltage: 'id! name backup(yes|no)=no icon=_0x0 note inivalue(on|off)=off accessibility(read|write|read-write)=read-write note-2 udf',
  scene_dimmer: 'id! name dimming_value=0 ramptime_ms=0 delay_ms=0 note link@! udf',
  scene_link: 'id! name icon=_0x0 note link@! udf',
  scene_relay: 'id! name relay_value(on|off)=off delay_ms=0 note link@! udf',
  scenes: 'id! name scene_resource@! note udf',
  settings: 'id! name icon=_0x0 note udf',
  utcs_project: 'version_major! version_minor! id1! id2! icon=_0x0 last_unique_id!',
};

const isId = v => /^_0x[0-9a-f]{3,}$/i.test(v || '');
const REFS = new Set(['link', 'link1', 'link2', 'scene_resource', 'typedef', 'variable', 'value', 'inivalue']);
export const PARTNER = new Set(['link_to_resource', 'link_from_resource', 'scene_link', 'scene_relay', 'scene_dimmer']);
const STEP = '   ';

export class VisError extends Error {
  constructor(code, what = '') { super(code + (what ? ': ' + what : '')); this.code = code; this.what = what; }
}

// ---- types --------------------------------------------------------------------

function parseDecl(s) {
  return s.split(' ').map(x => {
    const m = /^([\w-]+)(@)?(?:\(([^)]*)\))?([!?]|=(.*))?$/.exec(x);
    return { name: m[1], ref: !!m[2], values: m[3] ? m[3].split('|') : null, need: m[4] === '!', maybe: m[4] === '?', def: m[4] === '!' || m[4] === '?' ? undefined : m[5] || '' };
  });
}

function parseDTD(head) {
  const out = new Map();
  for (const m of head.matchAll(/<!ELEMENT\s+([\w.-]+)[^>]*>|<!ATTLIST\s+([\w.-]+)((?:[^>"]|"[^"]*")*)>/g)) {
    const tag = m[1] || m[2];
    if (!out.has(tag)) out.set(tag, []);
    for (const a of (m[3] || '').matchAll(/([\w.:-]+)\s+(\([^)]*\)|\w+)\s+(#REQUIRED|#IMPLIED|(?:#FIXED\s+)?"([^"]*)")/g)) {
      out.get(tag).push({ name: a[1], ref: a[2] === 'IDREF', values: a[2][0] === '(' ? a[2].slice(1, -1).split('|').map(s => s.trim()) : null,
        need: a[3] === '#REQUIRED', maybe: a[3] === '#IMPLIED', def: a[4] });
    }
  }
  return out;
}

const attText = (a, id) => `${a.name} ${id ? 'ID' : a.ref ? 'IDREF' : a.values ? '(' + a.values.join(' | ') + ')' : 'CDATA'} ` +
  (a.need ? '#REQUIRED' : a.maybe ? '#IMPLIED' : `"${a.def}"`);

// ---- the document -------------------------------------------------------------

export class Vis {
  // text has one character for each byte of the file: see fromBytes.
  constructor(text) {
    this.ids = new Map();   // id -> element
    this.refs = new Map();  // id -> set of the elements that refer to it
    this.done = [];         // changes that can be undone, each { label, ops }
    this.undone = [];
    this.saved = 0;         // length of done when it was saved, -1 if that cannot be reached
    this._tx = null;
    this._read(text);
  }

  static fromBytes(bytes) {
    const u = new Uint8Array(bytes), parts = [];
    for (let i = 0; i < u.length; i += 32768) parts.push(String.fromCharCode.apply(null, u.subarray(i, i + 32768)));
    return new Vis(parts.join(''));
  }

  toBytes() {
    const s = this.text(), u = new Uint8Array(s.length);
    for (let i = 0; i < s.length; i++) u[i] = s.charCodeAt(i);
    return u;
  }

  _read(s) {
    this.latin1 = /^[^>]*encoding="ISO-8859-1"/i.test(s.slice(0, 200)) || !/^\W*<\?xml/.test(s.slice(0, 40));
    let i = 0, up = null, pre = 0;
    this.root = null; this.head = ''; this.tail = '';
    const start = /<([A-Za-z_][\w.:-]*)((?:\s+[\w.:-]+="[^"<]*")*)\s*(\/?)>/y;
    for (;;) {
      const j = s.indexOf('<', i);
      if (j < 0) break;
      if (s.startsWith('<?', j)) { i = s.indexOf('?>', j) + 2; if (i < 2) throw new VisError('file'); continue; }
      if (s.startsWith('<!--', j)) { i = s.indexOf('-->', j) + 3; if (i < 3) throw new VisError('file'); continue; }
      if (s.startsWith('<!DOCTYPE', j)) { i = s.indexOf(']>', j) + 2; if (i < 2 || this.root) throw new VisError('file'); continue; }
      if (s[j + 1] === '/') {
        const k = s.indexOf('>', j) + 1;
        if (!up || !k || s.slice(j + 2, k - 1).trim() !== up.tag) throw new VisError('file');
        up.end = s.slice(pre, k); up = up.up; i = pre = k;
        continue;
      }
      start.lastIndex = j;
      const m = start.exec(s);
      if (!m) throw new VisError('file');
      if (!this.root) { this.head = s.slice(0, j); pre = j; } else if (!up) throw new VisError('file');
      const n = { tag: m[1], open: m[0], pre: s.slice(pre, j), end: null, kids: [], up, id: '' };
      if (up) up.kids.push(n); else this.root = n;
      if (!m[3]) up = n;
      i = pre = start.lastIndex;
    }
    if (!this.root || up) throw new VisError('file');
    this.tail = s.slice(pre);
    this.types = parseDTD(this.head);
    this.nl = s.includes('\r\n') ? '\r\n' : '\n';
    this._index(this.root, true);
    this._count();
  }

  _count() { this.last = parseInt((this.raw(this.root, 'last_unique_id') || '').replace('_0x', ''), 16) || 0; }

  text() {
    const out = [this.head];
    const walk = n => { out.push(n.pre, n.open); for (const k of n.kids) walk(k); if (n.end !== null) out.push(n.end); };
    walk(this.root);
    out.push(this.tail);
    return out.join('');
  }

  // ---- reading ----

  get(id) { return this.ids.get(id) || null; }

  // attrs returns the attributes of an element as they are in the file.
  attrs(n) {
    if (n._a && n._o === n.open) return n._a;
    const a = new Map();
    for (const m of n.open.matchAll(/\s([\w.:-]+)="([^"]*)"/g)) a.set(m[1], m[2]);
    n._o = n.open;
    return n._a = a;
  }

  raw(n, name) { return this.attrs(n).get(name); }

  // attr returns the value of an attribute, or its default. undefined: it has none.
  attr(n, name) {
    const v = this.raw(n, name);
    return v !== undefined ? this._decode(v) : this.def(n.tag, name)?.def;
  }

  def(tag, name) { return this.types.get(tag)?.find(a => a.name === name); }

  _decode(v) {
    if (!this.latin1 && /[\x80-\xff]/.test(v)) v = new TextDecoder().decode(Uint8Array.from(v, c => c.charCodeAt(0)));
    return v.replace(/&(?:#x([0-9a-f]+)|#(\d+)|(\w+));/gi, (all, hex, num, name) =>
      name ? { amp: '&', lt: '<', gt: '>', quot: '"', apos: "'" }[name] ?? all : String.fromCodePoint(parseInt(hex || num, hex ? 16 : 10)));
  }

  _encode(v) {
    let out = '';
    for (const c of String(v)) {
      const n = c.codePointAt(0);
      if (c === '&') out += '&amp;'; else if (c === '<') out += '&lt;'; else if (c === '>') out += '&gt;'; else if (c === '"') out += '&quot;';
      else if (n === 9 || n === 10 || n === 13) out += c === '\n' ? '&#10;' : ' ';
      else if (n < 0x20 || n === 0xfffe || n === 0xffff || n >= 0xd800 && n < 0xe000) continue;
      else out += n < 0x80 || this.latin1 && n >= 0xa0 && n <= 0xff ? c : `&#${n};`;
    }
    return out;
  }

  kid(n, tag) { return n.kids.find(k => k.tag === tag) || null; }
  *walk(n = this.root) { yield n; for (const k of n.kids) yield* this.walk(k); }
  up(n, test) { for (; n; n = n.up) if (test(n)) return n; return null; }
  room(n) { return this.up(n, x => x.tag === 'group'); }
  // owner is the product or function block an element belongs to.
  owner(n) { return this.up(n, x => x.up?.tag === 'group' && x.tag !== 'group'); }
  resource(n) { return this.up(n, x => /^(resource|dataline|airlink|rs485_led_dimmer_error)_|^light_indication$/.test(x.tag)); }
  name(n) { return (this.attr(n, 'name') || '').trim(); }
  // title is how a product is known: by the place it was given, or else its name.
  title(n) { return (n.tag !== 'functionblock' && (this.attr(n, 'position') || '').trim()) || this.name(n); }
  rooms() { const g = this.kid(this.root, 'groups'); return g ? g.kids.filter(k => k.tag === 'group') : []; }

  _refsOf(n) {
    const out = [];
    for (const [a, v] of this.attrs(n)) if (REFS.has(a) && isId(v)) out.push(v);
    return out;
  }

  _index(n, on) {
    for (const x of this.walk(n)) this._index1(x, on);
  }

  _index1(n, on) {
    if (on) {
      n.id = this.raw(n, 'id') || '';
      if (n.id && !this.ids.has(n.id)) this.ids.set(n.id, n);
      n._r = this._refsOf(n);
      for (const r of n._r) { if (!this.refs.has(r)) this.refs.set(r, new Set()); this.refs.get(r).add(n); }
    } else {
      if (this.ids.get(n.id) === n) this.ids.delete(n.id);
      for (const r of n._r) { const s = this.refs.get(r); s.delete(n); if (!s.size) this.refs.delete(r); }
    }
  }

  // ---- changing: everything goes through these four, which can be undone ----

  _do(op) { this._tx.ops.push(this._apply(op)); }

  // _apply does one step and returns the step that takes it back.
  _apply(op) {
    switch (op.do) {
      case 'text': {
        const n = op.n, back = { do: 'text', n, open: n.open, end: n.end, pre: n.pre };
        this._index1(n, false);
        n.open = op.open; n.end = op.end; n.pre = op.pre;
        this._index1(n, true);
        if (n === this.root) this._count();
        return back;
      }
      case 'add':
        op.up.kids.splice(op.at, 0, op.n); op.n.up = op.up; this._index(op.n, true);
        return { do: 'del', n: op.n };
      case 'del': {
        const up = op.n.up, at = up.kids.indexOf(op.n);
        this._index(op.n, false); up.kids.splice(at, 1); op.n.up = null;
        return { do: 'add', n: op.n, up, at };
      }
      case 'head': {
        const back = { do: 'head', head: this.head };
        this.head = op.head; this.types = parseDTD(op.head);
        return back;
      }
    }
  }

  // tx runs fn, whose changes are undone together. If it fails, nothing has changed.
  tx(label, fn) {
    if (this._tx) return fn();
    this._tx = { label, ops: [] };
    const last = this.last;
    let res;
    try {
      res = fn();
      if (this.last !== last) this._set(this.root, { last_unique_id: '_0x' + this.last.toString(16) });
    } catch (e) {
      for (const op of this._tx.ops.reverse()) this._apply(op);
      this.last = last;
      this._tx = null;
      throw e;
    }
    const t = this._tx; this._tx = null; if (label?.op === 'add' && res?.id) label.id = res.id;
    if (t.ops.length) {
      if (this.saved > this.done.length) this.saved = -1;
      this.done.push(t); this.undone = [];
    }
    return res;
  }

  _back(from, to) {
    const t = from.pop();
    if (!t) return null;
    to.push({ label: t.label, ops: t.ops.reverse().map(op => this._apply(op)) });
    return t.label;
  }

  undo() { return this._back(this.done, this.undone); }
  redo() { return this._back(this.undone, this.done); }
  get dirty() { return this.saved !== this.done.length; }
  markSaved() { this.saved = this.done.length; }
  // changes lists what was done since the last save, or null if that is not known.
  changes() { return this.saved < 0 || this.saved > this.done.length ? null : this.done.slice(this.saved).map(t => t.label); }

  _text(n, t) { this._do({ do: 'text', n, open: n.open, end: n.end, pre: n.pre, ...t }); }

  // _set changes attributes given as they are in the file; null and defaults are left out,
  // as IHC Visual does.
  _set(n, values) {
    let open = n.open;
    const list = this.types.get(n.tag) || [];
    for (let [name, v] of Object.entries(values)) {
      const d = list.find(a => a.name === name);
      if (v !== null && !d) { this._declare(n.tag, name); }
      if (v !== null && this.def(n.tag, name)?.def === v) v = null;
      const at = new RegExp(`\\s${name}="[^"]*"`), m = at.exec(open);
      if (v === null) { if (m) open = open.slice(0, m.index) + open.slice(m.index + m[0].length); continue; }
      if (m) { open = open.slice(0, m.index) + ` ${name}="${v}"` + open.slice(m.index + m[0].length); continue; }
      // in the order of the type list
      const order = this.types.get(n.tag).map(a => a.name), me = order.indexOf(name);
      let pos = n.tag.length + 1;
      for (const x of open.matchAll(/\s([\w.:-]+)="[^"]*"/g)) if (order.indexOf(x[1]) < me) pos = x.index + x[0].length;
      open = open.slice(0, pos) + ` ${name}="${v}"` + open.slice(pos);
    }
    if (open !== n.open) this._text(n, { open });
  }

  // _declare adds a type, or one attribute of it, to the project's list.
  _declare(tag, name) {
    const at = this.head.lastIndexOf(']>');
    const list = DECL[tag] && parseDecl(DECL[tag]);
    if (at < 0 || !list) throw new VisError('tag', tag);
    let add;
    if (!this.types.has(tag)) {
      add = `${STEP}<!ELEMENT ${tag} ANY>${this.nl}${STEP}<!ATTLIST ${tag} ` +
        list.map(a => attText(a, a.name === 'id')).join(this.nl + STEP.repeat(5)) + '>' + this.nl;
    } else {
      const a = list.find(x => x.name === name);
      if (!a) throw new VisError('attr', tag + ' ' + name);
      add = `${STEP}<!ATTLIST ${tag} ${attText(a)}>${this.nl}`;
    }
    this._do({ do: 'head', head: this.head.slice(0, at) + add + this.head.slice(at) });
  }

  newId(tag, type = TYPE[tag]) {
    if (type === undefined) throw new VisError('tag', tag);
    let id;
    do id = '_0x' + (++this.last * 256 + type).toString(16); while (this.ids.has(id) || this.refs.has(id));
    if (this.last > 0x7fffff) throw new VisError('count');
    return id;
  }

  // _make builds an element that is not in the document yet. Values are normal text.
  _make(tag, values = {}, kids = []) {
    if (!this.types.has(tag)) this._declare(tag);
    const list = this.types.get(tag);
    if (list.some(a => a.name === 'id') && !values.id) values = { id: this.newId(tag), ...values };
    for (const k of Object.keys(values)) if (values[k] != null && !list.some(a => a.name === k)) this._declare(tag, k);
    let open = '<' + tag;
    for (const a of this.types.get(tag)) {
      const v = values[a.name];
      if (v == null) { if (a.need) throw new VisError('attr', tag + ' ' + a.name); continue; }
      const raw = this._encode(v);
      if (raw !== a.def) open += ` ${a.name}="${raw}"`;
    }
    const n = { tag, open: open + (kids.length ? '>' : '/>'), pre: '', end: kids.length ? `</${tag}>` : null, kids, up: null, id: '' };
    for (const k of kids) k.up = n;
    return n;
  }

  // _add puts a new or removed element under another one.
  _add(up, n, at = up.kids.length) {
    let depth = 1;
    for (let x = up; x.up; x = x.up) depth++;
    const indent = (x, d) => {
      x.pre = this.nl + STEP.repeat(d);
      if (x.end !== null) x.end = x.pre + `</${x.tag}>`;
      for (const k of x.kids) indent(k, d + 1);
    };
    indent(n, depth);
    if (up.end === null) this._text(up, { open: up.open.replace(/\s*\/>$/, '>'), end: this.nl + STEP.repeat(depth - 1) + `</${up.tag}>` });
    this._do({ do: 'add', n, up, at });
    return n;
  }

  _del(n) {
    const up = n.up;
    this._do({ do: 'del', n });
    if (!up.kids.length) this._text(up, { open: up.open.replace(/>$/, '/>'), end: null });
  }

  // ---- what the editor does ----

  // set changes attributes; values are normal text, null for the default.
  set(n, values, label = { op: 'set', id: n.id }) {
    return this.tx(label, () => {
      const v = {};
      for (const [k, x] of Object.entries(values)) v[k] = x === null ? null : this._encode(x);
      this._set(n, v);
    });
  }

  rename(n, name) {
    name = name.replace(/\s+/g, ' ').trim();
    const old = this.name(n);
    if (name === old) return;
    if (!name && (n.tag === 'group' || n.tag === 'functionblock')) throw new VisError('name');
    const v = { name };
    // IHC Visual writes the name of a room as its note too
    if (n.tag === 'group' && this.attr(n, 'note') === this.attr(n, 'name')) v.note = name;
    this.set(n, v, { op: 'rename', id: n.id, name: old, to: name });
  }

  addRoom(name, at) {
    const g = this.kid(this.root, 'groups');
    if (!name.trim()) throw new VisError('name');
    const icon = this.rooms().length ? this.raw(this.rooms()[0], 'icon') : '_0x15';
    return this.tx({ op: 'add', name }, () => this._add(g, this._make('group', { name: name.trim(), icon, note: name.trim() }), at));
  }

  // affected tells what goes when an element is removed: the links to things outside it.
  affected(n) {
    const inside = new Set(this.walk(n)), out = [];
    for (const x of inside) {
      if (!x.id) continue;
      for (const r of this.refs.get(x.id) || []) if (!inside.has(r) && PARTNER.has(r.tag)) out.push(r);
    }
    return out;
  }

  remove(n, label = { op: 'remove', id: n.id, name: this.title(n) }) {
    return this.tx(label, () => {
      for (const l of this.affected(n)) if (l.up) this._del(l);
      this._del(n);
    });
  }

  move(n, up, at = up.kids.length, label = { op: 'move', id: n.id, name: this.title(n) }) {
    if (n.up === up && (at === up.kids.indexOf(n) || at === up.kids.indexOf(n) + 1)) return;
    this.tx(label, () => {
      if (n.up === up && at > up.kids.indexOf(n)) at--;
      const deep = x => { let d = 0; for (; x.up; x = x.up) d++; return d; }, was = deep(n);
      this._del(n);
      if (up.end === null) this._text(up, { open: up.open.replace(/\s*\/>$/, '>'), end: up.pre + `</${up.tag}>` });
      this._do({ do: 'add', n, up, at });
      const by = deep(n) - was, shift = s => by > 0 ? s.replace(/(\n[ \t]*)/, '$1' + STEP.repeat(by)) : s.replace(/(\n[ \t]*)/, x => x.slice(0, Math.max(1, x.length + by * STEP.length)));
      if (by) for (const x of [...this.walk(n)]) this._text(x, { pre: shift(x.pre), end: x.end && shift(x.end) });
    });
  }

  // ---- links ----

  // role: 'out' has a value that others can follow, 'in' can follow one, 'scene' sets
  // outputs, null cannot be linked.
  role(n) {
    if (n.tag === 'resource_scene') return n.up?.tag === 'outputs' ? 'scene' : null;
    if (n.up?.tag === 'inputs') return 'in';
    if (n.up?.tag === 'outputs') return 'out';
    if (n.up?.tag === 'settings' || n.up?.tag === 'internalsettings' || !this.owner(n) || this.owner(n).tag === 'functionblock') return null;
    if (/^(dataline_output|airlink_relay|airlink_dimmer_(in|de)crease)$/.test(n.tag)) return 'in';
    if (/^(dataline_input|airlink_input|airlink_dimming|light_indication)$/.test(n.tag) || n.tag.startsWith('rs485_led_dimmer_error_state_')) return 'out';
    return n.tag.startsWith('resource_') && this.attr(n, 'accessibility') === 'read' ? 'out' : null;
  }

  kind(n) {
    if (/^(dataline_(in|out)put|airlink_(input|relay|dimmer_(in|de)crease)|light_indication|resource_(input|output|flag))$/.test(n.tag) ||
      n.tag.startsWith('rs485_led_dimmer_error_state_')) return 'on';
    if (n.tag === 'airlink_dimming' || n.tag === 'resource_light_level') return 'level';
    if (n.tag === 'resource_timer' || n.tag === 'resource_timertime') return 'timer';
    return n.tag;
  }

  // scenesOf returns the element that holds the scene values of an output.
  scenesOf(n) {
    if (!/^(dataline_output|airlink_relay|airlink_dimming)$/.test(n.tag)) return null;
    return n.up.kids.find(k => k.tag === 'scenes' && this.raw(k, 'scene_resource') === n.id) || null;
  }

  // canLink returns [source, target] in the right order, or null.
  canLink(a, b) {
    if (!a || !b || a === b) return null;
    for (const [x, y] of [[a, b], [b, a]]) {
      const rx = this.role(x), ry = this.role(y);
      if (rx === 'scene' && this.scenesOf(y)) return this.links(x).some(l => l.other === y) ? null : [x, y];
      if (rx === 'out' && ry === 'in' && this.kind(x) === this.kind(y) && this.owner(x) !== this.owner(y))
        return this.links(x).some(l => l.other === y) ? null : [x, y];
    }
    return null;
  }

  // links lists the links of a resource: the element here, the one there, and the
  // resource there. An output also has those of its scenes.
  links(n) {
    const out = [];
    const add = (l, scene) => {
      const p = this.get(this.raw(l, 'link'));
      let other = p && p.up;
      if (other && other.tag === 'scenes') other = this.get(this.raw(other, 'scene_resource'));
      out.push({ here: l, there: p, other, scene, out: l.tag === 'link_from_resource' || l.tag === 'scene_link' });
    };
    for (const k of n.kids) if (PARTNER.has(k.tag)) add(k, k.tag === 'scene_link');
    for (const k of this.scenesOf(n)?.kids || []) if (PARTNER.has(k.tag)) add(k, true);
    return out;
  }

  // link connects two resources, whichever is the source. value is for scenes: on/off or
  // the light level.
  link(a, b, value) {
    const pair = this.canLink(a, b);
    if (!pair) throw new VisError('link');
    const [from, to] = pair;
    return this.tx({ op: 'link', a: from.id, b: to.id }, () => {
      const x = {}, scenes = this.role(from) === 'scene' ? this.scenesOf(to) : null;
      if (scenes) {
        const dim = to.tag === 'airlink_dimming', tag = dim ? 'scene_dimmer' : 'scene_relay';
        x.a = this.newId('scene_link'); x.b = this.newId(tag);
        this._add(from, this._make('scene_link', { id: x.a, name: 'Scenarie link', icon: '_0x47', link: x.b }));
        this._add(scenes, this._make(tag, { id: x.b, name: 'Scenarie link', link: x.a, ...(dim ? { dimming_value: String(value ?? 0) } : { relay_value: value ? 'on' : 'off' }) }));
      } else {
        x.a = this.newId('link_from_resource'); x.b = this.newId('link_to_resource');
        this._add(from, this._make('link_from_resource', { id: x.a, name: 'Følg Link', icon: '_0x47', link: x.b }));
        this._add(to, this._make('link_to_resource', { id: x.b, name: 'Følg Link', icon: '_0x4a', link: x.a }));
      }
      return this.get(x.a);
    });
  }

  unlink(l) {
    const p = this.get(this.raw(l, 'link'));
    const owner = x => x && (x.up.tag === 'scenes' ? this.get(this.raw(x.up, 'scene_resource')) : x.up);
    this.tx({ op: 'unlink', a: owner(l)?.id, b: owner(p)?.id }, () => { if (p) this._del(p); this._del(l); });
  }

  // ---- products, function blocks, copies ----

  // addProduct makes a product from products.js in a room. pick chooses the language.
  addProduct(room, p, pick, values = {}, at) {
    return this.tx({ op: 'add', name: values.position || pick(p.name) }, () => {
      const ids = {};
      const make = k => {
        const v = { ...k.set };
        if (k.name) v.name = pick(k.name);
        if (k.note) v.note = pick(k.note);
        v.id = this.newId(k.tag);
        if (k.key) ids[k.key] = v.id;
        if (k.of) v.scene_resource = ids[k.of];
        return this._make(k.tag, v, (k.kids || []).map(make));
      };
      const icon = p.set.icon, kids = p.kids.map(make);
      const v = { ...p.set, icon, name: pick(p.name) };
      for (const [k, x] of Object.entries(values)) if (x) v[k] = x;
      return this._add(room, this._make(p.tag, v, kids), at);
    });
  }

  // addBlock puts one of IHCore's own function blocks from blocks.js in a room.
  addBlock(room, b, pick, at) {
    return this.tx({ op: 'add', name: pick(b.name) }, () =>
      this._add(room, block(b, (tag, v, kids) => this._make(tag, v, kids), tag => this.newId(tag), pick), at));
  }

  // clip returns a product or function block as a file of its own, as an .ifb is.
  clip(n) {
    const enums = new Set();
    for (const x of this.walk(n)) { const t = this.get(this.raw(x, 'typedef')); if (t) enums.add(t); }
    const out = [this.head.replace(/<!DOCTYPE\s+\w+/, '<!DOCTYPE ' + n.tag), n.open.replace(/\s*\/>$/, '>')];
    const flat = x => { out.push(x.open); for (const k of x.kids) flat(k); if (x.end !== null) out.push(x.end.trim()); };
    for (const e of enums) flat(e);
    for (const k of n.kids) flat(k);
    out.push(`</${n.tag}>`);
    return out.join('');
  }

  // insert puts a function block file, or a clip, into a room. Everything gets new ids.
  // With copy, addresses are left empty: two things on one wire would be wrong.
  insert(room, text, { copy = false, name, at } = {}) {
    const src = new Vis(text), r = src.root;
    if (r.tag !== 'functionblock' && !r.tag.startsWith('product_')) throw new VisError('block');
    if (r.tag === 'functionblock' && ['inputs', 'outputs', 'settings', 'internalsettings', 'programs'].some(p => !src.kid(r, p))) throw new VisError('block');
    const title = name || src.title(r).replace(/^\d+#/, '');
    return this.tx({ op: 'add', name: title }, () => {
      const map = new Map();
      for (const e of r.kids) if (e.tag === 'enum_definition') this._enum(src, e, map);
      const gone = new Set();
      for (const x of src.walk(r)) {
        if (x.tag === 'enum_definition' || x.tag === 'enum_value') continue;
        if (PARTNER.has(x.tag) && !src.get(src.raw(x, 'link'))) { gone.add(x); continue; }
        if (x.id) map.set(x.id, this.newId(x.tag));
      }
      const ref = id => {
        // Some original blocks refer to things that are not there. That must not hit
        // something of the project by accident.
        if (!map.has(id)) map.set(id, this.newId('', parseInt(id.slice(-2), 16)));
        return map.get(id);
      };
      const build = x => {
        const v = {}, known = a => this.def(x.tag, a) || DECL[x.tag] && parseDecl(DECL[x.tag]).some(d => d.name === a);
        for (const a of src.types.get(x.tag) || []) {
          let val = src.attr(x, a.name);
          if (val === undefined) continue;
          if (!known(a.name)) continue;
          if (a.name === 'id') val = map.get(x.id);
          else if (REFS.has(a.name) && isId(val)) val = ref(val);
          v[a.name] = val;
        }
        for (const [k, val] of src.attrs(x)) if (!(k in v) && k !== 'id' && known(k)) v[k] = REFS.has(k) && isId(val) ? ref(val) : src._decode(val);
        if (x === r) {
          if (name) v[r.tag === 'functionblock' || !v.position ? 'name' : 'position'] = name;
          else if (v.name) v.name = v.name.replace(/^\d+#/, '');
        }
        if (copy) {
          delete v.address_dataline;
          if (x.tag === 'product_airlink') v.serialnumber = '_0x0';
          if (x.tag === 'product_rs485_led_dimmer') delete v.serialnumber;
          if (x.tag === 'rs485_led_dimmer_channel') v.channel_id = '';
        }
        if (!this.types.has(x.tag) && !DECL[x.tag]) throw new VisError('tag', x.tag);
        return this._make(x.tag, v, x.kids.filter(k => !gone.has(k) && k.tag !== 'enum_definition').map(build));
      };
      return this._add(room, build(r), at);
    });
  }

  // _enum finds a list of values in the project that is the same, or adds it.
  _enum(src, e, map) {
    const root = this.root;
    const defs = this.kid(root, 'enum_definitions') ||
      this._add(root, this._make('enum_definitions', { name: 'Enumerator definitioner' }), root.kids.indexOf(this.kid(root, 'groups')));
    const values = (d, n) => n.kids.filter(k => k.tag === 'enum_value');
    const same = (d, n) => {
      const type = src.attr(e, 'typeid');
      if (type && type !== '_0x0') return d.attr(n, 'typeid') === type;
      const a = values(d, n), b = values(src, e);
      return d.name(n) === src.name(e) && a.length === b.length && a.every((v, i) => d.name(v) === src.name(b[i]) && (d.attr(v, 'index') || '0') === (src.attr(b[i], 'index') || '0'));
    };
    let mine = defs.kids.find(n => n.tag === 'enum_definition' && same(this, n));
    if (!mine) {
      if (values(src, e).some(v => !src.name(v))) throw new VisError('enum', src.name(e));
      const copy = (n, kids) => this._make(n.tag, { name: src.attr(n, 'name'), note: src.attr(n, 'note'), typeid: src.attr(n, 'typeid'), ...(n.tag === 'enum_value' ? { index: src.attr(n, 'index') || '0' } : {}) }, kids);
      mine = this._add(defs, copy(e, values(src, e).map(v => copy(v, []))));
    }
    map.set(e.id, mine.id);
    const list = values(this, mine);
    values(src, e).forEach((v, i) => {
      const type = src.attr(v, 'typeid');
      const m = list.find(x => type && type !== '_0x0' ? this.attr(x, 'typeid') === type : this.name(x) === src.name(v)) || list[i];
      if (!m) throw new VisError('enum', src.name(e));
      map.set(v.id, m.id);
    });
  }
}

// number of an address like _0x21, 0 for none.
export const num = v => parseInt((v || '').replace(/^_?0x/, ''), 16) || 0;
export const hex = n => '_0x' + n.toString(16);
