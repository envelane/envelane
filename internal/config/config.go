// Package config resolves the API key and URL of the envelane CLI and keeps
// the config file.
package config

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// DefaultAPIURL is used when neither flag, environment nor config file name one.
const DefaultAPIURL = "https://api.envelane.dev"

// File is the content of config.json.
type File struct {
	APIKey string `json:"api_key,omitempty"`
	APIURL string `json:"api_url,omitempty"`
}

// Settings are the resolved credentials of one invocation. KeySource is
// "flag", "env", "config" or empty when there is no key.
type Settings struct {
	APIKey    string
	KeySource string
	APIURL    string
}

// Path is $XDG_CONFIG_HOME/envelane/config.json, with ~/.config as the default
// config home.
func Path() (string, error) {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "envelane", "config.json"), nil
}

// Load reads the config file. A missing file is an empty config.
func Load() (File, error) {
	var file File
	path, err := Path()
	if err != nil {
		return file, err
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return file, nil
	}
	if err != nil {
		return file, err
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		return file, errors.New(path + ": " + err.Error())
	}
	return file, nil
}

// Save writes the config file with mode 0600 in a directory of mode 0700. The
// file is replaced by rename, so the key is never in a file with a wider mode.
func Save(file File) error {
	path, err := Path()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "config-*.json") // created with mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Remove deletes the config file. A missing file is not an error.
func Remove() error {
	path, err := Path()
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Resolve picks the API key from flag, ENVELANE_API_KEY, then the config file,
// and the API URL from flag, ENVELANE_API_URL, the config file, then
// DefaultAPIURL.
func Resolve(flagKey, flagURL string) (Settings, error) {
	file, err := Load()
	if err != nil {
		return Settings{}, err
	}
	settings := Settings{APIURL: DefaultAPIURL}
	switch env := os.Getenv("ENVELANE_API_KEY"); {
	case flagKey != "":
		settings.APIKey, settings.KeySource = flagKey, "flag"
	case env != "":
		settings.APIKey, settings.KeySource = env, "env"
	case file.APIKey != "":
		settings.APIKey, settings.KeySource = file.APIKey, "config"
	}
	switch env := os.Getenv("ENVELANE_API_URL"); {
	case flagURL != "":
		settings.APIURL = flagURL
	case env != "":
		settings.APIURL = env
	case file.APIURL != "":
		settings.APIURL = file.APIURL
	}
	return settings, nil
}
