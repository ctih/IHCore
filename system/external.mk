include $(sort $(wildcard $(BR2_EXTERNAL_IHC_PATH)/package/*/*.mk))

# U-Boot board port for the LK IHC controller (Kerlink "Firefox", AT91SAM9G20).
# The board files are kept as plain files in board/ihc/uboot/ (same layout as
# the U-Boot tree) and copied in after extraction; the board is then hooked
# into the AT91 target list and the device tree Makefile.
define IHC_UBOOT_ADD_BOARD
	cp -a $(BR2_EXTERNAL_IHC_PATH)/board/ihc/uboot/. $(@D)/
	grep -q TARGET_IHC_FIREFOX $(@D)/arch/arm/mach-at91/Kconfig || \
		sed -i -e '/^config TARGET_AT91SAM9260EK$$/i config TARGET_IHC_FIREFOX\n\tbool "LK IHC Visual Controller V3 (Kerlink Firefox, AT91SAM9G20)"\n\tselect AT91SAM9G20\n\tselect BOARD_EARLY_INIT_F\n' \
			-e '/^source "board\/atmel\/at91sam9260ek\/Kconfig"$$/a source "board/lk/ihc-firefox/Kconfig"' \
			$(@D)/arch/arm/mach-at91/Kconfig
	grep -q at91-ihc-firefox.dtb $(@D)/arch/arm/dts/Makefile || \
		sed -i '/CONFIG_TARGET_TAURUS/a dtb-$$(CONFIG_TARGET_IHC_FIREFOX) += at91-ihc-firefox.dtb' \
			$(@D)/arch/arm/dts/Makefile
endef
UBOOT_POST_PATCH_HOOKS += IHC_UBOOT_ADD_BOARD
# The kernel names who built it, and where. Not the name of somebody's computer.
export KBUILD_BUILD_USER = ihcore
export KBUILD_BUILD_HOST = ihcore
