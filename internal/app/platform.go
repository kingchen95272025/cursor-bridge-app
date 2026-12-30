package app

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/kingchen95272025/cursor-bridge-app/internal/profiles"
)

// allowHTTP reports whether plain http addresses are accepted when adding a
// machine. Android builds only support HTTPS (the release policy; WebView on
// Android blocks cleartext LAN addresses as well). Desktop development builds
// accept http too, which makes local testing against 127.0.0.1:3590 easy.
func allowHTTP() bool { return runtime.GOOS != "android" }

// mygoSecrets adapts mygo.Secrets (Android Keystore on Android, Keychain on
// macOS, Credential Manager on Windows, Secret Service on Linux) to
// profiles.SecretStore.
type mygoSecrets struct{}

func (mygoSecrets) Get(key string) ([]byte, error) {
	v, err := mygo.Secrets.Get(key)
	if err != nil {
		if errors.Is(err, mygo.ErrSecretNotFound) {
			return nil, profiles.ErrSecretNotFound
		}
		return nil, err
	}
	return v, nil
}

func (mygoSecrets) Set(key string, value []byte) error {
	return mygo.Secrets.Set(key, value)
}

func (mygoSecrets) Delete(key string) error {
	err := mygo.Secrets.Delete(key)
	if err != nil && errors.Is(err, mygo.ErrSecretNotFound) {
		return nil
	}
	return err
}

// userDataDir returns the app's user data directory (machines.json lives here;
// secrets live in the system credential store instead).
func userDataDir() string {
	if dir, err := mygo.App.Path(mygo.PathUserData); err == nil && dir != "" {
		return dir
	}
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "cursor-bridge-app")
	}
	return filepath.Join(os.TempDir(), "cursor-bridge-app")
}
