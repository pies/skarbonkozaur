package budget

import (
	"errors"

	"github.com/zalando/go-keyring"
)

// Secrets keeps what must not lie around in files: the bank key, API keys.
type Secrets interface {
	Get(name string) string
	Set(name, value string) error
}

// Keyring keeps secrets in the desktop's keyring (GNOME Keyring, KWallet), encrypted with the login password.
type Keyring struct{}

const service = "skarbonkozaur"

func (Keyring) Get(name string) string {
	v, err := keyring.Get(service, name)
	if err != nil {
		return ""
	}
	return v
}

func (Keyring) Set(name, value string) error {
	if value == "" {
		err := keyring.Delete(service, name)
		if errors.Is(err, keyring.ErrNotFound) {
			return nil
		}
		return err
	}
	return keyring.Set(service, name, value)
}

type memSecrets map[string]string

func (m memSecrets) Get(name string) string { return m[name] }
func (m memSecrets) Set(name, value string) error {
	m[name] = value
	return nil
}
