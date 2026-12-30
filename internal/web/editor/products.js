// The products that can be added to a project: what IHC Visual knows them by (identifier,
// device type, picture) and their inputs and outputs. Names are [Danish, English].
//
// Not here: wireless blinds, the SMS modem, energy meters and products with logging. They
// need lists that only IHC Visual can make; projects that have them keep them.

const IN = ['Indgang', 'Input'], OUT = ['Udgang', 'Output'], NC = { inivalue: 'on' };
const BTN = {
  1: [['Tryk', 'Button']],
  2: [['Tryk venstre', 'Left button'], ['Tryk højre', 'Right button']],
  '2v': [['Tryk øverst', 'Top button'], ['Tryk nederst', 'Bottom button']],
  '3v': [['Tryk øverst', 'Top button'], ['Tryk midt', 'Middle button'], ['Tryk nederst', 'Bottom button']],
  4: [['Tryk øverst venstre', 'Top left button'], ['Tryk øverst højre', 'Top right button'],
    ['Tryk nederst venstre', 'Bottom left button'], ['Tryk nederst højre', 'Bottom right button']],
  6: [['Tryk øverst venstre', 'Top left button'], ['Tryk øverst højre', 'Top right button'],
    ['Tryk midt venstre', 'Middle left button'], ['Tryk midt højre', 'Middle right button'],
    ['Tryk nederst venstre', 'Bottom left button'], ['Tryk nederst højre', 'Bottom right button']],
};
const LED = {
  1: [['Diode', 'LED']],
  2: [['Diode øverst', 'Top LED'], ['Diode nederst', 'Bottom LED']],
  3: [['Diode øverst', 'Top LED'], ['Diode midt', 'Middle LED'], ['Diode nederst', 'Bottom LED']],
  4: [['Diode øverst venstre', 'Top left LED'], ['Diode øverst højre', 'Top right LED'],
    ['Diode nederst venstre', 'Bottom left LED'], ['Diode nederst højre', 'Bottom right LED']],
};
const count = (n, da, en, from = 1) => Array.from({ length: n }, (_, i) => [`${da} ${i + from}`, `${en} ${i + from}`]);

const input = (name, set = {}) => ({ tag: 'dataline_input', name, set });
const output = (name, set = {}) => ({ tag: 'dataline_output', name, set: { backup: 'yes', ...set }, key: 'out' });
const led = name => output(name, { type: 'led' });
const scenes = { tag: 'scenes', name: ['Scenarier', 'Scenes'], of: 'out' };

// Wired products. x: more attributes of the product.
const wired = (group, id, icon, name, kids, x = {}) =>
  ({ group, tag: 'product_dataline', name, kids, set: { product_identifier: '_0x' + id, icon: '_0x' + icon, locked: 'yes', ...x } });
const report = { enduser_report: 'yes' };
const button = (id, name, btn, leds, x = {}) => wired('buttons', id, '85', name, [...btn.map(b => input(b)), ...(leds || []).map(led)], { ...report, ...x });
const actor = (id, icon, name, withScenes = true) => wired('outputs', id, icon, name, withScenes ? [output(OUT), scenes] : [output(OUT)]);

const measure = (tag, name, note) => ({ tag, name, note, set: { accessibility: 'read', inivalue: tag === 'resource_light' ? '500.00' : '20.00' } });
const offset = (tag, name) => ({ tag, name, note: ['Lægges til det målte', 'Added to what is measured'], set: { setting: 'yes' } });
const sensor = (id, name, values, offsets) => wired('sensors', id, '83', name, [
  ...values, { tag: 'resource_input', name: ['Fejl', 'Fault'], note: ['ON når sensoren ikke svarer', 'ON when the sensor does not answer'], set: { accessibility: 'read' } },
  ...offsets, { tag: 'settings', name: ['Indstillinger', 'Settings'], kids: [input(['Sensorens indgang', 'Input of the sensor'])] }]);

// Wireless products.
const radio = (group, id, type, icon, name, kids, x = {}) =>
  ({ group, tag: 'product_airlink', name, kids, set: { product_identifier: '_0x' + id, device_type: '_0x' + type, icon: '_0x' + icon, serialnumber: '_0x0', locked: 'yes', ...x } });
const press = names => names.map((name, i) => ({ tag: 'airlink_input', name, set: { address_channel: '_0x0' + (i + 1) } }));
const one = { address_channel: '_0x01' };
const relay = [{ tag: 'airlink_relay', name: OUT, set: { ...one, backup: 'yes' }, key: 'out' }, scenes];
const limits = (min, max, up, down, rate, load) => ({ tag: 'dimmer_settings', kids: [
  { tag: 'dimmer_setting_minimum_value', set: { value: min, maximum: '100' } },
  { tag: 'dimmer_setting_maximum_value', set: { value: max, maximum: '100' } },
  { tag: 'dimmer_setting_fade_rate_up', set: { value: up, minimum: '200', maximum: '60000' } },
  { tag: 'dimmer_setting_fade_rate_down', set: { value: down, minimum: '200', maximum: '60000' } },
  { tag: 'dimmer_setting_dimming_rate', set: { value: rate, minimum: '2000', maximum: '10000' } },
  { tag: 'dimmer_setting_load_mode', set: { value: load } }] });
const dimmer = [
  { tag: 'airlink_dimmer_increase', name: ['Tænd / op', 'On / up'], set: one },
  { tag: 'airlink_dimmer_decrease', name: ['Sluk / ned', 'Off / down'], set: one },
  { tag: 'airlink_dimming', name: ['Lysniveau', 'Light level'], set: one, key: 'out' },
  { tag: 'light_indication', name: ['Lyset er tændt', 'The light is on'] },
  { ...scenes, name: ['Scenarier og regulering', 'Scenes and dimming'] }];
const fault = (kind, name) => ({ tag: 'rs485_led_dimmer_error_state_' + kind, name, set: {} });
const ledChannel = n => ({
  tag: 'rs485_led_dimmer_channel', name: ['Kanal ' + n, 'Channel ' + n],
  set: { product_identifier: '_0x4410', icon: '_0x86', channel: '_0x0' + (n - 1), channel_id: '' },
  kids: [...dimmer, fault('overcurrent', ['Fejl: for høj strøm', 'Fault: current too high']), fault('overvoltage', ['Fejl: for høj spænding', 'Fault: voltage too high']),
    fault('overheating', ['Fejl: for varm', 'Fault: too hot']), fault('loadfailure', ['Fejl: lampen mangler', 'Fault: no lamp'])],
});
ledChannel.settings = limits('22', '100', '700', '700', '5000', 'rc');

export const GROUPS = [
  ['buttons', 'Tryk', 'Push buttons'], ['sensors', 'Sensorer og kontakter', 'Sensors and contacts'],
  ['outputs', 'Lamper, udtag og andet', 'Lamps, outlets and more'], ['dimmers', 'Lysdæmpere', 'Dimmers'],
  ['general', 'Frie ind- og udgange', 'General inputs and outputs'], ['rbuttons', 'Trådløse tryk', 'Wireless push buttons'],
  ['routputs', 'Trådløse udgange', 'Wireless outputs'], ['rdimmers', 'Trådløse lysdæmpere', 'Wireless dimmers'],
];

const same = s => [s, s];
export const PRODUCTS = [
  button('2101', ['FUGA tryk, 2 tast', 'FUGA push button, 2 keys'], BTN[2]),
  button('2102', ['FUGA/OPUS tryk, 4 tast', 'FUGA/OPUS push button, 4 keys'], BTN[4]),
  button('2103', ['FUGA tryk, 6 tast', 'FUGA push button, 6 keys'], BTN[6]),
  button('2104', ['FUGA tryk, 2 tast, 1 diode', 'FUGA push button, 2 keys, 1 LED'], BTN[2], LED[1]),
  button('2105', ['FUGA tryk, 4 tast, 2 dioder', 'FUGA push button, 4 keys, 2 LEDs'], BTN[4], LED[2]),
  button('2107', ['FUGA tryk, 6 tast, 3 dioder', 'FUGA push button, 6 keys, 3 LEDs'], BTN[6], LED[3]),
  button('2108', ['FUGA/OPUS statustryk, 4 tast, 4 dioder', 'FUGA/OPUS status push button, 4 keys, 4 LEDs'], BTN[4], LED[4]),
  button('2130', ['FUGA betjeningstryk, 2 tast, 4 dioder', 'FUGA control push button, 2 keys, 4 LEDs'], BTN['2v'], LED[4]),
  button('2132', ['FUGA betjeningstryk, 3 tast, 3 dioder', 'FUGA control push button, 3 keys, 3 LEDs'], BTN['3v'], LED[3]),
  button('2106', ['OPUS tryk, 4 tast, 4 dioder', 'OPUS push button, 4 keys, 4 LEDs'], BTN[4], LED[4]),
  button('2131', ['OPUS betjeningstryk, 2 tast, 4 dioder', 'OPUS control push button, 2 keys, 4 LEDs'], BTN['2v'], LED[4]),
  button('104', ['Mini-modul, 1 tryk', 'Mini module, 1 button'], BTN[1]),
  button('105', ['Mini-modul, 2 tryk', 'Mini module, 2 buttons'], count(2, 'Tryk', 'Button')),
  button('106', ['Mini-modul, 3 tryk', 'Mini module, 3 buttons'], count(3, 'Tryk', 'Button')),
  button('2113', ['Ringetryk', 'Bell push'], [IN]),
  button('211f', ['Infrarød fjernbetjening, 8 tryk', 'Infrared remote control, 8 buttons'], count(8, 'Tryk', 'Button'), [], { locked: 'no' }),
  button('210d', ['Infrarød fjernbetjening, 16 tryk', 'Infrared remote control, 16 buttons'], count(16, 'Tryk', 'Button'), [], { locked: 'no' }),
  wired('buttons', '2111', '85', ['Kodetastatur', 'Code keypad'], [output(['Status fra IHC', 'Status from IHC']), ...count(3, 'Udgang', 'Output').map(n => input(n))]),

  wired('sensors', '210e', '83', ['Bevægelsessensor (PIR)', 'Motion sensor (PIR)'], [input(['Bevægelse', 'Motion'])]),
  wired('sensors', '210g', '83', ['Bevægelsessensor med skumringsrelæ', 'Motion sensor with twilight switch'], [input(['Bevægelse', 'Motion']), input(['Skumring', 'Twilight'], NC)]),
  wired('sensors', '210f', '83', ['Bevægelsessensor til alarm', 'Motion sensor for an alarm'], [input(['Alarm', 'Alarm'], NC)]),
  wired('sensors', '2110', '83', ['Skumringsrelæ', 'Twilight switch'], [input(['Skumring', 'Twilight'], NC)]),
  wired('sensors', '2114', '83', ['Skumringsrelæ med solsensor', 'Twilight switch with sun sensor'], [input(['Skumring', 'Twilight']), input(['Sol', 'Sun'])]),
  wired('sensors', '2109', '83', ['Magnetkontakt til dør eller vindue', 'Magnetic contact for a door or window'], [input(IN, NC)]),
  wired('sensors', '210a', '83', ['Røgsensor', 'Smoke detector'], [input(IN, NC), output(['Forsyning', 'Supply'], NC)]),
  wired('sensors', '210b', '83', ['Gassensor', 'Gas detector'], [input(['Indgang NC', 'Input NC'], NC), input(['Indgang NO', 'Input NO'])]),
  wired('sensors', '210c', '83', ['Vandsensor', 'Water detector'], [input(IN, NC)]),
  wired('sensors', '2112', '83', ['Sabotagekreds', 'Tamper loop'], [input(['Indgang NC', 'Input NC'], NC)]),
  wired('sensors', '2115', '83', ['Backupmodul', 'Backup power module'], [input(['12 V i orden', '12 V present'], NC), input(['24 V i orden', '24 V present'], NC)]),
  sensor('2124', ['Temperatursensor', 'Temperature sensor'],
    [measure('resource_temperature', ['Rumtemperatur', 'Room temperature']), measure('resource_temperature', ['Gulvtemperatur', 'Floor temperature'], ['Kun med ekstern føler', 'Only with an external probe'])],
    [offset('resource_temperature', ['Justering, rum', 'Correction, room']), offset('resource_temperature', ['Justering, gulv', 'Correction, floor'])]),
  sensor('2135', ['Fugt- og temperatursensor', 'Humidity and temperature sensor'],
    [measure('resource_humidity_level', ['Luftfugtighed', 'Humidity']), measure('resource_temperature', ['Temperatur', 'Temperature']), measure('resource_temperature', ['Dugpunkt', 'Dew point'])],
    [offset('resource_temperature', ['Justering, temperatur', 'Correction, temperature'])]),
  sensor('2136', ['Lys- og temperatursensor', 'Light and temperature sensor'],
    [measure('resource_light', ['Lysstyrke (lux)', 'Illuminance (lux)']), measure('resource_temperature', ['Temperatur', 'Temperature'])],
    [offset('resource_temperature', ['Justering, temperatur', 'Correction, temperature'])]),

  actor('2202', '86', ['Lampeudtag', 'Lamp outlet']),
  actor('2201', '88', ['Stikkontakt', 'Socket outlet']),
  actor('220c', '84', ['Ventilator', 'Fan']),
  actor('220b', '84', ['Cirkulationspumpe', 'Circulation pump']),
  actor('220a', '84', ['Telestat', 'Thermal actuator'], false),
  actor('220d', '84', ['Vandvarmer', 'Water heater'], false),
  actor('220e', '84', ['Elradiator', 'Electric radiator'], false),
  actor('220f', '84', ['Elgulvvarme', 'Electric floor heating'], false),
  actor('2208', '84', ['Dørlås', 'Door lock'], false),
  actor('2209', '84', ['Ringeklokke', 'Door bell'], false),
  wired('outputs', '2205', '84', ['Magnetventil NC', 'Solenoid valve NC'], [output(['Udgang NC', 'Output NC'], NC)]),
  wired('outputs', '2206', '84', ['Magnetventil NO', 'Solenoid valve NO'], [output(['Udgang NO', 'Output NO'])]),
  wired('outputs', '2203', '84', ['Indendørs sirene', 'Indoor siren'], [output(['Udgang 80 dB', 'Output 80 dB']), output(['Udgang 102 dB', 'Output 102 dB'])]),
  actor('2204', '84', ['Udendørs sirene', 'Outdoor siren'], false),
  wired('outputs', '107', '85', ['Diode', 'LED'], [output(['Diode', 'LED'])], { ...report, locked: 'no' }),

  wired('dimmers', '2303', '86', ['Lysdæmper, touch', 'Dimmer, touch'], [output(same('Touch')), output(['Sluk', 'Off'])]),
  wired('dimmers', '2304', '86', ['Lysdæmper, 2 tast', 'Dimmer, 2 keys'], [output(['Tænd / op', 'On / up']), output(['Sluk / ned', 'Off / down'])]),
  wired('dimmers', '2301', '86', ['UniDimmer, touch', 'UniDimmer, touch'], [output(same('Touch')), output(['Sluk', 'Off']), output(['Hukommelse 1', 'Memory 1']), output(['Hukommelse 2', 'Memory 2'])]),
  wired('dimmers', '2302', '86', ['UniDimmer eller 1-10 V, 2 tast', 'UniDimmer or 1-10 V, 2 keys'], [output(['Tænd / op', 'On / up']), output(['Sluk / ned', 'Off / down']), output(['Hukommelse 1', 'Memory 1']), output(['Hukommelse 2', 'Memory 2'])]),
  wired('dimmers', '2207', '84', ['1-10 V udgang, 8 bit', '1-10 V output, 8 bit'], count(8, 'Bit', 'Bit').map(n => output(n))),
  { group: 'dimmers', tag: 'product_rs485_led_dimmer', name: ['IHC LED-dæmper, 2 kanaler', 'IHC LED dimmer, 2 channels'],
    set: { product_identifier: '_0x4409', icon: '_0x86', locked: 'yes' },
    kids: [{ tag: 'resource_flag', name: ['Kanalerne følges ad', 'The channels follow each other'] },
      ...[1, 2].map(n => { const c = ledChannel(n); return { ...c, kids: [...c.kids, ledChannel.settings] }; })] },

  wired('outputs', '4408', '84', ['Vindue, WindowMaster WUC 101', 'Window, WindowMaster WUC 101'], [output(['Åbn', 'Open']), output(['Luk', 'Close'])]),
  wired('outputs', '4408', '84', ['Vindue, WindowMaster WUC 102', 'Window, WindowMaster WUC 102'], [output(['Åbn trinløst', 'Open stepless']), output(['Luk trinløst', 'Close stepless']), output(['Åbn helt', 'Open fully']), output(['Luk helt', 'Close fully'])]),
  wired('outputs', '21000007', '86', ['Vindue, Velux KLF 100', 'Window, Velux KLF 100'], [output(['Åbn', 'Open']), output(['Luk', 'Close'])]),

  wired('general', '2701', '87', ['Fri indgang', 'General input'], [input(IN)], { ...report, locked: 'no' }),
  wired('general', '2702', '84', ['Fri udgang med scenarier', 'General output with scenes'], [output(OUT), scenes], { locked: 'no' }),
  wired('general', '2703', '84', ['Fri udgang', 'General output'], [output(OUT)], { locked: 'no' }),
  wired('general', '2705', '87', ['Forbindelse fra en anden controller', 'Link from another controller'], count(16, 'Forbindelse', 'Link').map(n => input(n)), { locked: 'no' }),
  wired('general', '2704', '84', ['Forbindelse til en anden controller', 'Link to another controller'], count(8, 'Forbindelse', 'Link').map(n => output(n)), { locked: 'no' }),

  radio('rbuttons', '4101', '080e', '85', ['Trådløst tryk, 2 tast', 'Wireless push button, 2 keys'], press(BTN[2]), report),
  radio('rbuttons', '4102', '0801', '85', ['Trådløst tryk, 4 tast', 'Wireless push button, 4 keys'], press(BTN[4]), report),
  radio('rbuttons', '4103', '0802', '85', ['Trådløst tryk, 6 tast', 'Wireless push button, 6 keys'], press(BTN[6]), report),
  radio('rbuttons', '4105', '0811', '85', ['Nøglering', 'Key fob'], press(count(4, 'Tryk', 'Button')), report),
  radio('rbuttons', '4104', '080d', '85', ['Fjernbetjening, 8 tryk', 'Remote control, 8 buttons'], press(count(8, 'Tryk', 'Button')), report),
  radio('rbuttons', '4106', '0813', '85', ['Puck med 4 indgange', 'Puck with 4 inputs'], press(count(4, 'Indgang', 'Input')), report),
  radio('routputs', '4202', '0809', '86', ['Trådløst lampeudtag', 'Wireless lamp outlet'], relay),
  radio('routputs', '4201', '0804', '88', ['Trådløs stikkontakt', 'Wireless socket outlet'], relay, report),
  radio('routputs', '4204', '0804', '88', ['Trådløs mobil stikkontakt', 'Wireless plug-in outlet'], relay, report),
  radio('routputs', '4203', '080b', '86', ['Trådløs modtager med relæ', 'Wireless receiver with relay'], relay),
  radio('routputs', '4205', '0812', '86', ['Puck med relæ', 'Puck with relay'], relay),
  radio('routputs', '4404', '0807', '85', ['Trådløs kombi, relæ og 4 tast', 'Wireless combination, relay and 4 keys'], [...press(BTN[4]), ...relay], report),
  radio('rdimmers', '4306', '080a', '86', ['Trådløs lysdæmper, universal', 'Wireless dimmer, universal'], [...dimmer, limits('22', '100', '700', '700', '5000', 'auto')]),
  radio('rdimmers', '4304', '0808', '86', ['Trådløst lampeudtag med lysdæmper', 'Wireless lamp outlet with dimmer'], [...dimmer, limits('22', '100', '700', '700', '5000', 'auto')]),
  radio('rdimmers', '4303', '0803', '88', ['Trådløs mobil stikkontakt med lysdæmper', 'Wireless plug-in outlet with dimmer'], [...dimmer, limits('22', '100', '700', '700', '5000', 'auto')]),
  radio('rdimmers', '4406', '0806', '85', ['Trådløs kombi, lysdæmper og 4 tast', 'Wireless combination, dimmer and 4 keys'], [...press(BTN[4]), ...dimmer, limits('22', '100', '700', '700', '5000', 'auto')], report),
];
