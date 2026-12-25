# Changes

What is new in each version. The points of a version are shown on the controller's web
page when it is offered as an update, so write them for people who use a controller.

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
