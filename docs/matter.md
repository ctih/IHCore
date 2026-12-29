# Matter

With Matter the controller can be added to Apple Home, Google Home, Alexa and Home Assistant
directly, without an MQTT broker. It is new in version 0.6.0. **Of these apps only Apple Home
has been tried**: adding the controller, switching a lamp and connecting again work. This
page says how it works and how far it is.

## For the user

- Matter is **off** until it is turned on under Integrations. While it is off, nothing of it is
  in memory. (After turning it off, IPv6 stays loaded until the next restart, about 350 KB.)
- "Add to an app" opens the controller for 15 minutes and shows a QR code and an 11 digit
  code, also in the picture of the controller. The code is made by the controller itself; no
  two are the same. The app finds it over the network: controller and phone must be on the
  same one. There is no Bluetooth.
- Several apps can use the controller at the same time. The page lists them, and each can be
  removed.
- A list says what is offered. At first that is lamps, outlets, contacts and sensors; other
  outputs (fans, pumps, sirens) must be chosen, so that no voice assistant sets off an alarm
  by accident.

| In the project | In Matter |
|---|---|
| lamp | On/Off Light |
| lamp with a dimmer | Dimmable Light |
| outlet, other outputs | On/Off Plug-in Unit |
| door, window and other magnet contacts | Contact Sensor |
| motion | Occupancy Sensor |
| water, smoke | Water Leak Detector, Smoke CO Alarm |
| temperature, humidity, light | the sensor of that name |

**Batteries**: a wireless product that runs on a battery shows it with each of its offered
devices (cluster Power Source): OK or low, no percentage, because the products report no
more. It appears when the product has been heard for the first time. Wireless relays and
dimmers are wired to the mains and show none, although some of them report a battery. A
smoke alarm also warns about a low battery itself. The push buttons of a wall transmitter
are not offered at first; choose one to see its battery. This is tested with matter.js, not
yet with a real app.

It is the same classification that Home Assistant gets over MQTT
([`internal/devices`](../internal/devices)).

**Rooms**: a Matter bridge can send a list of rooms (cluster Actions). Home Assistant takes
its areas from it. We found nothing that says Apple, Google or Amazon do, so the name of a
device starts with its room.

**Not certified**: a certificate costs a membership and a test for each product. Without
one, the controller uses the numbers that are reserved for tests:

- Apple Home warns and has a button "Add Anyway".
- Google Home needs the device to be entered in Google's developer console first.
- Home Assistant adds it the way the phone does it: with an iPhone, or with Android and that
  entry.
- Alexa: not known yet.

Whoever uses MQTT **and** Matter with the same Home Assistant sees everything twice.

## Inside

Written in Go with only the standard library, like the rest of `ihcd`. The official software
(C++) is made for larger systems, and the Go libraries we found are either for the side of
the app or not finished. A bridge needs only a part of Matter:

| Part | State |
|---|---|
| Data format (TLV), AES-CCM, pairing arithmetic (SPAKE2+), QR code and digits | done, tested against published values |
| Messages over UDP: counters, repeats, acknowledgements | done |
| Pairing with the code (PASE), certificates, connecting again (CASE) | done |
| Being found: mDNS over IPv6 | done |
| Reading, writing, commands, subscriptions | done |
| Bridge with its devices and rooms | done |
| Connection to the engine of the controller | done |
| Web page, QR code, settings | done |

It is tested in two ways: with a small app written for the tests (`internal/matter/phone_test.go`),
and by hand with the shell of [matter.js](https://github.com/matter-js/matter.js), an independent
Matter software. That one adds a house of 150 devices in about 5 seconds on a PC, reads all of
it, switches, hears about changes, lets a second app in, and finds the controller again after a
restart. Of the real apps, Apple Home has been tried on a controller. **Google Home, Alexa and
Home Assistant have not been tried yet.**

On a real controller (65 devices offered), measured with the same program: adding it takes
8 seconds, a lamp switches 0.1 to 0.2 seconds after the command, and the app hears about a
change in the house after 0.04 seconds.

After a restart of the controller, apps notice only after about a minute that they must ask
again for news. Switching works at once.

Not supported: groups and scenes of Matter, events, continuing a session without new keys.

- **Speed**, measured on the controller: a signature takes 29 ms, checking one 94 ms, a key
  exchange 100 ms, a packet of 1200 bytes 1.2 ms. That is one or two seconds of computing to
  add the controller, and nothing one would notice when a lamp is switched.
- **IPv6** is a driver that is loaded when Matter is turned on. A packed copy (200 KB) is in
  the system itself, so Matter does not depend on the folder `Drivers`. The web pages listen
  on IPv4 only: with IPv6 the controller may get an address that the internet can reach.
  The stock Linux 2.6.38 is not supported.
- **Names** can have 32 bytes. They are made from the room, the product and the output
  (`matterNames` in `internal/app/matterlink.go`); what does not fit is left out.
- **Numbers of the devices** (endpoints) are stored, so that a device stays the same one for
  the apps when the project changes.
- **Keys** of the apps are kept with the settings and never shown or logged.