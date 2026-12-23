//go:build !linux

package netcfg

import "errors"

// Apply is a stub off the controller so host builds/tests compile.
func Apply(cfg Config) error {
	if !cfg.Enabled || cfg.SSID == "" {
		return nil
	}
	return errors.New("netcfg: WiFi bring-up is only supported on the controller (linux)")
}

// ReadStatus is a stub off the controller.
func ReadStatus(iface string) (Status, error) {
	if iface == "" {
		iface = "wlan0"
	}
	return Status{Iface: iface}, nil
}

// Adapters is a stub off the controller so host builds/tests compile.
func Adapters(store *AdapterStore) []Adapter { return nil }

// ApplyAdapter is a stub off the controller.
func ApplyAdapter(cfg AdapterConfig) error {
	return errors.New("netcfg: adapter configuration is only supported on the controller (linux)")
}

// ApplyEth0 is a stub off the controller.
func ApplyEth0(disable bool, mode, ip, netmask, gateway, dns string) {}

// ScanAPs is a stub off the controller.
func ScanAPs(iface string) ([]AccessPoint, error) {
	return nil, errors.New("netcfg: WiFi scan is only supported on the controller (linux)")
}

// WPARequest is a stub off the controller.
func WPARequest(iface, cmd string) (string, error) {
	return "", errors.New("netcfg: wpa_supplicant control is only supported on the controller (linux)")
}

// WPAState is a stub off the controller: no supplicant answers.
func WPAState(iface string) string { return "" }

var errNoDHCP = errors.New("netcfg: DHCP is only supported on the controller (linux)")

// StartDHCP is a stub off the controller.
func StartDHCP(ifc string) error { return errNoDHCP }

// RenewDHCP is a stub off the controller.
func RenewDHCP(ifc string) error { return errNoDHCP }

// SetName is a stub off the controller.
func SetName(string) error { return errNoDHCP }

// StopDHCP is a stub off the controller.
func StopDHCP(ifc string) {}

// DHCPServing is a stub off the controller: no DHCP client runs.
func DHCPServing(ifc string) bool { return false }

// ObserveLink is a stub off the controller: no interface is reported.
func ObserveLink(name string) LinkObs { return LinkObs{} }

// ScanWiFi is a stub off the controller.
func ScanWiFi(iface string) ([]WiFiNetwork, error) {
	return nil, errors.New("netcfg: WiFi scan is only supported on the controller (linux)")
}

// ResetUSB is only available on the controller.
func ResetUSB(string) error { return errors.New("not supported") }
