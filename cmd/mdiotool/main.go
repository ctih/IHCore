//go:build linux

// Command mdiotool is a small diagnostic for reading/writing an interface's PHY
// registers over the kernel MII ioctls (SIOCGMIIPHY / SIOCGMIIREG / SIOCSMIIREG).
// Used to investigate powering down the onboard eth0 PHY (link/activity LED).
// Read-only by default; "down"/"up" toggle the BMCR power-down bit (0x0800).
package main

import (
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"
)

const (
	siocGMIIPHY = 0x8947
	siocGMIIREG = 0x8948
	siocSMIIREG = 0x8949

	regBMCR       = 0 // basic mode control
	regBMSR       = 1 // basic mode status
	bmcrPowerDown = 0x0800
	bmsrLinkUp    = 0x0004
)

// ifreq with the mii_ioctl_data overlaid on the ifr_ifru union.
type ifreqMII struct {
	Name   [16]byte
	PhyID  uint16
	RegNum uint16
	ValIn  uint16
	ValOut uint16
	_      [8]byte
}

func ioctl(fd int, req uintptr, ifr *ifreqMII) error {
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), req, uintptr(unsafe.Pointer(ifr)))
	if e != 0 {
		return e
	}
	return nil
}

func main() {
	mode := "read"
	iface := "eth0"
	if len(os.Args) > 1 {
		mode = os.Args[1]
	}
	if len(os.Args) > 2 {
		iface = os.Args[2]
	}

	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_DGRAM, 0)
	if err != nil {
		fmt.Println("socket:", err)
		os.Exit(1)
	}
	defer syscall.Close(fd)

	base := func() ifreqMII { var r ifreqMII; copy(r.Name[:], iface); return r }

	phyr := base()
	if err := ioctl(fd, siocGMIIPHY, &phyr); err != nil {
		fmt.Printf("SIOCGMIIPHY(%s): %v — MDIO not accessible (interface not running / no phydev)\n", iface, err)
		os.Exit(2)
	}
	phy := phyr.PhyID
	fmt.Printf("phy_addr=%d\n", phy)

	readReg := func(reg uint16) (uint16, error) {
		r := base()
		r.PhyID, r.RegNum = phy, reg
		if err := ioctl(fd, siocGMIIREG, &r); err != nil {
			return 0, err
		}
		return r.ValOut, nil
	}
	writeReg := func(reg, val uint16) error {
		r := base()
		r.PhyID, r.RegNum, r.ValIn = phy, reg, val
		return ioctl(fd, siocSMIIREG, &r)
	}
	dump := func(tag string) {
		bmcr, e1 := readReg(regBMCR)
		bmsr, e2 := readReg(regBMSR)
		id1, _ := readReg(2)
		id2, _ := readReg(3)
		fmt.Printf("%-12s BMCR=0x%04x BMSR=0x%04x PHYID=%04x%04x link=%v powerdown=%v (e=%v,%v)\n",
			tag, bmcr, bmsr, id1, id2, bmsr&bmsrLinkUp != 0, bmcr&bmcrPowerDown != 0, e1, e2)
	}

	switch mode {
	case "read":
		dump("read")
	case "down":
		dump("before")
		bmcr, err := readReg(regBMCR)
		if err != nil {
			fmt.Println("read BMCR:", err)
			os.Exit(3)
		}
		if err := writeReg(regBMCR, bmcr|bmcrPowerDown); err != nil {
			fmt.Println("write BMCR:", err)
			os.Exit(3)
		}
		dump("after-write")
		time.Sleep(3 * time.Second)
		dump("after-3s")
	case "up":
		bmcr, err := readReg(regBMCR)
		if err != nil {
			fmt.Println("read BMCR:", err)
			os.Exit(3)
		}
		_ = writeReg(regBMCR, bmcr&^bmcrPowerDown)
		dump("after-up")
	default:
		fmt.Println("usage: mdiotool [read|down|up] [iface]")
		os.Exit(1)
	}
}
