// Package secret keeps the device token in the system keychain (Windows Credential Manager,
// macOS Keychain, Secret Service on Linux). Headless machines without a keychain fall back to
// a file readable only by this user.
package secret

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/zalando/go-keyring"

	"releasemakercommunity/companion/internal/config"
)

const service = "ReleaseMakerCommunity companion"

// UseKeyring can be turned off (tests, RMC_COMPANION_NO_KEYRING=1).
var UseKeyring = os.Getenv("RMC_COMPANION_NO_KEYRING") == ""

func filePath() (string, error) {
	dir, err := config.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "device-token"), nil
}

// Store saves the token for the server URL.
func Store(server, token string) error {
	if UseKeyring {
		if err := keyring.Set(service, server, token); err == nil {
			_ = removeFile()
			return nil
		}
	}
	p, err := filePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(server+"\n"+token+"\n"), 0o600)
}

// Load returns the token stored for server, or "" if there is none.
func Load(server string) (string, error) {
	if UseKeyring {
		if token, err := keyring.Get(service, server); err == nil {
			return token, nil
		}
	}
	p, err := filePath()
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) == 2 && strings.TrimSpace(lines[0]) == server {
		return strings.TrimSpace(lines[1]), nil
	}
	return "", nil
}

// Delete forgets the token for server.
func Delete(server string) error {
	if UseKeyring {
		_ = keyring.Delete(service, server)
	}
	return removeFile()
}

func removeFile() error {
	p, err := filePath()
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
