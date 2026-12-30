# Philips Hue

The sensors and buttons of a Philips Hue Bridge can drive the inputs of function blocks, and
the IHC logic can control the Hue lamps. The controller talks to the bridge itself, over your
own network: no Home Assistant, no broker and no account. Sensors and buttons are new in
version 0.8.0, lamps in 0.8.1. What has been tried with real devices is
[below](#tried-with-real-devices).

## For the user

**Connect**: open Integrations → Philips Hue, choose "Find the bridge" or type its address,
and press the round button on the bridge when the page says so. The bridge must be a model
that has the current interface (version 2). The old round one does not have it.

### Sensors and buttons

| Hue device | In the IHC logic |
|---|---|
| Motion sensors, also cameras and motion areas | ON while there is motion |
| Buttons of switches, wall switch modules, doorbells | ON while the button is held, like an IHC push button |
| Rotary knob | ON while it is turned, one point for each direction |
| Door and window contacts | ON while open |
| Tampering | ON after a contact was tampered with |
| Temperature, light level | a number, for inputs that take one |

- **Several sensors can share an input.** It is ON while any of them is.
- **Use an input without a link in the project.** If a button or another block drives the
  same input, the one that changed last wins. The page shows which inputs have a link.
- **A Hue switch that IHC uses should have no job in the Hue app**, or both act on it.
- **The devices are also in the [project editor](editor.md)**, from version 0.9.0. Drag them onto
  inputs and outputs there.
- The connections are stored on the controller, not in the IHC project. So IHC Visual can
  still open the project, and a new version of the project keeps them as long as the inputs
  are in it.

**How long motion lasts**: until the bridge says that it is over. It never ends because the
last message is old. The page shows since when a sensor has been ON or OFF, with the last
10 changes, so you can see whether the sensor or the function block has switched the light
off.

### Lamps

The page lists the lamps, plugs, rooms, zones and the whole house. You can switch, dim and
colour them there and start their scenes. "Connect to IHC…" at a lamp or a room lets the IHC
logic control it, in one of four ways:

| | What it does |
|---|---|
| Follows an output | On and off with an output, or the brightness of an output with a light level. When the lamp is switched in the Hue app or by a Hue switch, the output changes too, so the function block knows. This can be turned off. |
| Controlled by a push button | A short press switches on and off. Holding dims until you let go, the next time the other way. Down ends at the lowest level and does not switch off. No function block is needed. A button can also do only "on and brighter" or only "off and darker". |
| Is the dimmer of a function block | For blocks that control a dimmer with scenes, such as 1.2.04 and 1.2.05. The lamp takes the place of the dimmer: it does what the scenes say and tells the block its level. You set the brightness of each scene. |
| Starts a setting or a scene | A push button, an output or an IHC scene starts a brightness, a colour, an effect or a Hue scene, also one that follows the time of day. Nothing switches the lamp off again. |

- White tone, colour, effect or scene can be part of the connection. Otherwise the lamp comes
  on as it was before.
- A room is switched with one command, so its lamps change together. While a room is dimmed,
  all its lamps get the same level.
- If a push button already controls something in the project, a press does both. The page
  warns about it.
- A dimmer block that has a dimmer already gets the light level from that one, not from the
  lamp. Use a block of its own for the lamp.

### When something fails

- The bridge cannot be reached for 2 minutes, or a sensor has no valid value: motion counts
  as over, and buttons as released. A light cannot stay on because of it. Inputs with a
  number keep the last one.
- After a break and after a restart the real state is read, so motion that is still going on
  counts. A button that was pressed meanwhile does not.
- A button of which nothing is heard for 10 seconds counts as released.
- A lamp is never switched because the connection came back. What the logic wanted while the
  bridge was away is done only if it comes back within 30 seconds. After that the outputs
  take over the state of the lamps instead.
- The IHC logic never waits for the bridge.
- A sensor can be on the bridge and still say nothing, for example when its battery is flat,
  or when it was taken over from an older bridge and has not been in touch since. The page
  shows it as out of reach.

### Other systems

**Home Assistant**: an input that follows Hue can be sent there too, but only as a sensor, so
that there are never two sources. Hue devices themselves are not passed on to Home Assistant
or Matter. Both can get them from the bridge.

**Remove**: "Remove the connection" deletes the key from the controller. Delete the
controller in the Hue app too.

## Tried with real devices

| | |
|---|---|
| Bridge | Hue Bridge Pro (BSB003) |
| Motion sensors, with temperature and light level | tried, by listening for some minutes |
| Dimmer switches | tried: short presses are shown on the page; holding a button not yet |
| Lamps with white tones and colours, a room, scenes, an effect | tried: all four ways to connect them, and changes from outside |
| Dimmer block 1.2.05 with a room | tried: switching, dimming both ways |
| Dimmer block 1.2.04 | with simulated lamps only |
| Plugs, zones, scenes that follow the time of day, contacts, knobs, doorbells, cameras | with a simulated bridge only |

The motion sensors reported motion for 10 to 36 seconds when somebody walked past. They end
it soon after the last movement, so the time that a light stays on belongs in the function
block. The messages reached the controller at once, the slowest after about half a second.

A lamp followed an IHC output within about 0.1 seconds, and an output followed the lamp after
0.1 to 0.3 seconds. Sometimes a single lamp of a room reports another level for a moment.

## How it is built

- [`internal/hue`](../internal/hue) finds and pairs bridges, reads their devices and follows
  the stream of changes. [`internal/app/huelink.go`](../internal/app/huelink.go) connects them
  with the logic.
- Lamps are in [`internal/hue/command.go`](../internal/hue/command.go) and
  [`internal/app/huelamps.go`](../internal/app/huelamps.go). Of the commands for a lamp only the
  newest is sent, at most one every 0.1 seconds, for a room one every 0.4 seconds.
- Dimming is one slow change to the end of the range, and a stop is a change to the level that
  the lamp has reached by then. The bridge's own commands for this left it with a wrong level.
- A dimmer block gets the level when the dimming has ended, as from an IHC dimmer. Blocks
  switch by hand with a start and a stop of dimming at once; that counts as a short press.
- These blocks take a level that changes later for a change by hand, and then keep the light on
  for longer. So they are not told differences of up to 5 %, such as a lamp of a room that
  lags behind, and after a restart they learn the level without running their programs.
- The bridge is found by multicast DNS in the local network, not over the internet.
- The connection is encrypted. The certificate that the bridge shows when it is paired is
  remembered, and another one is refused afterwards.
- The key of the bridge is in `storage/hue.json`, readable by the program only. It is never
  shown on the web page and never written to a log.
- The stream gives no sign of life, so the state is also read once a minute. If a reading
  shows twice something that the stream did not tell, the stream is opened again.
- If the bridge gets another address, it is found again by its number.
- [`internal/hue/huetest`](../internal/hue/huetest) is a simulated bridge for the tests.
