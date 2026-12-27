package main

import (
	"bytes"
	"encoding/binary"
	"strings"
)

// parseDescriptor reads Windows' STORAGE_DEVICE_DESCRIPTOR: numbers, and the
// places where the names begin.
func parseDescriptor(b []byte) (vendor, model string, bus uint32) {
	if len(b) < 32 {
		return
	}
	text := func(at int) string {
		i := int(binary.LittleEndian.Uint32(b[at:]))
		if i <= 0 || i >= len(b) {
			return ""
		}
		s, _, _ := bytes.Cut(b[i:], []byte{0})
		return strings.TrimSpace(string(s))
	}
	return text(12), text(16), binary.LittleEndian.Uint32(b[28:])
}
