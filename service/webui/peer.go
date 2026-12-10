package webui

// Who is on the other end of a loopback connection (#131). A TCP
// connection between two sockets of this machine shows up twice in the
// IPv4 TCP table: once for the server socket (local = the WebUI port) and
// once for the client socket, whose row carries the client's PID. While a
// request is being served that connection is open, so its client port
// cannot belong to anybody else; the row found for it names the process
// that sent the request. From the PID the service (LocalSystem) can open
// the process and its token and read who runs it, in which session, from
// which exe.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
)

// tcpRow is one MIB_TCPROW_OWNER_PID, decoded.
type tcpRow struct {
	State  uint32
	Local  netip.AddrPort
	Remote netip.AddrPort
	PID    uint32
}

// mibTCPStateEstab is MIB_TCP_STATE_ESTAB.
const mibTCPStateEstab = 5

// tcpRowSize is sizeof(MIB_TCPROW_OWNER_PID): six DWORDs.
const tcpRowSize = 24

// parseTCPTable decodes MIB_TCPTABLE_OWNER_PID: a DWORD count, then the
// rows. Addresses are in network order as stored; a port is the first two
// bytes of its DWORD, big-endian.
func parseTCPTable(buf []byte) ([]tcpRow, error) {
	if len(buf) < 4 {
		return nil, errors.New("TCP table: short buffer")
	}
	n := binary.LittleEndian.Uint32(buf)
	if uint64(len(buf)-4) < uint64(n)*tcpRowSize {
		return nil, fmt.Errorf("TCP table: %d rows do not fit %d bytes", n, len(buf))
	}
	rows := make([]tcpRow, 0, n)
	for i := range n {
		b := buf[4+i*tcpRowSize:]
		rows = append(rows, tcpRow{
			State:  binary.LittleEndian.Uint32(b[0:]),
			Local:  netip.AddrPortFrom(netip.AddrFrom4([4]byte(b[4:8])), binary.BigEndian.Uint16(b[8:10])),
			Remote: netip.AddrPortFrom(netip.AddrFrom4([4]byte(b[12:16])), binary.BigEndian.Uint16(b[16:18])),
			PID:    binary.LittleEndian.Uint32(b[20:]),
		})
	}
	return rows, nil
}

// errNoPeerRow means no open connection matches the request's endpoints.
var errNoPeerRow = errors.New("no TCP connection matches the request")

// ownerPIDFor finds the client socket of the connection client → server:
// the established row whose local end is the client and whose remote end
// is the server. Exactly one may match; two would mean the table is not
// what this code believes, and nobody is trusted then.
func ownerPIDFor(rows []tcpRow, client, server netip.AddrPort) (uint32, error) {
	var pid uint32
	found := 0
	for _, r := range rows {
		if r.State == mibTCPStateEstab && r.Local == client && r.Remote == server {
			pid = r.PID
			found++
		}
	}
	switch found {
	case 0:
		return 0, errNoPeerRow
	case 1:
		return pid, nil
	}
	return 0, fmt.Errorf("%d TCP connections match %s → %s", found, client, server)
}

// peerProcess is what the service learns about the process behind a PID.
type peerProcess struct {
	PID       uint32
	SessionID uint32
	// UserSID is the token's user.
	UserSID string
	// SessionUserSID is the user logged on to SessionID (WTSQueryUserToken),
	// "" when nobody is or it cannot be read.
	SessionUserSID string
	// Interactive: the token holds INTERACTIVE (S-1-5-4), i.e. it comes
	// from a console or remote desktop logon, not a service, batch or
	// network one.
	Interactive bool
	// Admin: the user is a member of BUILTIN\Administrators, however it
	// shows (peeradmin.go): enabled in the token (elevated), deny-only (the
	// UAC-filtered token), enabled in the linked token, or the user's SID —
	// or a group of the token — in the local group (#168).
	Admin bool
	// AdminVia is the check that found it, AdminDetail what the checks saw
	// along the way; both for the log.
	AdminVia    string
	AdminDetail string
	// Image is the full path of the process's exe.
	Image string
}
