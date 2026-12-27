package config

import (
	"os"
	"path/filepath"
	"testing"
)

func isolate(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("ENVELANE_API_KEY", "")
	t.Setenv("ENVELANE_API_URL", "")
	return home
}

func TestPathFollowsXDGConfigHomeAndDefaultsToDotConfig(t *testing.T) {
	home := isolate(t)
	path, err := Path()
	if err != nil || path != filepath.Join(home, "envelane", "config.json") {
		t.Fatalf("Path() = %q, %v", path, err)
	}

	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", home)
	path, err = Path()
	if err != nil || path != filepath.Join(home, ".config", "envelane", "config.json") {
		t.Fatalf("Path() = %q, %v", path, err)
	}
}

func TestSaveWritesPrivateFileInPrivateDirectory(t *testing.T) {
	home := isolate(t)
	dir := filepath.Join(home, "envelane")
	// An existing directory and file with wider modes are narrowed.
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	want := File{APIKey: "envl_live_secret", APIURL: "http://localhost:4040"}
	if err := Save(want); err != nil {
		t.Fatal(err)
	}

	for path, mode := range map[string]os.FileMode{dir: 0o700, filepath.Join(dir, "config.json"): 0o600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != mode {
			t.Errorf("%s has mode %o, want %o", path, got, mode)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("directory holds %v, %v; want config.json only", entries, err)
	}
	got, err := Load()
	if err != nil || got != want {
		t.Fatalf("Load() = %+v, %v; want %+v", got, err, want)
	}
}

func TestLoadAndRemoveTolerateMissingFile(t *testing.T) {
	isolate(t)
	if got, err := Load(); err != nil || got != (File{}) {
		t.Fatalf("Load() = %+v, %v", got, err)
	}
	if err := Remove(); err != nil {
		t.Fatal(err)
	}
	if err := Save(File{APIKey: "k"}); err != nil {
		t.Fatal(err)
	}
	if err := Remove(); err != nil {
		t.Fatal(err)
	}
	if got, _ := Load(); got != (File{}) {
		t.Fatalf("config survived Remove: %+v", got)
	}
}

func TestLoadRejectsBrokenFile(t *testing.T) {
	home := isolate(t)
	if err := os.MkdirAll(filepath.Join(home, "envelane"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "envelane", "config.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve("", ""); err == nil {
		t.Fatal("a broken config file was accepted")
	}
}

func TestResolvePrecedence(t *testing.T) {
	isolate(t)

	got, err := Resolve("", "")
	if err != nil || got != (Settings{APIURL: DefaultAPIURL}) {
		t.Fatalf("nothing configured: %+v, %v", got, err)
	}

	if err := Save(File{APIKey: "config-key", APIURL: "http://config"}); err != nil {
		t.Fatal(err)
	}
	got, _ = Resolve("", "")
	if got != (Settings{APIKey: "config-key", KeySource: "config", APIURL: "http://config"}) {
		t.Fatalf("config only: %+v", got)
	}

	t.Setenv("ENVELANE_API_KEY", "env-key")
	t.Setenv("ENVELANE_API_URL", "http://env")
	got, _ = Resolve("", "")
	if got != (Settings{APIKey: "env-key", KeySource: "env", APIURL: "http://env"}) {
		t.Fatalf("env over config: %+v", got)
	}

	got, _ = Resolve("flag-key", "http://flag")
	if got != (Settings{APIKey: "flag-key", KeySource: "flag", APIURL: "http://flag"}) {
		t.Fatalf("flag over env: %+v", got)
	}

	// Key and URL are resolved independently.
	got, _ = Resolve("flag-key", "")
	if got != (Settings{APIKey: "flag-key", KeySource: "flag", APIURL: "http://env"}) {
		t.Fatalf("flag key, env URL: %+v", got)
	}
}
