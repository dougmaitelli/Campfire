package service

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"strings"
	"testing"

	"campfire/internal/campfire/database/repository"

	"golang.org/x/crypto/ssh"
)

func TestSSHKeyEnrollment(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}

	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))

	value, err := sshKeyFingerprint(line + " example comment")
	if err != nil || value != ssh.FingerprintSHA256(key) {
		t.Fatal(value, err)
	}

	for _, input := range []string{"", "-----BEGIN OPENSSH PRIVATE KEY-----", "no-pty " + line, line + "\n" + line, "# header\n" + line, "ssh-rsa " + strings.Fields(line)[1], "ssh-ed25519 invalid"} {
		if _, err := sshKeyFingerprint(input); !errors.Is(err, repository.ErrAccessInput) {
			t.Fatal("accepted invalid key format")
		}
	}
}
