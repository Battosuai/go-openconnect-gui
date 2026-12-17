// Package secrets keeps VPN passwords in the Secret Service keyring (GNOME
// Keyring, KWallet), one entry per profile.
package secrets

import (
	"errors"
	"fmt"

	"github.com/Battosuai/go-openconnect-gui/internal/config"
	"github.com/zalando/go-keyring"
)

const service = config.AppName

func account(profileID string) string { return "vpn-password-" + profileID }

// Load returns the saved password, or "" when none is saved.
func Load(profileID string) (string, error) {
	pw, err := keyring.Get(service, account(profileID))
	if errors.Is(err, keyring.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("could not read keyring: %w", err)
	}
	return pw, nil
}

func Store(profileID, password string) error {
	if err := keyring.Set(service, account(profileID), password); err != nil {
		return fmt.Errorf("could not save password to keyring: %w", err)
	}
	return nil
}

// Forget deletes the saved password; nothing saved counts as success.
func Forget(profileID string) error {
	err := keyring.Delete(service, account(profileID))
	if err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return fmt.Errorf("could not delete password from keyring: %w", err)
	}
	return nil
}

// Probe proves the keyring is reachable without changing anything.
func Probe(profileID string) (string, error) {
	_, err := keyring.Get(service, account(profileID))
	switch {
	case err == nil:
		return "reachable — saved password present", nil
	case errors.Is(err, keyring.ErrNotFound):
		return "reachable — no password saved yet", nil
	default:
		return "", fmt.Errorf("not reachable: %w", err)
	}
}
