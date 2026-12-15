// Package pveapi is the small part of the Proxmox VE API the Proxmox
// extension uses (#186, docs/design/linux-agent.md §7): the guests of this
// node, start and shutdown with their task, the token's own permissions and
// the version. It talks to pveproxy on this machine
// (https://127.0.0.1:8006/api2/json) with an API token
// ("Authorization: PVEAPIToken=<id>=<secret>").
//
// TLS is verified, never skipped: the certificate pveproxy must present is
// the leaf the caller hands in (Trust), read from
// /etc/pve/local/pveproxy-ssl.pem or pve-ssl.pem, or the copy pinned in the
// extension's configuration. It is the only trust anchor, so a self-signed
// or ACME certificate both work and anything else is cert_changed.
package pveapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// DefaultURL is pveproxy on this machine.
const DefaultURL = "https://127.0.0.1:8006/api2/json"

// Error codes; the extension shows them and says how to fix each.
const (
	// CodeUnauthorized: the token is unknown, expired or its secret wrong (401).
	CodeUnauthorized = "unauthorized"
	// CodeForbidden: the token lacks the privilege (403).
	CodeForbidden = "forbidden"
	// CodeUnreachable: pveproxy does not answer (refused, timed out).
	CodeUnreachable = "api_unreachable"
	// CodeCertChanged: pveproxy presented another certificate than the
	// trusted one (a renewal, or something else answering on 8006).
	CodeCertChanged = "cert_changed"
	// CodeNoCert: no certificate to trust (no readable file, no pin).
	CodeNoCert = "cert_unknown"
	// CodeAPI: the API refused the request (5xx with its reason).
	CodeAPI = "api_error"
	// CodeBadResponse: an answer that does not parse.
	CodeBadResponse = "bad_response"
	// CodeTaskFailed: the task ran and ended with an error.
	CodeTaskFailed = "task_failed"
)

const (
	requestTimeout = 10 * time.Second
	dialTimeout    = 5 * time.Second
	maxBody        = 4 << 20
	taskPoll       = time.Second
)

// Error is a failed call.
type Error struct {
	Code   string
	Status int    // HTTP status, 0 before one
	Msg    string // pveproxy's reason or the transport error
}

func (e *Error) Error() string {
	if e.Msg == "" {
		return e.Code
	}
	return e.Code + ": " + e.Msg
}

// CodeOf is err's code, "" for nil, CodeUnreachable for any other error.
func CodeOf(err error) string {
	if err == nil {
		return ""
	}
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return CodeUnreachable
}

// Trust returns the certificate pveproxy must present; it is called for
// every new connection, so a renewed file is picked up at once.
type Trust func() (*x509.Certificate, error)

// Client is one API token against one pveproxy.
type Client struct {
	base string
	auth string
	http *http.Client
}

// New is a client of base (DefaultURL) for the token tokenID
// ("user@realm!name") with its secret, trusting what trust returns.
func New(base, tokenID, secret string, trust Trust) *Client {
	tr := &http.Transport{
		Proxy:               nil, // loopback: never through a proxy from the environment
		DialTLSContext:      dialTLS(trust),
		MaxIdleConns:        2,
		IdleConnTimeout:     30 * time.Second,
		TLSHandshakeTimeout: dialTimeout,
	}
	return &Client{
		base: strings.TrimRight(base, "/"),
		auth: "PVEAPIToken=" + tokenID + "=" + secret,
		http: &http.Client{Transport: tr, Timeout: requestTimeout},
	}
}

// errCertChanged is VerifyConnection's refusal of another leaf.
var errCertChanged = errors.New("pveproxy presented another certificate")

// dialTLS opens a TLS connection that trusts only the leaf trust returns:
// it is the one root of the pool, the name checked is one the leaf
// carries, and the presented leaf must be byte for byte the same.
func dialTLS(trust Trust) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		leaf, err := trust()
		if err != nil {
			return nil, &Error{Code: CodeNoCert, Msg: err.Error()}
		}
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		pool := x509.NewCertPool()
		pool.AddCert(leaf)
		cfg := &tls.Config{
			RootCAs:    pool,
			ServerName: serverName(leaf, host),
			MinVersion: tls.VersionTLS12,
			VerifyConnection: func(cs tls.ConnectionState) error {
				if len(cs.PeerCertificates) == 0 || !bytes.Equal(cs.PeerCertificates[0].Raw, leaf.Raw) {
					return errCertChanged
				}
				return nil
			},
		}
		raw, err := (&net.Dialer{Timeout: dialTimeout}).DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		conn := tls.Client(raw, cfg)
		if err := conn.HandshakeContext(ctx); err != nil {
			raw.Close()
			return nil, err
		}
		return conn, nil
	}
}

// serverName is the name the leaf is checked against: host when the leaf
// carries it (pve-ssl.pem lists 127.0.0.1), else its first DNS name (an
// ACME certificate for the node's public name, served on loopback too).
func serverName(leaf *x509.Certificate, host string) string {
	if ip := net.ParseIP(host); ip != nil {
		for _, a := range leaf.IPAddresses {
			if a.Equal(ip) {
				return host
			}
		}
	} else if leaf.VerifyHostname(host) == nil {
		return host
	}
	if len(leaf.DNSNames) > 0 {
		return leaf.DNSNames[0]
	}
	return host
}

// classify turns a transport error into an *Error.
func classify(err error) error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	var cv *tls.CertificateVerificationError
	if errors.Is(err, errCertChanged) || errors.As(err, &cv) {
		return &Error{Code: CodeCertChanged, Msg: err.Error()}
	}
	return &Error{Code: CodeUnreachable, Msg: err.Error()}
}

// do runs one request and decodes "data" into out (nil: ignored).
func (c *Client) do(ctx context.Context, method, path string, out any) error {
	var body io.Reader
	if method == http.MethodPost {
		body = strings.NewReader("")
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return &Error{Code: CodeBadResponse, Msg: err.Error()}
	}
	req.Header.Set("Authorization", c.auth)
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return classify(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return classify(err)
	}
	if resp.StatusCode != http.StatusOK {
		// pveproxy puts its reason in the status line.
		reason := strings.TrimSpace(strings.TrimPrefix(resp.Status, strconv.Itoa(resp.StatusCode)))
		code := CodeAPI
		switch resp.StatusCode {
		case http.StatusUnauthorized:
			code = CodeUnauthorized
		case http.StatusForbidden:
			code = CodeForbidden
		}
		return &Error{Code: code, Status: resp.StatusCode, Msg: reason}
	}
	if out == nil {
		return nil
	}
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return &Error{Code: CodeBadResponse, Status: resp.StatusCode, Msg: err.Error()}
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return &Error{Code: CodeBadResponse, Status: resp.StatusCode, Msg: err.Error()}
	}
	return nil
}

// Guest kinds.
const (
	KindVM = "qemu"
	KindCT = "lxc"
)

// Guest is a VM or a container of this node.
type Guest struct {
	VMID     int
	Name     string
	Kind     string // KindVM or KindCT
	Status   string // running, stopped, paused…
	Template bool
	// Lock is set while a backup, migration or snapshot holds it.
	Lock string
}

// Running reports whether the guest runs.
func (g Guest) Running() bool { return g.Status == "running" }

// flex is a JSON value the API sends as a number in one list and a string
// in another (vmid and template of the container list).
type flex string

func (f *flex) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*f = flex(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err == nil {
		*f = flex(n.String())
		return nil
	}
	var v bool
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*f = flex(map[bool]string{true: "1", false: "0"}[v])
	return nil
}

type guestJSON struct {
	VMID     flex   `json:"vmid"`
	Name     string `json:"name"`
	Status   string `json:"status"`
	Template flex   `json:"template"`
	Lock     string `json:"lock"`
}

// Guests lists the VMs and containers of node (templates included; the
// caller leaves them out of its counts).
func (c *Client) Guests(ctx context.Context, node string) ([]Guest, error) {
	var out []Guest
	for _, kind := range []string{KindVM, KindCT} {
		var list []guestJSON
		if err := c.do(ctx, http.MethodGet, "/nodes/"+url.PathEscape(node)+"/"+kind, &list); err != nil {
			return nil, err
		}
		for _, g := range list {
			id, err := strconv.Atoi(string(g.VMID))
			if err != nil {
				return nil, &Error{Code: CodeBadResponse, Msg: "vmid " + strconv.Quote(string(g.VMID))}
			}
			out = append(out, Guest{VMID: id, Name: g.Name, Kind: kind, Status: g.Status, Template: g.Template == "1", Lock: g.Lock})
		}
	}
	return out, nil
}

func (c *Client) power(ctx context.Context, node, kind string, vmid int, verb string) (string, error) {
	if kind != KindVM && kind != KindCT {
		return "", &Error{Code: CodeBadResponse, Msg: "kind " + strconv.Quote(kind)}
	}
	var upid string
	err := c.do(ctx, http.MethodPost, fmt.Sprintf("/nodes/%s/%s/%d/status/%s", url.PathEscape(node), kind, vmid, verb), &upid)
	return upid, err
}

// Start starts a guest and returns its task id (UPID).
func (c *Client) Start(ctx context.Context, node, kind string, vmid int) (string, error) {
	return c.power(ctx, node, kind, vmid, "start")
}

// Shutdown asks a guest to shut down (ACPI or the container's init: never
// a hard stop) and returns its task id.
func (c *Client) Shutdown(ctx context.Context, node, kind string, vmid int) (string, error) {
	return c.power(ctx, node, kind, vmid, "shutdown")
}

// WaitTask follows a task until it ends: nil when it ended OK (or with
// warnings), a CodeTaskFailed error with its exit status otherwise.
func (c *Client) WaitTask(ctx context.Context, node, upid string) error {
	t := time.NewTicker(taskPoll)
	defer t.Stop()
	for {
		var st struct {
			Status     string `json:"status"`
			ExitStatus string `json:"exitstatus"`
		}
		if err := c.do(ctx, http.MethodGet, "/nodes/"+url.PathEscape(node)+"/tasks/"+url.PathEscape(upid)+"/status", &st); err != nil {
			return err
		}
		if st.Status == "stopped" {
			if st.ExitStatus == "OK" || strings.HasPrefix(st.ExitStatus, "WARNINGS") {
				return nil
			}
			return &Error{Code: CodeTaskFailed, Msg: st.ExitStatus}
		}
		select {
		case <-ctx.Done():
			return &Error{Code: CodeUnreachable, Msg: "task still running: " + ctx.Err().Error()}
		case <-t.C:
		}
	}
}

// Permissions are the token's effective privileges by ACL path
// ("/vms" → {"VM.Audit", …}), only the granted ones.
type Permissions map[string]map[string]bool

// Has reports whether priv is granted on path or on a parent of it
// ("/vms/101" looks at "/vms/101", "/vms" and "/").
func (p Permissions) Has(path, priv string) bool {
	for {
		if p[path][priv] {
			return true
		}
		if path == "/" || path == "" {
			return false
		}
		i := strings.LastIndex(path, "/")
		path = path[:i]
		if path == "" {
			path = "/"
		}
	}
}

// Privileges is every granted privilege on any path.
func (p Permissions) Privileges() map[string]bool {
	out := map[string]bool{}
	for _, privs := range p {
		for k := range privs {
			out[k] = true
		}
	}
	return out
}

// Permissions asks for the token's own effective privileges.
func (c *Client) Permissions(ctx context.Context) (Permissions, error) {
	var raw map[string]map[string]json.RawMessage
	if err := c.do(ctx, http.MethodGet, "/access/permissions", &raw); err != nil {
		return nil, err
	}
	out := Permissions{}
	for path, privs := range raw {
		for priv, v := range privs {
			s := strings.TrimSpace(string(v))
			if s == "0" || s == "false" || s == "null" || s == `"0"` {
				continue
			}
			if out[path] == nil {
				out[path] = map[string]bool{}
			}
			out[path][priv] = true
		}
	}
	return out, nil
}

// Version is pveproxy's version ("9.3.1").
func (c *Client) Version(ctx context.Context) (string, error) {
	var v struct {
		Version string `json:"version"`
	}
	err := c.do(ctx, http.MethodGet, "/version", &v)
	return v.Version, err
}

// ---- certificates -------------------------------------------------------------

// LeafFromFile is the first certificate in a PEM file.
func LeafFromFile(path string) (*x509.Certificate, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return LeafFromPEM(b)
}

// LeafFromPEM is the first certificate in PEM text.
func LeafFromPEM(b []byte) (*x509.Certificate, error) {
	for {
		var blk *pem.Block
		blk, b = pem.Decode(b)
		if blk == nil {
			return nil, errors.New("no certificate in the PEM text")
		}
		if blk.Type == "CERTIFICATE" {
			return x509.ParseCertificate(blk.Bytes)
		}
	}
}

// Fingerprint is the SHA-256 of the certificate, lower-case hex.
func Fingerprint(c *x509.Certificate) string {
	sum := sha256.Sum256(c.Raw)
	return hex.EncodeToString(sum[:])
}

// EncodePEM is the certificate as PEM text.
func EncodePEM(c *x509.Certificate) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw}))
}
