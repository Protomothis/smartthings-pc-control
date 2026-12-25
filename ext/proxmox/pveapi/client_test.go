package pveapi

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakePVE is pveproxy for one node "pve" with a VM, a container and a
// template, answering only the token "stpc@pve!pve=s3cret".
type fakePVE struct {
	mu      sync.Mutex
	paths   []string
	auths   []string
	polls   int
	perms   string
	exit    string
	slow    time.Duration
	reason  int
	reasonS string
}

func (f *fakePVE) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.paths = append(f.paths, r.Method+" "+r.URL.EscapedPath())
	f.auths = append(f.auths, r.Header.Get("Authorization"))
	slow, reason, reasonS := f.slow, f.reason, f.reasonS
	f.mu.Unlock()
	if slow > 0 {
		time.Sleep(slow)
	}
	if r.Header.Get("Authorization") != "PVEAPIToken=stpc@pve!pve=s3cret" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if reason != 0 {
		// pveproxy puts its reason in the status line, which net/http
		// cannot write: hijack and write it raw.
		conn, buf, _ := w.(http.Hijacker).Hijack()
		fmt.Fprintf(buf, "HTTP/1.1 %d %s\r\nContent-Type: application/json\r\nContent-Length: 13\r\nConnection: close\r\n\r\n{\"data\":null}", reason, reasonS)
		buf.Flush()
		// The client hangs up first (Connection: close). Closing right after
		// the write can reset the connection on Windows, and the reset
		// overtakes the answer.
		_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		_, _ = io.Copy(io.Discard, conn)
		conn.Close()
		return
	}
	p := strings.TrimPrefix(r.URL.EscapedPath(), "/api2/json")
	w.Header().Set("Content-Type", "application/json")
	switch {
	case p == "/nodes/pve/qemu":
		io.WriteString(w, `{"data":[{"vmid":100,"name":"web","status":"running"},{"vmid":9000,"name":"tmpl","status":"stopped","template":1}]}`)
	case p == "/nodes/pve/lxc":
		io.WriteString(w, `{"data":[{"vmid":"101","name":"dns","status":"stopped","type":"lxc","lock":"backup"}]}`)
	case p == "/nodes/pve/qemu/100/status/shutdown" && r.Method == http.MethodPost:
		io.WriteString(w, `{"data":"UPID:pve:00001234:00ABCDEF:6750A1B2:qmshutdown:100:stpc@pve!pve:"}`)
	case strings.HasPrefix(p, "/nodes/pve/tasks/") && strings.HasSuffix(p, "/status"):
		f.mu.Lock()
		f.polls++
		done := f.polls >= 2
		exit := f.exit
		f.mu.Unlock()
		if !done {
			io.WriteString(w, `{"data":{"status":"running"}}`)
			return
		}
		io.WriteString(w, `{"data":{"status":"stopped","exitstatus":"`+exit+`"}}`)
	case p == "/access/permissions":
		io.WriteString(w, f.perms)
	case p == "/version":
		io.WriteString(w, `{"data":{"version":"9.3.1","release":"9.3"}}`)
	default:
		http.NotFound(w, r)
	}
}

func newFake(t *testing.T) (*fakePVE, *httptest.Server) {
	f := &fakePVE{exit: "OK", perms: `{"data":{"/vms":{"VM.Audit":1,"VM.PowerMgmt":1},"/":{"Sys.Audit":0}}}`}
	srv := httptest.NewTLSServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

// selfSigned is a certificate for 127.0.0.1 that no fake server presents.
func selfSigned(t *testing.T) *x509.Certificate {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "pve"},
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func trustOf(c *x509.Certificate) Trust {
	return func() (*x509.Certificate, error) { return c, nil }
}

func TestGuestsAndTasks(t *testing.T) {
	f, srv := newFake(t)
	c := New(srv.URL+"/api2/json", "stpc@pve!pve", "s3cret", trustOf(srv.Certificate()))
	ctx := context.Background()

	gs, err := c.Guests(ctx, "pve")
	if err != nil {
		t.Fatal(err)
	}
	want := []Guest{
		{VMID: 100, Name: "web", Kind: KindVM, Status: "running"},
		{VMID: 9000, Name: "tmpl", Kind: KindVM, Status: "stopped", Template: true},
		{VMID: 101, Name: "dns", Kind: KindCT, Status: "stopped", Lock: "backup"},
	}
	if len(gs) != len(want) {
		t.Fatalf("guests = %+v", gs)
	}
	for i := range want {
		if gs[i] != want[i] {
			t.Errorf("guest %d = %+v, want %+v", i, gs[i], want[i])
		}
	}

	upid, err := c.Shutdown(ctx, "pve", KindVM, 100)
	if err != nil || !strings.HasPrefix(upid, "UPID:pve:") {
		t.Fatalf("shutdown = %q, %v", upid, err)
	}
	if err := c.WaitTask(ctx, "pve", upid); err != nil {
		t.Errorf("task: %v", err)
	}
	f.mu.Lock()
	f.polls, f.exit = 0, "VM quit/powerdown failed"
	f.mu.Unlock()
	if err := c.WaitTask(ctx, "pve", upid); CodeOf(err) != CodeTaskFailed || !strings.Contains(err.Error(), "powerdown failed") {
		t.Errorf("failed task: %v", err)
	}
	// The UPID's colons and the "!" stay escaped in the path.
	f.mu.Lock()
	var sawTask bool
	for _, p := range f.paths {
		if strings.Contains(p, "/tasks/UPID:pve:00001234") && strings.Contains(p, "stpc@pve%21pve") {
			sawTask = true
		}
	}
	for _, a := range f.auths {
		if a != "PVEAPIToken=stpc@pve!pve=s3cret" {
			t.Errorf("Authorization %q", a)
		}
	}
	f.mu.Unlock()
	if !sawTask {
		t.Errorf("task path not escaped: %v", f.paths)
	}
	if _, err := c.Start(ctx, "pve", "bogus", 100); CodeOf(err) != CodeBadResponse {
		t.Errorf("start of a bogus kind: %v", err)
	}

	perms, err := c.Permissions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !perms.Has("/vms/100", "VM.PowerMgmt") || perms.Has("/", "Sys.Audit") || perms.Has("/storage", "VM.Audit") {
		t.Errorf("permissions = %v", perms)
	}
	if p := perms.Privileges(); len(p) != 2 {
		t.Errorf("privileges = %v (a 0 is not granted)", p)
	}
	if v, err := c.Version(ctx); err != nil || v != "9.3.1" {
		t.Errorf("version = %q, %v", v, err)
	}
}

// Every way a call fails has its code: the page and the bot name the fix
// by it.
func TestErrorCodes(t *testing.T) {
	f, srv := newFake(t)
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := "https://" + ln.Addr().String() + "/api2/json"
	ln.Close()
	ctx := context.Background()

	cases := []struct {
		name   string
		client *Client
		setup  func()
		want   string
	}{
		{"wrong secret", New(srv.URL+"/api2/json", "stpc@pve!pve", "nope", trustOf(srv.Certificate())), nil, CodeUnauthorized},
		{"no privilege", New(srv.URL+"/api2/json", "stpc@pve!pve", "s3cret", trustOf(srv.Certificate())), func() {
			f.reason, f.reasonS = http.StatusForbidden, "Permission check failed (/vms/100, VM.PowerMgmt)"
		}, CodeForbidden},
		{"API refusal", New(srv.URL+"/api2/json", "stpc@pve!pve", "s3cret", trustOf(srv.Certificate())), func() {
			f.reason, f.reasonS = http.StatusInternalServerError, "VM 100 already running"
		}, CodeAPI},
		{"refused", New(closed, "stpc@pve!pve", "s3cret", trustOf(srv.Certificate())), nil, CodeUnreachable},
		{"another certificate", New(srv.URL+"/api2/json", "stpc@pve!pve", "s3cret", trustOf(selfSigned(t))), nil, CodeCertChanged},
		{"no certificate", New(srv.URL+"/api2/json", "stpc@pve!pve", "s3cret", func() (*x509.Certificate, error) {
			return nil, os.ErrNotExist
		}), nil, CodeNoCert},
		{"slow", func() *Client {
			c := New(srv.URL+"/api2/json", "stpc@pve!pve", "s3cret", trustOf(srv.Certificate()))
			c.http.Timeout = 50 * time.Millisecond
			return c
		}(), func() { f.slow = 300 * time.Millisecond }, CodeUnreachable},
	}
	for _, c := range cases {
		f.mu.Lock()
		f.reason, f.reasonS, f.slow = 0, "", 0
		f.mu.Unlock()
		if c.setup != nil {
			f.mu.Lock()
			c.setup()
			f.mu.Unlock()
		}
		_, err := c.client.Version(ctx)
		if got := CodeOf(err); got != c.want {
			t.Errorf("%s: code %q (%v), want %q", c.name, got, err, c.want)
		}
		var e *Error
		if c.name == "API refusal" && (!errors.As(err, &e) || e.Msg != "VM 100 already running") {
			t.Errorf("API refusal reason = %v", err)
		}
	}
}

// The certificate comes from the PEM file the extension reads
// (pveproxy-ssl.pem, pve-ssl.pem), and the pinned copy round-trips.
func TestLeafFromFile(t *testing.T) {
	_, srv := newFake(t)
	dir := t.TempDir()
	p := filepath.Join(dir, "pve-ssl.pem")
	// A key block first, as a combined PEM may have.
	text := "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n" + EncodePEM(srv.Certificate())
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	leaf, err := LeafFromFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if Fingerprint(leaf) != Fingerprint(srv.Certificate()) || len(Fingerprint(leaf)) != 64 {
		t.Errorf("fingerprint %s", Fingerprint(leaf))
	}
	c := New(srv.URL+"/api2/json", "stpc@pve!pve", "s3cret", func() (*x509.Certificate, error) { return LeafFromFile(p) })
	if _, err := c.Version(context.Background()); err != nil {
		t.Errorf("trusting the file: %v", err)
	}
	if _, err := LeafFromPEM([]byte("nothing")); err == nil {
		t.Error("no certificate parsed from nothing")
	}
}

// An ACME certificate names the node's public name, not 127.0.0.1: the
// name checked is then the one it carries (the leaf itself is still the
// only trust anchor).
func TestServerName(t *testing.T) {
	acme := &x509.Certificate{DNSNames: []string{"pve.example.org"}}
	self := &x509.Certificate{IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, DNSNames: []string{"pve"}}
	if got := serverName(acme, "127.0.0.1"); got != "pve.example.org" {
		t.Errorf("ACME: %q", got)
	}
	if got := serverName(self, "127.0.0.1"); got != "127.0.0.1" {
		t.Errorf("pve-ssl.pem: %q", got)
	}
}
