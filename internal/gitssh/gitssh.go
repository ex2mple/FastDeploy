package gitssh

import (
	"path/filepath"
	"strings"
)

func Command(keyPath string) string {
	knownHostsPath := filepath.Join(filepath.Dir(keyPath), "known_hosts")
	return "ssh -i " + shellQuote(keyPath) +
		" -o IdentitiesOnly=yes" +
		" -o StrictHostKeyChecking=accept-new" +
		" -o UserKnownHostsFile=" + shellQuote(knownHostsPath)
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}
