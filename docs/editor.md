# The project editor

The page Project shows the whole IHC project and changes it, in the browser, on a computer or a
phone. IHC Visual and a Windows PC are not needed for that. New in version 0.9.0; the inside of
function blocks since 0.10.0. What it cannot do yet is [below](#not-yet).

## For the user

**The page**: rooms with their products on the left, the same rooms with their function blocks on
the right, and below them the properties of what is selected. On a phone one of them at a time.

**Three ways to do the same thing**

- **Drag**: a product or block from the library into a room; an input or output onto another one
  to link them; anything to another place or room. Only what fits lights up.
- **Right-click**, on a phone a long press, on a keyboard the menu key: everything that can be done
  with the thing you are on, also what can be dragged.
- **Properties**: names, notes, terminals, serial numbers, cables, start values, block settings and
  dimmer settings.

**Links.** The arrow in front of an input or output unfolds its links, one line each. With "Show or hide
all links" in the right-click menu that is done for a whole room, product or block. A double-click on such
a line, or Enter, goes to the other end, and Del removes the link.

**Large window.** Double-click a product, an input or an output, press Enter on it, or press the button with
the two arrows in the properties: it opens in a window that fills the screen. For a product all its inputs
and outputs are there with their links; for an input or output of a function block also where the programs
use it. "Go to" shows the other end in the same window, and the arrow at the top left goes back. Esc closes
the window. Renaming in the list is F2, or Rename in the menu.

Undo and redo go back to the start of your work. Before something is deleted, the page tells which
links, scenes and Philips Hue connections go with it.

**Library**

| Part | What is in it |
|---|---|
| Products | wired, wireless, LED dimmer and sensors |
| IHCore | our own function blocks: on and off, timed light, light with motion, dimming, light with fan, short and long press, clock timer, calendar, blind or awning, steps, delay, blinker, gather signals, counter; and an empty one to build your own |
| Imported | function blocks from `.ifb` files. Choose files, or the whole folder FunctionBlocks of IHC Visual. They are kept on your controller |
| From this project | the blocks you use already, as new and without links |

The function blocks that come with IHC Visual belong to Schneider Electric, so they are not part of
IHCore. If you have IHC Visual you can import yours. Our own blocks are written from scratch and
have other programs, names and settings. *Dimming*, for example, is simpler than 1.2.04.

**Inside a function block.** Double-click a block, or choose "Open the block" (Enter or F3). It fills the
screen until you close it (Esc). On the left are its inputs, outputs, settings and internal values, on the right its programs:

| Part of a program | What it is |
|---|---|
| When | events. The program begins when one of them happens, or when the controller starts |
| Do | actions, done in their order |
| If … then … otherwise | actions that depend on conditions: all must be true, or at least one. Conditions can be in groups |
| Depending on … | a choice by a value: an entry of a list, a number, a counter or a day of the week |

- The + on a line adds something there. You choose what it is about, then what happens with it. Only what
  fits is offered. Dragging a value onto a program does the same.
- Select a line to change it. Select a value to see where it is used.
- Internal values can be flags, timers, periods, counters, numbers, times, dates, days, levels and entries
  of your own lists. The lists are under More → Lists of values. Outputs can also be scenes.
- "Download as .ifb" saves a block for other projects and for IHC Visual. "Put in the library" keeps it on
  your controller under Imported.
- Blocks that their maker has locked can be seen but not changed. "Unlock" makes a block your own, as in
  IHC Visual. If you only want to change a copy, duplicate the block first.

**Philips Hue** devices are the last room on the left. Drag what a sensor or button measures onto the
input of a function block, or a lamp onto an output. These connections work at once and are not part
of the project file. See [Philips Hue](hue.md).

**Saving**

1. Nothing changes on the controller until you press Save. The page first lists what has changed.
2. The controller checks the project. If something is wrong, nothing is saved, and the page names
   what it is and takes you there.
3. The last 10 saved projects are kept: More → Earlier versions. Going back to one keeps the present
   one too.
4. "Restart now" puts the new project to use. That takes about 12 seconds. Outputs stay as they are,
   but push buttons do nothing meanwhile.
5. If the project was changed elsewhere since you opened it, you are asked what to do.

A large project takes 4 to 9 seconds to save. If the power goes meanwhile, the controller starts with
the old project or the new one, never with half of one.

**IHC Visual** can open the project again: More → Download as .vis. The editor changes only the lines
that your change is about; everything else stays as IHC Visual wrote it.

## Not yet

- A new, empty project, and the details of customer and installer.
- Pairing a wireless product from the tree. Do that on the page IHC Wireless.
- Lists to print, and trying a project out without real outputs.

IHC Visual is still needed for these.

## For developers

| Part | Where |
|---|---|
| The document: reads the file, changes it, writes it back | [`internal/web/editor/vis.js`](../internal/web/editor/vis.js) |
| The page | `project.js`, `project.css`, `texts.js` in the same folder |
| The inside of a block | `program.js` for the page, `logic.js` for the document |
| Events, conditions and actions of each type | `methods.js` for the page, [`internal/project/methods.go`](../internal/project/methods.go) for the check. A test compares the two |
| Products and our own blocks | `products.js`, `blocks.js` |
| The check before a project is stored | [`internal/project/check.go`](../internal/project/check.go) |
| Saving and earlier versions | [`internal/app/project.go`](../internal/app/project.go) |
| Imported blocks | [`internal/fblib`](../internal/fblib) |

- The browser gets the project byte for byte. Elements keep their original text, and only changed ones
  are written anew. An unchanged project comes back identical.
- The browser compresses the project, because the controller would need seconds for that.
- What was already wrong in a project before a change is no reason to refuse the change.
- Tests: `node --test internal/web/editor/*.test.mjs` for the document, and Go tests that run every
  own block (`internal/engine/blocks_test.go`) and every event, condition and action
  (`internal/engine/methods_test.go`) in the logic. The first use
  `internal/project/testdata/sample.xml`, made by `node internal/web/editor/sample.mjs`. Run that again
  after a change to a block or product.
