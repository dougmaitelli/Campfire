package sftp

import (
	"context"
	"os"
	"slices"
	"strings"
	"time"

	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/utils"

	"golang.org/x/crypto/ssh"
)

type sessionAuth func(context.Context) (service.Principal, error)

func (s *Server) authConfig(ctx context.Context, peer string, session *fileHandler) *ssh.ServerConfig {
	check := func(serverID string, auth sessionAuth, fingerprint string, verified bool) (*ssh.Permissions, error) {
		if utils.IsValidResourceID(serverID) {
			c, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()

			p, err := auth(c)
			if err == nil {
				permissions, err := s.Auth.Access().ServerPermissions(c, p, serverID)
				if err == nil && slices.Contains(permissions, accessperm.ServerView) && slices.Contains(permissions, accessperm.ServerFilesRead) {
					if verified {
						session.id = serverID
						session.owner = resumeOwner{p.UserID, p.CredentialVersion, p.APITokenID, fingerprint}
						session.authenticate = func(ctx context.Context) (service.Principal, error) {
							current, err := auth(ctx)
							if err != nil || current.UserID != p.UserID || current.CredentialVersion != p.CredentialVersion {
								return service.Principal{}, os.ErrPermission
							}

							return current, nil
						}
					}

					return nil, nil
				}
			}
		}

		s.authenticationFailure()

		return nil, os.ErrPermission
	}
	keyCheck := func(user string, key ssh.PublicKey, verified bool) (*ssh.Permissions, error) {
		username, server, ok := strings.Cut(user, "+")
		if !ok || !utils.IsValidUsername(username) {
			s.authenticationFailure()
			return nil, os.ErrPermission
		}

		fingerprint := ssh.FingerprintSHA256(key)

		return check(server, func(c context.Context) (service.Principal, error) {
			return s.Auth.ProfileSSHPrincipal(c, username, fingerprint)
		}, fingerprint, verified)
	}
	config := &ssh.ServerConfig{MaxAuthTries: 3, ServerVersion: "SSH-2.0-Campfire", PublicKeyAuthAlgorithms: ssh.SupportedAlgorithms().PublicKeyAuths,
		PasswordCallback: func(m ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			secret := string(password)

			return check(m.User(), func(c context.Context) (service.Principal, error) {
				return s.Auth.AuthenticateAPIToken(c, secret, peer)
			}, "", true)
		},
		// An unsigned offer may be one of several keys; only the verified callback binds the session.
		PublicKeyCallback: func(m ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			return keyCheck(m.User(), k, false)
		},
		VerifiedPublicKeyCallback: func(m ssh.ConnMetadata, k ssh.PublicKey, _ *ssh.Permissions, _ string) (*ssh.Permissions, error) {
			return keyCheck(m.User(), k, true)
		}}
	config.AddHostKey(s.HostKey)

	return config
}
