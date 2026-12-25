package proxmox

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Protomothis/smartthings-pc-control/ext/proxmox/pveapi"
	"github.com/Protomothis/smartthings-pc-control/ext/proxmox/pveum"
)

const testSecret = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"

// fakeNode is a Proxmox VE node "pve": the files Detect reads, pveproxy
// (TLS, its certificate in /etc/pve/local/pve-ssl.pem) and pveum. Tokens
// get the privileges the roles pveum granted them.
type fakeNode struct {
	t    *testing.T
	root string
	srv  *httptest.Server

	mu      sync.Mutex
	tokens  map[string]string          // id → secret
	privs   map[string]map[string]bool // id → privileges on /vms
	qemu    string
	lxc     string
	pveum   []string
	actions []string
	down    bool
}

func newNode(t *testing.T) *fakeNode {
	n := &fakeNode{
		t:      t,
		tokens: map[string]string{},
		privs:  map[string]map[string]bool{},
		qemu:   `[{"vmid":100,"name":"web","status":"running"},{"vmid":102,"name":"db","status":"stopped"},{"vmid":9000,"name":"tmpl","status":"stopped","template":1}]`,
		lxc:    `[{"vmid":"101","name":"dns","status":"running"}]`,
	}
	n.srv = httptest.NewTLSServer(n)
	t.Cleanup(n.srv.Close)
	n.root = fakeRoot(t, dpkgPVE, mountFuse, "nodes/pve")
	p := filepath.Join(n.root, "etc/pve/local/pve-ssl.pem")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(pveapi.EncodePEM(n.srv.Certificate())), 0o644); err != nil {
		t.Fatal(err)
	}
	return n
}

// grant gives a token made in the PVE UI.
func (n *fakeNode) grant(id, secret string, privs ...string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.tokens[id] = secret
	n.privs[id] = map[string]bool{}
	for _, p := range privs {
		n.privs[id][p] = true
	}
}

func (n *fakeNode) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.down {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	auth := strings.TrimPrefix(r.Header.Get("Authorization"), "PVEAPIToken=")
	id, secret, _ := strings.Cut(auth, "=")
	if s, ok := n.tokens[id]; !ok || s != secret {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	p := strings.TrimPrefix(r.URL.Path, "/api2/json")
	w.Header().Set("Content-Type", "application/json")
	switch {
	case p == "/nodes/pve/qemu":
		fmt.Fprintf(w, `{"data":%s}`, n.qemu)
	case p == "/nodes/pve/lxc":
		fmt.Fprintf(w, `{"data":%s}`, n.lxc)
	case strings.HasSuffix(p, "/status/start") || strings.HasSuffix(p, "/status/shutdown"):
		if !n.privs[id][pveum.PrivPower] {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		n.actions = append(n.actions, p)
		io.WriteString(w, `{"data":"UPID:pve:1:2:3:qmstart:100:x:"}`)
	case strings.Contains(p, "/tasks/"):
		io.WriteString(w, `{"data":{"status":"stopped","exitstatus":"OK"}}`)
	case p == "/access/permissions":
		privs := map[string]int{}
		for k := range n.privs[id] {
			privs[k] = 1
		}
		b, _ := json.Marshal(map[string]any{"data": map[string]any{"/vms": privs}})
		w.Write(b)
	case p == "/version":
		io.WriteString(w, `{"data":{"version":"9.3.1"}}`)
	default:
		http.NotFound(w, r)
	}
}

// runPveum is pveum: it answers the lists, makes tokens and grants roles.
func (n *fakeNode) runPveum(_ context.Context, args ...string) ([]byte, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	line := strings.Join(args, " ")
	n.pveum = append(n.pveum, line)
	switch {
	case strings.HasPrefix(line, "role list"), strings.HasPrefix(line, "user list"):
		return []byte("[]"), nil
	case strings.HasPrefix(line, "user token list"):
		var list []map[string]string
		for id := range n.tokens {
			if name, ok := strings.CutPrefix(id, pveum.User+"!"); ok {
				list = append(list, map[string]string{"tokenid": name})
			}
		}
		b, _ := json.Marshal(list)
		return b, nil
	case strings.HasPrefix(line, "user token add"):
		id := pveum.TokenID(args[4])
		n.tokens[id] = testSecret
		n.privs[id] = map[string]bool{}
		return []byte(`{"full-tokenid":"` + id + `","value":"` + testSecret + `"}`), nil
	case strings.HasPrefix(line, "user token remove"):
		delete(n.tokens, pveum.TokenID(args[4]))
		return nil, nil
	case strings.HasPrefix(line, "acl modify /vms --tokens"):
		privs := map[string]bool{}
		for _, p := range strings.Fields(pveum.RolePrivs[args[6]]) {
			privs[p] = true
		}
		n.privs[args[4]] = privs
		return nil, nil
	}
	return nil, nil
}

// newTestExt is the extension on n with its settings in a temporary
// folder, a fixed clock and the given root rights.
func newTestExt(t *testing.T, n *fakeNode, root bool) *Ext {
	t.Helper()
	e := New(Options{ConfigDir: t.TempDir()})
	e.root = n.root
	e.isRoot = func() bool { return root }
	e.pveum = n.runPveum
	e.logf = func(format string, args ...any) { t.Logf("log: "+format, args...) }
	// An action's follow-up polls and logs after act returned: it must end
	// before the test does, and before the node and the folders go away.
	t.Cleanup(e.follows.Wait)
	e.newAPI = func(cfg Config) api {
		return pveapi.New(n.srv.URL+"/api2/json", cfg.TokenID, cfg.TokenSecret, e.trust(cfg))
	}
	clock := time.Date(2026, 12, 15, 10, 0, 0, 0, time.Local)
	e.now = func() time.Time { return clock }
	return e
}

// advance moves e's clock.
func advance(e *Ext, d time.Duration) {
	now := e.now().Add(d)
	e.now = func() time.Time { return now }
}
