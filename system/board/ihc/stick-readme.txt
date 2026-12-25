@NAME@ - USB stick for the LK IHC Visual Controller V3
======================================================

DOES WINDOWS WANT TO FORMAT A DISK?  Click Cancel.
  The stick has a second part, for the controller only, that Windows cannot read.

START
  1. Switch the controller off and put this stick in its USB port.
  2. Switch it on. The first start takes some minutes: the project is read from
     the controller's own memory. Nothing in there is changed.
  3. Open the controller's web page and follow the guide:
       - with a USB cable between controller and computer:  http://10.18.93.2
       - on the network: the address your router shows for "IHCore", or try
         http://ihcore
  To go back to the original system, switch off, pull out the stick, switch on.

YOUR OWN PROJECT
  Copy .vis files to this folder. The web page lists them under Project.

WHAT IS HERE
  uImage, initramfs.cpio.gz.uboot   start the controller from this stick
  ihc                               the system; SOURCES.txt in it says which programs
                                    it has, their licences and source code
  Drivers                           drivers for WiFi adapters and other devices,
                                    see Drivers\README.txt
  An empty file named ihcd.off here keeps the control program from starting.

Version @VERSION@