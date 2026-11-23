package gui

import (
	"strings"
	"testing"
)

// The SmartThings section names the likely cause: a PC whose responder
// answers on a public address (plugged in past the router), a Public
// network, a missing firewall rule — with every address masked (#180).
func TestReportConnPublicAddress(t *testing.T) {
	st := sampleReportState(LangKo)
	st.Hub = STHub{
		SSDP: STSSDPState{
			Running: true, FirewallRule: true,
			Interfaces: []STSSDPInterface{{Name: "이더넷", IP: "121.130.4.5"}},
		},
		CommandPort: &STCommandPort{Port: 5001, FirewallRule: true, Checked: true},
	}
	st.System.Networks = []NetProfile{{Alias: "이더넷", Category: "Public"}}
	m := NewMasker(ReportMaskInput(st.Config, st.System))
	r := NewReport(st, "기기 연결이 안 돼요", ReportIncludeAll, reportTime, m)

	got := map[string]string{}
	for _, row := range r.ConnRows() {
		got[row.Name] = row.Value
	}
	for k, v := range map[string]string{
		"검색 응답":     "켜짐 · 이더넷 <public-ip> (공인 주소)",
		"방화벽 규칙":    "UDP 1900 있음 · TCP 5001 있음",
		"마지막 검색 요청": "서비스 시작 뒤 없음",
		"허브 마지막 연결": "서비스 시작 뒤 없음",
		"허브 제한":     "없음 (모든 허브)",
		"네트워크 프로필":  "이더넷: 공용",
	} {
		if got[k] != v {
			t.Errorf("%s: %q, want %q", k, got[k], v)
		}
	}
	hints := strings.Join(r.ConnHints(), "\n")
	if !strings.Contains(hints, "이더넷 주소가 사설 주소가 아니에요") || !strings.Contains(hints, "이더넷 네트워크가 공용이에요") {
		t.Errorf("hints:\n%s", hints)
	}
	if strings.Contains(hints, "방화벽") && strings.Contains(hints, "빠져") {
		t.Errorf("no firewall hint with both rules in place:\n%s", hints)
	}
	body := r.IssueBody(nil, "x.zip")
	if !strings.Contains(body, "### SmartThings 연결") || strings.Contains(body, "121.130") {
		t.Errorf("body:\n%s", body)
	}
	if md := r.Markdown(nil); !strings.Contains(md, "## SmartThings 연결") {
		t.Errorf("report.md lacks the section:\n%s", md)
	}
}

// A PC behind the router that the hub has reached: private address, the
// hub's search and contact with their masked addresses, no hints.
func TestReportConnHealthy(t *testing.T) {
	st := sampleReportState(LangKo)
	st.Config.SmartThings.AllowedHubs = []string{"192.168.1.20"}
	st.Hub = STHub{
		Connected: true, IP: "192.168.1.20", DriverVersion: "1.4.2", LastSeen: "2026-11-21T15:29:00+09:00",
		SSDP: STSSDPState{
			Running: true, FirewallRule: true,
			LastSearch: &STLastSearch{IP: "192.168.1.20", At: "2026-11-21T15:20:00+09:00"},
			Interfaces: []STSSDPInterface{{Name: "Wi-Fi", IP: "192.168.1.33"}},
		},
		WoL: STWoLInfo{Adapters: []STWoLAdapter{{MAC: "AA:BB:CC:DD:EE:FF"}}},
	}
	st.System.Networks = []NetProfile{{Alias: "Wi-Fi", Category: "Private"}}
	m := NewMasker(ReportMaskInput(st.Config, st.System))
	r := NewReport(st, "", ReportIncludeAll, reportTime, m)

	var all strings.Builder
	for _, row := range r.ConnRows() {
		all.WriteString(row.Name + "=" + row.Value + "\n")
	}
	s := all.String()
	for _, want := range []string{
		"검색 응답=켜짐 · Wi-Fi 192.168.1.x (사설 주소)",
		"방화벽 규칙=UDP 1900 있음\n",
		"마지막 검색 요청=10분 전 · 192.168.1.x",
		"허브 마지막 연결=1분 전 · 192.168.1.x · 드라이버 1.4.2",
		"허브 제한=1개만 허용",
		"네트워크 프로필=Wi-Fi: 개인",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, ".20") || strings.Contains(s, ".33") {
		t.Errorf("an address is not masked:\n%s", s)
	}
	if h := r.ConnHints(); len(h) != 0 {
		t.Errorf("no hints for a healthy PC: %q", h)
	}
	if len(r.State.Hub.WoL.Adapters) != 0 {
		t.Error("the WoL adapters are dropped from the report")
	}
}

// Off, a missing rule, an older service without the adapters, and a hub
// state the app has not read.
func TestReportConnHintsAndUnknown(t *testing.T) {
	st := sampleReportState(LangEn)
	st.Hub = STHub{SSDP: STSSDPState{Running: false, FirewallRule: false}}
	st.System.Networks = []NetProfile{{Alias: "Ethernet", Category: "Public"}}
	r := NewReport(st, "", ReportIncludeAll, reportTime, NewMasker(MaskInput{}))
	hints := strings.Join(r.ConnHints(), "\n")
	for _, want := range []string{"responder is off", "The Ethernet network is Public", "firewall rule is missing"} {
		if !strings.Contains(hints, want) {
			t.Errorf("hints lack %q:\n%s", want, hints)
		}
	}
	st.System.Networks = nil
	st.HubSet = false
	r = NewReport(st, "", ReportIncludeAll, reportTime, NewMasker(MaskInput{}))
	if r.ConnRows() != nil || r.ConnHints() != nil || strings.Contains(r.IssueBody(nil, "x.zip"), "SmartThings connection") {
		t.Error("no section before the hub state is read")
	}
}

func TestParseNetProfiles(t *testing.T) {
	got := parseNetProfiles(utf8BOM + "이더넷\tPublic\r\nWi-Fi\tPrivate\r\n\r\nbroken line\r\n\tPrivate\r\n")
	if len(got) != 2 || got[0] != (NetProfile{"이더넷", "Public"}) || got[1] != (NetProfile{"Wi-Fi", "Private"}) {
		t.Fatalf("got %+v", got)
	}
	if profileName(LangKo, "DomainAuthenticated") != "도메인" || profileName(LangEn, "Other") != "Other" {
		t.Error("profile names")
	}
}
