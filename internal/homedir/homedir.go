// Package homedir names the home directory without trusting $HOME alone.
package homedir

import (
	"errors"
	"os"
	"os/user"
)

// Dir is $HOME when set, else the passwd home of the current user, as Python's
// expanduser does. A guard runs under `env -i` in hooks and CI.
func Dir() (string, error) {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return home, nil
	}
	u, err := user.Current()
	if err != nil {
		return "", err
	}
	if u.HomeDir == "" {
		return "", errors.New("$HOME is not defined and the passwd entry names no home")
	}
	return u.HomeDir, nil
}
