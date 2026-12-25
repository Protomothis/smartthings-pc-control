// Package proxmox is the Linux client's Proxmox VE extension (#186,
// docs/design/linux-agent.md §7): on a Proxmox VE node it shows the
// node's guests (status, Telegram /guests, a WebUI card), starts and shuts
// them down when allowed, and lists the running ones in the message of a
// host shutdown.
//
// The core never imports this package; cmd/linux's main.go registers it
// and the client finds what it offers through optional interfaces
// (cmd/linux/ext.go). Off by default: it does nothing until proxmox.json
// says enabled with an API token, and shows nothing at all where Proxmox VE
// is absent (Detect).
package proxmox

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Protomothis/smartthings-pc-control/ext/proxmox/pveapi"
	"github.com/Protomothis/smartthings-pc-control/ext/proxmox/pveum"
	"github.com/Protomothis/smartthings-pc-control/internal/logx"
	"github.com/Protomothis/smartthings-pc-control/service/core"
)

// Name is the extension's name (log, status "extensions" key).
const Name = "proxmox"

// The PEM files pveproxy serves, the custom one first (relative to root).
var certFiles = []string{"etc/pve/local/pveproxy-ssl.pem", "etc/pve/local/pve-ssl.pem"}

// Options are what main.go gives the extension.
type Options struct {
	// ConfigDir holds proxmox.json (/etc/smartthings-pc-control).
	ConfigDir string
	// KeepOwner gives a file the folder's owner (cmd/linux keepDirOwner):
	// root's CLI on a --user install must leave the file readable to it.
	KeepOwner func(dir, file string) error
}

// api is the part of pveapi.Client the extension uses (a fake in tests).
type api interface {
	Guests(ctx context.Context, node string) ([]pveapi.Guest, error)
	Start(ctx context.Context, node, kind string, vmid int) (string, error)
	Shutdown(ctx context.Context, node, kind string, vmid int) (string, error)
	WaitTask(ctx context.Context, node, upid string) error
	Permissions(ctx context.Context) (pveapi.Permissions, error)
	Version(ctx context.Context) (string, error)
}

// Ext is the extension.
type Ext struct {
	dir       string
	root      string
	keepOwner func(dir, file string) error
	now       func() time.Time
	logf      func(format string, args ...any)
	isRoot    func() bool
	// newAPI builds the API client for a configuration.
	newAPI func(cfg Config) api
	// pveum runs pveum (the CLI only).
	pveum pveum.Runner

	// Attach (the daemon): notifications, the bot's language, and "turned
	// on or off" for the bot's menu.
	emit    func(category, kind string, fields map[string]string)
	lang    func() string
	changed func()

	// flags are setup's --proxmox and --proxmox-power.
	flags setupFlags

	mu    sync.Mutex
	st    state
	clock clock

	// follows are the running follow goroutines (the tests wait for them).
	follows sync.WaitGroup
}

// New is the extension over opts.
func New(opts Options) *Ext {
	e := &Ext{
		dir:       opts.ConfigDir,
		root:      "/",
		keepOwner: opts.KeepOwner,
		now:       time.Now,
		logf:      logx.Printf,
		isRoot:    func() bool { return os.Geteuid() == 0 },
		pveum:     pveum.ExecRunner,
		emit:      func(string, string, map[string]string) {},
		lang:      func() string { return "ko" },
		changed:   func() {},
	}
	e.newAPI = func(cfg Config) api {
		u := cfg.APIURL
		if u == "" {
			u = pveapi.DefaultURL
		}
		return pveapi.New(u, cfg.TokenID, cfg.TokenSecret, e.trust(cfg))
	}
	return e
}

// Name implements cmd/linux's Extension.
func (*Ext) Name() string { return Name }

// Commands implements cmd/linux's Extension: none in the catalogue (a
// guest is not a /st/v1 command).
func (*Ext) Commands() map[string]core.Command { return nil }

// Attach implements cmd/linux's Attacher.
func (e *Ext) Attach(emit func(category, kind string, fields map[string]string), lang func() string, changed func()) {
	e.emit, e.lang, e.changed = emit, lang, changed
}

// language is the bot's language, "ko" or "en".
func (e *Ext) language() string {
	if e.lang() == "en" {
		return "en"
	}
	return "ko"
}

// trust is the certificate pveproxy must present: the PEM file it serves,
// read again for every connection (an ACME renewal is followed), else the
// copy pinned in proxmox.json, whose fingerprint must still match.
func (e *Ext) trust(cfg Config) pveapi.Trust {
	return func() (*x509.Certificate, error) {
		if c, _, err := e.certFromFiles(); err == nil {
			return c, nil
		}
		if cfg.CertPEM == "" {
			return nil, errors.New("no readable /etc/pve/local/pve-ssl.pem and no pinned certificate (sudo smartthings-pc-control proxmox refresh-cert)")
		}
		c, err := pveapi.LeafFromPEM([]byte(cfg.CertPEM))
		if err != nil {
			return nil, err
		}
		if pveapi.Fingerprint(c) != cfg.CertSHA256 {
			return nil, errors.New("the pinned certificate does not match its fingerprint")
		}
		return c, nil
	}
}

// certFromFiles is the first readable certificate file and its path.
func (e *Ext) certFromFiles() (*x509.Certificate, string, error) {
	var errs []error
	for _, f := range certFiles {
		p := filepath.Join(e.root, f)
		c, err := pveapi.LeafFromFile(p)
		if err == nil {
			return c, p, nil
		}
		errs = append(errs, err)
	}
	return nil, "", errors.Join(errs...)
}

// pin is cfg with pveproxy's current certificate pinned, when a file can
// be read.
func (e *Ext) pin(cfg Config) (Config, bool) {
	c, _, err := e.certFromFiles()
	if err != nil {
		return cfg, false
	}
	cfg.CertSHA256 = pveapi.Fingerprint(c)
	cfg.CertPEM = pveapi.EncodePEM(c)
	return cfg, true
}

// allowedPrivs are the privileges a token may hold: anything more is
// token_too_broad.
var allowedPrivs = map[string]bool{pveum.PrivAudit: true, pveum.PrivPower: true}

// tooBroad lists the privileges p grants beyond allowedPrivs.
func tooBroad(p pveapi.Permissions) []string {
	var out []string
	for priv := range p.Privileges() {
		if !allowedPrivs[priv] {
			out = append(out, priv)
		}
	}
	return out
}

// checkTokenPerms asks the API for the token's own privileges and refuses
// one that cannot see guests or may do more than see and power them.
func checkTokenPerms(ctx context.Context, c api) (pveapi.Permissions, error) {
	p, err := c.Permissions(ctx)
	if err != nil {
		return nil, err
	}
	if extra := tooBroad(p); len(extra) > 0 {
		return p, &codeError{code: codeTooBroad, msg: fmt.Sprintf("the token may do more than see and power guests (%v); give it only VM.Audit and VM.PowerMgmt", extra)}
	}
	if !p.Has(pveum.ACLPath, pveum.PrivAudit) {
		return p, &codeError{code: pveapi.CodeForbidden, msg: "the token cannot see guests (no VM.Audit on /vms)"}
	}
	return p, nil
}

// Codes of the extension's own refusals (the API's are pveapi's).
const (
	codeTooBroad   = "token_too_broad"
	codeDisabled   = "disabled"
	codeNotReady   = "not_ready"
	codeControlOff = "control_off"
	codeNoGuest    = "no_guest"
	codeBusy       = "busy"
	codeState      = "wrong_state"
	codeManaged    = "managed_token"
	codeBadToken   = "bad_token"
)

// codeError is a refusal with its code.
type codeError struct{ code, msg string }

func (e *codeError) Error() string { return e.msg }

// codeOf is err's code: the extension's own or the API's.
func codeOf(err error) string {
	var ce *codeError
	if errors.As(err, &ce) {
		return ce.code
	}
	return pveapi.CodeOf(err)
}
