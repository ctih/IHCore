// The pictures of the products, drawn for this page: 24 x 24, only lines (.f is filled, .g is
// what shines while the product is on, .turn what turns).
// They are chosen by the identifier that IHC Visual gives a product.

const dot = (x, y, r = 1.1) => `<circle class="f" cx="${x}" cy="${y}" r="${r}"/>`;
const LEDDOT = (x, y) => `<circle class="f d" cx="${x}" cy="${y}" r="1.35"/>`;
const BOX = '<rect x="3.5" y="3.5" width="17" height="17" rx="3"/>';

// keys draws a push button: its keys in columns and rows, and its LEDs.
function keys(cols, rows, leds = 0) {
  const w = 17 / cols, h = 17 / rows; let s = BOX;
  if (cols === 2) s += '<path d="M12 3.5v17"/>';
  for (let i = 1; i < rows; i++) s += `<path d="M3.5 ${3.5 + i * h}h17"/>`;
  const at = [...Array(leds).keys()].map(i => leds > rows ? [i % 2, i >> 1] : [0, i]), n = leds > rows ? leds / 2 : leds;
  for (const [c, r] of at) s += LEDDOT(cols === 2 ? 3.5 + c * w + w / 2 : leds > rows ? 8 + c * 8 : 12, 3.5 + 17 / Math.max(n, rows) * (r + 0.5));
  return s;
}
const mini = n => '<path d="M5 6.5h14a2 2 0 0 1 2 2v7a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-7a2 2 0 0 1 2-2z"/>' + [...Array(n).keys()].map(i => `<circle cx="${12 + (i - (n - 1) / 2) * 5.4}" cy="12" r="1.7"/>`).join('');
const BULB = '<path class="g" d="M9.5 17.5c0-2.5-3.3-3.7-3.3-7.7a5.8 5.8 0 0 1 11.6 0c0 4-3.3 5.2-3.3 7.7zM10 20.5h4"/>';
const SLIDE = '<path d="M20.5 4v16"/><path class="t" d="M18.5 9h4"/>';
// lamp with something at its side
const lamp = side => `<g transform="translate(-3)">${BULB}</g>${side}`;
const waves = s => `<g transform="translate(0 5) scale(.79)">${s}</g><path class="w" d="M16.5 6.5a3 3 0 0 1 2 2M17 2.5a6.5 6.5 0 0 1 5 5"/>`;
const remote = n => '<rect x="7" y="2.5" width="10" height="19" rx="2.5"/>' + [...Array(n).keys()].map(i => dot(10 + i % 2 * 4, 6.5 + (i >> 1) * (n > 6 ? 3.7 : 5.5))).join('');
const SOCKET = BOX + '<circle class="g" cx="12" cy="12" r="5.5"/>' + dot(9.8, 12) + dot(14.2, 12);
const PLUG = '<path class="g" d="M6.5 8h11v4a5.5 5.5 0 0 1-11 0z"/><path d="M9 3v5M15 3v5M12 17.5v4"/>';
const PIR = '<path d="M7 4h10v3.5a5 5 0 0 1-10 0z"/><path d="M8.5 15.5 7 20M15.5 15.5 17 20M12 16v5"/>';
const MOON = '<path d="M19 14.5A8 8 0 1 1 10.5 4a6.5 6.5 0 0 0 8.5 10.5z"/>';
const SUN = '<circle cx="12" cy="12" r="4"/><path d="M12 2.5v2.5M12 19v2.5M2.5 12H5M19 12h2.5M5.3 5.3 7 7M17 17l1.7 1.7M5.3 18.7 7 17M17 7l1.7-1.7"/>';
const THERMO = '<path d="M10 13.5V5a2.5 2.5 0 0 1 5 0v8.5a4.5 4.5 0 1 1-5 0z"/><path d="M12.5 9v8"/>';
const DROP = '<path d="M12 3c3.5 4.5 6 7.5 6 11a6 6 0 0 1-12 0c0-3.5 2.5-6.5 6-11z"/>';
const VALVE = '<path class="g" d="M4 11v8l16-8v8z"/><path d="M12 15V8"/>';
const WINDOW = '<rect x="4" y="3.5" width="16" height="17" rx="1"/><path d="M12 3.5v17M4 12h16"/>';
const CTRL = '<rect x="3" y="5" width="9" height="14" rx="1.5"/><path d="M6 9h3M6 12h3"/>';
const WAVE = '<path d="M7 16c5 0 5-8 10-8"/>', CURVE = '<path d="M4 4v16h16"/>' + WAVE;
const LEDLAMP = '<path class="g" d="M7 14V9.5a5 5 0 0 1 10 0V14z"/><path d="M5.5 14h13M10 14v6.5M14 14v4.5"/>';
const ALERT = '<path d="M20.5 4v7"/>' + dot(20.5, 14.5);
const LOG = '<path class="t" d="M17 21v-3M19.5 21v-6M22 21v-4"/>';
const small = (s, x = 0, y = 0, k = 0.8) => `<g transform="translate(${x} ${y}) scale(${k})">${s}</g>`;
const BLIND = '<path d="M3.5 4h17M5.5 4v13.5h13V4M5.5 8h13M5.5 11.2h13M5.5 14.4h13M12 17.5v3"/>';

export const PICTURES = {
  btn2: keys(2, 1), btn4: keys(2, 2), btn6: keys(2, 3), btn2d1: keys(2, 1, 1), btn4d2: keys(2, 2, 2), btn6d3: keys(2, 3, 3), btn4d4: keys(2, 2, 4), btn2v: keys(1, 2, 4), btn3v: keys(1, 3, 3),
  mini1: mini(1), mini2: mini(2), mini3: mini(3),
  push: BOX + '<circle cx="12" cy="12" r="4"/>' + dot(12, 12), remote8: remote(8), remote16: remote(10),
  keypad: '<rect x="5" y="2.5" width="14" height="19" rx="2"/>' + [0, 1, 2, 3].flatMap(r => [0, 1, 2].map(c => dot(8.6 + c * 3.4, 6.6 + r * 3.6))).join(''),
  pir: PIR, pirdusk: PIR + small(MOON, 13.5, -1, 0.5), piralarm: PIR + ALERT, dusk: MOON, sun: small(MOON, 9, 7.5, 0.68) + small(SUN, -1, -1, 0.68),
  contact: '<path d="M4 20.5V4h8v16.5M2.5 20.5h12"/><rect x="15.5" y="8" width="5" height="8" rx="1"/>' + dot(9.5, 12.5),
  smoke: '<path d="M5 19h14M7 15c-2-2 1.5-3.5 0-6M12 15c-2-2.5 1.5-4.5 0-8M17 15c-2-2 1.5-3.5 0-6"/>',
  gas: '<path d="M12 3c.5 4 5.5 6 5.5 11a5.5 5.5 0 0 1-11 0c0-2.5 1.5-3.5 2-5.5 1.5.5 2 1.5 2.5 2.5 1-2 1.5-5 1-8z"/>',
  water: DROP + '<path d="M9 14.5a3 3 0 0 0 3 3"/>', tamper: '<path d="M12 3 19.5 6v5.5c0 4.5-3 7.5-7.5 9.5-4.5-2-7.5-5-7.5-9.5V6z"/><path d="M12 8v4.5"/>' + dot(12, 15.7),
  battery: '<rect x="3" y="7.5" width="15.5" height="9" rx="1.5"/><path d="M21 10.5v3M7 12h6M10 9.5v5"/>',
  temp: THERMO, humid: small(DROP, 0, 0, 0.92) + small(THERMO, 11, 9, 0.6), lux: small(SUN, -1, 0, 0.85) + small(THERMO, 11, 9, 0.6),
  templog: small(THERMO, -2) + LOG, humidlog: small(DROP, -2) + LOG, luxlog: small(SUN, -2) + LOG,
  lamp: BULB, lamps: small(BULB, -3, 1, 0.8) + small(BULB, 8, 1, 0.8), socket: SOCKET, plug: PLUG,
  fan: '<g class="turn"><circle cx="12" cy="12" r="1.8"/><path class="g" d="M12 10.2c-3-2-2.5-6.7 1-6.7 3 0 3 3.5 1 6.5M13.6 12.9c3.2-1.6 7 1.2 5.3 4.2-1.5 2.6-4.5 1-6.1-2.3M10.4 12.9c-.2 3.6-4.5 5.5-6.3 2.5-1.5-2.6 1.5-4.3 5.1-4.1"/></g>',
  pump: '<circle class="g" cx="12" cy="12" r="6.5"/><path d="M10 8.7v6.6l5.2-3.3zM1.5 12h4M18.5 12h4"/>',
  actuator: VALVE + '<rect x="8.5" y="3.5" width="7" height="4.5" rx="1"/>', valvenc: VALVE + '<path d="M9 8h6M9 4.5h6"/>', valveno: VALVE + '<circle cx="12" cy="5.5" r="2.5"/>',
  boiler: '<rect class="g" x="6" y="2.5" width="12" height="16" rx="3"/><path d="M9.5 18.5v3M14.5 18.5v3"/>' + small(DROP, 7.2, 5, 0.4),
  radiator: '<path class="g" d="M4 7.5h16v10H4z"/><path d="M8 7.5v10M12 7.5v10M16 7.5v10M6 17.5V20M18 17.5V20M9 4.5c1-1 1-1.5 0-2.5M15 4.5c1-1 1-1.5 0-2.5"/>',
  floor: '<path d="M3 20.5h18M4 16.5h13a2 2 0 0 0 0-4H7M8 9c1.5-1.5-1.5-3 0-5.5M12.5 9c1.5-1.5-1.5-3 0-5.5M17 9c1.5-1.5-1.5-3 0-5.5"/>',
  doorlock: '<path d="M5 21V3h14v18M2.5 21h19"/><circle class="g" cx="14.5" cy="11.5" r="1.7"/><path d="M14.5 13.2v3"/>',
  bell: '<path class="g" d="M6 16.5V11a6 6 0 0 1 12 0v5.5l1.5 1.5h-15z"/><path d="M10 20.5h4M12 5V3"/>',
  siren: '<path class="g" d="M4 9.5v5h3.5l5.5 4.5V5L7.5 9.5z"/><path d="M16 9.5a4 4 0 0 1 0 5M18.5 7a7.5 7.5 0 0 1 0 10"/>',
  sirenout: '<path class="g" d="M7 17v-5a5 5 0 0 1 10 0v5z"/><path d="M4.5 20.5h15V17h-15zM12 4.5V2.5M5.5 6.5 4 5M18.5 6.5 20 5"/>',
  led: LEDLAMP,
  dimtouch: lamp('<path d="M20.5 4.5v3M20.5 10.5v3M20.5 16.5v3"/>'), dimkeys: lamp('<path d="m18 9 2.5-3L23 9M18 15l2.5 3L23 15"/>'),
  unitouch: BOX + WAVE + dot(17, 16.5), unikeys: BOX + WAVE, dim10: CURVE,
  dimmer: lamp(SLIDE), dimplug: small(PLUG, -1, 2, 0.88) + SLIDE, leddim: small(LEDLAMP, -2.5, 2, 0.9) + SLIDE,
  window: WINDOW, windowopen: '<path d="M10 3.5h10v17H10"/><path d="M10 3.5 4 6v12l6 2.5z"/>',
  roof: '<path d="M2.5 15.5 13 3.5l8.5 5L11 20.5z"/><path class="g" d="m6.5 15.3 7-8 4 2.4-7 8z"/>',
  blind: BLIND, genin: BOX + '<path d="M7 12h8M12 8.5l3.5 3.5-3.5 3.5"/>', genout: '<path d="M12 3.5H6.5a3 3 0 0 0-3 3v11a3 3 0 0 0 3 3H12M9 12h12M17.5 8.5 21 12l-3.5 3.5"/>',
  linkin: CTRL + '<path d="M22 12h-7M18 9l-3 3 3 3"/>', linkout: CTRL + '<path d="M15 12h7M19 9l3 3-3 3"/>',
  key: '<circle cx="12" cy="6" r="3.2"/><path d="M8.5 9.5h7a2 2 0 0 1 2 2v7.5a2.5 2.5 0 0 1-2.5 2.5h-6a2.5 2.5 0 0 1-2.5-2.5v-7.5a2 2 0 0 1 2-2z"/>' + dot(10.2, 13.5) + dot(13.8, 13.5) + dot(10.2, 17.5) + dot(13.8, 17.5),
  puck: '<ellipse cx="12" cy="9.5" rx="8.5" ry="4.5"/><path d="M3.5 9.5v5c0 2.5 3.8 4.5 8.5 4.5s8.5-2 8.5-4.5v-5"/>',
  relay: BOX + '<path d="M6 14.5h3.5L15 9M14.5 14.5H18"/>', combi: keys(2, 2) + '<circle class="b g" cx="12" cy="12" r="3.6"/>',
  combidim: keys(2, 2) + '<circle class="b g" cx="12" cy="12" r="3.6"/><path d="M12 9.8v2.2"/>',
  phone: '<rect x="7" y="2.5" width="10" height="19" rx="2"/><path d="M10.5 18.5h3"/>', tester: '<path d="M4 20v-3M8.5 20v-6M13 20v-9M17.5 20V7M22 20V4"/>',
};
for (const k of ['btn2', 'btn4', 'btn6', 'key', 'remote8', 'puck', 'lamp', 'socket', 'plug', 'relay', 'combi', 'combidim', 'dimmer', 'dimplug', 'blind', 'tester']) PICTURES['w_' + k] = waves(PICTURES[k]);

const OF = {
  2101: 'btn2', 2102: 'btn4', 2103: 'btn6', 2104: 'btn2d1', 2105: 'btn4d2', 2107: 'btn6d3', 2108: 'btn4d4', 2106: 'btn4d4', 2130: 'btn2v', 2131: 'btn2v', 2132: 'btn3v',
  104: 'mini1', 105: 'mini2', 106: 'mini3', 2113: 'push', '211f': 'remote8', '210d': 'remote16', 2111: 'keypad', 21000001: 'remote16', 21000002: 'remote16', 21000003: 'remote16',
  '210e': 'pir', '210g': 'pirdusk', '210f': 'piralarm', 21000004: 'pir', 2110: 'dusk', 2114: 'sun', 2109: 'contact', '210a': 'smoke', '210b': 'gas', '210c': 'water', 2112: 'tamper', 2115: 'battery',
  2124: 'temp', 2135: 'humid', 2136: 'lux', 2125: 'templog', 2138: 'humidlog', 2139: 'luxlog',
  2202: 'lamp', 2201: 'socket', '220c': 'fan', '220b': 'pump', '220a': 'actuator', '220d': 'boiler', '220e': 'radiator', '220f': 'floor', 2208: 'doorlock', 2209: 'bell', 2205: 'valvenc', 2206: 'valveno', 2203: 'siren', 2204: 'sirenout', 107: 'led',
  2303: 'dimtouch', 2304: 'dimkeys', 2301: 'unitouch', 2302: 'unikeys', 2207: 'dim10', 4409: 'leddim', 4408: 'windowopen', 21000007: 'roof',
  2701: 'genin', 2702: 'genout', 2703: 'genout', 2705: 'linkin', 2704: 'linkout', 2706: 'genin', 2707: 'genout', 3103: 'phone',
  4101: 'w_btn2', 4102: 'w_btn4', 4103: 'w_btn6', 4105: 'w_key', 4104: 'w_remote8', 4106: 'w_puck', 4202: 'w_lamp', 4201: 'w_socket', 4204: 'w_plug', 4203: 'w_relay', 4205: 'w_puck', 4404: 'w_combi', 4407: 'w_combi',
  4306: 'w_dimmer', 4304: 'w_dimmer', 4303: 'w_dimplug', 4406: 'w_combidim', 4501: 'w_blind', 4502: 'w_blind', 4801: 'w_tester',
};
// What the picture of IHC Visual says about a product that is not in the list.
const LIKE = { 83: 'pir', 84: 'genout', 85: 'btn4', 86: 'lamp', 87: 'genin', 88: 'socket' };

// pictureOf names the picture of a product. id and like are attributes as they are in the project.
export function pictureOf(id, like, radio) {
  const p = OF[(id || '').replace(/^_0x0*/, '').toLowerCase()]; if (p) return p;
  const l = LIKE[(like || '').replace(/^_0x0*/, '')], w = radio && l && 'w_' + l; return w && PICTURES[w] ? w : l || '';
}
