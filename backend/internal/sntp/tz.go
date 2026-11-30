package sntp

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// zoneDirs are where systems keep the IANA time zone files.
var zoneDirs = []string{"/usr/share/zoneinfo", "/usr/lib/zoneinfo", "/usr/share/lib/zoneinfo"}

// PosixTZ returns the POSIX TZ string of an IANA zone, such as
// WET0WEST,M3.5.0/1,M10.5.0 for Europe/Lisbon, from the footer of its TZif
// file (RFC 8536 section 3.3). The iON Smart Relays take their time zone
// in this form.
func PosixTZ(zone string) (string, error) {
	if zone == "UTC" || zone == "Etc/UTC" {
		return "UTC0", nil
	}
	if strings.Contains(zone, "..") {
		return "", errors.New("not a zone name")
	}
	for _, dir := range zoneDirs {
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(zone)))
		if err != nil {
			continue
		}
		if tz, err := footer(b); err == nil {
			return tz, nil
		}
	}
	return "", errors.New("no TZif v2 file for " + zone + "; set sntp.relays.tz")
}

func footer(b []byte) (string, error) {
	if len(b) < 44 || string(b[:4]) != "TZif" || b[4] < '2' {
		return "", errors.New("not a TZif v2+ file")
	}
	b = bytes.TrimSuffix(b, []byte("\n"))
	i := bytes.LastIndexByte(b, '\n')
	if i < 0 {
		return "", errors.New("no footer")
	}
	tz := string(b[i+1:])
	if tz == "" || strings.ContainsAny(tz, " \x00") {
		return "", errors.New("empty footer")
	}
	return tz, nil
}
