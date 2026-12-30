# Changes

What is new in each version. The points of a version are shown on the controller's web
page when it is offered as an update, so write them for people who use a controller.

## 0.11.0

- Live view on the Project page: press Live to see the state of every input, output, timer and
  flag right now, and which programs run. Press inputs, switch outputs and run scenes from the
  page to find out why something does not work. It really happens in the house.
- Icons light up while the output is on: lamps, outlets, fans, the lights in push buttons and
  the room itself. A dimmed lamp is weaker, and a button that is pressed is blue.
- Every product has its own icon.
- "Go to" on a link goes to exactly that input or output, for example the top button of a push
  button with three.
- The properties at the bottom can be made a narrow strip, so the lists get the room.
- New empty project, and the details of customer and installer.
- Find a wireless device from the project: press a button on it, and its serial number is filled in.
- Lists to print or to open in a spreadsheet: products, addresses, cables and links.
- Seven new function blocks: fan by humidity, airing at intervals, heating for a room, burglar
  alarm, smoke, gas and water, doorbell and sound signal.
- A branch of a "Depending on" can no longer be dragged to where it does not fit; the project could
  not be saved then.

## 0.10.1

- Project page: every link has a line of its own. Unfold an input or output, among the products
  or the function blocks, to see all it is linked to. "Show or hide all links" in the right-click
  menu does it for a whole room, product or block.
- Double-click, or press Enter, to open something in a window that fills the screen. A product
  shows all its inputs and outputs with their links; "Go to" follows a link, and the arrow goes
  back. A function block fills the screen too. Esc closes the window.
- A double-click now works: before, it often did nothing, or hit another line because a long
  list moved.
- To rename something in the list, press F2 or choose Rename.

## 0.10.0

- Function blocks can be opened and changed on the Project page: inputs, outputs, settings,
  timers, flags, counters, times and scenes, and the programs with events, conditions and
  actions. You choose from lists that only offer what fits.
- Build your own function blocks from an empty one, with your own lists of values. Download a
  block as `.ifb` for IHC Visual or another project, or put it in the library.
- Blocks that their maker has locked can be seen, and unlocked if you want to change them.
- Eight new function blocks: clock timer, calendar, blind or awning, steps, delay, blinker,
  gather signals and counter.
- The controller also checks the programs before a project is saved.
- A right-click menu no longer closes by itself in a long list.

## 0.9.0

- The Project page is now an editor for the whole IHC project, on a computer or a phone. Add
  products and function blocks, link them, move, copy, rename and delete, with drag and drop
  or a right-click (a long press on a phone). Undo and redo are there too.
- A library with products, our own function blocks (on and off, timed light, light with
  motion, dimming, light with fan, short and long press) and the blocks you already use.
  Function blocks from IHC Visual (`.ifb` files or the whole folder) can be imported.
- Philips Hue devices are in the project tree and can be dragged onto inputs and outputs.
- Nothing changes until you press Save. The controller checks the project first and tells what
  is wrong, if anything. The last 10 versions are kept, and you can go back to each of them.
- The inside of function blocks cannot be changed yet; that comes in a later version. The
  project can still be opened in IHC Visual.

## 0.8.1

- Philips Hue lamps: a lamp, a plug, a room, a zone or the whole house can follow an IHC
  output. When it is switched in the Hue app or by a Hue switch, the output knows.
- One IHC push button can control a Hue lamp or room without a function block: a short press
  switches, holding dims up or down.
- A Hue lamp or room can be the dimmer of a dimmer block such as 1.2.04 or 1.2.05, so motion,
  night mode and timers of the block work for it.
- Hue scenes, colours, white tones and effects can be started by a push button, an output or
  an IHC scene.
- Lamps can be switched, dimmed and coloured on the Philips Hue page.

## 0.8.0

- Philips Hue: motion sensors, buttons, the rotary knob and contacts of a Hue Bridge can
  drive the function blocks of your IHC project. The controller listens to the bridge
  itself, so it works without Home Assistant. Set it up under Integrations. Lamps follow in
  a later version.
- Motion lasts until the bridge says that it is over, also after a restart of the
  controller. If the bridge cannot be reached for 2 minutes, motion counts as over.
- Home Assistant can get inputs, outputs and flags of function blocks: "Add from function
  blocks" on the Home Assistant page. None is sent unless you choose it. Inputs that Home
  Assistant has switched on go off when it shuts down.
- A new menu that stays at the top of the page, with a menu button on phones. Philips Hue,
  Home Assistant and Matter each have their own page under Integrations. Notices, such as a
  new version, are behind the bell.

## 0.7.0

- Home Assistant over MQTT: everything in a room is now together in one device with the
  name of the room, instead of one device for every lamp and button. The entities keep
  their ids, so dashboards and automations go on working. Automations that use a device
  instead of an entity must be set up again.
- A new connection to Home Assistant starts with lights, fans and outlets only. Turn on
  what else you need on the Smart home page. If Home Assistant is already connected,
  nothing is removed; the button "Only lights, fans and outlets" does that in one go.
- Rooms can be renamed on the Project page, with æ, ø and å too. The name is changed in the
  IHC project itself, so after a restart it is used everywhere: on the web page, in Home
  Assistant, in Matter and in IHC Visual. Download the project afterwards if you keep a
  copy on your computer; otherwise the old names come back when you load that copy.
- Fans are recognised and have a fan icon in Home Assistant.
- The dashboard shows the serial number of the controller.

## 0.6.5

- The project page on GitHub also shows how many times IHCore has been installed. For that
  a new installation fetches a small file from GitHub once, about two minutes after its
  first start. An installation from before this version is counted once after the update.
  No identification and nothing about your house is sent.

## 0.6.4

- "Install to internal memory (NAND)" on the System page is easier to follow. It shows
  whether the controller runs from the USB stick or the internal memory, and what is in
  each. Then come two steps, backup and install, and a separate part for going back.
- Original Java can be saved on the USB stick, the SD card or in the internal memory, and
  moved between them. The page shows where it is. It can only be started from where the
  controller runs; elsewhere it is kept as one file. To take it along when installing,
  switch on "Include original Java" in the install step.
- Restarting takes the power from the USB port for two seconds. Before, a USB stick could
  hang after a restart, for example after an update, and the original LK firmware started
  instead of IHCore. The restart that installs this version is still the old one. If the
  LK firmware starts after it, switch the controller off and on again.

## 0.6.3

- Matter shows the battery of wireless products that run on one: OK, or low. It comes with
  what the product offers, so choose at least one of its buttons or contacts under Smart
  home. The battery appears after the product has been used once. A percentage is not
  possible, as the products only report OK or low.

## 0.6.2

- The project page on GitHub shows about how many controllers run IHCore. For that each
  controller fetches a small file from GitHub once a day, also when looking for new
  versions is switched off. No identification and nothing about your house is sent; GitHub
  sees your internet address, as with every visit.

## 0.6.1

- A backup of the internal memory gets a name. The page asks for it and suggests one, for
  example "Original firmware". The name is shown in the list of backups and is part of
  the folder name on the SD card or USB stick.
- Backups you already have can be renamed. Without a name they are listed as what they
  hold: the original firmware or IHCore.
- Before a backup is put back, the page says which one it is.

## 0.6.0

- Matter, as a first version to try: add the controller to Apple Home, Google Home, Alexa
  or Home Assistant with a QR code, without a broker. Turn it on under Smart home; it is
  off until then. Lamps, dimmers, outlets, contacts and sensors come with the name of
  their room. Fans, pumps, sirens and push buttons only if you choose them.
- Matter works with Apple Home. Google Home, Alexa and Home Assistant have not been tried
  yet. The controller is not certified: Apple Home warns ("Add Anyway"), Google Home
  needs an entry in its developer console first. Please tell us on GitHub what works for
  you.
- The page "Home Assistant" is called "Smart home" now.
- Turned on, Matter loads IPv6. The web pages stay on IPv4, so they cannot be reached
  from the internet that way.

## 0.5.0

- In Home Assistant every lamp, outlet and contact is a device of its own now and comes
  with its room from the project. Home Assistant puts it in the area of that name when it
  sees it for the first time; restart Home Assistant once after the update.
- Lamps that can only be switched on and off are lights in Home Assistant, not switches.
  Outlets, door and window contacts, motion, smoke and water sensors are shown as what
  they are. If your automations use one of the lamps, change "switch." to "light." there.
- Door and window contacts say "open" and "closed" now. In automations, "on" means open;
  before it was the other way round.
- Home Assistant sees when the controller is gone.
- Wireless relays work: lamp outlets, plugs and universal relays without a dimmer.
- Wired sensors for temperature, humidity and light are read, for the project's own logic
  and for Home Assistant.
- These relays and sensors could not be tried on real ones yet. If one of them does not
  work for you, please tell us on GitHub.
- When the connection to Home Assistant is turned off, it does not use memory any more.

## 0.4.5

- The dashboard says when the controller runs from its spare copy, because it could not
  start from its internal memory.
- After installing to the internal memory, or bringing the original system back, there is
  a button to restart. The controller says when to pull out the USB stick.

## 0.4.4

- Installing to the internal memory needs much less working memory. Before, the controller
  could run out of it on the way and become very slow.

## 0.4.3

- IHCore is free software now, under the GNU General Public License 3.0 or later.
- Each version comes with a list of all programs in it, their licences and links to their
  source code: the file SOURCES.txt in the folder ihc on the USB stick.

## 0.4.2

- You can choose to be offered beta versions too, under System.

## 0.4.1

- Home Assistant settings that come with the project from the internal memory are switched
  off until you turn them on. Before, a second controller with the same settings pushed the
  first one off Home Assistant.
- Every controller has its own name at the MQTT broker.
- The text of the status lights at the top is readable again, and a USB sign shows when you
  are connected over the USB cable.

## 0.4.0

- First version with a ready-made image for a USB stick: write it, start the controller
  from it and follow the guide on the web page. Nothing in the controller is changed.
- The project in the controller is found and used by itself. Other projects can be loaded
  from the SD card, a USB stick or your computer.
- New versions are shown on the web page and installed with one click. If a new version
  does not run well, the controller goes back to the old one by itself.
- Drivers for USB adapters are in the folder Drivers and load when an adapter is plugged in.
- The rest of a larger USB stick can be used with one click.
