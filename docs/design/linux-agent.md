# Linux 클라이언트 설계 (v1.3.0)

Windows 전용인 PC Control을 **Windows 클라이언트**와 **Linux 클라이언트**로 나눈다.
Linux 클라이언트는 화면 없는 서버(Proxmox 호스트, 홈 서버, NAS 등)를 위한 헤드리스
에이전트다. Proxmox 연동은 Linux 클라이언트의 **확장 기능**으로 따로 둔다.

- 이슈: #185 (Linux 클라이언트), #186 (Proxmox 확장)
- 관련 문서: [`edge-driver.md`](edge-driver.md) (`/st/v1` 계약), [`hub-agent.md`](hub-agent.md), [`update-signing.md`](update-signing.md)

## 1. 목표와 비목표

목표

1. **클라이언트를 OS별로 확실히 나눈다.** 공용 코어(허브 API, 텔레그램, 예약, 설정 모델)는 한 벌, OS에 닿는 부분은 `windows`·`linux` 구현으로 갈라 각자 바이너리를 만든다. 한쪽을 고치다 다른 쪽이 깨지지 않게 빌드 태그와 CI로 강제한다.
2. **Linux 서버의 전원을 SmartThings·텔레그램에서 다룬다.** 끄기 · 재시작 · 절전 · 최대 절전, 유예와 취소, 예약, Wake-on-LAN, 상태와 알림.
3. **드라이버와 계약은 그대로.** 같은 Edge 드라이버, 같은 `/st/v1`, 같은 SSDP 검색. 드라이버는 `status.platform`과 `features`를 보고 서버에 없는 기능을 숨긴다.
4. **Proxmox는 확장으로.** 코어와 Linux 클라이언트는 Proxmox를 몰라야 한다. 확장은 설정으로 켤 때만 동작한다(§7).

비목표

- Linux 데스크톱 지원(트레이, 볼륨 · 미디어, 화면 알림, 앱 감지). 서버에는 사용자 세션이 없다. 단 그래픽 세션이 있으면 잠금과 잠들지 않기는 한다(P1 메모).
- macOS.
- 1단계의 Linux 자체 업데이트(§6.4).

## 2. 지금 구조와 Windows 결합도

`GOOS=linux go build ./service/...`는 첫 줄에서 막힌다(`x/sys/windows`, `registry`, `svc`, `svc/mgr`).
비테스트 Go 파일 214개 중 59개가 Windows API를 직접 쓴다.

| 묶음 | Windows 결합 | Linux 클라이언트에서 |
|---|---|---|
| `service/stapi` (허브 API·푸시·SSDP·WoL 선택) | `ssdp.go`, `status.go` 일부 | 재사용. OS 부분만 분리 |
| `service/telegram`, `tgcontrol`, `notify`, `action`, `wolscan`, `status` | 없음 | 그대로 재사용 |
| `service/power` | `windows.go`, `awake.go`, `displayidle.go`, `screenhold.go` | 예약(`schedule.go`)·`caps.go`는 재사용, 실행부는 Linux 구현 |
| `service/session` | WTS 전부 | 쓰지 않음(사용자 세션 없음) |
| `service/webui` | `peer*.go`(트레이 신뢰), `server.go`, `deps.go` 일부 | 재사용. 트레이 신뢰 경로는 빼고 LAN WebUI가 설정 화면을 대신 |
| `service` 루트 | 서비스 관리자, 방화벽, `machine.go`(MachineGuid) 등 6/37 | OS 계층으로 분리 |
| `internal/secureacl`, `crashdump`, `systool`, `health` 일부 | Windows ACL·덤프·프로세스 | Linux는 파일 권한 0600, journald, `/proc` |
| `gui`, `ui`, `useraction`, `trayexec` | 트레이·사용자 세션 | Windows 클라이언트에만 |

## 3. 목표 구조

```
            ┌──────────────── 공용 코어 (OS 무관) ────────────────┐
            │ stapi · telegram · tgcontrol · notify · action      │
            │ power/schedule · config 모델 · webui · release      │
            └───────────────▲────────────────────▲────────────────┘
                            │ platform 인터페이스 │
          ┌─────────────────┴───┐         ┌──────┴───────────────────┐
          │ Windows 클라이언트   │         │ Linux 클라이언트          │
          │ platform/windows    │         │ platform/linux            │
          │ SCM 서비스 + 트레이  │         │ systemd 데몬 (헤드리스)    │
          │ gui · ui · session  │         │ └ ext/proxmox (선택, §7)  │
          └─────────────────────┘         └──────────────────────────┘
```

- **진입점 분리**: 지금 `main.go`는 Windows 클라이언트로 `cmd/windows`(또는 루트 유지)에 두고, Linux는 `cmd/linux/main.go`. 두 `main`은 공용 코어를 조립만 한다.
- **platform 인터페이스**: 코어가 OS에 묻는 것은 인터페이스 하나로 모은다. 코어 패키지는 `x/sys/windows`를 import하지 않는다(lint로 강제, §8).

```go
// 이름은 착수 때 확정
type Platform interface {
    Identity() Identity          // machine_id, 호스트 이름, OS 이름·버전
    Power() Power                // Shutdown/Reboot/Suspend/Hibernate, 지원 여부(Can*)
    Uptime() (boot time.Time, err error)
    Network() Network            // 주소, WoL 준비 상태
    Secrets() SecretStore        // Windows=DPAPI, Linux=0600 파일
    Firewall() Firewall          // Windows=규칙 생성, Linux=안내만(no-op)
    Features() []string          // status.features 에 실을 OS 기능
}
```

- **파일 규칙**: OS 구현은 `_windows.go` / `_linux.go`, 공용은 접미사 없이. Windows 전용 패키지(`gui`, `ui`, `session` 등)는 패키지 전체에 `//go:build windows`.

## 4. Linux 클라이언트

### 4.1 전원

| 명령 | 구현 | 비고 |
|---|---|---|
| 끄기 · 재시작 | logind D-Bus `org.freedesktop.login1.Manager.PowerOff/Reboot` | 실패 시 `systemctl poweroff/reboot` |
| 절전 · 최대 절전 | `Suspend` / `Hibernate` | `CanSuspend`/`CanHibernate`가 `yes`일 때만 `features`에 싣는다 |
| 유예 · 취소 · 예약 | 공용 `power/schedule` | 그대로 |
| 잠금 · 잠들지 않기 | 그래픽 세션이 있을 때만 `loginctl lock-sessions` · `systemd-inhibit --what=idle` | 없으면 `features`에서 빠진다(P1 메모) |
| 화면 · 볼륨 · 미디어 · 알림 · 앱 감지 | 없음 | `features`에서 빠지므로 드라이버가 숨기거나 "이 PC에서 지원 안 함" |

Proxmox 호스트는 `poweroff` 때 게스트를 스스로 정리하고 끈다(`pve-guests.service`). 클라이언트는 따로 하지 않는다.

### 4.2 신원과 상태

- `machine_id`: `/etc/machine-id`를 그대로 내보내지 않고 앱 전용 값으로 바꾼다(systemd 권고, `sd_id128_get_machine_app_specific`과 같은 HMAC). 드라이버는 Windows와 똑같이 이 값으로 장치를 구분한다.
- 업타임·부팅 시각: `/proc/uptime`. 호스트 이름·OS: `os.Hostname`, `/etc/os-release`.
- WoL 준비: `/sys/class/net/<if>`와 ethtool(`wol g`). 꺼져 있으면 상태에 그렇게 말하고 켜는 방법을 안내한다(영구 설정은 배포판마다 달라 자동으로 바꾸지 않는다).
- 배터리: `/sys/class/power_supply`가 있으면 Windows와 같은 블록(1단계에선 선택).

### 4.3 실행 · 권한 · 파일

| 항목 | 값 |
|---|---|
| 서비스 | systemd 유닛 `smartthings-pc-control.service`, `Type=notify`(sd_notify), `Restart=on-failure` |
| 실행 사용자 | **root 기본**. 유닛은 `CAP_SYS_BOOT`와 `CAP_NET_ADMIN`만 남긴다. logind는 `CAP_SYS_BOOT`면 polkit 없이 허용한다 — Proxmox VE에는 polkitd가 없는 경우가 많고 PVE 7의 polkit 0.105는 JS 규칙을 못 읽기 때문. 커널은 `CAP_NET_ADMIN`이 있어야 ethtool에 WoL 설정을 읽게 한다(rc2는 이것이 없어 켜진 WoL이 꺼짐으로 보였다, #190). 더 좁은 읽기 경로는 없다: sysfs `power/wakeup`은 드라이버마다 따로 노는 PCI 장치의 깨우기 표시이고 매직 패킷을 말하지 않으며, 시작 때 한 번 적는 `ExecStartPre=+`는 그 뒤 `ethtool -s`를 못 본다. 서비스는 `ethtool <if>` 읽기 말고 네트워크를 건드리지 않는다. 읽지 못한 어댑터는 "꺼짐"이 아니라 "모름"(`wol_unknown`)이다. 전용 사용자는 선택지: `install.sh --user stpc`가 사용자 · polkit 규칙 · drop-in(`User=`, 권한 없음 — WoL은 모름)을 깔고, polkit 0.106+가 없으면 거부 |
| 설정 | `/etc/smartthings-pc-control/config.json` (0600, 서비스 사용자 소유, 디렉터리 0700). 키는 Windows와 같은 스키마, OS 전용 키만 다름 |
| 상태 | `/var/lib/smartthings-pc-control/state.json` |
| 로그 | journald (`journalctl -u smartthings-pc-control`), 파일 로그는 선택 |
| 포트 | TCP 5001(허브 API), UDP 1900(SSDP). 방화벽은 건드리지 않고 안내만 |

### 4.4 설정 화면

트레이가 없으므로 첫 설정은 CLI, 그다음은 기존 브라우저 WebUI.

- `smartthings-pc-control setup`: 시크릿 정하기, WebUI 원격 접속 켜기, 텔레그램 토큰(선택).
- 사용률(#188)은 기본 꺼짐이고 `setup --telemetry on`으로 켠다. CPU는 `/proc/stat`, CPU 전력은 powercap RAPL(root만 읽힘), GPU는 `nvidia-smi`(있을 때 5초마다 실행)와 amdgpu sysfs. 유닛은 이 때문에 `PrivateDevices=` 대신 `DevicePolicy=closed`와 NVIDIA 장치만 허용한다.
- `smartthings-pc-control status`: 서비스·허브 연결·WoL 상태를 한 화면에.
- WebUI는 시크릿이 있으면 127.0.0.1에, 원격 접속을 켜면 LAN에도 연다(P1 메모).

## 5. Edge 드라이버

- `status`에 `platform`(`"windows"` | `"linux"`)을 더한다. 없으면 `windows`로 본다(옛 서비스 호환).
- 서버용 프로필 `pc-server`(전원 · 상태 · 예약 · WoL만)를 추가하고, `platform`이 `linux`면 그 프로필로 바꾼다(`try_update_metadata`). 기존 프로필 32개의 조합에 OS 축을 곱하지 않도록, 서버 프로필은 모니터·배터리 변형 없이 최소로 시작한다.
- 명령 가드는 지금의 `features.refusal`을 그대로 쓴다.
- 드라이버 변경은 `edge-v1.3.0` 마일스톤으로 따로 낸다.

## 6. 빌드 · 배포

### 6.1 CI

- `GOOS=linux` 빌드와 테스트를 `ubuntu-latest`에 추가. 코어 패키지 테스트는 두 OS에서 모두 돈다.
- lint: 코어 패키지가 `x/sys/windows`·`gui`를 import하면 실패(depguard).

### 6.2 릴리스 산출물

| 클라이언트 | 파일 |
|---|---|
| Windows | 지금 그대로 (`SmartThingsPCControl-Setup-<버전>.exe`, `smartthings-pc-control.exe`) |
| Linux | `smartthings-pc-control_<버전>_linux_<arch>.tar.gz`, `smartthings-pc-control_<버전>_<arch>.deb`(amd64 · arm64), 버전 없는 사본 `smartthings-pc-control_linux_<arch>.tar.gz`/`.deb`(`releases/latest/download/`용), `SHA256SUMS`, 서명 매니페스트 `update-linux.json` · `update-linux.json.sig`(§6.3) |

tar.gz에는 바이너리, systemd 유닛, polkit 규칙, `install.sh` · `uninstall.sh`, README가 들어가고 바이너리는 `/usr/local/bin`에 깔린다. .deb는 `/usr/bin`과 `/usr/lib/systemd/system`에 깔고 설치 때 enable --now, 업그레이드 때 try-restart, purge 때 설정 · 상태를 지운다. 한 줄 설치 `packaging/linux/get.sh`는 최신 정식 릴리스(또는 지정 버전)를 받아 `SHA256SUMS`로 확인하고 Debian 계열이면 .deb, 아니면 tar.gz를 깐다. 버전은 두 클라이언트가 같은 태그를 공유한다.

### 6.3 서명

Linux 산출물은 Windows의 Ed25519 매니페스트(`update.json`)에 싣지 않는다. 거기 실으면 Windows 업데이트의 `AssetFor(arch)`가 같은 arch의 Linux 파일을 고를 수 있다. 대신 Linux 전용 `update-linux.json` + `.sig`를 같은 키(`UPDATE_SIGNING_KEY`)로 서명하고 같은 내장 공개키(`release.PublicKey`)로 확인한다. 형식은 같고 자산마다 `kind`(`deb`, `tar.gz`)가 붙는다(`update.json`에는 없는 키라 Windows 쪽 모양은 그대로). release.yml의 linux 작업이 `signmanifest sign-linux`로 버전 붙은 네 파일을 싣고 내장 키로 다시 확인한다. 시크릿이 없으면 Windows 작업처럼 그 단계에서 실패한다.

```json
{
  "version": "v1.3.0",
  "published_at": "2026-12-11T00:00:00Z",
  "assets": [
    { "name": "smartthings-pc-control_1.3.0_linux_amd64.tar.gz", "sha256": "…", "arch": "amd64", "size": 5242880, "kind": "tar.gz" },
    { "name": "smartthings-pc-control_1.3.0_amd64.deb", "sha256": "…", "arch": "amd64", "size": 5111808, "kind": "deb" }
  ]
}
```

`SHA256SUMS`는 그대로 두고 `get.sh`(서명 확인 수단이 없는 셸)가 쓴다. 서명까지 확인하는 길은 `update` 명령이다.

### 6.4 업데이트

데몬은 스스로 업데이트하지 않는다. 24시간마다 새 버전을 알리고(알림에 `sudo smartthings-pc-control update`를 적는다), `status`도 같은 명령을 안내한다.

`smartthings-pc-control update`:

- `--check`: 설치된 버전과 최신을 보여 주고, 새 버전이 있으면 종료 코드 10(없으면 0). root 불필요.
- 어떤 릴리스를 볼지(#198): `--pre`/`--stable`(이번만) > 설정 `update_channel` > `stable`. `stable`은 정식 릴리스 중 최신, `pre`는 rc까지 포함한 semver 최신이고, `--version vX.Y.Z`는 채널과 상관없이 그 릴리스. 새 버전이 아니면 `--force`로만 다시 깐다. rc를 쓰다 `stable`로 바꿔도 더 낮은 정식으로 내리지 않는다.
- 설정은 root면 `config.json`에서 읽는다. root가 아니면 `config.json`(0600)을 못 읽으므로 데몬이 런타임 폴더에 남긴 `update-channel`(채널 이름만, 0644, `webui-url`과 같은 방식)을 읽고, 없으면(데몬이 꺼짐) `stable`로 보고 그렇다고 알린다. 출력 첫 줄은 기준과 출처다(`Channel:   pre (config.json)`).
- `update --channel pre|stable`(root)은 `config.json`에 저장한 뒤 그 기준으로 확인한다. 데몬은 시작 때 설정을 읽으므로 서비스가 돌고 있으면 `systemctl try-restart`로 다시 시작한다(안 그러면 뒤의 WebUI 저장이 옛 채널을 되쓴다). systemd가 없거나 재시작이 실패하면 안내만 한다. WebUI에서 바꾸면 데몬이 바로 따른다.
- 설치(root): `update-linux.json` 서명 확인(실패하면 중단) → 이 arch와 설치 형식의 자산 → `/var/tmp` 임시 폴더에 받아 SHA-256 · 크기 확인 → 설치 → 재시작.
- 설치 형식: `dpkg-query`가 패키지를 설치됨으로 보면 .deb(`apt-get install -y`, apt가 없으면 `dpkg -i`; postinst가 실행 중인 서비스를 다시 시작하고, 멈춰 있었으면 `systemctl restart`). 아니면 tar.gz: 풀어서 바이너리(유닛의 `ExecStart`, 없으면 `/usr/local/bin`, 없으면 실행 중인 파일)를 옆에 쓰고 rename으로 바꾼다. `install.sh`가 둔 유닛 · 앱 메뉴 항목 · 아이콘이 있으면 함께 바꾸고(`daemon-reload`), polkit 규칙과 `--user` 드롭인은 건드리지 않는다. 그다음 `systemctl restart`.

SSH 로그인 알림: 확인 결과 새 버전이 있으면 데몬이 `/var/lib/smartthings-pc-control/update-available`(`latest=` · `current=` 두 줄, 0644)을 쓰고, 없으면 지운다. 시작할 때도 지금 버전이 따라잡았으면 지운다. `update`는 설치가 끝나면 이 파일을 지운다. `/etc/update-motd.d/90-smartthings-pc-control`(POSIX sh, .deb의 conffile, tar.gz는 그 폴더가 있을 때만)은 이 파일만 읽어 두 줄을 찍는다. 네트워크 · 느린 명령 없이 늘 종료 코드 0, 바이너리가 없으면(`apt remove` 뒤) 아무것도 찍지 않는다.

## 7. Proxmox 확장 (`ext/proxmox`, #186)

Linux 클라이언트 위에 얹는 선택 기능. 코어(`service/...`, `internal/...`)와 `cmd/linux`(main.go 제외)는 `ext/`를 가져오지 않는다(`cmd/linux/boundary_test.go`가 `go list -deps`로 두 OS 모두 확인). main.go의 `extensions()`가 등록하고, 클라이언트는 `cmd/linux/ext.go`의 선택 인터페이스(Attacher · StatusBlock · TelegramCommands · WebUIExtension · EventNote · SetupStep · CLICommand)로 찾는다. 서비스 쪽 자리는 `stapi.Deps.Extensions`, `tgcontrol.Deps.Extra`/`ExtraStatus`(`ext:<prefix>:<arg>` 버튼), `core.TelegramSink.Note`, `webui.Deps.Extensions`(`/api/ext…`, 선언형 카드를 textContent로만 그림)다.

- **감지**(파일만 읽음): `/var/lib/dpkg/status`에 pve-manager가 `install ok installed`이고, `/proc/self/mountinfo`에서 `/etc/pve`가 fuse이고, `/etc/pve/local`이 `nodes/<노드>`를 가리키면 `ready`. 패키지만 있으면 `detected_not_ready`(30초마다 다시, 상태가 바뀔 때만 로그), 없으면 `absent`(LXC 게스트 · PBS · 일반 Debian은 아무것도 보이지 않음). 노드 이름은 링크에서, 없으면 짧은 호스트 이름.
- **설정**: `/etc/smartthings-pc-control/proxmox.json`(0600, 폴더 주인): `enabled` · `token_id` · `token_secret` · `managed` · `control` · `notify_guests` · `notify_actions` · `cert_sha256`/`cert_pem` · `api_url`(테스트). 데몬은 10초마다 mtime으로 다시 읽는다. 시크릿은 WebUI · CLI · 로그에 나오지 않는다.
- **PVE 권한**: 사용자 `stpc@pve`(비밀번호 없음), 역할 `STPCGuestAudit`(VM.Audit) · `STPCGuestPower`(VM.Audit VM.PowerMgmt). 사용자 ACL은 `/vms`에 Power, 노드별 토큰 `stpc@pve!<노드>`는 `--privsep 1`에 Audit 또는 Power(실제 권한은 둘의 교집합). pveum은 root CLI만 부르고(`ext/proxmox/pveum`, 셸 없이 인자 배열), 중간에 실패하면 만든 것을 거꾸로 지운다. 붙여 넣은 토큰이든 만든 토큰이든 VM.Audit · VM.PowerMgmt 밖의 권한이 있으면 `token_too_broad`로 거부한다.
- **API**: `https://127.0.0.1:8006/api2/json`, `InsecureSkipVerify` 없이 pveproxy 인증서를 고정한다. 연결마다 `/etc/pve/local/pveproxy-ssl.pem`, 없으면 `pve-ssl.pem`을 읽어 그 leaf와 바이트가 같아야 하고(ACME 갱신을 따라감), 둘 다 못 읽으면(`--user`) proxmox.json의 `cert_pem`(지문 확인)을 쓴다. 오류 코드 `unauthorized` · `forbidden` · `api_unreachable` · `cert_changed` · `cert_unknown` · `task_failed`.
- **데몬**: 켜져 있고 ready면 30초마다 게스트(qemu · lxc, 이 노드)를, 5분마다 `/access/permissions`를 읽어 메모리에 둔다. 모든 화면은 이 메모리에서 답한다.
  - 상태 `extensions.proxmox = {running, total}`(템플릿 제외) 또는 `{error}`, 꺼져 있으면 키 없음. `features`에는 넣지 않는다.
  - 텔레그램 `/guests`(목록 · ▶ 시작 · ⏹ 종료 확인 · 새로고침)와 `/status` 한 줄. 켜져 있고 ready일 때만 메뉴에 나온다.
  - `power.stopping`(shutdown · restart · forceshutdown)과 같은 명령의 `remote.grace_scheduled` · `schedule.created` 텔레그램 메시지에 실행 중 게스트를 붙인다. 2분 넘은 목록은 "(n분 전 기준)". 종료 중에는 네트워크를 쓰지 않는다.
  - WebUI 제어 탭 "게스트" 카드, 설정 탭 "Proxmox" 카드(준비 안 됨 안내 / 꺼짐: CLI 한 줄 복사 · 토큰 붙여넣기 / 켜짐: 토큰 · 실제 권한 · 제어 · 알림 스위치 · 이 PC에서 끄기).
- **게스트 제어**: control 켜짐 + 토큰의 VM.PowerMgmt(게스트 경로) + 텔레그램 제어 · 허용 채팅(또는 WebUI 로그인) + 종료는 확인. 시작은 `status/start`, 끄기는 늘 `status/shutdown`(강제 `stop` 없음). UPID를 따라가 끝나면 `extension.action`(`ext` · `title` · `text`) 알림을 낸다. 이 종류는 알림 카탈로그에 넣지 않았다(config.json · `/st/v1` 계약 · 드라이버 테스트가 바뀜). 카탈로그에 없는 종류는 늘 전달되므로 끄기는 `notify_actions`로 한다. 허브로는 보내지 않는다.
- **CLI**: `proxmox status | enable [--power] [--yes] | power on|off | use-token --id <id>`(시크릿은 stdin) `| disable | remove [--yes] | refresh-cert`. `setup`은 감지됐을 때만 묻고(`게스트 보기? [Y/n]`, `시작·종료 허용? [y/N]`), `--proxmox on|off` · `--proxmox-power on|off`도 받는다. `status`에 두 줄.
- **패키징**: 유닛 `After=… pve-cluster.service pveproxy.service`. `uninstall.sh` · deb prerm은 `managed` 토큰이 PVE에 남는다고 알린다(지우는 건 `proxmox remove --yes`).
- **나중 후보**: 게스트별 SmartThings 자식 장치(드라이버 변경이 큼), 백업 · 스토리지 경고.

## 8. 단계

| 단계 | 내용 | 끝났다는 기준 |
|---|---|---|
| P0 | Windows 코드에 platform 인터페이스 도입, `_windows.go` 분리, 진입점 정리 | Windows 동작 변화 없음, 코어 패키지가 `GOOS=linux`로 빌드됨, depguard 통과 |
| P1 | Linux 클라이언트 MVP: 전원 · 상태 · WoL · SSDP · 텔레그램 · `setup`/`status` CLI | Proxmox 호스트 한 대에서 SmartThings 검색 → 장치 생성 → 끄기 · 재시작 · WoL 깨우기 |
| P2 | 패키징(tar.gz · deb · systemd · polkit), CI · 릴리스, 드라이버 `pc-server` 프로필, README | 릴리스 산출물로 새 서버에 설치 가능 |
| P3 | Proxmox 확장 1차 기능 (§7) | #186 |

P0만으로도 Windows 코드의 경계가 분명해지므로, P1 이후가 미뤄져도 손해가 작다.

## 9. 미정

- 바이너리 · 패키지 이름(같은 이름 `smartthings-pc-control`로 갈지)
- arm64(라즈베리 파이) 1단계 포함 여부
- 실행 사용자: 전용 사용자 + polkit을 기본으로 할지, root 기본으로 단순하게 갈지

## P1 메모

- 공용 코어는 `service/core`(명령 엔진·예약 훅·state.json·알림 버스·텔레그램 싱크·업데이트 확인). §3의 `Platform` 인터페이스는 `cmd/linux/platform.go`의 작은 인터페이스로 대신했다. Windows 루트는 같은 코어를 래퍼로 쓴다.
- 시크릿이 없으면 `run`은 끝나지 않고 허브 API를 닫은 채 `setup`을 기다린다(시크릿 없는 허브 API는 LAN 누구나 끌 수 있다). Windows의 시크릿 없는 모드는 Linux에 없다.
- `/st/v1`은 `Deps.Features`·`Deps.Supports`로 클라이언트별 기능을 고른다. Linux는 `features: []`, 데스크톱 명령은 `501 unsupported`. 레거시 `/{secret}/{command}` 경로는 Linux에 없다.
- 절전 뒤 `power.resumed`는 아직 없다(logind `PrepareForSleep` 구독이 필요).
- 데스크톱(#187 아이디어): logind에 로컬 그래픽 세션(Type x11/wayland, Active, 좌석 있음, 원격 아님, user 클래스)이 있으면 `features: ["awake","lock"]`이고 `lock`(`loginctl lock-sessions`)·`awake`/`awakeoff`(`systemd-inhibit --what=idle --mode=block … sleep infinity` 자식, Windows와 같은 분·기간·푸시)가 돈다. 세션은 5초 캐시로 상태마다·30초마다 다시 보므로 로그인·로그아웃을 따라가고, 세션이 사라지면 잠들지 않기를 끈다. 없으면 지금처럼 `features: []`와 501. `session` 블록은 logind `LockedHint`.
- 잠금 권한: logind `LockSessions`는 `CAP_SYS_ADMIN` 또는 polkit `org.freedesktop.login1.lock-sessions`를 본다. 유닛은 `CAP_SYS_BOOT`·`CAP_NET_ADMIN`만 남기고 `CAP_SYS_ADMIN`은 넣지 않는다(너무 넓다). root는 polkit이 늘 허용하고 데스크톱엔 polkitd가 있으니 충분하다. `--user`면 polkit 규칙에 `lock-sessions`를 더했다. idle 억제는 기본 정책이 누구에게나 허용이다.
- 로컬 WebUI: 시크릿이 있으면 Windows처럼 리스너 하나로 `127.0.0.1:<포트+1>`(루프백 Host 검사, `webui.LoopbackHandler`), 원격 접속이면 `0.0.0.0`. 로그인은 시크릿뿐이다. 앱 메뉴 항목(`.desktop`)은 `smartthings-pc-control open`을 실행하고, 이는 데몬이 남긴 `/run/smartthings-pc-control/webui-url`(비밀 없음, 0644)을 읽어 `xdg-open`한다. 없으면 읽히는 config.json, 그다음 기본 포트.
