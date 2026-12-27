package main

import (
	"html"
	"regexp"
	"strconv"
	"strings"
)

var plistRe = regexp.MustCompile(`<key>([^<]*)</key>\s*(?:<(?:string|integer|real)>([^<]*)</|<(true|false)\s*/>)`)

// parseDiskutil reads what "diskutil info -plist" says about a volume on a
// Mac. It returns nil for anything that isn't a plugged-in drive.
func parseDiskutil(s, dir string) *Drive {
	v := map[string]string{}
	for _, m := range plistRe.FindAllStringSubmatch(s, -1) {
		if _, ok := v[m[1]]; !ok {
			v[m[1]] = html.UnescapeString(m[2] + m[3])
		}
	}
	bus := v["BusProtocol"]
	card := bus == "Secure Digital"
	if bus == "Disk Image" || v["DeviceIdentifier"] == "" || bus != "USB" && !card && v["Internal"] != "false" {
		return nil
	}
	d := &Drive{Dir: dir, Dev: v["DeviceIdentifier"], UUID: v["VolumeUUID"], Label: v["VolumeName"], ReadOnly: v["WritableVolume"] == "false", Kind: "USB drive"}
	if card {
		d.Kind = "Memory card"
	}
	for _, k := range []string{"TotalSize", "Size", "VolumeSize"} {
		if d.Size == 0 {
			d.Size, _ = strconv.ParseInt(v[k], 10, 64)
		}
	}
	name := v["MediaName"]
	if name == "" {
		name = strings.TrimSuffix(v["IORegistryEntryName"], " Media")
	}
	vendor, model, _ := strings.Cut(strings.TrimSpace(name), " ")
	d.identify(vendor, strings.TrimSpace(model))
	d.ID = hash(d.Dev, dir, d.UUID)[:12]
	if d.Label == "" {
		d.Label = d.Kind
	}
	return d
}
