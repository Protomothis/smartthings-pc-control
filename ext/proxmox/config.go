package proxmox

// proxmox.json: the extension's own settings, next to config.json but in a
// file of its own so the core configuration never learns about Proxmox.
// 0600, owned like its folder (root, or the --user account); the daemon
// reads it again when its mtime changes.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// FileName is the file in the configuration folder.
const FileName = "proxmox.json"

// Config is proxmox.json.
type Config struct {
	// Enabled turns the extension on (off by default).
	Enabled bool `json:"enabled"`
	// TokenID is "user@realm!name"; TokenSecret its secret (never shown).
	TokenID     string `json:"token_id,omitempty"`
	TokenSecret string `json:"token_secret,omitempty"`
	// Managed says `proxmox enable` made the PVE user, roles and token,
	// so `proxmox remove` takes them away again. A pasted token is not.
	Managed bool `json:"managed"`
	// Control allows starting and shutting down guests from Telegram and
	// the WebUI; the token must hold VM.PowerMgmt as well.
	Control bool `json:"control"`
	// CertSHA256 and CertPEM pin pveproxy's certificate for when the PEM
	// files under /etc/pve/local cannot be read (the --user install);
	// `proxmox refresh-cert` renews them.
	CertSHA256 string `json:"cert_sha256,omitempty"`
	CertPEM    string `json:"cert_pem,omitempty"`
	// NotifyGuests lists the running guests in the Telegram message of a
	// host shutdown, restart or schedule.
	NotifyGuests bool `json:"notify_guests"`
	// NotifyActions sends a Telegram message for each guest start or
	// shutdown asked for here.
	NotifyActions bool `json:"notify_actions"`
	// APIURL overrides pveapi.DefaultURL (tests).
	APIURL string `json:"api_url,omitempty"`
}

// defaultConfig is a missing file and the keys a file leaves out.
func defaultConfig() Config {
	return Config{NotifyGuests: true, NotifyActions: true}
}

// HasToken reports whether a token is set.
func (c Config) HasToken() bool { return c.TokenID != "" && c.TokenSecret != "" }

// tokenIDRe is "user@realm!name" as PVE writes it.
var tokenIDRe = regexp.MustCompile(`^[A-Za-z0-9._-]+@[A-Za-z0-9._-]+![A-Za-z][A-Za-z0-9._-]*$`)

// secretRe is a token secret: PVE makes a UUID.
var secretRe = regexp.MustCompile(`^[A-Za-z0-9-]{8,128}$`)

// checkToken refuses what cannot be a token before anything is asked.
func checkToken(id, secret string) error {
	switch {
	case !tokenIDRe.MatchString(id):
		return fmt.Errorf("token id %q is not user@realm!name", id)
	case !secretRe.MatchString(secret):
		return errors.New("the token secret is not a PVE token secret (a UUID)")
	}
	return nil
}

// LoadConfig reads dir/proxmox.json; a missing file is the defaults.
func LoadConfig(dir string) (Config, error) {
	cfg := defaultConfig()
	b, err := os.ReadFile(filepath.Join(dir, FileName))
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return defaultConfig(), fmt.Errorf("%s: %w", FileName, err)
	}
	cfg.TokenID = strings.TrimSpace(cfg.TokenID)
	cfg.TokenSecret = strings.TrimSpace(cfg.TokenSecret)
	return cfg, nil
}

// saveConfig writes dir/proxmox.json 0600 through a temporary file and
// gives it the folder's owner (keepOwner, root's CLI on a --user install).
func saveConfig(dir string, cfg Config, keepOwner func(dir, file string) error) error {
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".proxmox-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if keepOwner != nil {
		if err := keepOwner(dir, tmp.Name()); err != nil {
			return err
		}
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, FileName))
}

// removeConfig deletes dir/proxmox.json; a missing one is fine.
func removeConfig(dir string) error {
	err := os.Remove(filepath.Join(dir, FileName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
