// What a program can do with each type of resource: its events, conditions and actions, by the
// numbers they have in the file, with their texts [Danish, English]. %P is the resource, %S
// what it is compared with or takes over.
//
// The table is the same as in internal/project/methods.go, where a test compares them:
// events, conditions, actions; after a number = needs an operand, - is not offered.
const TABLE = {
  input: ['10 20 30= 40= 150 155', '10 20 30= 40=', '10 20 30= 35- 40='],
  switch: ['10 20 30= 40= 150 155', '10 20 30= 40=', '10 20 30= 35 40='],
  counter: ['10 30= 150 155', '10 30= 40= 50= 60= 70= 80=', '10 30= 84 87 90= 100= 110=- 120=-'],
  integer: ['10 30= 150 155', '10 30= 40= 50= 60= 70= 80=', '10 30= 84- 87- 90= 100= 110= 120='],
  level: ['10- 30= 150 155', '10- 30= 40= 50= 60= 70= 80=', '10- 30= 84- 87- 90= 100= 110=- 120=-'],
  light: ['10- 30=- 150 155', '10- 30= 40= 50= 60= 70= 80=', '10- 30= 84- 87- 90= 100= 110=- 120=-'],
  decimal: ['150 155', '30= 40= 50= 60= 70= 80=', '30= 90= 100= 110=- 120=-'],
  enum: ['30= 150 155', '30= 40=', '30='],
  timer: ['10 30= 155', '10 50= 60= 70= 80= 200 210 220', '10 25 30= 90= 100= 190 200 210 220'],
  timertime: ['155', '10- 50= 60= 70= 80=', '10- 25- 30= 90= 100='],
  scene: ['', '', '10 20 50 60 70'],
  time: ['10 30= 150 155', '10 30= 45 50= 55 60= 65 70= 75 80=', '10 30= 90= 100='],
  date: ['10 30= 150 155', '15 30= 45 50= 55 60= 65 70= 75 80=', '10 30='],
  weekday: ['5 150 155', '10 30= 45 50= 55 60= 65 70= 75 80=', '10 30='],
};

const CLASS = {
  resource_input: 'input', resource_output: 'switch', resource_flag: 'switch', resource_counter: 'counter', resource_integer: 'integer',
  resource_light_level: 'level', resource_light: 'light', resource_temperature: 'decimal', resource_humidity_level: 'decimal', resource_enum: 'enum',
  resource_timer: 'timer', resource_timertime: 'timertime', resource_scene: 'scene', resource_time: 'time', resource_date: 'date', resource_weekday: 'weekday',
};

// The texts by number; one for a single class goes before the general one.
const same = s => [s, s];
const clock = (da, en) => ({ 45: [`${da} er efter %P`, `The ${en} is after %P`], 55: [`${da} er f\u00f8r %P`, `The ${en} is before %P`],
  65: [`${da} er %P eller senere`, `The ${en} is %P or later`], 75: [`${da} er %P eller f\u00f8r`, `The ${en} is %P or earlier`] });
const TEXT = {
  event: {
    10: same('%P -> 0'), 20: same('%P -> OFF'), 30: same('%P -> %S'), 40: ['%P bliver andet end %S', '%P becomes other than %S'],
    150: ['%P \u00e6ndres', '%P changes'], 155: ['%P f\u00e5r en v\u00e6rdi, ogs\u00e5 den samme', '%P gets a value, even the same'],
    input: { 10: same('%P -> ON') }, switch: { 10: same('%P -> ON') },
    timer: { 30: ['%P n\u00e5r til %S', '%P reaches %S'], 155: ['%P f\u00e5r en v\u00e6rdi eller t\u00e6ller', '%P gets a value or counts'] },
    time: { 10: ['Klokken bliver %P', 'The time becomes %P'] }, date: { 10: ['Datoen bliver %P', 'The date becomes %P'] }, weekday: { 5: ['Dagen bliver %P', 'The day becomes %P'] },
  },
  condition: {
    10: same('%P = 0'), 20: same('%P = OFF'), 30: same('%P = %S'), 40: ['%P er ikke %S', '%P is not %S'], 50: same('%P > %S'), 60: same('%P < %S'), 70: same('%P >= %S'), 80: same('%P <= %S'),
    200: ['%P t\u00e6ller op', '%P counts up'], 210: ['%P t\u00e6ller ned', '%P counts down'], 220: ['%P st\u00e5r stille', '%P stands still'],
    input: { 10: same('%P = ON') }, switch: { 10: same('%P = ON') },
    time: { 10: ['Klokken er %P', 'The time is %P'], ...clock('Klokken', 'time') }, date: { 15: ['Datoen er %P', 'The date is %P'], ...clock('Datoen', 'date') },
    weekday: { 10: ['Dagen er %P', 'The day is %P'], ...clock('Dagen', 'day') },
  },
  action: {
    10: same('%P = 0'), 20: same('%P = OFF'), 25: ['%P = sin startv\u00e6rdi', '%P = its start value'], 30: same('%P = %S'), 35: ['Skift %P', 'Toggle %P'], 40: ['%P = det modsatte af %S', '%P = the opposite of %S'],
    84: same('%P + 1'), 87: same('%P - 1'), 90: ['L\u00e6g %S til %P', 'Add %S to %P'], 100: ['Tr\u00e6k %S fra %P', 'Take %S from %P'], 110: ['Del %P med %S', 'Divide %P by %S'], 120: ['Gang %P med %S', 'Multiply %P by %S'],
    190: ['Start %P forfra', 'Start %P from the beginning'], 200: ['Lad %P t\u00e6lle op', 'Let %P count up'], 210: ['Lad %P t\u00e6lle ned herfra', 'Let %P count down from here'], 220: ['Stop %P', 'Stop %P'],
    input: { 10: same('%P = ON') }, switch: { 10: same('%P = ON') },
    scene: { 10: ['Brug %P', 'Use %P'], 20: ['Gem lyset, som det er nu, i %P', 'Keep the light as it is now in %P'], 50: ['%P: skru op', '%P: dim up'], 60: ['%P: skru ned', '%P: dim down'], 70: ['%P: stop', '%P: stop'] },
    time: { 10: ['%P = klokken nu', '%P = the time now'] }, date: { 10: ['%P = datoen i dag', '%P = the date today'] }, weekday: { 10: ['%P = dagen i dag', '%P = the day today'] },
  },
};
const WHAT = ['event', 'condition', 'action'];

// methods lists what a type has, as { num, op, offered, text }: what is event, condition or action.
export function methods(what, tag) {
  const c = CLASS[tag], t = TEXT[what];
  return !c ? [] : TABLE[c][WHAT.indexOf(what)].split(' ').filter(Boolean).map(s => {
    const num = parseInt(s, 10); return { num, op: s.includes('='), offered: !s.includes('-'), text: t[c]?.[num] || t[num] };
  });
}
export const method = (what, tag, num) => methods(what, tag).find(m => m.num === num) || null;

// operandFits tells whether something can be compared with, or take over, another resource.
const like = tag => ({ resource_input: 'on', resource_output: 'on', resource_flag: 'on', resource_counter: 'n', resource_integer: 'n', resource_timer: 't', resource_timertime: 't' }[tag] || tag);
export const operandFits = (tag, operand) => like(tag) === like(operand);

// The types that a "case" can choose by.
export const CASES = ['resource_enum', 'resource_integer', 'resource_counter', 'resource_weekday'];

// ---- the types of resources that a function block can have ----

const ALL = ['inputs', 'outputs', 'settings', 'internalsettings'], IN = ['settings', 'internalsettings'];
export const KINDS = [
  { tag: 'resource_input', in: ['inputs'], name: ['Indgang (ON/OFF)', 'Input (on/off)'], icon: '_0x36' },
  { tag: 'resource_output', in: ['outputs'], name: ['Udgang (ON/OFF)', 'Output (on/off)'], icon: '_0x39' },
  { tag: 'resource_scene', in: ['outputs'], name: ['Scenarie', 'Scene'] },
  { tag: 'resource_flag', in: IN, name: ['Flag (ON/OFF)', 'Flag (on/off)'], icon: '_0x33' },
  { tag: 'resource_timer', in: ALL, name: ['Timer', 'Timer'], icon: '_0x43' },
  { tag: 'resource_timertime', in: IN, name: ['Tidsrum', 'Length of time'], icon: '_0x4d' },
  { tag: 'resource_counter', in: ALL, name: ['T\u00e6ller', 'Counter'] },
  { tag: 'resource_integer', in: ALL, name: ['Heltal', 'Whole number'] },
  { tag: 'resource_enum', in: ALL, name: ['V\u00e6rdi fra en liste', 'Value from a list'], icon: '_0x22' },
  { tag: 'resource_light_level', in: ALL, name: ['Lysniveau', 'Light level'] },
  { tag: 'resource_temperature', in: ALL, name: ['Temperatur', 'Temperature'] },
  { tag: 'resource_humidity_level', in: ALL, name: ['Luftfugtighed', 'Humidity'] },
  { tag: 'resource_light', in: ALL, name: ['Lysstyrke', 'Brightness'] },
  { tag: 'resource_time', in: ALL, name: ['Klokkesl\u00e6t', 'Time of day'], icon: '_0x2f' },
  { tag: 'resource_date', in: ALL, name: ['Dato', 'Date'], icon: '_0x29' },
  { tag: 'resource_weekday', in: ALL, name: ['Ugedag', 'Day of the week'], icon: '_0x2c' },
];

// valueOf gives the attributes of a resource with a value: seconds for a timer, 'h:mm' for a
// time of day, 'm-d' for a date, else what is in inivalue. Without a value it has a usual one.
export function valueOf(tag, v) {
  const icon = KINDS.find(k => k.tag === tag)?.icon, set = icon ? { icon } : {}, s = x => String(x);
  switch (CLASS[tag]) {
    case 'timer': case 'timertime': v = Math.round((v ?? 60) * 1000);
      return { ...set, hour: s(Math.floor(v / 3600000)), minute: s(Math.floor(v / 60000) % 60), second: s(Math.floor(v / 1000) % 60), millisecond: s(v % 1000) };
    case 'time': { const [h, m, x = 0] = (v ?? '12:00').split(':').map(Number); return { ...set, hour: s(h), minute: s(m), second: s(x) }; }
    case 'date': { const [m, d] = (v ?? '1-1').split('-').map(Number); return { ...set, year: '2026', month: s(m), day: s(d) }; }
    case 'light': case 'decimal': return { ...set, inivalue: Number(v ?? (tag === 'resource_temperature' ? 20 : 0)).toFixed(2) };
    case 'enum': return { ...set, ...v }; // { typedef, inivalue }
    case 'scene': return set;
    case 'weekday': return { ...set, inivalue: v ?? 'monday' };
    case 'input': case 'switch': return { ...set, inivalue: v ? 'on' : 'off' };
  }
  return { ...set, inivalue: s(v ?? 0) };
}
