package service

import "campfire/internal/campfire/database/repository"

// AccessService owns role validation and resource-scoped permission decisions.
type AccessService struct {
	store *repository.AccessRepository
	auth  *AuthService
}

// Access returns authorization and account management for this authentication store.
func (s *AuthService) Access() *AccessService {
	store := s.store.Access().WithOIDCPolicy(s.NativeLoginEnabled(), s.disableLocal, s.autoLinkEmail)

	return &AccessService{store: store, auth: s}
}
