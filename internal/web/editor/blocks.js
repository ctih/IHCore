// IHCore's own function blocks. They are written here in a short form; block() in this file
// turns one into the element that a project has. Names and notes are [Danish, English].
//
// The numbers of events, conditions and actions are those of the controller's logic
// (internal/engine). The tests in internal/engine/blocks_test.go run every block.

// ---- events, conditions, actions: [text, resource, number, value to compare with] ----

const on = r => ['%P = ON', r, 10], off = r => ['%P = OFF', r, 20];
const turnsOn = r => ['%P -> ON', r, 10], turnsOff = r => ['%P -> OFF', r, 20];
const ends = r => ['%P -> 0', r, 10], changes = r => [['%P ændres', '%P changes'], r, 150];
const isOn = on, isOff = off, runs = r => [['%P tæller ned', '%P counts down'], r, 210];
const above = (r, n) => ['%P > %S', r, 50, n];
const toggle = r => [['Skift %P', 'Toggle %P'], r, 35];
const start = r => [['Start %P forfra', 'Start %P from the beginning'], r, 190], stop = r => [['Stop %P', 'Stop %P'], r, 220];
const recall = r => [['Brug %P', 'Use %P'], r, 10];
const dimUp = r => [['%P: skru op', '%P: dim up'], r, 50], dimDown = r => [['%P: skru ned', '%P: dim down'], r, 60];
const dimStop = r => [['%P: stop', '%P: stop'], r, 70];
const when = (conds, then, other = [], or = false) => ({ if: conds, then, else: other, or });
const POWER = 'power';

// ---- resources ----

const input = (da, en, note) => ({ tag: 'resource_input', name: [da, en], note, set: { icon: '_0x36' } });
const output = (da, en, note) => ({ tag: 'resource_output', name: [da, en], note, set: { icon: '_0x39' } });
const flag = (da, en, note) => ({ tag: 'resource_flag', name: [da, en], note, set: { icon: '_0x33' } });
const scene = (da, en, note) => ({ tag: 'resource_scene', name: [da, en], note, set: {} });
const level = (da, en, note) => ({ tag: 'resource_light_level', name: [da, en], note, set: {} });
const timer = (da, en, sec, note, ms = 0) => ({ tag: 'resource_timer', name: [da, en], note,
  set: { icon: '_0x43', hour: `${Math.floor(sec / 3600)}`, minute: `${Math.floor(sec / 60) % 60}`, second: `${sec % 60}`, millisecond: `${ms}` } });

// ---- the blocks ----

export const BLOCKS = [
  {
    key: 'onoff', group: 'light', version: '1.0', date: [2026, 12, 30],
    name: ['Tænd og sluk', 'On and off'],
    note: ['Lys eller stikkontakt med tryk. Skift tænder og slukker med samme tryk; Tænd og Sluk er til tryk, der kun gør det ene.',
      'A light or outlet with push buttons. Toggle switches on and off with one button; On and Off are for buttons that do only one of them.'],
    inputs: {
      toggle: input('Skift', 'Toggle', ['Et tryk tænder, det næste slukker', 'One press switches on, the next one off']),
      on: input('Tænd', 'On'),
      off: input('Sluk', 'Off', ['Kan deles med andre blokke, fx til Alt sluk', 'Can be shared with other blocks, for example to switch everything off']),
    },
    outputs: { light: output('Lys', 'Light') },
    programs: [
      { name: ['Skift', 'Toggle'], on: [turnsOn('toggle')], do: [toggle('light')] },
      { name: ['Tænd', 'On'], on: [turnsOn('on')], do: [on('light')] },
      { name: ['Sluk', 'Off'], on: [turnsOn('off')], do: [off('light')] },
    ],
  },
  {
    key: 'timed', group: 'light', version: '1.0', date: [2026, 12, 30],
    name: ['Lys på tid', 'Timed light'],
    note: ['Til trappe, gang og depot: et tryk tænder, og lyset slukker selv. Et nyt tryk starter tiden forfra.',
      'For stairs, halls and storerooms: a press switches on, and the light goes off by itself. Another press starts the time again.'],
    inputs: {
      press: input('Tryk', 'Button'),
      off: input('Sluk', 'Off'),
      keep: input('Bliv tændt', 'Stay on', ['Lyset er tændt så længe indgangen er ON, fx fra en dørkontakt', 'The light is on as long as this input is, for example from a door contact']),
    },
    outputs: { light: output('Lys', 'Light') },
    settings: { time: timer('Tændt i', 'On for', 300) },
    programs: [
      { name: ['Tryk', 'Button'], on: [turnsOn('press')], do: [stop('time'), on('light')] },
      { name: ['Slip', 'Let go'], on: [turnsOff('press')], do: [when([isOn('light'), isOff('keep')], [start('time')])] },
      { name: ['Sluk', 'Off'], on: [turnsOn('off')], do: [stop('time'), off('light')] },
      { name: ['Bliv tændt', 'Stay on'], on: [turnsOn('keep')], do: [stop('time'), on('light')] },
      { name: ['Må slukke igen', 'May go off again'], on: [turnsOff('keep')], do: [when([isOn('light')], [start('time')])] },
      { name: ['Tiden er gået', 'Time is up'], on: [ends('time')], do: [when([isOff('press'), isOff('keep')], [off('light')])] },
      { name: ['Efter en genstart', 'After a restart'], on: [POWER], do: [when([isOn('light'), isOff('keep')], [start('time')])] },
    ],
  },
  {
    key: 'motion', group: 'light', version: '1.0', date: [2026, 12, 30],
    name: ['Lys med bevægelse', 'Light with motion'],
    note: ['Bevægelse tænder lyset. Tiden begynder først, når bevægelsen er slut. Slukker du med trykket, bliver der slukket, til der har været ro i pausen.',
      'Motion switches the light on. The time only starts when the motion has ended. If you switch off with the button, it stays off until it has been quiet for the pause.'],
    inputs: {
      motion: input('Bevægelse', 'Motion', ['Flere sensorer kan forbindes til samme indgang', 'Several sensors can be connected to the same input']),
      press: input('Tryk', 'Button', ['Tænder og slukker', 'Switches on and off']),
      bright: input('Lyst nok', 'Bright enough', ['ON: bevægelse tænder ikke. Lad den være tom uden lyssensor', 'ON: motion does not switch on. Leave it empty without a light sensor']),
    },
    outputs: { light: output('Lys', 'Light') },
    settings: {
      after: timer('Slukker efter', 'Goes off after', 300, ['Regnes fra bevægelsen er slut', 'Counted from the end of the motion']),
      pause: timer('Pause efter sluk med tryk', 'Pause after switching off by hand', 60),
    },
    internal: { quiet: flag('Slukket med tryk', 'Switched off by hand') },
    programs: [
      { name: ['Bevægelse', 'Motion'], on: [turnsOn('motion')], do: [stop('after'), stop('pause'),
        when([isOff('quiet'), isOff('bright')], [on('light')])] },
      { name: ['Bevægelsen er slut', 'Motion has ended'], on: [turnsOff('motion')], do: [
        when([isOn('light')], [start('after')]), when([isOn('quiet')], [start('pause')])] },
      { name: ['Tryk', 'Button'], on: [turnsOn('press')], do: [stop('after'), stop('pause'),
        when([isOn('light')],
          [off('light'), on('quiet'), when([isOff('motion')], [start('pause')])],
          [on('light'), off('quiet'), when([isOff('motion')], [start('after')])])] },
      { name: ['Det bliver mørkt', 'It gets dark'], on: [turnsOff('bright')], do: [when([isOn('motion'), isOff('quiet')], [on('light')])] },
      { name: ['Tiden er gået', 'Time is up'], on: [ends('after')], do: [when([isOff('motion')], [off('light')])] },
      { name: ['Pausen er slut', 'The pause has ended'], on: [ends('pause')], do: [off('quiet')] },
      { name: ['Efter en genstart', 'After a restart'], on: [POWER], do: [when([isOn('light'), isOff('motion')], [start('after')])] },
    ],
  },
  {
    key: 'dim', group: 'light', version: '1.0', date: [2026, 12, 30],
    name: ['Lysdæmpning', 'Dimming'],
    note: ['Kort tryk tænder og slukker, langt tryk dæmper, til du slipper. Næste lange tryk går den anden vej. Forbind Tænd og Sluk til lysdæmperen med hver sit niveau, og dæmperens lysniveau til Lysniveau.',
      'A short press switches on and off, holding dims until you let go. The next hold goes the other way. Connect On and Off to the dimmer, each with its level, and the light level of the dimmer to Light level.'],
    inputs: {
      press: input('Tryk', 'Button', ['Kort: tænd og sluk. Langt: dæmp', 'Short: on and off. Long: dim']),
      on: input('Tænd', 'On'), off: input('Sluk', 'Off'),
      up: input('Op', 'Up', ['Skruer op, så længe den er ON', 'Dims up as long as it is ON']),
      down: input('Ned', 'Down', ['Skruer ned, så længe den er ON', 'Dims down as long as it is ON']),
      level: level('Lysniveau', 'Light level', ['Fra lysdæmperen', 'From the dimmer']),
    },
    outputs: {
      son: scene('Tænd', 'On', ['Lysniveau når der tændes', 'The level when it is switched on']),
      soff: scene('Sluk', 'Off', ['Lysniveau 0', 'Level 0']),
      lit: output('Lyset er tændt', 'The light is on'),
    },
    settings: { hold: timer('Langt tryk efter', 'A long press after', 0, undefined, 500) },
    internal: { dims: flag('Dæmper', 'Dimming'), rise: flag('Sidst op', 'Last time up') },
    programs: [
      { name: ['Tryk', 'Button'], on: [turnsOn('press')], do: [start('hold')] },
      { name: ['Langt tryk', 'Long press'], on: [ends('hold')], do: [on('dims'),
        when([isOff('lit')], [off('rise')]), toggle('rise'),
        when([isOn('rise')], [dimUp('son')], [dimDown('son')])] },
      { name: ['Slip', 'Let go'], on: [turnsOff('press')], do: [stop('hold'),
        when([isOn('dims')], [dimStop('son'), off('dims')],
          [when([isOn('lit')], [recall('soff'), off('lit')], [recall('son'), on('lit'), on('rise')])])] },
      { name: ['Tænd', 'On'], on: [turnsOn('on')], do: [recall('son'), on('lit'), on('rise')] },
      { name: ['Sluk', 'Off'], on: [turnsOn('off')], do: [recall('soff'), off('lit')] },
      { name: ['Op', 'Up'], on: [turnsOn('up')], do: [dimUp('son'), on('rise')] },
      { name: ['Ned', 'Down'], on: [turnsOn('down')], do: [dimDown('son'), off('rise')] },
      { name: ['Op eller Ned slippes', 'Up or Down is let go'], on: [turnsOff('up'), turnsOff('down')], do: [dimStop('son')] },
      { name: ['Lysniveauet ændres', 'The light level changes'], on: [changes('level')], do: [
        when([above('level', 0)], [on('lit')], [off('lit')])] },
    ],
  },
  {
    key: 'fan', group: 'fan', version: '1.0', date: [2026, 12, 30],
    name: ['Lys med ventilator', 'Light with fan'],
    note: ['Til bad og toilet: ventilatoren starter, når lyset har været tændt lidt, og kører videre, når det slukkes. Et kort besøg starter den ikke.',
      'For bathrooms and toilets: the fan starts when the light has been on for a while, and runs on after it goes off. A short visit does not start it.'],
    inputs: {
      press: input('Tryk lys', 'Light button'),
      fan: input('Tryk ventilator', 'Fan button', ['Tænder og slukker ventilatoren. Uden lys stopper den selv igen', 'Switches the fan on and off. Without light it stops by itself']),
      on: input('Tænd lys', 'Light on', ['Fx fra en blok med bevægelse', 'For example from a block with motion']),
      off: input('Sluk lys', 'Light off'),
    },
    outputs: { light: output('Lys', 'Light'), vent: output('Ventilator', 'Fan') },
    settings: {
      delay: timer('Starter efter', 'Starts after', 120), run: timer('Kører videre i', 'Runs on for', 600),
    },
    programs: [
      { name: ['Tryk lys', 'Light button'], on: [turnsOn('press')], do: [toggle('light')] },
      { name: ['Tænd lys', 'Light on'], on: [turnsOn('on')], do: [on('light')] },
      { name: ['Sluk lys', 'Light off'], on: [turnsOn('off')], do: [off('light')] },
      { name: ['Lyset tændes', 'The light goes on'], on: [turnsOn('light')], do: [stop('run'), when([isOff('vent')], [start('delay')])] },
      { name: ['Lyset slukkes', 'The light goes off'], on: [turnsOff('light')], do: [stop('delay'), when([isOn('vent')], [start('run')])] },
      { name: ['Tid til ventilation', 'Time for the fan'], on: [ends('delay')], do: [on('vent')] },
      { name: ['Færdig', 'Done'], on: [ends('run')], do: [off('vent')] },
      { name: ['Tryk ventilator', 'Fan button'], on: [turnsOn('fan')], do: [stop('delay'), stop('run'), toggle('vent'),
        when([isOn('vent'), isOff('light')], [start('run')])] },
      { name: ['Efter en genstart', 'After a restart'], on: [POWER], do: [
        when([isOn('vent'), isOff('light')], [start('run')]), when([isOn('light'), isOff('vent')], [start('delay')])] },
    ],
  },
  {
    key: 'hold', group: 'button', version: '1.0', date: [2026, 12, 30],
    name: ['Kort og langt tryk', 'Short and long press'],
    note: ['Gør et tryk til to: Kort giver en puls, når du slipper hurtigt. Langt er ON, fra tiden er gået, til du slipper.',
      'Makes two buttons of one: Short gives a pulse when you let go quickly. Long is ON from the end of the time until you let go.'],
    inputs: { press: input('Tryk', 'Button') },
    outputs: { short: output('Kort', 'Short'), long: output('Langt', 'Long') },
    settings: { time: timer('Langt tryk efter', 'A long press after', 0, undefined, 800) },
    programs: [
      { name: ['Tryk', 'Button'], on: [turnsOn('press')], do: [start('time')] },
      { name: ['Tiden er gået', 'Time is up'], on: [ends('time')], do: [on('long')] },
      { name: ['Slip', 'Let go'], on: [turnsOff('press')], do: [stop('time'),
        when([isOn('long')], [off('long')], [on('short'), off('short')])] },
    ],
  },
];

const PARTS = {
  inputs: ['_0x4', 'Indgange', 'Inputs'], outputs: ['_0x14', 'Udgange', 'Outputs'],
  settings: ['_0xd', 'Indstillinger', 'Settings'], internal: ['_0x13', 'Interne', 'Internal'],
};

// block builds a function block. make(tag, values, kids) makes an element, id(tag) gives a
// new id, pick chooses the language.
export function block(b, make, id, pick) {
  const text = x => Array.isArray(x) ? pick(x) : x;
  const ids = {}, tags = {}, programs = [];
  const part = (key, list) => {
    const [icon, ...name] = PARTS[key];
    return make(key === 'internal' ? 'internalsettings' : key, { icon, name: pick(name) }, Object.entries(list || {}).map(([k, r]) => {
      ids[k] = id(r.tag); tags[k] = r.tag;
      return make(r.tag, { ...r.set, id: ids[k], name: pick(r.name), note: r.note && pick(r.note) });
    }));
  };
  const parts = ['inputs', 'outputs', 'settings', 'internal'].map(k => part(k, b[k]));
  const line = (tag, icon, [name, r, method, value]) => {
    if (!ids[r]) throw new Error(b.key + ': ' + r);
    const v = { name: text(name), icon, link1: ids[r], method: '_0x' + method.toString(16) };
    if (value === undefined) return make(tag, v);
    v.link2 = id(tags[r]);
    return make(tag, v, [make(tags[r], { id: v.link2, name: String(value), inivalue: String(value) })]);
  };
  const actions = (list, type, da, en) => make('actions', { name: pick([da, en]), icon: '_0x8', type }, list.map(a => !a.if ? line('action', '_0x9', a) :
    make('program_sub', { name: pick(['Hvis', 'If']), icon: '_0x7' }, [
      make('conditions', { name: pick(['Betingelser', 'Conditions']), icon: '_0x16', type: a.or ? 'or' : 'and' }, a.if.map(c => line('condition', '_0x1a', c))),
      actions(a.then, '_0x1', 'Så', 'Then'), actions(a.else, '_0x0', 'Ellers', 'Otherwise')])));
  for (const p of b.programs) {
    programs.push(make('program_simple', { name: pick(p.name), icon: '_0x7' }, [
      make('events', { name: pick(['Hændelser', 'Events']), icon: '_0xb' }, p.on.map(e => e === POWER ?
        make('event_power', { name: pick(['Ved start', 'At start']), icon: '_0xc' }) : line('event', '_0xc', e))),
      actions(p.do, '_0x2', 'Kommandoer', 'Actions')]));
  }
  return make('functionblock', {
    name: pick(b.name), note: pick(b.note), icon: '_0xe', master_name: pick(b.name), master_version: b.version, master_programmer: 'IHCore',
    master_date_year: String(b.date[0]), master_date_month: String(b.date[1]), master_date_day: String(b.date[2]),
  }, [...parts, make('programs', { name: pick(['Programmer', 'Programs']), icon: '_0x19' }, programs)]);
}
