// Package pveum creates and removes what the Proxmox extension needs on the
// Proxmox VE side (#186): a user that cannot log in, two roles, an ACL on
// /vms and one API token per node. It runs pveum, only from the root CLI
// (`smartthings-pc-control proxmox enable`): the daemon never does, since
// it cannot write /etc/pve under ProtectSystem=strict and handing it that
// power would make a compromised daemon cluster root.
//
// Every call is a fixed argv started without a shell; the only values in
// it are the node's name (checked against PVE's own token-name rule) and
// the role names below.
package pveum

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

// The objects on the PVE side.
const (
	// User is the extension's PVE user: no password, so no login; only
	// its tokens are used.
	User = "stpc@pve"
	// RoleAudit sees guests; RolePower also starts and shuts them down.
	RoleAudit = "STPCGuestAudit"
	RolePower = "STPCGuestPower"
	// ACLPath is where both roles are granted (propagating to every guest).
	ACLPath = "/vms"
	// PrivAudit and PrivPower are the only privileges the extension uses.
	PrivAudit = "VM.Audit"
	PrivPower = "VM.PowerMgmt"
	comment   = "SmartThings PC Control (guest status)"
)

// RolePrivs are the privileges of each role.
var RolePrivs = map[string]string{
	RoleAudit: PrivAudit,
	RolePower: PrivAudit + " " + PrivPower,
}

// Runner runs pveum with args and returns its standard output.
type Runner func(ctx context.Context, args ...string) ([]byte, error)

// pveumPaths are where pveum may live; it is never looked up on PATH.
var pveumPaths = []string{"/usr/sbin/pveum", "/usr/bin/pveum"}

// ExecRunner runs the real pveum by absolute path with a fixed
// environment, no shell.
func ExecRunner(ctx context.Context, args ...string) ([]byte, error) {
	path := ""
	for _, p := range pveumPaths {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			path = p
			break
		}
	}
	if path == "" {
		return nil, fmt.Errorf("pveum: %w", exec.ErrNotFound)
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if line, _, _ := strings.Cut(strings.TrimSpace(stderr.String()), "\n"); line != "" {
			err = fmt.Errorf("%w: %s", err, line)
		}
		return stdout.Bytes(), err
	}
	return stdout.Bytes(), nil
}

// tokenNameRe is PVE's rule for a token name (pve-access-control
// PVE::AccessControl's $token_subid_regex).
var tokenNameRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]{0,63}$`)

// nodeNameRe is a host name: what a node may be called.
var nodeNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*$`)

// TokenName is the token name for node: the node's name when PVE accepts
// it as one (it always starts with a letter there), "node-" + it otherwise.
func TokenName(node string) (string, error) {
	if tokenNameRe.MatchString(node) {
		return node, nil
	}
	if alt := "node-" + node; nodeNameRe.MatchString(node) && tokenNameRe.MatchString(alt) {
		return alt, nil
	}
	return "", fmt.Errorf("node name %q cannot name a token", node)
}

// TokenID is the full token id "stpc@pve!<name>".
func TokenID(name string) string { return User + "!" + name }

// Manager runs the pveum steps.
type Manager struct {
	Run Runner
	// Log, when set, gets one line per step.
	Log func(format string, args ...any)
}

func (m Manager) logf(format string, args ...any) {
	if m.Log != nil {
		m.Log(format, args...)
	}
}

// Provisioned is what Provision made.
type Provisioned struct {
	TokenID string
	Secret  string
}

// Provision makes the user, the roles, the user's ACL and a fresh token for
// node with privilege separation, granted RolePower when power and
// RoleAudit otherwise. A token of that name is replaced (its secret is
// shown only at creation). On a failure what this call created is removed
// again, newest first; what was there before is left.
func (m Manager) Provision(ctx context.Context, node string, power bool) (Provisioned, error) {
	name, err := TokenName(node)
	if err != nil {
		return Provisioned{}, err
	}
	var undo [][]string
	rollback := func(cause error) error {
		for i := len(undo) - 1; i >= 0; i-- {
			if _, err := m.Run(ctx, undo[i]...); err != nil {
				m.logf("pveum rollback %s: %v", strings.Join(undo[i], " "), err)
			}
		}
		return cause
	}
	step := func(args []string, back []string) error {
		m.logf("pveum %s", strings.Join(args, " "))
		if _, err := m.Run(ctx, args...); err != nil {
			return fmt.Errorf("pveum %s: %w", args[0]+" "+args[1], err)
		}
		if back != nil {
			undo = append(undo, back)
		}
		return nil
	}

	roles, err := m.listIDs(ctx, "roleid", "role", "list")
	if err != nil {
		return Provisioned{}, err
	}
	for _, role := range []string{RoleAudit, RolePower} {
		if roles[role] {
			// Reset the privileges: nobody widens our role behind our back.
			if err := step([]string{"role", "modify", role, "--privs", RolePrivs[role]}, nil); err != nil {
				return Provisioned{}, rollback(err)
			}
			continue
		}
		if err := step([]string{"role", "add", role, "--privs", RolePrivs[role]}, []string{"role", "delete", role}); err != nil {
			return Provisioned{}, rollback(err)
		}
	}
	users, err := m.listIDs(ctx, "userid", "user", "list")
	if err != nil {
		return Provisioned{}, rollback(err)
	}
	if !users[User] {
		if err := step([]string{"user", "add", User, "--comment", comment}, []string{"user", "delete", User}); err != nil {
			return Provisioned{}, rollback(err)
		}
	}
	// The token can never do more than its user: the user gets RolePower,
	// the token what was asked for.
	if err := step([]string{"acl", "modify", ACLPath, "--users", User, "--roles", RolePower}, nil); err != nil {
		return Provisioned{}, rollback(err)
	}
	tokens, err := m.listIDs(ctx, "tokenid", "user", "token", "list", User)
	if err != nil {
		return Provisioned{}, rollback(err)
	}
	if tokens[name] {
		if err := step([]string{"user", "token", "remove", User, name}, nil); err != nil {
			return Provisioned{}, rollback(err)
		}
	}
	m.logf("pveum user token add %s %s --privsep 1", User, name)
	out, err := m.Run(ctx, "user", "token", "add", User, name, "--privsep", "1", "--comment", comment, "--output-format", "json")
	if err != nil {
		return Provisioned{}, rollback(fmt.Errorf("pveum user token add: %w", err))
	}
	undo = append(undo, []string{"user", "token", "remove", User, name})
	var tok struct {
		FullID string `json:"full-tokenid"`
		Value  string `json:"value"`
	}
	if err := json.Unmarshal(out, &tok); err != nil || tok.Value == "" {
		return Provisioned{}, rollback(fmt.Errorf("pveum user token add: unreadable answer (%v)", err))
	}
	if tok.FullID == "" {
		tok.FullID = TokenID(name)
	}
	if err := step(tokenACL(tok.FullID, power), nil); err != nil {
		return Provisioned{}, rollback(err)
	}
	return Provisioned{TokenID: tok.FullID, Secret: tok.Value}, nil
}

func tokenACL(tokenID string, power bool) []string {
	role := RoleAudit
	if power {
		role = RolePower
	}
	return []string{"acl", "modify", ACLPath, "--tokens", tokenID, "--roles", role}
}

// SetPower grants the token RolePower (power) or only RoleAudit.
func (m Manager) SetPower(ctx context.Context, tokenID string, power bool) error {
	if !strings.HasPrefix(tokenID, User+"!") {
		return fmt.Errorf("token %q is not one this program made", tokenID)
	}
	// Drop the other role first, so the token never holds both.
	other := RolePower
	if power {
		other = RoleAudit
	}
	m.logf("pveum acl delete %s --tokens %s --roles %s", ACLPath, tokenID, other)
	if _, err := m.Run(ctx, "acl", "delete", ACLPath, "--tokens", tokenID, "--roles", other); err != nil {
		m.logf("pveum acl delete: %v (it may not have had it)", err)
	}
	args := tokenACL(tokenID, power)
	m.logf("pveum %s", strings.Join(args, " "))
	_, err := m.Run(ctx, args...)
	return err
}

// Remove deletes the token name (one node's, TokenName) and, when no other
// node's token is left, the user and the roles too (a cluster shares them).
func (m Manager) Remove(ctx context.Context, name string) error {
	if !tokenNameRe.MatchString(name) {
		return fmt.Errorf("token name %q is not one PVE accepts", name)
	}
	tokens, err := m.listIDs(ctx, "tokenid", "user", "token", "list", User)
	if err != nil {
		return err
	}
	var errs []error
	if tokens[name] {
		// Removing the token removes its ACL entries with it.
		m.logf("pveum user token remove %s %s", User, name)
		if _, err := m.Run(ctx, "user", "token", "remove", User, name); err != nil {
			errs = append(errs, fmt.Errorf("pveum user token remove: %w", err))
		}
		delete(tokens, name)
	}
	if len(tokens) > 0 {
		m.logf("pveum: %d other token(s) of %s remain; the user and roles stay", len(tokens), User)
		return errors.Join(errs...)
	}
	for _, args := range [][]string{{"user", "delete", User}, {"role", "delete", RolePower}, {"role", "delete", RoleAudit}} {
		m.logf("pveum %s", strings.Join(args, " "))
		if _, err := m.Run(ctx, args...); err != nil {
			errs = append(errs, fmt.Errorf("pveum %s: %w", strings.Join(args, " "), err))
		}
	}
	return errors.Join(errs...)
}

// listIDs runs a pveum list with --output-format json and returns the
// values of key. A list command that fails because the user does not
// exist (token list of a missing user) is an empty list.
func (m Manager) listIDs(ctx context.Context, key string, args ...string) (map[string]bool, error) {
	out, err := m.Run(ctx, append(args, "--output-format", "json")...)
	if err != nil {
		if args[0] == "user" && args[1] == "token" && strings.Contains(err.Error(), "no such user") {
			return map[string]bool{}, nil
		}
		return nil, fmt.Errorf("pveum %s: %w", strings.Join(args, " "), err)
	}
	var list []map[string]any
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("pveum %s: unreadable answer: %w", strings.Join(args, " "), err)
	}
	ids := map[string]bool{}
	for _, e := range list {
		if v, ok := e[key].(string); ok {
			ids[v] = true
		}
	}
	return ids, nil
}
