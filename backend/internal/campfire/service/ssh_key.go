package service

import (
	"context"
	"crypto/rsa"
	"strings"
	"unicode"
	"unicode/utf8"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/shared/validation"

	"golang.org/x/crypto/ssh"
)

// ProfileSSHPrincipal authenticates a profile's currently registered key, not a bearer token.
func (s *AuthService) ProfileSSHPrincipal(ctx context.Context, username, fingerprint string) (Principal, error) {
	user, err := s.store.SSHAccount(ctx, username, fingerprint)
	if err != nil {
		return Principal{}, err
	}

	// SFTP checks live server grants, not the account’s Spark provisioning rights.
	return PrincipalFromSession(database.UserSession{UserID: user.ID, User: user}), nil
}

// SSHKeys lists the signed-in account’s SFTP credentials.
func (s *AuthService) SSHKeys(ctx context.Context, p Principal) ([]database.UserSSHKey, error) {
	if p.UserID <= 0 || p.APITokenID != 0 {
		return nil, repository.ErrAccessDenied
	}

	return s.store.SSHKeys(ctx, p.UserID)
}

// AddSSHKey registers a named public key, retaining only its SHA-256 fingerprint.
func (s *AuthService) AddSSHKey(ctx context.Context, p Principal, name, input string) (database.UserSSHKey, error) {
	if p.UserID <= 0 || p.APITokenID != 0 {
		return database.UserSSHKey{}, repository.ErrAccessDenied
	}

	if err := s.requireRecentAuth(p.recentAuthUntil); err != nil {
		return database.UserSSHKey{}, err
	}

	name = strings.TrimSpace(name)
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 100 || strings.ContainsFunc(name, unicode.IsControl) {
		return database.UserSSHKey{}, validation.Detail(repository.ErrAccessInput, "account.ssh_keys.name_invalid")
	}

	fingerprint, err := sshKeyFingerprint(input)
	if err != nil {
		return database.UserSSHKey{}, err
	}

	key := database.UserSSHKey{UserID: p.UserID, Name: name, Fingerprint: fingerprint}
	err = s.store.AddSSHKey(ctx, &key, p.CredentialVersion)

	return key, err
}

// RevokeSSHKey removes one key without changing the account’s other credentials.
func (s *AuthService) RevokeSSHKey(ctx context.Context, p Principal, id int64) error {
	if p.UserID <= 0 || p.APITokenID != 0 {
		return repository.ErrAccessDenied
	}

	return s.store.RevokeSSHKey(ctx, p.UserID, id)
}

func sshKeyFingerprint(value string) (string, error) {
	line := strings.TrimSpace(value)

	invalid := validation.Detail(repository.ErrAccessInput, "account.ssh_keys.key_invalid")
	if line == "" || len(line) > 8192 || strings.ContainsAny(line, "\r\n") {
		return "", invalid
	}

	key, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil || len(options) != 0 || len(rest) != 0 || strings.Fields(line)[0] != key.Type() {
		return "", invalid
	}

	fingerprint := ssh.FingerprintSHA256(key)
	switch key.Type() {
	case ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521:
		return fingerprint, nil
	case ssh.KeyAlgoRSA:
		if pub, ok := key.(ssh.CryptoPublicKey); ok {
			if rsaKey, ok := pub.CryptoPublicKey().(*rsa.PublicKey); ok && rsaKey.N.BitLen() >= 2048 {
				return fingerprint, nil
			}
		}
	}

	return "", invalid
}
