package homedir

import (
	"os/user"
	"testing"
)

func TestDirIsHomeWhenSet(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", "")
	got, err := Dir()
	if err != nil || got == "" {
		t.Fatalf("Dir() = %q, %v", got, err)
	}
}

func TestDirFallsBackToThePasswdHomeWithHomeUnset(t *testing.T) {
	u, err := user.Current()
	if err != nil || u.HomeDir == "" {
		t.Skip("no passwd home to fall back to")
	}
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	got, err := Dir()
	if err != nil {
		t.Fatalf("Dir() with HOME unset: %v", err)
	}
	if got != u.HomeDir {
		t.Fatalf("Dir() = %q, want the passwd home %q", got, u.HomeDir)
	}
}
