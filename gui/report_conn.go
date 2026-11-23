package gui

// The problem report's "SmartThings 연결" section (#180): what the hub's
// search and commands need from this PC, so a "the device won't connect"
// report says why without guessing from log lines. The addresses in it are
// masked like the logs (NewReport); whether this PC's address was a private
// one is worked out before that.

import (
	"fmt"
	"net/netip"
	"strings"
)

// maskHub is h with its addresses masked by m, and each responder
// adapter's Public set from the address before it is masked.
func maskHub(h STHub, m *Masker) STHub {
	h.IP = m.Line(h.IP)
	if h.SSDP.LastSearch != nil {
		ls := *h.SSDP.LastSearch
		ls.IP = m.Line(ls.IP)
		h.SSDP.LastSearch = &ls
	}
	ifaces := make([]STSSDPInterface, len(h.SSDP.Interfaces))
	for i, f := range h.SSDP.Interfaces {
		f.Public = !privateAddr(f.IP)
		f.Name, f.IP = m.Line(f.Name), m.Line(f.IP)
		ifaces[i] = f
	}
	h.SSDP.Interfaces = ifaces
	// The WoL adapters are not in the report; drop them rather than mask.
	h.WoL = STWoLInfo{}
	return h
}

// privateAddr reports whether s is an address a home router hands out
// (RFC 1918, link-local, the 100.64/10 shared space); what does not parse
// counts as private, so it never raises the public-address hint.
func privateAddr(s string) bool {
	a, err := netip.ParseAddr(s)
	if err != nil {
		return true
	}
	return a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsLoopback() || cgnat.Contains(a)
}

// ConnRows is the SmartThings section's table; nil when the app has not
// read the hub state yet.
func (r Report) ConnRows() []ReportRow {
	l, st := r.State.Lang, r.State
	if !st.HubSet {
		return nil
	}
	h := st.Hub
	yesNo := func(ok bool) string {
		if ok {
			return T(l, "ui.report.conn.yes")
		}
		return T(l, "ui.report.conn.no")
	}

	ssdp := T(l, "home.off")
	if h.SSDP.Running {
		ssdp = T(l, "home.on")
		for _, f := range h.SSDP.Interfaces {
			kind := T(l, "ui.report.conn.private")
			if f.Public {
				kind = T(l, "ui.report.conn.public")
			}
			ssdp += " · " + fmt.Sprintf("%s %s (%s)", f.Name, f.IP, kind)
		}
	}

	fw := fmt.Sprintf("UDP 1900 %s", yesNo(h.SSDP.FirewallRule))
	if h.CommandPort != nil && h.CommandPort.Checked {
		fw += fmt.Sprintf(" · TCP %d %s", h.CommandPort.Port, yesNo(h.CommandPort.FirewallRule))
	}

	now := r.Created
	search := T(l, "ui.report.conn.never")
	if ls := h.SSDP.LastSearch; ls != nil && ls.At != "" {
		search = RelativeTime(l, ls.At, now)
		if ls.IP != "" {
			search += " · " + ls.IP
		}
	}

	hub := T(l, "ui.report.conn.never")
	if h.LastSeen != "" {
		hub = RelativeTime(l, h.LastSeen, now)
		if h.IP != "" {
			hub += " · " + h.IP
		}
		if h.DriverVersion != "" {
			hub += " · " + fmt.Sprintf(T(l, "ui.report.hub.driver"), h.DriverVersion)
		}
	}

	rows := []ReportRow{
		{T(l, "ui.report.conn.ssdp"), ssdp},
		{T(l, "ui.report.conn.firewall"), fw},
		{T(l, "ui.report.conn.search"), search},
		{T(l, "ui.report.conn.hub"), hub},
	}
	if st.ConfigSet {
		allowed := T(l, "ui.report.conn.allowed.any")
		if n := len(st.Config.SmartThings.AllowedHubs); n > 0 {
			allowed = fmt.Sprintf(T(l, "ui.report.conn.allowed.n"), n)
		}
		rows = append(rows, ReportRow{T(l, "ui.report.conn.allowed"), allowed})
	}
	return append(rows, ReportRow{T(l, "ui.report.conn.profile"), r.profilesText()})
}

// profilesText is "이더넷: 공용 · Wi-Fi: 개인", or "읽을 수 없음".
func (r Report) profilesText() string {
	l := r.State.Lang
	nets := r.State.System.Networks
	if len(nets) == 0 {
		return T(l, "ui.report.unknown")
	}
	parts := make([]string, 0, len(nets))
	for _, n := range nets {
		parts = append(parts, n.Alias+": "+profileName(l, n.Category))
	}
	return strings.Join(parts, " · ")
}

// profileName is a network category in the report's language.
func profileName(l Lang, cat string) string {
	switch strings.ToLower(cat) {
	case "public":
		return T(l, "ui.report.conn.profile.public")
	case "private":
		return T(l, "ui.report.conn.profile.private")
	case "domainauthenticated":
		return T(l, "ui.report.conn.profile.domain")
	}
	return cat
}

// ConnHints is the lines under the table that name a likely cause: an
// address that is not private (the PC is not behind the hub's router), a
// network Windows calls Public, a missing firewall rule, a responder that
// is off.
func (r Report) ConnHints() []string {
	l, st := r.State.Lang, r.State
	if !st.HubSet {
		return nil
	}
	h := st.Hub
	var out []string
	if !h.SSDP.Running {
		out = append(out, T(l, "ui.report.conn.hint.off"))
	}
	for _, f := range h.SSDP.Interfaces {
		if f.Public {
			out = append(out, fmt.Sprintf(T(l, "ui.report.conn.hint.public"), f.Name))
			break
		}
	}
	for _, n := range st.System.Networks {
		if strings.EqualFold(n.Category, "public") && r.answersOn(n.Alias) {
			out = append(out, fmt.Sprintf(T(l, "ui.report.conn.hint.profile"), n.Alias))
			break
		}
	}
	if !h.SSDP.FirewallRule || (h.CommandPort != nil && h.CommandPort.Checked && !h.CommandPort.FirewallRule) {
		out = append(out, T(l, "ui.report.conn.hint.firewall"))
	}
	return out
}

// answersOn reports whether the responder answers on the adapter named
// alias, or nothing is known of its adapters (an older service).
func (r Report) answersOn(alias string) bool {
	ifs := r.State.Hub.SSDP.Interfaces
	if len(ifs) == 0 {
		return true
	}
	for _, f := range ifs {
		if strings.EqualFold(f.Name, alias) {
			return true
		}
	}
	return false
}

// connSection is the section's body (the table and the hints), "" when
// there is nothing to show.
func (r Report) connSection() string {
	rows := r.ConnRows()
	if rows == nil {
		return ""
	}
	s := table(r.State.Lang, rows)
	for _, h := range r.ConnHints() {
		s += "\n> " + h + "\n"
	}
	return s
}
