// IHCore's own function blocks. They are written here in a short form; block() in this file
// turns one into the element that a project has. Names and notes are [Danish, English].
//
// The numbers of events, conditions and actions are those of the controller's logic
// (methods.js). The tests in internal/engine/blocks_test.go run every block.

import { method, valueOf } from './methods.js';

// ---- events, conditions, actions: [resource, number, value]. The value is one as valueOf
// takes it, or of('...') for another resource of the block. ----

const on = r => [r, 10], off = r => [r, 20], turnsOn = on, turnsOff = off, isOn = on, isOff = off;
const ends = r => [r, 10], zero = ends, isNow = ends, changes = r => [r, 150];
const above = (r, v) => [r, 50, v], below = (r, v) => [r, 60, v], least = (r, v) => [r, 70, v], add = (r, v) => [r, 90, v];
const before = r => [r, 55], since = r => [r, 65]; // now, compared with a time or a date
const toggle = r => [r, 35], start = r => [r, 190], stop = r => [r, 220];
const still = r => [r, 220], take = (r, v) => [r, 100, v]; // a timer that does not run
const recall = r => [r, 10], dimUp = r => [r, 50], dimDown = r => [r, 60], dimStop = r => [r, 70];
const of = r => ({ of: r });
const when = (conds, then, other = []) => ({ if: conds, then, else: other });
const any = (conds, then, other) => ({ ...when(conds, then, other), or: true });
const choose = (r, cases, other = []) => ({ by: r, cases, else: other });
const POWER = 'power';

// ---- resources ----

const res = (tag, da, en, v, note, more) => ({ tag, name: [da, en], note, set: { ...valueOf(tag, v), ...more } });
const input = (da, en, note) => res('resource_input', da, en, false, note);
const output = (da, en, note, more) => res('resource_output', da, en, false, note, more);
const flag = (da, en, note, v = false) => res('resource_flag', da, en, v, note);
const scene = (da, en, note) => res('resource_scene', da, en, undefined, note);
const level = (da, en, note) => res('resource_light_level', da, en, 0, note);
const timer = (da, en, sec, note) => res('resource_timer', da, en, sec, note);
const KEEP = { backup: 'yes' };

// ---- the blocks ----

export const BLOCK_GROUPS = {
  light: ['Lys', 'Light'], button: ['Tryk', 'Push buttons'], time: ['Tid', 'Time'], blind: ['Persienner', 'Blinds'], fan: ['Ventilation', 'Ventilation'],
  climate: ['Varme', 'Heating'], alarm: ['Alarm', 'Alarm'], sound: ['Lyd', 'Sound'], special: ['Andet', 'Other'],
};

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
    settings: { hold: timer('Langt tryk efter', 'A long press after', 0.5) },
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
    key: 'humid', group: 'fan', version: '1.0', date: [2026, 12, 30],
    name: ['Ventilator efter fugt', 'Fan by humidity'],
    note: ['Starter, når luften er for fugtig, og stopper, når den er tør nok. Bliver den ikke tør, holder ventilatoren en pause og prøver igen. Trykket starter den en tid, eller stopper den.',
      'Starts when the air is too humid, and stops when it is dry enough. If the air does not get dry, the fan takes a break and tries again. The button starts it for a time, or stops it.'],
    inputs: {
      hum: res('resource_humidity_level', 'Luftfugtighed', 'Humidity', 0, ['Fra sensoren', 'From the sensor']),
      press: input('Tryk', 'Button', ['Starter en tid, eller stopper', 'Starts for a time, or stops']),
      hold: input('Spær', 'Hold off', ['Ventilatoren står stille, så længe den er ON', 'The fan stands still as long as this is ON']),
    },
    outputs: { vent: output('Ventilator', 'Fan') },
    settings: {
      high: res('resource_humidity_level', 'Starter over', 'Starts above', 70), low: res('resource_humidity_level', 'Stopper under', 'Stops below', 60),
      hand: timer('Kører efter et tryk i', 'Runs after a press for', 900), max: timer('Længste tid ad gangen', 'Longest time in one go', 7200), rest: timer('Pause derefter', 'Break after that', 1800),
    },
    programs: [
      { name: ['Fugten ændres', 'The humidity changes'], on: [changes('hum'), changes('high'), changes('low'), turnsOff('hold'), ends('rest'), POWER], do: [
        when([above('hum', of('high')), isOff('hold'), isOff('vent'), still('rest')], [on('vent'), start('max')]),
        when([below('hum', of('low')), isOn('vent'), still('hand')], [stop('max'), off('vent')])] },
      { name: ['Tryk', 'Button'], on: [turnsOn('press')], do: [when([isOff('hold')], [stop('max'), stop('hand'),
        when([isOn('vent')], [off('vent'), start('rest')], [stop('rest'), on('vent'), start('hand')])])] },
      { name: ['Tiden efter et tryk er gået', 'The time after a press is up'], on: [ends('hand')], do: [
        when([above('hum', of('high'))], [start('max')], [off('vent')])] },
      { name: ['Kørt længe nok', 'Has run long enough'], on: [ends('max')], do: [off('vent'), start('rest')] },
      { name: ['Spærret', 'Held off'], on: [turnsOn('hold')], do: [stop('hand'), stop('max'), stop('rest'), off('vent')] },
      { name: ['Efter en genstart', 'After a restart'], on: [POWER], do: [when([isOn('vent'), still('max')], [start('hand')])] },
    ],
  },
  {
    key: 'air', group: 'fan', version: '1.0', date: [2026, 12, 30],
    name: ['Udluftning med mellemrum', 'Airing at intervals'],
    note: ['Kører lidt ad gangen hele dagen, fx i en kælder eller et sommerhus. Trykket starter en omgang nu.',
      'Runs for a while at intervals all day, for example in a basement or a holiday home. The button starts a round now.'],
    inputs: { press: input('Start nu', 'Start now'), hold: input('Spær', 'Hold off', ['Fx om natten, fra et ur', 'For example at night, from a clock timer']) },
    outputs: { vent: output('Ventilator', 'Fan') },
    settings: { run: timer('Kører i', 'Runs for', 900), rest: timer('Pause', 'Break', 7200) },
    programs: [
      { name: ['Begynd', 'Begin'], on: [turnsOn('press'), ends('rest'), turnsOff('hold'), POWER], do: [when([isOff('hold')], [stop('rest'), on('vent'), start('run')])] },
      { name: ['Pause', 'Break'], on: [ends('run')], do: [off('vent'), start('rest')] },
      { name: ['Spærret', 'Held off'], on: [turnsOn('hold')], do: [stop('run'), stop('rest'), off('vent')] },
    ],
  },
  {
    key: 'heat', group: 'climate', version: '1.0', date: [2026, 12, 30],
    name: ['Varme i et rum', 'Heating for a room'],
    note: ['Holder temperaturen med gulvvarme eller radiator. Med Sænk gælder den lave temperatur, fx om natten fra et ur. Når et vindue er åbent, varmes der kun mod frost.',
      'Keeps the temperature with floor heating or a radiator. With Lower the low temperature applies, for example at night from a clock timer. While a window is open it only heats against frost.'],
    inputs: {
      temp: res('resource_temperature', 'Temperatur', 'Temperature', 20, ['Fra sensoren', 'From the sensor']),
      lower: input('Sænk', 'Lower', ['ON: den lave temperatur gælder', 'ON: the low temperature applies']),
      open: input('Vindue åbent', 'Window open', ['Flere kontakter kan forbindes hertil', 'Several contacts can be connected to it']),
      fault: input('Fejl på sensoren', 'Sensor fault', ['ON: der varmes ikke, da temperaturen ikke kendes', 'ON: no heating, as the temperature is not known']),
    },
    outputs: {
      heat: output('Varme', 'Heat', ['Til ventil eller telestat', 'To the valve or actuator']),
      want: res('resource_temperature', 'Ønsket temperatur', 'Wanted temperature', 21),
    },
    settings: {
      normal: res('resource_temperature', 'Normal temperatur', 'Normal temperature', 21), low: res('resource_temperature', 'Lav temperatur', 'Low temperature', 18),
      gap: res('resource_temperature', 'Varmer igen, når der mangler', 'Heats again when it lacks', 0.3, ['Et par tiendedele, så ventilen ikke skifter hele tiden', 'A few tenths, so that the valve does not switch all the time']),
      frost: res('resource_temperature', 'Varm altid under', 'Always heat below', 7), wait: timer('Vindue åbent i', 'Window open for', 60, ['Så længe, før varmen slukkes', 'So long before the heat goes off']),
    },
    internal: { from: res('resource_temperature', 'Varm under', 'Heat below', 20.7), airing: flag('Der luftes ud', 'Airing') },
    programs: [
      { name: ['Hvilken temperatur?', 'Which temperature?'], on: [changes('lower'), changes('normal'), changes('low'), changes('gap'), POWER], do: [
        when([isOn('lower')], [['from', 30, of('low')]], [['from', 30, of('normal')]]), take('from', of('gap')),
        when([isOn('lower')], [['want', 30, of('low')]], [['want', 30, of('normal')]])] },
      { name: ['Varme', 'Heat'], on: [changes('temp'), changes('want'), changes('gap'), changes('frost'), changes('airing'), changes('fault'), POWER], do: [
        when([isOn('fault')], [off('heat')], [
          when([isOn('airing')], [when([below('temp', of('frost'))], [on('heat')], [off('heat')])], [
            when([least('temp', of('want'))], [off('heat')]), when([below('temp', of('from'))], [on('heat')])])])] },
      { name: ['Vinduet åbnes', 'The window is opened'], on: [turnsOn('open'), POWER], do: [when([isOn('open')], [start('wait')])] },
      { name: ['Vinduet lukkes', 'The window is closed'], on: [turnsOff('open')], do: [stop('wait'), off('airing')] },
      { name: ['Åbent længe nok', 'Open long enough'], on: [ends('wait')], do: [when([isOn('open')], [on('airing')])] },
    ],
  },
  {
    key: 'alarm', group: 'alarm', version: '1.0', date: [2026, 12, 30],
    name: ['Tyverialarm', 'Burglar alarm'],
    note: ['Til og fra med tryk, kodetastatur eller nøgle. Du har tid til at gå ud og til at slå fra, når du kommer hjem. Den er en hjælp, ikke et godkendt alarmanlæg.',
      'On and off with a button, a keypad or a key. You have time to leave, and to switch it off when you come home. It is a help, not a certified alarm system.'],
    inputs: {
      arm: input('Slå til', 'Switch on'), disarm: input('Slå fra', 'Switch off'),
      door: input('Dør med ventetid', 'Door with a delay', ['Døren, du går ind og ud ad', 'The door that you use']),
      window: input('Vinduer og andre døre', 'Windows and other doors', ['Alarm med det samme', 'Alarm at once']),
      motion: input('Bevægelse', 'Motion', ['Alarm med det samme, men ikke mens ventetiden løber', 'Alarm at once, but not while the delay runs']),
      home: input('Nogen er hjemme', 'Someone is at home', ['ON: bevægelse tæller ikke, fx om natten', 'ON: motion does not count, for example at night']),
      tamper: input('Sabotage', 'Tampering', ['Alarm, også når den er slået fra', 'Alarm, also when it is switched off']),
    },
    outputs: {
      armed: output('Slået til', 'Switched on', undefined, KEEP), beep: output('Ventetid', 'Delay', ['Til en lille summer: gå ud, eller slå fra', 'For a small buzzer: leave, or switch off']),
      siren: output('Sirene', 'Siren'), memo: output('Der har været alarm', 'There was an alarm', ['Slukkes, næste gang den slås til', 'Goes off the next time it is switched on'], KEEP),
      ready: output('Alt er lukket', 'All is closed', ['Døre og vinduer', 'Doors and windows']),
    },
    settings: { leave: timer('Tid til at gå ud', 'Time to leave', 45), enter: timer('Tid til at slå fra', 'Time to switch off', 30), sound: timer('Sirenen lyder i', 'The siren sounds for', 180) },
    internal: { go: flag('Giv alarm', 'Give the alarm') },
    programs: [
      { name: ['Slå til', 'Switch on'], on: [turnsOn('arm')], do: [when([isOff('armed'), still('leave')], [off('memo'), on('beep'), start('leave')])] },
      { name: ['Tiden til at gå ud er slut', 'The time to leave is over'], on: [ends('leave')], do: [off('beep'), on('armed')] },
      { name: ['Slå fra', 'Switch off'], on: [turnsOn('disarm')], do: [stop('leave'), stop('enter'), stop('sound'), off('armed'), off('beep'), off('siren')] },
      { name: ['Døren', 'The door'], on: [turnsOn('door')], do: [when([isOn('armed'), isOff('siren'), still('enter')], [on('beep'), start('enter')])] },
      { name: ['Ikke slået fra i tide', 'Not switched off in time'], on: [ends('enter')], do: [when([isOn('armed')], [on('go')])] },
      { name: ['Vinduer og andre døre', 'Windows and other doors'], on: [turnsOn('window')], do: [when([isOn('armed')], [on('go')])] },
      { name: ['Bevægelse', 'Motion'], on: [turnsOn('motion')], do: [when([isOn('armed'), isOff('home'), still('enter')], [on('go')])] },
      { name: ['Sabotage', 'Tampering'], on: [turnsOn('tamper')], do: [on('go')] },
      { name: ['Alarm', 'Alarm'], on: [turnsOn('go')], do: [stop('enter'), when([still('leave')], [off('beep')]), on('memo'), on('siren'), start('sound'), off('go')] },
      { name: ['Sirenen har lydt længe nok', 'The siren has sounded long enough'], on: [ends('sound')], do: [off('siren')] },
      { name: ['Er alt lukket?', 'Is all closed?'], on: [changes('door'), changes('window'), POWER], do: [when([isOff('door'), isOff('window')], [on('ready')], [off('ready')])] },
      { name: ['Efter en genstart', 'After a restart'], on: [POWER], do: [
        when([isOn('siren')], [start('sound')]), when([isOn('beep')], [when([isOn('armed')], [start('enter')], [start('leave')])])] },
    ],
  },
  {
    key: 'danger', group: 'alarm', version: '1.0', date: [2026, 12, 30],
    name: ['Røg, gas og vand', 'Smoke, gas and water'],
    note: ['Tænder lys og sirene ved fare og lukker for vand eller gas. Luk op er lukket, til du nulstiller, og kun når faren er ovre. Godkendte røgalarmer med egen lyd skal stadig være der.',
      'Switches light and siren on in danger, and shuts off water or gas. The supply stays shut until you reset, and only when the danger is over. Certified smoke alarms with their own sound are still needed.'],
    inputs: {
      alert: input('Fare', 'Danger', ['Flere sensorer kan forbindes hertil', 'Several sensors can be connected to it']),
      quiet: input('Stop lyden', 'Silence'), reset: input('Nulstil', 'Reset', ['Lukker op igen, når faren er ovre', 'Opens again when the danger is over']),
    },
    outputs: {
      siren: output('Sirene', 'Siren'), light: output('Lys', 'Light', ['Alt lys på vejen ud', 'All light on the way out']),
      memo: output('Der har været fare', 'There was danger', undefined, KEEP), shut: output('Luk for vand eller gas', 'Shut off water or gas', ['ON lukker', 'ON shuts it'], KEEP),
    },
    settings: { sound: timer('Sirenen lyder højst i', 'The siren sounds at most for', 600) },
    programs: [
      { name: ['Fare', 'Danger'], on: [turnsOn('alert'), POWER], do: [when([isOn('alert')], [on('shut'), on('memo'), on('light'), on('siren'), start('sound')])] },
      { name: ['Faren er ovre', 'The danger is over'], on: [turnsOff('alert')], do: [stop('sound'), off('siren')] },
      { name: ['Stop lyden', 'Silence'], on: [turnsOn('quiet'), ends('sound')], do: [stop('sound'), off('siren')] },
      { name: ['Nulstil', 'Reset'], on: [turnsOn('reset')], do: [stop('sound'), off('siren'), when([isOff('alert')], [off('shut'), off('memo'), off('light')])] },
    ],
  },
  {
    key: 'bell', group: 'sound', version: '1.0', date: [2026, 12, 30],
    name: ['Dørklokke', 'Doorbell'],
    note: ['Klokken lyder kort, uanset hvor længe der trykkes, og et lys kan vise, at nogen er ved døren. Med Stille er der kun lyset.',
      'The bell sounds briefly, however long the button is held, and a light can show that someone is at the door. With Quiet there is only the light.'],
    inputs: { press: input('Tryk', 'Button'), quiet: input('Stille', 'Quiet', ['Fx om natten, fra et ur', 'For example at night, from a clock timer']) },
    outputs: { bell: output('Klokke', 'Bell'), light: output('Lys', 'Light') },
    settings: { ring: timer('Klokken lyder i', 'The bell sounds for', 1.5), show: timer('Lyset er tændt i', 'The light is on for', 20), rest: timer('Næste gang tidligst efter', 'Again after at least', 4) },
    programs: [
      { name: ['Tryk', 'Button'], on: [turnsOn('press')], do: [on('light'), start('show'), when([isOff('quiet'), still('rest')], [on('bell'), start('ring'), start('rest')])] },
      { name: ['Klokken stopper', 'The bell stops'], on: [ends('ring'), POWER], do: [off('bell')] },
      { name: ['Lyset slukker', 'The light goes off'], on: [ends('show'), POWER], do: [off('light')] },
    ],
  },
  {
    key: 'beeps', group: 'sound', version: '1.0', date: [2026, 12, 30],
    name: ['Lydsignal', 'Sound signal'],
    note: ['Giver et antal korte toner, når indgangen bliver ON. Med Gentag bliver den ved, så længe indgangen er ON. Brug forskellige antal, så man kan høre, hvad det er.',
      'Gives a number of short tones when the input goes ON. With Repeat it goes on as long as the input is ON. Use different numbers, so that one can hear what it is.'],
    inputs: { begin: input('Start', 'Start'), quiet: input('Stille', 'Quiet') },
    outputs: { sound: output('Lyd', 'Sound') },
    settings: {
      count: res('resource_integer', 'Antal toner', 'Number of tones', 3), lit: timer('Tonens længde', 'Length of a tone', 0.3), dark: timer('Mellem tonerne', 'Between the tones', 0.3),
      again: flag('Gentag', 'Repeat'), rest: timer('Mellem gentagelser', 'Between repetitions', 3),
    },
    internal: { sum: res('resource_integer', 'Toner indtil nu', 'Tones so far', 0) },
    programs: [
      { name: ['Start', 'Start'], on: [turnsOn('begin'), ends('rest')], do: [when([isOff('quiet')], [stop('dark'), stop('rest'), zero('sum'), on('sound'), start('lit')])] },
      { name: ['Tonen slutter', 'The tone ends'], on: [ends('lit')], do: [off('sound'), add('sum', 1),
        when([below('sum', of('count'))], [start('dark')], [when([isOn('again'), isOn('begin')], [start('rest')])])] },
      { name: ['Næste tone', 'Next tone'], on: [ends('dark')], do: [on('sound'), start('lit')] },
      { name: ['Gentag ikke mere', 'Repeat no more'], on: [turnsOff('begin')], do: [stop('rest')] },
      { name: ['Stille', 'Quiet'], on: [turnsOn('quiet'), POWER], do: [stop('lit'), stop('dark'), stop('rest'), off('sound')] },
    ],
  },
  {
    key: 'hold', group: 'button', version: '1.0', date: [2026, 12, 30],
    name: ['Kort og langt tryk', 'Short and long press'],
    note: ['Gør et tryk til to: Kort giver en puls, når du slipper hurtigt. Langt er ON, fra tiden er gået, til du slipper.',
      'Makes two buttons of one: Short gives a pulse when you let go quickly. Long is ON from the end of the time until you let go.'],
    inputs: { press: input('Tryk', 'Button') },
    outputs: { short: output('Kort', 'Short'), long: output('Langt', 'Long') },
    settings: { time: timer('Langt tryk efter', 'A long press after', 0.8) },
    programs: [
      { name: ['Tryk', 'Button'], on: [turnsOn('press')], do: [start('time')] },
      { name: ['Tiden er gået', 'Time is up'], on: [ends('time')], do: [on('long')] },
      { name: ['Slip', 'Let go'], on: [turnsOff('press')], do: [stop('time'),
        when([isOn('long')], [off('long')], [on('short'), off('short')])] },
    ],
  },
  {
    key: 'clock', group: 'time', version: '1.0', date: [2026, 12, 30],
    name: ['Ur', 'Clock timer'],
    note: ['Tænder og slukker på faste klokkeslæt, på de dage du vælger. Slukker den efter midnat, er det dagen, hvor den tænder, der tæller.',
      'Switches on and off at fixed times, on the days you choose. If it goes off after midnight, the day on which it goes on counts.'],
    inputs: { hold: input('Spær', 'Hold off', ['Uret er slukket, så længe den er ON', 'The timer is off as long as this is ON']) },
    outputs: { active: output('Aktiv', 'Active', undefined, KEEP) },
    settings: {
      from: res('resource_time', 'Tænder kl.', 'Goes on at', '18:00'), to: res('resource_time', 'Slukker kl.', 'Goes off at', '23:00'),
      monday: flag('Mandag', 'Monday', undefined, true), tuesday: flag('Tirsdag', 'Tuesday', undefined, true), wednesday: flag('Onsdag', 'Wednesday', undefined, true),
      thursday: flag('Torsdag', 'Thursday', undefined, true), friday: flag('Fredag', 'Friday', undefined, true), saturday: flag('Lørdag', 'Saturday', undefined, true),
      sunday: flag('Søndag', 'Sunday', undefined, true),
    },
    internal: { day: res('resource_weekday', 'I dag', 'Today'), go: flag('Skal tænde', 'Is to go on') },
    programs: [
      { name: ['Tid at tænde', 'Time to go on'], on: [isNow('from')], do: [when([isOff('hold')], [on('go')])] },
      { name: ['Er det en af dagene?', 'Is it one of the days?'], on: [turnsOn('go')], do: [isNow('day'), choose('day',
        ['monday', 'tuesday', 'wednesday', 'thursday', 'friday', 'saturday', 'sunday'].map(d => [d, [when([isOn(d)], [on('active')], [off('active')])]])), off('go')] },
      { name: ['Tid at slukke', 'Time to go off'], on: [isNow('to')], do: [off('active')] },
      { name: ['Spærret', 'Held off'], on: [turnsOn('hold')], do: [off('active')] },
      { name: ['Efter en genstart, og når tiderne ændres', 'After a restart, and when the times change'], on: [POWER, changes('from'), changes('to'), turnsOff('hold')], do: [
        when([isOff('hold')], [when([below('from', of('to'))],
          [when([since('from'), before('to')], [on('go')], [off('active')])],
          [when([since('from')], [on('go')], [when([since('to')], [off('active')])])])])] },
    ],
  },
  {
    key: 'calendar', group: 'time', version: '1.0', date: [2026, 12, 30],
    name: ['Kalender', 'Calendar'],
    note: ['Aktiv i en del af året, fx til julelys eller havevanding. Forbind Uden for perioden til Spær på et ur, så virker uret kun i perioden.',
      'Active for a part of the year, for example for Christmas lights or watering. Connect Outside the period to Hold off of a clock timer, and the timer only works in the period.'],
    inputs: {},
    outputs: { active: output('I perioden', 'In the period', undefined, KEEP), outside: output('Uden for perioden', 'Outside the period', undefined, KEEP) },
    settings: { from: res('resource_date', 'Første dag', 'First day', '12-1'), to: res('resource_date', 'Dagen efter den sidste', 'The day after the last', '1-7') },
    programs: [
      { name: ['Perioden begynder', 'The period begins'], on: [isNow('from')], do: [on('active')] },
      { name: ['Perioden er slut', 'The period is over'], on: [isNow('to')], do: [off('active')] },
      { name: ['Efter en genstart, og når datoerne ændres', 'After a restart, and when the dates change'], on: [POWER, changes('from'), changes('to')], do: [
        when([below('from', of('to'))], [when([since('from'), before('to')], [on('active')], [off('active')])],
          [any([since('from'), before('to')], [on('active')], [off('active')])]),
        ['outside', 40, of('active')]] },
      { name: ['Det modsatte', 'The opposite'], on: [changes('active')], do: [['outside', 40, of('active')]] },
    ],
  },
  {
    key: 'blind', group: 'blind', version: '1.0', date: [2026, 12, 30],
    name: ['Persienne eller markise', 'Blind or awning'],
    note: ['To udgange til en motor, aldrig begge på samme tid. Et tryk kører hele vejen, et tryk undervejs stopper. Ved vind køres den op og bliver der.',
      'Two outputs for a motor, never both at once. A press goes all the way, a press on the way stops. In wind it goes up and stays there.'],
    inputs: {
      up: input('Op', 'Up'), down: input('Ned', 'Down'), stop: input('Stop', 'Stop'),
      allup: input('Alle op', 'All up', ['Kan deles med de andre persienner', 'Can be shared with the other blinds']), alldown: input('Alle ned', 'All down'),
      wind: input('Vind', 'Wind', ['ON: kører op, og trykkene virker ikke', 'ON: goes up, and the buttons do not work']),
    },
    outputs: { rise: output('Motor op', 'Motor up'), fall: output('Motor ned', 'Motor down') },
    settings: {
      run: timer('Køretid', 'Running time', 60, ['Lidt længere end hele turen tager', 'A little longer than the whole way takes']),
      rest: timer('Pause før start', 'Pause before starting', 0.5, ['Skåner motoren, når den skifter retning', 'Spares the motor when it changes direction']),
    },
    internal: { goup: flag('Skal op', 'Is to go up'), godown: flag('Skal ned', 'Is to go down'), halt: flag('Skal stoppe', 'Is to stop') },
    programs: [
      { name: ['Op', 'Up'], on: [turnsOn('up')], do: [when([isOff('wind')], [any([isOn('goup'), isOn('godown')], [on('halt')], [on('goup')])])] },
      { name: ['Ned', 'Down'], on: [turnsOn('down')], do: [when([isOff('wind')], [any([isOn('goup'), isOn('godown')], [on('halt')], [on('godown')])])] },
      { name: ['Stop', 'Stop'], on: [turnsOn('stop')], do: [when([isOff('wind')], [on('halt')])] },
      { name: ['Alle op', 'All up'], on: [turnsOn('allup')], do: [when([isOff('wind')], [on('goup')])] },
      { name: ['Alle ned', 'All down'], on: [turnsOn('alldown')], do: [when([isOff('wind')], [on('godown')])] },
      { name: ['Vind', 'Wind'], on: [turnsOn('wind')], do: [on('goup')] },
      { name: ['Begynd op', 'Begin up'], on: [turnsOn('goup')], do: [off('godown'), off('fall'), stop('run'), start('rest')] },
      { name: ['Begynd ned', 'Begin down'], on: [turnsOn('godown')], do: [off('goup'), off('rise'), stop('run'), start('rest')] },
      { name: ['Pausen er slut', 'The pause has ended'], on: [ends('rest')], do: [
        when([isOn('goup')], [on('rise'), start('run')]), when([isOn('godown')], [on('fall'), start('run')])] },
      { name: ['Hele vejen', 'All the way'], on: [ends('run')], do: [on('halt')] },
      { name: ['Stands', 'Halt'], on: [turnsOn('halt'), POWER], do: [stop('rest'), stop('run'), off('rise'), off('fall'), off('goup'), off('godown'), off('halt')] },
    ],
  },
  {
    key: 'steps', group: 'special', version: '1.0', date: [2026, 12, 30],
    name: ['Trin', 'Steps'],
    note: ['Hvert tryk går et trin videre og til sidst til slukket. Fx til en ventilator med flere hastigheder.',
      'Each press goes one step on, and to off in the end. For example for a fan with several speeds.'],
    inputs: { next: input('Næste', 'Next'), off: input('Sluk', 'Off') },
    outputs: { one: output('Trin 1', 'Step 1'), two: output('Trin 2', 'Step 2'), three: output('Trin 3', 'Step 3') },
    settings: { count: res('resource_integer', 'Antal trin', 'Number of steps', 3, ['1 til 3', '1 to 3']) },
    internal: { at: res('resource_integer', 'Nu på trin', 'Now at step', 0, undefined, KEEP) },
    programs: [
      { name: ['Næste', 'Next'], on: [turnsOn('next')], do: [when([least('at', of('count'))], [zero('at')], [add('at', 1)])] },
      { name: ['Sluk', 'Off'], on: [turnsOn('off')], do: [zero('at')] },
      { name: ['Vis trinnet', 'Show the step'], on: [changes('at'), POWER], do: [choose('at', [
        [1, [off('two'), off('three'), on('one')]], [2, [off('one'), off('three'), on('two')]], [3, [off('one'), off('two'), on('three')]],
      ], [off('one'), off('two'), off('three')])] },
    ],
  },
  {
    key: 'delay', group: 'special', version: '1.0', date: [2026, 12, 30],
    name: ['Forsinkelse', 'Delay'],
    note: ['Udgangen følger indgangen, men først når den har været ON eller OFF i den valgte tid.', 'The output follows the input, but only when that has been ON or OFF for the chosen time.'],
    inputs: { from: input('Indgang', 'Input') },
    outputs: { to: output('Udgang', 'Output') },
    settings: { don: timer('ON efter', 'ON after', 5), doff: timer('OFF efter', 'OFF after', 5) },
    programs: [
      { name: ['Indgangen bliver ON', 'The input goes ON'], on: [turnsOn('from')], do: [stop('doff'), when([isOff('to')], [start('don')])] },
      { name: ['Indgangen bliver OFF', 'The input goes OFF'], on: [turnsOff('from')], do: [stop('don'), when([isOn('to')], [start('doff')])] },
      { name: ['Tid til ON', 'Time for ON'], on: [ends('don')], do: [on('to')] },
      { name: ['Tid til OFF', 'Time for OFF'], on: [ends('doff')], do: [off('to')] },
      { name: ['Efter en genstart', 'After a restart'], on: [POWER], do: [
        when([isOn('from'), isOff('to')], [start('don')]), when([isOff('from'), isOn('to')], [start('doff')])] },
    ],
  },
  {
    key: 'blink', group: 'special', version: '1.0', date: [2026, 12, 30],
    name: ['Blink', 'Blinker'],
    note: ['Blinker, så længe indgangen er ON.', 'Blinks as long as the input is ON.'],
    inputs: { run: input('Blink', 'Blink') },
    outputs: { light: output('Lys', 'Light') },
    settings: { lit: timer('Tændt i', 'On for', 1), dark: timer('Slukket i', 'Off for', 1) },
    programs: [
      { name: ['Begynd', 'Begin'], on: [turnsOn('run'), POWER], do: [when([isOn('run')], [on('light'), start('lit')])] },
      { name: ['Sluk', 'Off'], on: [ends('lit')], do: [off('light'), start('dark')] },
      { name: ['Tænd igen', 'On again'], on: [ends('dark')], do: [on('light'), start('lit')] },
      { name: ['Stop', 'Stop'], on: [turnsOff('run')], do: [stop('lit'), stop('dark'), off('light')] },
    ],
  },
  {
    key: 'gather', group: 'special', version: '1.0', date: [2026, 12, 30],
    name: ['Saml flere signaler', 'Gather signals'],
    note: ['Fortæller, om mindst én af indgangene er ON, om ingen er, og om et vist antal er. Fx til vinduer og døre.',
      'Tells whether at least one of the inputs is ON, whether none is, and whether a certain number is. For example for windows and doors.'],
    inputs: Object.fromEntries([1, 2, 3, 4, 5, 6].map(i => ['in' + i, input('Indgang ' + i, 'Input ' + i)])),
    outputs: { some: output('Mindst én', 'At least one'), none: output('Ingen', 'None'), enough: output('Antallet er nået', 'The number is reached') },
    settings: { need: res('resource_integer', 'Antal', 'Number', 2) },
    internal: { sum: res('resource_integer', 'Så mange er ON', 'So many are ON') },
    programs: [
      { name: ['Tæl', 'Count'], on: [...[1, 2, 3, 4, 5, 6].map(i => changes('in' + i)), changes('need'), POWER], do: [zero('sum'),
        ...[1, 2, 3, 4, 5, 6].map(i => when([isOn('in' + i)], [add('sum', 1)])),
        when([above('sum', 0)], [off('none'), on('some')], [off('some'), on('none')]),
        when([least('sum', of('need'))], [on('enough')], [off('enough')])] },
    ],
  },
  {
    key: 'count', group: 'special', version: '1.0', date: [2026, 12, 30],
    name: ['Tæller', 'Counter'],
    note: ['Tæller, hvor mange gange indgangen er blevet ON, og melder, når et antal er nået.', 'Counts how often the input has gone ON, and tells when a number is reached.'],
    inputs: { pulse: input('Tæl', 'Count'), clear: input('Nulstil', 'Reset') },
    outputs: { reached: output('Nået', 'Reached'), sum: res('resource_counter', 'Antal', 'Number', 0, undefined, KEEP) },
    settings: { limit: res('resource_integer', 'Meld ved', 'Tell at', 10) },
    programs: [
      { name: ['Tæl', 'Count'], on: [turnsOn('pulse')], do: [['sum', 84]] },
      { name: ['Nulstil', 'Reset'], on: [turnsOn('clear')], do: [zero('sum')] },
      { name: ['Er det nået?', 'Is it reached?'], on: [changes('sum'), changes('limit'), POWER], do: [when([least('sum', of('limit'))], [on('reached')], [off('reached')])] },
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
  const ids = {}, tags = {}, programs = [];
  const part = (key, list) => {
    const [icon, ...name] = PARTS[key];
    return make(key === 'internal' ? 'internalsettings' : key, { icon, name: pick(name) }, Object.entries(list || {}).map(([k, r]) => {
      ids[k] = id(r.tag); tags[k] = r.tag;
      return make(r.tag, { ...r.set, id: ids[k], name: pick(r.name), note: r.note && pick(r.note) });
    }));
  };
  const parts = ['inputs', 'outputs', 'settings', 'internal'].map(k => part(k, b[k]));
  const line = (tag, icon, [r, num, value]) => {
    const m = tags[r] && method(tag, tags[r], num); if (!m) throw new Error(`${b.key}: ${tag} ${r} ${num}`);
    const v = { name: pick(m.text), icon, link1: ids[r], method: '_0x' + num.toString(16) };
    if (!m.op) return make(tag, v);
    if (value?.of) return make(tag, { ...v, link2: ids[value.of] });
    v.link2 = id(tags[r]);
    return make(tag, v, [make(tags[r], { id: v.link2, name: String(value), ...valueOf(tags[r], value) })]);
  };
  const sub = a => make('program_sub', { name: pick(['Hvis', 'If']), icon: '_0x7' }, [
    make('conditions', { name: pick(['Betingelser', 'Conditions']), icon: '_0x16', type: a.or ? 'or' : 'and' }, a.if.map(c => line('condition', '_0x1a', c))),
    actions(a.then, '_0x1', 'Så', 'Then'), actions(a.else, '_0x0', 'Ellers', 'Otherwise')]);
  const list = l => l.map(a => a.if ? sub(a) : a.by ? make('program_case', { name: 'Case (%LT)', icon: '_0x7', link: ids[a.by] }, [
    ...a.cases.map(([v, l2]) => { const value = id(tags[a.by]);
      return make('case_action', { name: 'Case', icon: '_0x8', variable: ids[a.by], value }, [make(tags[a.by], { id: value, name: String(v), ...valueOf(tags[a.by], v) }), ...list(l2)]); }),
    actions(a.else, '_0x1', 'Ellers', 'Otherwise')]) : line('action', '_0x9', a));
  const actions = (l, type, da, en) => make('actions', { name: pick([da, en]), icon: '_0x8', type }, list(l));
  for (const p of b.programs) {
    programs.push(make('program_simple', { name: pick(p.name), icon: '_0x7' }, [
      make('events', { name: pick(['Hændelser', 'Events']), icon: '_0xb' }, p.on.map(e => e === POWER ?
        make('event_power', { name: pick(['Ved start', 'At start']), icon: '_0xc' }) : line('event', '_0xc', e))),
      actions(p.do, '_0x2', 'Kommandoer', 'Actions')]));
  }
  return make('functionblock', {
    name: pick(b.name), note: pick(b.note), icon: '_0xf', master_name: pick(b.name), master_version: b.version, master_programmer: 'IHCore',
    master_date_year: String(b.date[0]), master_date_month: String(b.date[1]), master_date_day: String(b.date[2]),
  }, [...parts, make('programs', { name: pick(['Programmer', 'Programs']), icon: '_0x19' }, programs)]);
}
