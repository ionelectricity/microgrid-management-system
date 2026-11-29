package config

import (
	"fmt"
	"os"
	"runtime"
)

// Secrets is the content of the secrets file. Keep it outside any
// repository, owned by the service user, mode 0600.
type Secrets struct {
	// Values maps secret names, as used in config.yaml, to their values.
	Values map[string]string `yaml:"secrets"`
	// BootstrapAdmin creates the first administrator when the user table
	// is empty. Remove it once that user has logged in and changed the
	// password.
	BootstrapAdmin *BootstrapAdmin `yaml:"bootstrap_admin"`
}

// BootstrapAdmin is the first administrator account.
type BootstrapAdmin struct {
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

// LoadSecrets reads the secrets file and refuses it if other users can read
// it.
func LoadSecrets(path string) (*Secrets, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if runtime.GOOS != "windows" && st.Mode().Perm()&0o007 != 0 {
		return nil, fmt.Errorf("%s is readable by other users (mode %v); run chmod 600 on it", path, st.Mode().Perm())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	s := &Secrets{}
	if err := decodeStrict(raw, s); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if s.Values == nil {
		s.Values = map[string]string{}
	}
	if b := s.BootstrapAdmin; b != nil && (b.Username == "" || len(b.Password) < 12) {
		return nil, fmt.Errorf("%s: bootstrap_admin needs a username and a password of at least 12 characters", path)
	}
	return s, nil
}

// Secret returns a named secret.
func (c *Config) Secret(name string) string { return c.Secrets.Values[name] }
