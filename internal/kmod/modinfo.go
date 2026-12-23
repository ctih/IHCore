package kmod

import (
	"debug/elf"
	"strings"
)

// ModInfo is the metadata carried in a kernel module's ELF ".modinfo" section.
// It is the same data the host `modinfo` tool prints — readable with debug/elf,
// so the controller needs no modinfo/strings binary of its own.
type ModInfo struct {
	Version    string   `json:"version,omitempty"`
	SrcVersion string   `json:"srcversion,omitempty"` // build fingerprint; distinguishes two builds with the same version string
	VerMagic   string   `json:"vermagic,omitempty"`
	Info       string   `json:"info,omitempty"` // modinfo "description" (kept separate from the user's manifest note)
	Author     string   `json:"author,omitempty"`
	License    string   `json:"license,omitempty"`
	Depends    []string `json:"depends,omitempty"`
	Params     int      `json:"params,omitempty"` // number of module parameters
	Firmware   []string `json:"-"`                // firmware files it may ask for
}

// parseModInfoData parses the raw bytes of a .modinfo section — NUL-separated
// key=value pairs — into a ModInfo. Pure, so it is unit-testable without a file.
func parseModInfoData(d []byte) ModInfo {
	var mi ModInfo
	seenParm := map[string]bool{}
	for _, kv := range strings.Split(string(d), "\x00") {
		kv = strings.TrimSpace(kv)
		if kv == "" {
			continue
		}
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		switch k {
		case "version":
			mi.Version = v
		case "srcversion":
			mi.SrcVersion = v
		case "vermagic":
			mi.VerMagic = v
		case "description":
			if mi.Info == "" {
				mi.Info = v
			}
		case "author":
			if mi.Author == "" {
				mi.Author = v
			}
		case "license":
			mi.License = v
		case "depends":
			if v != "" {
				mi.Depends = strings.Split(v, ",")
			}
		case "firmware":
			mi.Firmware = append(mi.Firmware, v)
		case "parm":
			// parm entries are "name:description"; count distinct names.
			name := v
			if i := strings.IndexByte(v, ':'); i >= 0 {
				name = v[:i]
			}
			if name != "" && !seenParm[name] {
				seenParm[name] = true
				mi.Params++
			}
		}
	}
	return mi
}

// parseModInfoFile reads and parses the .modinfo section of a .ko on disk. A
// module with no .modinfo section yields an empty ModInfo and no error.
func parseModInfoFile(path string) (ModInfo, error) {
	f, err := elf.Open(path)
	if err != nil {
		return ModInfo{}, err
	}
	defer f.Close()
	sec := f.Section(".modinfo")
	if sec == nil {
		return ModInfo{}, nil
	}
	d, err := sec.Data()
	if err != nil {
		return ModInfo{}, err
	}
	return parseModInfoData(d), nil
}
