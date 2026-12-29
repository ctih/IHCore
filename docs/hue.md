# Philips Hue

The controller can listen to a Philips Hue Bridge and let its sensors and buttons drive the
inputs of function blocks. It talks to the bridge itself, over your own network: no Home
Assistant, no broker and no account. It is new in version 0.8.0. What has
been tried with real devices is [below](#tried-with-real-devices).

## For the user

**Connect**: open Integrations → Philips Hue, choose "Find the bridge" or type its address,
and press the round button on the bridge when the page says so. The bridge must be a model
that has the current interface (version 2). The old round one does not have it.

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
- The connections are stored on the controller, not in the IHC project. So IHC Visual can
  still open the project, and a new version of the project keeps them as long as the inputs
  are in it.
- Lamps are not controlled yet.

**How long motion lasts**: until the bridge says that it is over. It never ends because the
last message is old. The page shows since when a sensor has been ON or OFF, with the last
10 changes, so you can see whether the sensor or the function block has switched the light
off.

**When something fails**:

- The bridge cannot be reached for 2 minutes, or a sensor has no valid value: motion counts
  as over, and buttons as released. A light cannot stay on because of it. Inputs with a
  number keep the last one.
- After a break and after a restart the real state is read, so motion that is still going on
  counts. A button that was pressed meanwhile does not.
- A button of which nothing is heard for 10 seconds counts as released.
- A sensor can be on the bridge and still say nothing, for example when its battery is flat,
  or when it was taken over from an older bridge and has not been in touch since. The page
  shows it as out of reach.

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
| Everything else | with a simulated bridge only |

The motion sensors reported motion for 10 to 36 seconds when somebody walked past. They end
it soon after the last movement, so the time that a light stays on belongs in the function
block. The messages reached the controller at once, the slowest after about half a second.

## How it is built

- [`internal/hue`](../internal/hue) finds and pairs bridges, reads their devices and follows
  the stream of changes. [`internal/app/huelink.go`](../internal/app/huelink.go) connects them
  with the logic.
- The bridge is found by multicast DNS in the local network, not over the internet.
- The connection is encrypted. The certificate that the bridge shows when it is paired is
  remembered, and another one is refused afterwards.
- The key of the bridge is in `storage/hue.json`, readable by the program only. It is never
  shown on the web page and never written to a log.
- The stream gives no sign of life, so the state is also read once a minute. If a reading
  shows twice something that the stream did not tell, the stream is opened again.
- If the bridge gets another address, it is found again by its number.
- [`internal/hue/huetest`](../internal/hue/huetest) is a simulated bridge for the tests.
