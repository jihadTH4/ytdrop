package main

import (
	"net/url"
	"os"
	"runtime"
)

// markFromWeb gives a downloaded file Windows' "came from the internet" mark (Mark of the Web), the
// same one a browser download gets: Office then opens it in Protected View and SmartScreen warns
// before running a program from it. Only the site's address is written, never the link itself
// (Moodle links carry the token).
func markFromWeb(path, src string) {
	if runtime.GOOS != "windows" {
		return
	}
	host := ""
	if u, err := url.Parse(src); err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" {
		host = "HostUrl=" + u.Scheme + "://" + u.Host + "/\r\n"
	}
	// ZoneId=3 is the Internet zone; a failure (FAT32/exFAT has no streams) just leaves the file as it was
	os.WriteFile(path+":Zone.Identifier", []byte("[ZoneTransfer]\r\nZoneId=3\r\n"+host), 0o644)
}
