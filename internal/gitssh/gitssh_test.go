package gitssh

import (
	"strings"
	"testing"
)

func TestCommandUsesDeployKeyAndAppKnownHosts(t *testing.T) {
	command := Command("/var/lib/fast-deploy/secrets/git/shop/id_ed25519")

	for _, want := range []string{
		"ssh -i '/var/lib/fast-deploy/secrets/git/shop/id_ed25519'",
		"-o IdentitiesOnly=yes",
		"-o StrictHostKeyChecking=accept-new",
		"-o UserKnownHostsFile='/var/lib/fast-deploy/secrets/git/shop/known_hosts'",
	} {
		if !strings.Contains(command, want) {
			t.Fatalf("Command() missing %q: %s", want, command)
		}
	}
}
