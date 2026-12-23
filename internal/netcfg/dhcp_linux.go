package netcfg

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// DHCP client: one busybox udhcpc DAEMON per adapter, as the stock system runs
// it for eth0 (`udhcpc -b -p pidfile`). It keeps the lease renewed for as long
// as the adapter is configured for DHCP. ihcd starts it, asks it to renew when
// the link comes back (SIGUSR1) and stops it for static/disabled adapters
// (SIGTERM; -R releases the lease).
//
// Event script: on the new kernel the system's own Buildroot busybox script
// (/usr/share/udhcpc/default.script; the firmware image adds a hook in its
// default.script.d that gives WiFi's default route metric 100 so wired is
// preferred). The stock 2.6.38 system has no such script — its /etc/udhcpc.sh
// deletes every default route — so there ihcd's embedded script is used.

const (
	systemDHCPScript = "/usr/share/udhcpc/default.script"
	embeddedScript   = "/tmp/ihc_udhcpc.script"
	dhcpRunDir       = "/var/run"
)

func dhcpPidFile(ifc string) string { return dhcpRunDir + "/ihc-udhcpc." + ifc + ".pid" }

// dhcpIdxFile remembers which incarnation (ifindex) the daemon was started for:
// a re-plugged USB adapter keeps its name but gets a new index.
func dhcpIdxFile(ifc string) string { return dhcpRunDir + "/ihc-udhcpc." + ifc + ".ifindex" }

func dhcpScript() (string, error) {
	if st, err := os.Stat(systemDHCPScript); err == nil && st.Mode()&0o111 != 0 {
		return systemDHCPScript, nil
	}
	if err := os.WriteFile(embeddedScript, renderUDHCPCScript(), 0o755); err != nil {
		return "", fmt.Errorf("write udhcpc script: %w", err)
	}
	return embeddedScript, nil
}

// dhcpPID returns the pid of ifc's udhcpc daemon, or 0 if none is running.
func dhcpPID(ifc string) int {
	b, err := os.ReadFile(dhcpPidFile(ifc))
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 1 {
		return 0
	}
	cmd, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil || !bytes.Contains(cmd, []byte("udhcpc")) || !bytes.Contains(cmd, []byte("\x00"+ifc+"\x00")) {
		return 0
	}
	return pid
}

// DHCPServing reports whether a udhcpc daemon serves ifc as it is now.
func DHCPServing(ifc string) bool {
	if dhcpPID(ifc) == 0 {
		return false
	}
	in, err := net.InterfaceByName(ifc)
	if err != nil {
		return false
	}
	b, _ := os.ReadFile(dhcpIdxFile(ifc))
	return strings.TrimSpace(string(b)) == strconv.Itoa(in.Index)
}

// StopDHCP stops ifc's udhcpc daemon, if any.
func StopDHCP(ifc string) {
	if pid := dhcpPID(ifc); pid > 0 {
		_ = syscall.Kill(pid, syscall.SIGTERM)
		for i := 0; i < 30; i++ {
			if _, err := os.Stat(fmt.Sprintf("/proc/%d", pid)); err != nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		_ = syscall.Kill(pid, syscall.SIGKILL) // no-op if it is gone
	}
	_ = os.Remove(dhcpPidFile(ifc))
	_ = os.Remove(dhcpIdxFile(ifc))
}

// RenewDHCP asks ifc's daemon to renew its lease now (link came back, or the
// adapter may be on another network).
func RenewDHCP(ifc string) error {
	pid := dhcpPID(ifc)
	if pid == 0 {
		return fmt.Errorf("no DHCP client running on %s", ifc)
	}
	return syscall.Kill(pid, syscall.SIGUSR1)
}

// SetName sets the controller's name in the network. The DHCP clients that are
// running tell the router right away; the address normally stays the same.
func SetName(name string) error {
	if now, err := os.Hostname(); err == nil && now == name {
		return nil
	}
	if err := syscall.Sethostname([]byte(name)); err != nil {
		return err
	}
	// eth0's client belongs to ifplugd (cable detection), which starts it with this script.
	const eth0Client, eth0Script = "/run/udhcpc.eth0.pid", "/etc/ifplugd/ifplugd.action"
	if _, err := os.Stat(eth0Client); err == nil {
		go func() { _, _ = runTool(eth0Script, "eth0", "up") }()
	}
	pids, _ := filepath.Glob(dhcpPidFile("*"))
	for _, f := range pids {
		ifc := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), "ihc-udhcpc."), ".pid")
		if pid := dhcpPID(ifc); pid > 0 {
			go func() {
				_ = syscall.Kill(pid, syscall.SIGKILL) // not SIGTERM: that gives the address back
				time.Sleep(200 * time.Millisecond)
				_ = StartDHCP(ifc)
			}()
		}
	}
	return nil
}

// StartDHCP makes sure a udhcpc daemon serves ifc and waits for an address.
// A daemon that already serves this incarnation is asked to renew (an
// interface bounce drops the default route); otherwise a new one is started.
// udhcpc stays in the foreground for its first attempt (4 tries, ~12 s) and
// then forks into the background either way, so an error here means "no lease
// yet" — the daemon keeps trying every 10 s.
func StartDHCP(ifc string) error {
	if DHCPServing(ifc) {
		if err := RenewDHCP(ifc); err == nil {
			for i := 0; i < 50; i++ {
				time.Sleep(200 * time.Millisecond)
				if HasIPv4(ifc) && hasDefaultRoute(ifc) {
					return nil
				}
			}
			if HasIPv4(ifc) {
				return nil
			}
			return fmt.Errorf("no DHCP lease on %s yet (still trying)", ifc)
		}
	}
	StopDHCP(ifc)
	in, err := net.InterfaceByName(ifc)
	if err != nil {
		return err
	}
	script, err := dhcpScript()
	if err != nil {
		return err
	}
	if err := os.WriteFile(dhcpIdxFile(ifc), []byte(strconv.Itoa(in.Index)), 0o644); err != nil {
		return err
	}
	args := []string{"-i", ifc, "-s", script, "-p", dhcpPidFile(ifc), "-b", "-t", "4", "-T", "3", "-A", "10", "-R"}
	if name, err := os.Hostname(); err == nil && script == systemDHCPScript {
		args = append(args, "-x", "hostname:"+name) // the router can then find us by name
	}
	bin := "udhcpc"
	if _, err := exec.LookPath(bin); err != nil {
		bin, args = "busybox", append([]string{"udhcpc"}, args...)
	}
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer null.Close()
	cmd := exec.Command(bin, args...)
	// Real files, not pipes: the daemon inherits them, and Run must return when
	// the foreground part exits rather than when the daemon closes a pipe.
	cmd.Stdin, cmd.Stdout, cmd.Stderr = null, null, null
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("udhcpc %s: %w", ifc, err)
	}
	if !HasIPv4(ifc) {
		return fmt.Errorf("no DHCP lease on %s yet (still trying in the background)", ifc)
	}
	return nil
}
