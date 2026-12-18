# SmartThings Edge 드라이버 설계

이 프로젝트의 전용 SmartThings Edge 드라이버와, 그 드라이버가 쓰는 서비스 API
`/st/v1`의 계약 문서다. 플랫폼 자체의 제약과 실측 동작은 별도로
[`edge-platform-notes.md`](edge-platform-notes.md)에 있다.

- 드라이버: `edge/` (Lua 5.3)
- 서비스: `service/stapi`(`/st/v1`·푸시·SSDP·WoL 선택), `service/st_idle.go`, `firewall.go`, 세션 조회는 `service/session`, 예약은 `service/power`
- 사용자 안내: `edge/README.md`, Wiki [SmartThings Edge 드라이버]

## 1. 개요와 목표

허브 안에서 로컬로 도는 드라이버가 PC Control 서비스와 직접 이야기해서,
서비스가 이미 알고 있는 것을 SmartThings 앱에 그대로 드러낸다.

1. **실제 전원 상태** — 켜짐·절전·최대 절전·꺼짐·깨우는 중·종료 대기. 스위치는 전원 상태에서 파생되므로 실제와 어긋나지 않는다.
2. **유예와 예약이 보인다** — 남은 시간, 실행 시각, 출처(SmartThings·앱·텔레그램), 취소.
3. **IP를 손으로 넣지 않는다** — SSDP 자동 검색으로 주소·포트·호스트 이름이 채워진 채 장치가 생기고, DHCP로 주소가 바뀌면 따라간다.
4. **조용한 실패가 없다** — 시크릿 불일치·연결 불가·버전 비호환·WoL 미준비를 한 줄로 말한다.
5. **여러 PC** — Windows MachineGuid로 장치를 구분하므로 허브 하나가 여러 PC를, 허브 여럿이 한 PC를 다룰 수 있다.
6. **기존 경로 불변** — 레거시 `/{secret}/{command}`는 그대로다. [PCControl 드라이버](https://github.com/toddaustin07/PCControl) 사용자가 옮겨 갈 의무는 없다.

비목표: 클라우드 연동(SmartApp), 화면 전용 자식 장치(#81에서 없앤 모니터 장치), 텔레그램 관련 기능. 감시 앱마다의 자식 장치도 만들지 않는다 — 감시 목록은 PC 장치의 슬롯 카드다(§4.2, #123).

## 2. 아키텍처

```
  SmartThings 앱
        │ (클라우드)
  ┌─────┴──────────────────────────────┐
  │ SmartThings 허브                    │
  │  ┌──────────────────────────────┐  │        ┌────────────────────────┐
  │  │ smartthings-pc-control 드라이버│  │        │ Windows PC             │
  │  │  handlers  lifecycle·명령      │  │        │  smartthings-pc-control│
  │  │  poll   주기 상태 조회         │──┼── HTTP ─┼─→ :5001 /st/v1        │
  │  │  push   TCP 리스너 /pc/evt    │←─┼── HTTP ─┼── 이벤트 푸시          │
  │  │  discovery  SSDP M-SEARCH     │──┼── UDP ──┼─→ :1900 SSDP 응답기    │
  │  │  wol    매직 패킷              │──┼── UDP ──┼─→ :7 :9               │
  │  │  device 방출 규칙·줄·필드       │  │        │                        │
  │  │  model  순수 상태 머신·매핑     │  │        │                        │
  │  └──────────────────────────────┘  │        └────────────────────────┘
  └────────────────────────────────────┘
```

드라이버 모듈은 **순수한 부분과 I/O를 분리**한다. `model/*`·`features`·`i18n`·`profiles`와
`client`/`push`/`discovery`의 파싱·판정 함수는 `st.*`·cosock을 건드리지 않아 허브
없이 단위 테스트한다. 장치와 소켓을 만지는 것은 `handlers/*`·`poll`·`device/*`와 각
모듈의 얇은 글루뿐이다. 하위 폴더의 모듈은 점 이름으로 부른다(`require "device.emit"`,
`src/`가 패키지 뿌리).

의존은 아래로만 흐른다(순환 require 없음):

```
init → handlers/* → poll → push · wol · discovery → device/* → state(model/*) · features · caps · i18n
```

`poll`이 필요한 두 곳 — 주소가 바뀐 뒤의 폴링(discovery)과 배터리 프로필 따라가기(push) —
은 `poll.lua`가 불러올 때 `discovery.use`·`push.use`로 넘긴다.

| 파일 | 역할 |
|---|---|
| `src/init.lua` | 진입점. capability 표를 엮고(`switch`의 main/awake 구분 포함) Driver를 만든다 |
| `src/handlers/lifecycle.lua` | `init`/`added`/`removed`/`infoChanged`/`doConfigure`, 드라이버 종료 |
| `src/handlers/common.lua` | 전환 가드(§6.9), 거절 응답, 오류 보고, v1.2.0 명령 경로(`run_feature`) |
| `src/handlers/power.lua` | main `switch`, `refresh`, `pcRemote`(`execute`와 버튼) |
| `src/handlers/schedule.lua` | `pcDefer`(`schedule`·`cancel`·`setPlanCommand`) |
| `src/handlers/media.lua` | `audioVolume`·`audioMute`·`mediaPlayback`·`mediaTrackControl` |
| `src/handlers/preset.lua` · `toast.lua` · `awake.lua` | `pcPreset.run`, `pcToast.send`, `awake` 컴포넌트의 switch |
| `src/poll.lua` | 폴링 주기와 타이머, 명령의 응답 창(`poll.answer`), 다시 칠하기(`repaint`·`repaint_soon`), 순환 단계(`rotate_due`), 오류 → 연결 상태·문구 |
| `src/device/emit.lua` | 모든 방출이 지나는 `emit.rows(device, records, { reason = … })`: 강제 규칙(실행 첫 전송·명령 응답·순환·다시 칠하기), 중복 거르기, 상태 캐시 시드, 예산 경고, 나눠 칠하기 큐 |
| `src/device/rows.lua` | 드라이버가 스스로 쓰는 줄: 전원, 상태 문장, `lastAction`, 예약 명령·시간, 프리셋, 메시지. answer/settle 두 패턴 |
| `src/device/fields.lua` | 모든 장치 필드 이름, 저장(persist) 여부, `get`/`set`과 작은 접근자 |
| `src/device/clock.lua` | 시각과 epoch 시계(테스트가 바꾸는 곳 하나) |
| `src/state.lua` | `model/*`를 한 표로 합친 얼굴 |
| `src/model/power.lua` | 전원 상태 머신(§6.2), 전환 판정(§6.9) |
| `src/model/commands.lua` | 목록 줄의 값(`lastAction`·`execute`·`planCommand`·`minutesPick`), busy 값 |
| `src/model/text.lua` | 요약·버전·남은 시간·세션 문장, `pcInfo.message` 우선순위 |
| `src/model/status.lua` | status JSON → 이벤트 레코드, 초기 줄, 방출 속성 목록 |
| `src/model/wol.lua` | status의 WoL 어댑터 판정 |
| `src/client.lua` | `/st/v1` HTTP 클라이언트, 오류 분류 |
| `src/push.lua` | 허브 TCP 리스너(`/pc/evt`), 구독·갱신 |
| `src/discovery.lua` | SSDP 검색, 식별·중복 방지, 모델명의 PC id |
| `src/wol.lua` | 매직 패킷, 깨우기 시퀀스 |
| `src/profiles.lua` | 프로필 이름과 장치 이전, 남은 자식 장치(#81 모니터·#123 앱) 지우기(`remove_child`·`remove_children`, §4.2) |
| `src/features.lua` | v1.2.0 기능(media-notify.md): `status.features` 판정, 새 status 블록 → 이벤트(감시 목록 카드 `watch_events`·`watch_state`, §4.2 포함), 명령 가드 |
| `src/caps.lua` | 커스텀 capability id |
| `src/i18n.lua` | 속성 **값** 문구의 ko/en |
| `src/driver_version.lua` | 드라이버 버전(단일 출처) |

패키지는 `src/`가 아니라 `tools/build.js`가 주석을 빈 줄로 바꿔 쓰는 `build/edge/`다(§10).

## 3. 서비스 프로토콜 `/st/v1`

명령 포트(기본 5001)에 레거시 경로와 나란히 붙는다. 프로토콜 버전은 `1`이며 모든
응답 본문의 `protocol` 필드로 확인한다.

### 3.1 인증과 오류

- 시크릿은 **`X-PC-Secret` 헤더**로만 보낸다. URL에는 절대 넣지 않는다.
- `smartthings.allowed_hubs`가 비어 있지 않으면 목록 밖 출처는 `403`.
- 출처 IP별 초당 10회(버스트 10)를 넘으면 `429` + `Retry-After: 1`.
- `GET /st/v1/description`만 인증이 없다(레이트 리밋은 적용된다).
- 오류 본문은 언제나 `{"error": "…"}`이다.

| 코드 | 뜻 | 드라이버의 `connection` |
|---|---|---|
| 401 | 시크릿 불일치 | `unauthorized` |
| 403 | 허브가 허용 목록 밖 | `unauthorized` (메시지는 별도) |
| 400 | 알 수 없는 명령·모드·범위 | `incompatible` |
| 404 | `/st/v1`이 없는 구버전 서비스 | `incompatible` |
| 429 | 레이트 리밋 | (상태 유지, 아무것도 다시 칠하지 않음) |
| 연결 거부(RST, `connection refused`) | PC는 켜져 있고 PC 앱이 응답 없음 — err_kind `app_down` | `unreachable` (enum이 고정이라 같은 값, 요약·메시지·전원이 다르다, §6.2) |
| 그 밖의 연결 실패(시간 초과, 경로 없음, DNS, `closed`) | PC 응답 없음 | `unreachable` |

전송 오류의 분류는 `client.transport_kind`다. 오류 문구에 `refused`(대소문자 무관 — luasocket "connection refused", Rust 계층 "Connection refused (os error 111)", `ECONNREFUSED`)가 있을 때만 `app_down`이고, 나머지는 모두 `unreachable`이다. 서비스가 자기 TCP 포트에 인바운드 허용 규칙을 만들므로(`service/firewall.go`) 서비스가 멈춘 PC는 SYN에 RST로 답하고(거부), 꺼지거나 잠들거나 선이 빠진 PC는 아무 답도 없다(시간 초과) — 는 것이 설계의 가정이었으나, 실기(2026-10-03)에서는 서비스가 멈춘 PC도 **시간 초과**였다(Windows 방화벽 스텔스 모드, 플랫폼 노트 "연결 거부와 시간 초과"). 그래서 앱 중단은 실제로는 §3.5 `power.stopping` `app_stop` push로만 알 수 있다. luasocket은 연결 단계의 RST도, 응답 도중 끊긴 연결도 `closed`라고 해서 구별되지 않으므로 `closed`는 `unreachable`에 둔다(보수적). **예외 하나**: 그 장애가 서비스 자신의 `power.stopping` `app_stop`(§3.5, §6.2)으로 시작됐으면(상태 `app_stopped`) `closed`·`reset`이 든 문구도 `app_down`이다 — 방금 "PC는 켜진 채 서비스만 멈춘다"고 말한 PC가 꺼졌다면 `shutdown`/`restart`를 보냈을 것이고, 허브가 닫힌 포트의 RST를 "closed"로 적을 수 있기 때문이다. **그리고 보류 창**(2026-10-03 실기): `app_stop` push를 받은 뒤 **10분**(`state.APP_STOP_HOLD`, 허브 시계 기준 — push를 받은 시각 `app_stopped_at`부터) 동안은 거부가 아닌 전송 오류 전부(시간 초과 포함)를 `app_down`으로 읽는다(`state.app_stop_holding`). 멈춘 서비스의 포트는 거부가 아니라 침묵이어서(플랫폼 노트 "연결 거부와 시간 초과") 보류가 없으면 다음 폴링 두 번이 "PC 꺼짐"을 만든다. 창은 `status_ok`·`app_answered`(HTTP 응답 무엇이든)·다른 `stopping`·10분 경과에서 끝나고, 그 뒤 시간 초과는 평소처럼 `off` 쪽으로 센다 — 앱이 멈춘 채 PC가 꺼졌으면 결국 "꺼짐"이 된다. `app_stopped`는 `status_ok`·`app_answered`·다른 `stopping`·`off`(2회 실패)에서 지워진다(10분 경과로는 지워지지 않아 위 `closed` 예외는 그대로다). 전송 오류가 나면 `client.request`가 원문과 분류를 `log.info("transport error: <원문> -> app_down|unreachable (<장치>)")`로 남긴다 — 장치마다 직전과 원문이나 분류가 다를 때만(`fields.TRANSPORT_ERROR`, HTTP 응답이 오면 지운다), 그래서 꺼진 PC가 폴링마다 줄을 쌓지 않는다. 허브에서의 실측은 플랫폼 노트 "연결 거부와 시간 초과".

### 3.2 `GET /st/v1/status`

```json
{
  "protocol": 1,
  "service_version": "v1.1.0",
  "platform": "windows",              // runtime.GOOS: "windows" | "linux" (#185). 없으면 windows
  "machine_id": "8f1b…",            // HKLM\SOFTWARE\Microsoft\Cryptography\MachineGuid
  "hostname": "DESKTOP-ABC",
  "power": "on",                     // 응답했다는 것 자체가 증거
  "uptime_seconds": 43210,
  "last_shutdown_clean": true,
  "secret_set": true,
  "grace": { "enabled": true, "seconds": 300 },
  "schedule": { "active": true, "command": "shutdown", "origin": "smartthings",
                "remaining_seconds": 240, "execute_at": "2026-09-22T23:05:00+09:00" },
  "last_command": { "command": "lock", "origin": "smartthings", "at": "2026-09-22T22:41:07+09:00" },
  "update": { "available": false, "latest": "v1.1.0" },
  "wol": { "ready": true,
           "selected": { "name": "이더넷", "mac": "B4-2E-99-45-B4-F5", "ip": "192.168.1.30",
                         "wol_enabled": true, "wol_capable": true, "source": "auto" },
           "adapters": [ { "name": "이더넷", "mac": "B4-2E-99-45-B4-F5", "ip": "192.168.1.30",
                           "wol_enabled": true, "wol_capable": true, "selected": true },
                         { "name": "Wi-Fi", "mac": "11-22-33-44-55-66", "ip": "192.168.1.31",
                           "wol_enabled": false, "wol_capable": true, "selected": false } ] },
  "display": "on",
  "session": { "exposed": true, "locked": false, "idle_seconds": 1200, "user": "kim" }
}
```

- 예약이 없으면 `"schedule": {"active": false}`, 실행한 명령이 없으면 `"last_command": null`.
- `update.latest`는 PC 설정 `update_channel`(#198) 기준의 최신이다: `stable`(기본)이면 정식 릴리스만, `pre`면 rc까지. 채널을 바꾸면 서비스가 바로 다시 확인하고, 그 전까지 다른 채널에서 본 `latest`는 내보내지 않는다. rc를 쓰는 PC가 `stable`이면 더 낮은 정식은 `available: false`다. 드라이버는 채널을 모르고 받은 값을 그대로 쓴다.
- `wol.selected`는 **매직 패킷을 보낼 어댑터를 PC가 골라 준 결과**다(#96). 드라이버는 이 MAC을 쓰고, 없으면(옛 서비스) 예전 규칙으로 폴백한다(#97). MAC이 있는 어댑터가 하나도 없을 때만 `null`이다.
  - `source`는 `manual`(`smartthings.wol_mac`이 이 어댑터를 가리킴) 또는 `auto`.
  - 자동 규칙: **① 허브의 `/st/v1` 요청이 실제로 들어온 인터페이스를 가진 어댑터** (연결의 로컬 주소를 매 요청 기억해 어댑터의 IPv4 목록과 대조) → ② `wol_enabled` → ③ `wol_capable` → ④ MAC이 있는 첫 어댑터. ②~④에서는 가상 어댑터(`vEthernet` `Hyper-V` `VirtualBox` `VMware` `TAP` `Tailscale` `WireGuard` `Loopback` `Bluetooth`)를 실제 어댑터 뒤로 미룬다 — 실제 어댑터가 하나도 없을 때만 고른다. ①은 증거이므로 가상 어댑터에도 그대로 적용된다.
  - `wol_mac`이 어떤 어댑터와도 맞지 않으면 자동으로 되돌아가고 로그에 한 번 남긴다.
- `wol.ready`는 **선택된 어댑터** 기준이다("아무 어댑터나 하나 켜져 있으면 true"가 아니다).
- `wol_unknown: true`(#190, `selected`와 `adapters[]`)는 PC가 그 어댑터의 설정을 **읽지 못했다**는 뜻이다(Linux 클라이언트: ethtool 없음, `CAP_NET_ADMIN` 없음, virtio처럼 WoL이 없는 드라이버). 그때 `wol_enabled`·`wol_capable`은 `false`지만 "꺼짐"이 아니고, `ready`도 `false`다. 읽었으면 키가 없다(Windows 서비스는 싣지 않는다). 드라이버는 이 어댑터에 "WoL 꺼짐"을 띄우지 않는다.
- `adapters[]`의 `ip`는 그 어댑터의 첫 IPv4(없으면 `""`), `selected`는 위에서 고른 어댑터인지 여부다.
- `grace.seconds`는 이 PC에 설정된 유예 길이(기본 300초 = 5분, 최대 3600초 = 1시간 — `config.MaxGraceSeconds`. 앱의 선택지는 30분까지)다. 드라이버는 이것을 **"곧 실행될 예약 = PC가 떠나는 중"의 상한**으로 쓴다(§6.9).
- `session`은 옵트인이다. `smartthings.expose_session`이 꺼져 있으면 `{"exposed": false}`뿐이고, 켜져 있어도 세션을 읽을 수 없으면 `locked`가 없다. `idle_seconds`는 트레이 앱의 하트비트가 90초 이내일 때만 실린다.
- `platform`(#185, `features.platform`)은 장치의 화면을 고른다. `linux`면 서버 프로필(§6.6), 없거나 다른 값이면 Windows로 보고 프로필을 건드리지 않는다. 단 `linux`라도 `features`에 `lock`이나 `awake`가 있으면(로컬 그래픽 세션이 있는 Linux 데스크톱, #187 아이디어 — `features.offers_desktop`) PC 화면에 둔다. `linux`인 PC의 명령 목록(`supportedCommands`)에는 화면 끄기/켜기가 없고, 잠금은 `features`에 `lock`이 있을 때만 있다.
- `features`의 `suspend`·`hibernate`(#191)도 Linux 클라이언트만 싣는다: logind가 시작 때 `CanSuspend`/`CanHibernate`에 `yes`라고 한 것만. `linux`인 PC는 실린 것만 명령 목록에 두고(`commands.offered`), 예약의 명령 목록은 `supportedValues`가 없어 항목을 숨길 수 없으므로 고르거나 예약하면 보내지 않고 "이 PC에서 지원 안 함"이라고 답한다 — 다른 명령으로 바꾸어 보내지 않는다(`common.refuse_unoffered`, 실행 목록·버튼·스위치 끄기의 `offAction`에도 같은 가드). Windows 서비스는 싣지 않고 드라이버도 요구하지 않는다. 이 키를 싣지 않던 Linux rc1·rc2는 두 명령을 잃는다(공개된 Linux 클라이언트는 없었다).
- `features`의 `lock`은 Linux 클라이언트만 싣는다(그래픽 세션이 있을 때 `awake`와 함께). Windows 서비스는 잠금이 늘 되므로 싣지 않고, 드라이버도 잠금 명령에 기능을 요구하지 않는다(`COMMAND_FEATURE`에 없음). 세션이 없어지면(로그아웃) 두 기능이 빠지고 `lock`·`awake`·`awakeoff`는 `501 unsupported`, 켜져 있던 잠들지 않기는 꺼지며 `awake.changed`를 보낸다. Linux 데스크톱의 `session` 블록은 logind의 `LockedHint`와 사용자 이름이다(`idle_seconds` 없음).
- `telemetry`(#188)는 늘 있는 객체 `{"enabled": bool, "cpu_percent", "gpu_percent", "mem_percent", "cpu_watts", "gpu_watts", "watts_readable", "gpu_readable"}`다. 값은 소수 한 자리 숫자이거나, 이 PC에서 읽을 수 없으면(NVIDIA 없음 → `gpu_watts`, RAPL 없음 → `cpu_watts`, 첫 표본 전) `null`. `telemetry.enabled`(Windows 기본 켜짐, Linux 기본 꺼짐)가 꺼져 있으면 `enabled: false`에 다섯 값 모두 `null`이다. `features`의 `telemetry`는 값이 하나라도 있을 때만 실린다. 서비스가 5초마다 표본을 떠 두고 status는 그것을 복사만 한다. 수치 변화는 push를 일으키지 않는다(다른 이벤트의 push와 폴링에 실려 갈 뿐). `gpu_percent`는 가장 바쁜 GPU의 3D·연산 엔진, `gpu_watts`는 GPU 보드 전력의 합이다. `mem_percent`(#199)는 사용 중인 물리 메모리 비율(0–100)이다 — Windows는 `GlobalMemoryStatusEx`의 (전체 − 사용 가능) / 전체(정수인 `dwMemoryLoad`는 쓰지 않는다), Linux는 `/proc/meminfo`의 (`MemTotal` − `MemAvailable`) / `MemTotal`이고 `MemAvailable`이 없으면(3.14 전 커널) `null`. 변화율이 아니라 순간값이라 첫 표본부터 있다. 이 키가 없는 클라이언트(v1.3.0까지)는 "모름"으로 읽는다. `watts_readable`(#194 후속, bool)은 **이 PC가 전력을 읽는가**다: 표본을 뜨기 시작한 뒤(서비스 시작, 텔레메트리를 켬) `cpu_watts`나 `gpu_watts`가 한 번이라도 있었으면 `true`이고, 그 실행 동안은 뒤의 표본이 값을 놓쳐도 `true`로 남는다. 텔레메트리가 꺼져 있으면 `false`. 드라이버는 이것으로 사용률 카드의 전력 줄을 숨긴다(§4.3) — 값 하나가 빠졌다고 줄이 오가지 않도록 서비스 쪽에서 붙들어 둔다. `gpu_readable`(#194 후속, bool)은 같은 규칙의 `gpu_percent`판이다 — GPU 사용률을 한 번이라도 읽었으면 `true`(GPU가 없는 서버, Linux의 Intel 내장 GPU처럼 읽을 곳이 없으면 늘 `false`). 드라이버는 이것으로 GPU 줄을 숨긴다. 두 키가 없는 클라이언트(v1.3.0 rc)는 "모름"으로 읽는다.

### 3.3 `POST /st/v1/command`

```json
// 요청
{ "command": "shutdown", "mode": "default", "minutes": 0 }
// 응답
{ "accepted": true, "executed": true, "schedule": { "active": false } }
```

- `command` — `shutdown` `forceshutdown` `restart` `hibernate` `suspend` `lock` `turnscreenoff` `turnscreenon` `ping`.
- `mode` — `default`(PC에 설정된 유예를 따름) / `immediate`(유예 없이) / `grace`(유예 강제). `forceshutdown`은 언제나 즉시다. 유예 대상은 `shutdown` `restart` `suspend` `hibernate` 넷뿐이다.
- `minutes` — `0`이면 즉시 처리, `1`~`4320`(3일, #89)이면 **예약**으로 바뀌고 출처는 `smartthings`다. 기존 예약은 대체된다. 같은 상한을 `/api/schedule`과 텔레그램 `/shutdown N`, 앱의 예약 탭이 함께 쓴다.
- 유예로 미뤄진 경우 `executed`는 `false`이고 `schedule`이 채워진다.

### 3.4 `DELETE /st/v1/schedule`

`{"cancelled": true}` — 취소할 예약이 없었으면 `false`.

### 3.5 `POST /st/v1/subscribe`, `DELETE /st/v1/subscribe/{id}`

```json
// 요청
{ "callback": "http://192.168.1.20:41234/pc/evt", "ttl_seconds": 600, "driver_version": "1.0.0" }
// 응답
{ "id": "sub-1", "expires_at": "2026-09-22T23:15:00+09:00" }
```

- 콜백은 **`http://`이고 호스트가 요청 출처 IP와 같아야** 하며 사설·링크로컬·루프백 대역이어야 한다. 아니면 `400`.
- TTL은 60~3600초, 생략하면 600초. 같은 콜백으로 다시 구독하면 갱신이고, 같은 호스트의 다른 콜백이 오면 옛 구독을 대체한다.
- 구독은 메모리에만 있다. 서비스가 재시작하면 드라이버의 다음 폴링이 다시 구독한다.
- 콜백 본문:

```json
{ "protocol": 1, "machine_id": "8f1b…", "type": "schedule.created",
  "at": "2026-09-22T23:01:00+09:00",
  "data": { "command": "shutdown", "origin": "smartthings" },
  "status": { …GET /st/v1/status와 같은 문서… } }
```

- 보내는 `type`: `power.stopping|started|resumed`, `schedule.*`, `remote.*`, `system.updated|update_available`, `display.changed`, `session.locked|unlocked`(세션 노출을 켠 경우만).
- 알림 카테고리 필터와 조용한 시간대는 **적용되지 않는다.** 장치 상태는 알림이 아니다.
- `power.stopping`은 종료가 진행되기 전에 **동기로** 보낸다. `data.reason`이 `suspend`/`hibernate`/`shutdown`/`restart`를 구분해 주므로 타일이 "꺼짐" 대신 "절전"을 보여 준다.
  - **마감(재시도 포함)은 reason마다 다르다**(`stapi.StoppingDeadline`): `app_stop`은 **4초**(2초 시도 한 번 + 재시도), 그 밖(OS 종료·재시작·절전·최대 절전)은 **1.5초**. `app_stop`은 OS가 서두르지 않는 단순 서비스 중지이고, 서비스가 멈춘 PC의 포트는 거부가 아니라 침묵(시간 초과)으로 답하므로 이 push가 허브가 "PC 앱 응답 없음"을 알 **유일한** 신호다(플랫폼 노트 "연결 거부와 시간 초과").
  - **본문은 메모리 상태로만 만든다**(`StoppingStatus`). 같은 §3.2 문서지만 WoL 블록은 마지막 어댑터 스캔(나이와 상관없이, 새로 스캔하지 않음, 첫 스캔 전이면 빈 블록), 세션·`update`는 마지막 전체 status 빌드가 본 값이다 — PowerShell·WTS·파일·네트워크를 건드리지 않는다. 나머지 블록은 원래 메모리 값이다. 이유(2026-10-03 실기, rc15): 마감이 본문 생성 전부터 흐르는데, WoL 캐시(1분)가 만료돼 있으면 status 빌드가 PowerShell 스캔(약 1~1.6초, 외부 IP 갱신이 겹치면 최대 +3초)부터 돌아 push가 허브에 닿기 전에 `context deadline exceeded`로 끝났다. 30초 폴링에서는 정지 시점의 약 1/3이 그 경우였고, 스캔 중인 폴링이 있으면 캐시 잠금에 막혀 같은 시간을 기다렸다. 지금은 스캔과 캐시 값 잠금이 분리돼 있어 정지 push가 스캔을 기다리지 않는다. 같은 측정(실제 스캔, 로컬 콜백)에서 수정 전 1.57초·도달 0회, 수정 후 2~12ms.
  - 순서: SCM 정지가 오면 `StopPending`(CheckPoint 1, WaitHint = 일반 정지 5초, 시스템 종료 4초 = reason 조회 1.5초 + push 1.5초 + 여유) → clean-shutdown 기록 → `power.stopping` push → 서비스 종료 채널(`s.stop`) 닫기 → `StopPending`(CheckPoint 2, 알림 버스 정리 6초) → 나머지 정리. push는 서비스의 어떤 부분도 내려가기 전에 나간다.
  - 연결은 매번 새로 연다. 드라이버가 모든 push에 `Connection: close`로 답하므로(`edge/src/push.lua`) keep-alive를 재사용할 수 없지만 LAN 연결은 몇 ms다.
- `reason`을 정하는 순서(#87): ① 최근 2분 안에 이 서비스가 실행한 전원 명령(절전·최대 절전을 아는 유일한 출처) → ② 시스템 종료면 **System 로그의 User32 이벤트 1074**(최근 120초, `wevtutil qe … /f:xml`의 `param5` = Shutdown Type)로 `restart`/`shutdown` 구분 → ③ 시스템 종료면 `shutdown`, 단순 서비스 중지면 `app_stop`(업데이트·제거·서비스 재시작·사용자가 멈춤 — 서비스만 내려가고 PC는 켜져 있다. 드라이버는 `shuttingDown`/`off`로 가지 않고 앱 응답 없음 상태를 바로 보인다). `unknown`은 프로토콜에 남아 있지만 지금 서비스는 보내지 않는다. SCM은 시스템 종료인지만 알려 줄 뿐 재시작인지 전원 끄기인지는 말해 주지 않는다. ②는 ①이 없을 때만, 1.5초 제한으로 돈다(push 마감과 별도로, push 전에).
- 전송은 2초 타임아웃에 재시도 1회, 연속 3회 실패하면 구독을 지운다. 매 이벤트에 전체 status가 실려 드라이버는 차이를 계산하지 않는다.

### 3.6 SSDP와 `GET /st/v1/description`

- 검색 대상: `urn:smartthings-pc-control:device:pc:1`. `ssdp:all`에도 응답하며 응답의 `ST`는 언제나 구체적인 대상이다.
- `LOCATION`은 **M-SEARCH를 받은 인터페이스의 주소**로 만든다(`http://<ip>:<port>/st/v1/description`). `USN`은 `uuid:<machine_id>::<ST>`.
- `MX`는 3초로 상한을 두고 그 안에서 무작위로 지연시켜 답한다. 출처당 1초에 한 번만 답한다.
- 설명 문서는 무인증이고 장치를 만드는 데 필요한 것만 담는다.

```json
{ "protocol": 1, "machine_id": "8f1b…", "hostname": "DESKTOP-ABC",
  "service_version": "v1.1.0", "platform": "windows", "port": 5001, "secret_set": true }
```

- `platform`이 `linux`면 검색이 장치를 처음부터 서버 프로필로 만든다(#185, §6.6).

- 인바운드 **UDP 1900** 방화벽 규칙 *SmartThings PC Control SSDP*는 설치 때 만들고, 서비스가 시작할 때마다 조건 없이 다시 확인한다. 제거는 `uninstall`에서만 한다.
- **응답기는 끌 수 없다(#95).** 장치를 추가할 경로가 검색뿐이므로 서비스가 도는 동안 항상 켜져 있고, 접근 제어는 시크릿과 `allowed_hubs`가 맡는다. 응답한 M-SEARCH의 출처 IP·시각을 메모리에 하나 남기고, 응답기 상태(소켓·방화벽 규칙)와 함께 `GET /api/st/hub`의 `machine_id`·`ssdp: {running, firewall_rule, last_search}`로 내보낸다. 앱은 이것으로 "허브의 검색이 이 PC까지 왔는가"를 보여 준다.

### 3.7 `config.json`의 `smartthings`

전부 핫 리로드다(저장 즉시 반영, 재시작 불필요). SSDP 응답기는 항상 켜져 있으므로
설정이 없다. 예전의 `discovery` 키는 읽어도 무시하고 다음 저장에서 지운다(#95).

| 키 | 기본 | 뜻 |
|---|---|---|
| `allowed_hubs` | `[]` | `/st/v1/*`를 쓸 수 있는 허브 IP. 비어 있으면 모두 허용 |
| `expose_session` | `false` | 잠금 여부·유휴 시간을 status와 푸시에 포함 |
| `expose_session_user` | `false` | 위가 켜져 있을 때 로그인 사용자 이름까지 포함 |
| `wol_mac` | `""` | WoL 매직 패킷을 보낼 어댑터의 MAC. 비어 있으면 서비스가 자동 선택(§3.2 `wol.selected`). `B4-2E-99-45-B4-F5` / `b4:2e:99:45:b4:f5` / `b42e9945b4f5` 모두 받아 대문자 하이픈 형태로 저장하고, 어느 어댑터와도 맞지 않는 값은 자동으로 되돌린다 |

## 4. 장치 모델

한 장치가 한 PC다. 자식 장치는 만들지 않는다(앱 감지는 PC 장치의 감시 목록 카드, §4.2, #123). 표준 capability `switch`와 `refresh`에
커스텀 capability 여섯을 더한다(네임스페이스 `numbersystem53811`, id는 소문자).

| capability | 속성 | 명령 |
|---|---|---|
| `pcPower` | `powerState` enum: `on` `sleeping` `hibernated` `off` `waking` `shuttingDown` `unknown` | – |
| `pcRemote` | `lastAction` enum(= `execute`의 `command` enum), `supportedCommands` string 배열, `lastCommand` string("종료 · SmartThings · 23:05") | `execute(command, mode?, minutes?)`, 인자 없는 `wake` `suspend` `hibernate` `restart` `shutdown` `lock` `screenOff` `screenOn` |
| `pcDefer` | `summary` string, `status` enum `idle`\|`scheduled`, `active` bool, `command` string, `remainingSeconds` int(0~259200), `executeAt` string(`HH:MM`), `origin` string, `planCommand` enum `shutdown` `restart` `suspend` `hibernate`, `minutesPick` enum `-1`(한 값) | `schedule(minutes: 문자열 enum `-1` `0` `5`…`4320`, command?)`, `cancel()`, `setPlanCommand(command)` |
| `pcUser` | `exposed` bool, `summary` string, `locked` bool, `idleMinutes` int, `user` string | – |
| `pcInfo` | `summary` string, `connection` enum `ok` `unauthorized` `unreachable` `incompatible`, `serviceVersion`, `updateAvailable` bool, `wolReady` bool, `lastSeen` string, `message` string, `versions` string | – |
| `pcVersion` | `versions` string("v1.1.0 · 드라이버 1.0", 업데이트가 있으면 " · 업데이트 v1.2.0") | – |

- `execute`의 `command` enum은 서비스 명령 여덟에 `wake`와 `none`, 그리고 #93의 `busyOff` `busyRestart` `busyWake` `busySleep` `busyHibernate`를 더한 열다섯이다. `wake`는 서비스로 나가지 않는 WoL 시퀀스이고, **`none`과 `busy*`는 아무것도 하지 않고 폴링만 한다** — 목록을 고르지 않고 닫으면 휴대폰이 그 줄의 현재 값을 인자로 보내기 때문이다.
- `lastAction`은 **쉬는 값**에 머문다. 평소에는 `none`("명령 선택…"), 전원 전환 중에는 `busy*`("종료 진행 중…")다(§6.9). 무엇이 실행됐는지는 `lastCommand`가 말한다.
- `supportedCommands`(#93)는 명령 목록이 보여 줄 키의 배열이다. 평소에는 메뉴 전체(`wake` `suspend` `hibernate` `restart` `shutdown` `lock` `turnscreenoff` `turnscreenon`), 전환 중에는 지금 쉬는 `busy*` 하나뿐이다 — 그 값은 메뉴 항목이 아니므로 고를 것이 없어지기를 노린다. 프레젠테이션의 `supportedValues`가 이 속성을 읽는다. 확인 전이다(§12, 플랫폼 노트 "supportedValues"). 빈 배열은 쓰지 않는다.
- `schedule`의 `minutes`는 **문자열 enum**이다: `-1` `0`과 프리셋 열여섯(`5` `10` `15` `30` `45` `60` `90` `120` `180` `240` `360` `480` `720` `1440` `2880` `4320`). **`-1`은 무동작**(폴링만), **`0`은 취소**, 나머지는 예약이다. 드라이버는 `tonumber`로 숫자를 되읽는다. `remainingSeconds`의 상한은 가장 긴 프리셋에 맞춘 259200이다.
- 문자열인 이유(#91, 실측): 목록을 고르지 않고 닫을 때 나가는 현재 값은 프레젠테이션의 `argumentType` 변환을 **거치지 않는다.** `schedule(-1)`은 허브에 닿았지만 `schedule("-1")`은 `422 commands[0].arguments[0]: string found, integer expected`로 클라우드에서 막혔다. 그래서 목록이 보내는 인자는 문자열 enum으로 정의하고, 프레젠테이션에서 `argumentType`은 뺀다. 정의가 바뀌었으므로 capability id도 `pcDelay` → `pcDefer`다 — 허브가 정의를 id로 캐시한다(#89에는 같은 이유로 `pcPlanner` → `pcDelay`였다).
- 클라우드가 인자를 정의로 검증하므로 목록이 보내는 값 — 고른 값이든 닫을 때 나가는 현재 값이든 — 이 모두 정의 안에 있어야 한다.
- `minutesPick`은 `-1` 한 값뿐인 enum이고, 예약 시간 목록이 쉬는 자리다. `lastAction`이 `none`에 머무는 것과 같은 이유다 — 목록을 고르지 않고 닫으면 그 줄의 현재 값이 `minutes` 인자로 나간다. 그 전에는 이 줄이 `status`에 묶여 있어 `schedule(minutes: "idle")`이 나갔고, 클라우드가 거부해 "네트워크 오류" 팝업만 떴다.
- `pcDefer.status`는 `active`의 문자열 판이고, 이제 자동화 조건 전용이다. 목록의 `state`는 bool을 읽지 못한다.
- `pcInfo.versions`는 정의에 남아 있고 계속 emit 되지만, 화면에 그려지는 줄은 `pcVersion.versions`다.

### 4.1 v1.2.0 기능 (드라이버 1.1.0, `docs/design/media-notify.md`)

서비스 v1.2.0의 기능은 되도록 **표준 capability**로 드러낸다. 표준은 정의 캐시 문제가 없고(플랫폼 노트 "허브의 정의 캐시") 앱이 슬라이더·토글·버튼을 스스로 그린다.

| capability | 컴포넌트 | 속성 ← status | 명령 → `/st/v1/command` |
|---|---|---|---|
| `audioTrackData` (표준, #118) | main (또는 `media`, §6.6) | `audioTrackData` = `{title, artist?, album?}` ← `media.title/artist/album` — `features`에 `nowplaying`(옵트인)이 있고 제목이 있을 때만. 블록은 있는데 제목이 없으면 `{title: "재생 중인 미디어 없음"}`(옵트인 꺼짐이면 "재생 정보 꺼짐"), 블록이 없으면(#117 이전) 내보내지 않음. 빈 필드는 빼고 `""`는 보내지 않는다 | – |
| `mediaPlayback` (표준) | main (또는 `media`) | `supportedPlaybackCommands` = `play` `pause` `stop` (상수). #118: `playbackStatus` ← `media.status`(`playing`/`paused`/`stopped`, `none` → `stopped`). 블록이 없으면 보내지 않음(`features.PLAYBACK_RESTING`, §12) | `play` `pause` `stop`, `setPlaybackStatus(playing\|paused\|stopped)` → `play`/`pause`/`stop` |
| `mediaTrackControl` (표준) | main | `supportedTrackControlCommands` = `nextTrack` `previousTrack` (상수) | `nextTrack` → `next`, `previousTrack` → `prev` |
| `audioVolume` (표준) | main | `volume` ← `audio.volume`(0–100) | `setVolume(v)` → `volume` + `value`, `volumeUp`/`volumeDown` → `volumeup`/`volumedown`(`value` 없음 = 서비스 기본 5) |
| `audioMute` (표준) | main | `mute` ← `audio.muted` (`muted`/`unmuted`) | `mute`/`unmute`, `setMute(state)` |

| `pcPreset` (커스텀 `numbersystem53811.pcpreset`, #113) | main | `lastPreset` enum `none` `1`…`10`(목록이 쉬는 값), `names` string ← `presets[]` ("1 게임 모드 · 2 방송 시작" / "없음" / 옛 서비스면 "PC 앱 v1.2.0 필요". 이름마다 13자, 넘으면 12자 + "…"라서 열 개의 번호가 모두 200자 안에 든다, 계약 C4), `supportedSlots` string 배열 ← 등록된 슬롯(없으면 `["none"]`) | `run(slot: 문자열 enum none\|1…10)` → `preset` + `value` N |
| `pcWatchList` (커스텀 `numbersystem53811.pcwatchlist`, #123. `pc*.v7`–`v9`의 `pcWatch`를 대신한다, §4.2) | **`apps`** (label "감시 목록") | `summary` string(≤ 60) ← `activity.apps`/`top`: "Steam" / "Steam 외 2"(en "Steam +2") / 실행 중인 것 없음 "없음" / 옵트인 꺼짐 "꺼짐" / 옛 서비스 "PC 앱 v1.2.0 필요". `names` string(≤ 120): "1 Steam · 3 OBS" / "없음" / "꺼짐". `slotOne`–`slotFive` enum `running`/`stopped`/`empty` — 루틴 조건 "감시 1"–"감시 5"(§4.2) | – |
| `switch` (표준, #115) | **`awake`** (label "잠들지 않기") | `switch` ← `awake.on` (`on`/`off`; 블록이 없는 옛 서비스는 `off`) | `on` → `awake` + `value` = 환경설정 `awakeMinutes`(기본 60, 0 = 끌 때까지), `off` → `awakeoff` |
| `pcToast` (커스텀 `numbersystem53811.pctoast`, #108) | main | `lastMessage` string(200자) — status가 아니라 드라이버가 가진다: 마지막으로 보낸 문구, 보낸 적이 없으면 "없음"/"None" | `send(text: string, maxLength 200)` → `POST /st/v1/notify {text}` |
| `battery`, `powerSource` (표준, #116) | **`battery`** (label "배터리", `-battery` 프로필에만) | `battery` ← `battery.percent`(-1이면 내보내지 않음), `powerSource` ← `battery.ac` (`mains`/`battery`). `present`가 거짓이면 아무것도 내보내지 않는다 | – |

- 요청 본문은 `{command, value?}`(`client.action`)이다. `mode`·`minutes`는 보내지 않는다 — 이 명령들은 즉시 실행이고 예약되지 않는다.
- **볼륨·음소거는 읽은 값이 있을 때만** 내보낸다(`audio.available` 참, 또는 `updated_at`이 있음). 서비스가 한 번도 재지 않은 0으로 슬라이더를 끌어내리지 않는다.
- **명령 가드**(`features.refusal`): 마지막 status의 `features`에 해당 기능(`audio`·`media`)이 없으면 보내지 않는다. 키 자체가 없거나, 기능이 없는데 서비스가 `RECOMMENDED_SERVICE_VERSION`보다 낮으면 → "PC 앱 v%s 필요"(§10.1), 새 서비스인데 기능이 없으면 "이 PC에서 지원 안 함" — 단 `audio`·`media`는 서비스가 `media.enabled`일 때만 싣으므로(#104/#105) "미디어 제어 꺼짐" — , `audio.available=false`면 "사용자 없음". 서비스의 거절은 `409 no_user_session` → "사용자 없음", `403 media_disabled` → "미디어 제어 꺼짐", `501 unsupported` → "이 PC에서 지원 안 함", `502 failed`·`504 timeout` → "PC에서 실행 실패"(`features.error_note`, 본문의 `error` 코드로 가른다 — `client.classify`는 5xx를 `unreachable`로 보므로 그보다 먼저). 코드 없는 403은 예전대로 허브 허용 목록이다. 409는 `client.classify`에서 `conflict`다(전에는 `unreachable`로 떨어졌다).
- 막힌 명령은 그 줄의 현재 값을 강제로 다시 내보내고(회전 표시 뒤 오류 방지), `pcInfo.message`·`summary`에 이유를 띄운다(§6.9의 `emit_note`와 같은 모양). 성공하면 바로 폴링하면서 그 줄들을 강제로 내보낸다(`poll.once(..., {force = rows})`).
- 이번 구동에서 아직 status를 읽지 못했으면(허브 재시작 직후) 명령 전에 한 번 폴링한다. 그래도 모르면 "PC에 연결할 수 없습니다".
- 전원 전환 가드(§6.9)는 적용하지 않는다. 종료 유예 중의 볼륨 조절은 해가 없고, 깨우는 중에는 요청이 연결 실패로 끝난다.
- **프리셋 목록(#113)**: 목록 항목은 프레젠테이션에 고정이라 "프리셋 1 (Preset 1)"…"프리셋 10"의 슬롯이고, 비어 있는 슬롯은 `supportedValues: "supportedSlots.value"`로 숨긴다(#93과 같은 실험, §12). 이름은 따로 `names` 상태 줄. 목록이 쉬는 값은 `none`("프리셋 선택…")이고 `run("none")`은 줄에 강제로 답만 한다. 실행에 성공하면 `lastPreset`을 그 슬롯("프리셋 3 실행함")으로 강제로 내보내고, `rows.PRESET_HOLD_SECONDS`(5초) 뒤에 장치별 타이머(`rows.hold_preset`, `preset-reset`)가 `none`으로 되돌리고 `rows.PRESET_REPEAT_SECONDS`(2초) 뒤 타이머(`preset-repeat`)가 한 번 더 보낸다 — 바뀔 때 강제 한 번 + 한 번 더, 그 뒤로는 보내지 않는다(`lastAction`의 규칙, 플랫폼 노트 "강제 이벤트 연발"). 예전에는 5초가 지난 **첫 폴링·푸시**가 되돌려 기본 간격 30초에서 최대 35초 동안 같은 프리셋을 다시 실행할 수 없었다. 그 사이 다른 슬롯을 실행하면 걸린 타이머를 바꿔 끼우고(쌓지 않는다), 타이머를 못 걸면 폴링·푸시가 예전처럼 되돌린다. 5초보다 줄이지 않는 이유: 명령의 응답 폴링(바로, 또는 합쳐진 창이 닫히는 1.5초 뒤 + PC 응답 시간)이 먼저 되돌리지 않아야 하는데 `clock.epoch`이 초 단위라 3초면 실제 2초 남짓에 끝날 수 있다. 그 몇 초 동안 줄이 "3"에 쉬므로 목록을 그냥 닫으면 `run("3")`이 온다. **줄이 보여 주는 바로 그 슬롯의 `run`은 무동작**으로 받는다 — 같은 프리셋을 연달아 두 번 실행하지 않는다. 등록되지 않은 슬롯(루틴)은 보내지 않고 "프리셋 7 비어 있음". 원격은 슬롯 번호만 보낸다(media-notify.md §10).
- **앱 감지(#123, §4.2)**: 켜져 있다는 판단은 `activity.enabled`와 `features`의 `"activity"` 둘 다다(서비스는 옵트인이 켜져 있을 때만 기능을 싣는다, #110). 컴포넌트 `apps`의 카드 하나가 요약·이름·슬롯 다섯을 말한다. 요약은 실행 중인 것 중 **슬롯 번호가 가장 작은** 앱을 이름으로 말한다(`top`이 실행 중인 항목을 가리키지 않으면 가장 작은 번호의 실행 중 항목). 푸시 `activity.changed`(`data`는 status의 `activity` 블록 그대로)도 전체 status를 싣고 오므로 폴링과 같은 경로로 카드가 바로 반영된다. kind 방식(#114, `pcActivity`)도, 앱마다 자식 장치를 두던 v6(`pcApps` + `pcApp`)도 공개된 적이 없어 호환 계층 없이 바뀌었다.
- **잠들지 않기(#115)**: 표준 `switch`가 두 컴포넌트에 있으므로 핸들러는 `command.component`로 가른다 — `main`(또는 없음)은 전원(§6.2), `awake`는 `awake`/`awakeoff`. 기능 가드는 `"awake"`이고 사용자 세션은 필요 없다. 켜져 있는 동안 다시 켜면 지금부터 새 기간이다(media-notify.md §12). 막힌 명령은 토글을 마지막 status의 값으로 강제로 되돌린다. 전원 전환 가드(§6.9)는 적용하지 않는다 — 전원을 움직이지 않는다. 푸시 `awake.changed`로 바로 반영된다.
- **PC 알림(#108)**: 문구는 제어 문자를 공백으로, 연속 공백을 하나로, 양끝을 다듬고 200자(코드 포인트)에서 "…"로 자른다. 비면 보내지 않는다("보낼 문구 없음"). 입력 줄은 `lastMessage`에 묶여 있고 앱은 그 속성의 이벤트를 기다리므로, **`send`마다 그 줄에 강제로 답한다** — 보냈으면 보낸 문구(같은 문구를 두 번 보내도 `state_change`), 거절·실패면 지금 값을 다시. 보낸 문구는 persist 해 재시작 뒤에도 줄에 남고, 폴링·푸시가 강제 없이 다시 내보내 구동마다 첫 번째만 강제된다(`fields.ROWS_FORCED`). 가드는 `"notify"`, 결과 문구는 `pcInfo.message`에만 — 보냈으면 "PC에 메시지를 보냈습니다", 옛 서비스·기능 없음은 §4.1 위의 문구, `403 notify_disabled` "PC 알림 꺼짐", `409` "사용자 없음", `429` "잠시 후 다시"(서비스의 출처별 분당 10회).
- **왜 커스텀 `pcToast`인가**: 처음에는 표준 `notification`을 썼지만 앱이 그 줄을 "텍스트 표시"로 부르고, 표준 capability의 라벨은 장치 쪽에서 덮어쓸 수 없다(플랫폼 노트 "표준 capability"). 그래서 커스텀 capability로 "PC에 메시지 보내기"를 번역 파일에 둔다(media-notify.md §5). 소리내어 읽기는 없앴다 — 그것까지 있던 `pcMessage`(Dev 채널의 `pc.v3`)와 v2의 표준 두 핸들러도 함께 지웠다. 명령만 있던 `pcNotify`(`pc.v4`)는 입력 줄이 속성에 묶이지 않아 회전 뒤 "네트워크 오류"로 끝났고(2026-10-01), 속성을 더하는 것은 정의 변경이라 새 id `pcToast`가 됐다. 셋 다 공개된 적이 없어 옮겨 줄 장치는 개발 장치뿐이고, 그 장치는 첫 `init`에서 v10으로 옮겨진다.
- **배터리(#116)**: 데스크톱에 빈 배터리 카드가 생기지 않도록 배터리는 `-battery` 프로필에만 있다. 폴링·푸시마다 `profiles.apply_battery(device, status.battery.present)`가 장치의 프로필과 status를 비교하고, **연속 두 번**(`profiles.BATTERY_VOTES`) 같은 답이 나와야 같은 스타일의 반대쪽으로 옮긴다(`pc-tv.v10` ⇄ `pc-tv-battery.v10`). 한 번 튀는 값은 무시하고, 거절된 대상은 같은 구동에서 다시 묻지 않는다. 옮기면 1초 뒤 `repaint_soon`(폴링 안에서 요청을 겹치지 않으려고 타이머로). 답은 `fields.HAS_BATTERY`에 persist 해 다음 버전 이전(`ensure`)이 바로 맞는 쪽으로 가게 한다. 옮기기 전의 배터리 이벤트는 컴포넌트가 없어 건너뛰고, 옮긴 뒤의 다시 칠하기가 채운다. 푸시 `battery.changed`는 전체 status를 싣고 온다.

### 4.2 감시 목록 카드 (#123, `features.watch_*`)

감시 목록(media-notify.md §11)은 PC 장치의 컴포넌트 `apps`(label "감시 목록")에 있는 카드 하나다. 슬롯은 1–5이고 번호가 곧 우선순위(1이 가장 높음)이며, 루틴은 "감시 1이 실행 중이 되면 / 꺼짐이 되면"처럼 **슬롯 번호**로 쓴다. 어느 앱이 몇 번인지는 같은 카드의 이름 줄과 PC 앱의 감시 목록 편집기가 말한다 — 프리셋(`pcPreset`)과 같은 방식이다. 왜 자식 장치가 아니라 슬롯인지는 플랫폼 노트 "자식 장치 대신 슬롯"(루틴에서 사용자가 찾는 곳은 PC 장치, 동적인 앱 이름은 조건 라벨이 될 수 없음).

| | |
|---|---|
| 서비스 → 드라이버 | status·모든 푸시의 `activity = { enabled, apps: [ {slot, id, label, running} ], top, scanned }`. `apps`는 slot 순서이고 채워진 슬롯만, `id`는 소문자 프로세스 이름, `top`은 실행 중인 것 중 가장 작은 슬롯의 `id`(없으면 `""`). `scanned`는 지금 설정(목록·칸·라벨, 켜기)으로 스캔이 한 번 끝났으면 `true`, 설정을 바꾸거나 켠 직후 첫 스캔 전에는 `false`(그동안 `running`은 자리표시자다). 꺼져 있으면 `{enabled: false, apps: [], top: "", scanned: false}` |
| 프로필 | `pc*.v10`부터(지금 `pc.v13`·`pc-battery.v13`)의 컴포넌트 `apps`: `numbersystem53811.pcwatchlist` 하나. main의 요약 줄 `pcApps`(v6)는 없앴다. v7–v9는 같은 카드를 옛 id `numbersystem53811.pcwatch`로 썼다: v7은 첫 배치(아래 "미리보기"), v8·v9는 `pcwatch`의 프레젠테이션을 갱신한 뒤의 새 프로필 이름이었지만 화면이 처음 프레젠테이션으로 만들어졌다(§6.6, 플랫폼 노트 "프로필과 화면 생성") |
| capability `pcWatchList` | `summary` string(≤ 60), `names` string(≤ 120), `slotOne`–`slotFive` enum `running`/`stopped`/`empty`. 명령 없음. 정의는 `pcWatch`와 같고, 프레젠테이션은 처음부터 지금의 것(아래)이다 — capability 프레젠테이션은 처음 쓰인 내용으로 굳어 `presentation:update`로는 화면이 바뀌지 않았다 |
| 상세 화면 | 요약("실행 중인 앱") → "감시 1"…"감시 5"(값 "실행 중" / "꺼짐" / "비어 있음", 한국어만) → 이름("감시 이름"). 대시보드 상태 없음 |
| 미리보기 | 메인 화면의 카드는 처음 상태 줄 셋을 1/3 폭에 큰 글씨로 보여 준다(플랫폼 노트 "화면 배치"): **실행 중인 앱 · 감시 1 · 감시 2**. 그래서 이 셋의 값은 한 줄에 드는 길이다 |
| 루틴 조건 | 목록 다섯: "감시 1"…"감시 5", 값은 `running`/`stopped` 둘뿐("실행 중 (Running)" / "꺼짐 (Stopped)", 병기 그대로). `empty`는 기다릴 사건이 아니라 쉬는 값이라 조건에 없다 |

줄이 말하는 것(`features.watch_events`, ko/en은 `i18n`):

| status | `summary` | `names` | `slotN` |
|---|---|---|---|
| 켜짐, 항목 있음 | "Steam" / "Steam 외 1"(en "Steam +1") / 실행 중 없음 "없음". 앱 이름은 13자, 넘으면 12자 + "…"(`WATCH_SUMMARY_LABEL_MAX_CHARS`). 줄 라벨 "실행 중인 앱"이 이미 실행 중을 말한다 | "1 Steam · 3 OBS"(채워진 슬롯 순, 앱 이름마다 13자, 넘으면 12자 + "…" — `SLOT_NAME_MAX_CHARS`, 그래서 다섯 번호가 모두 줄에 남는다. 줄 전체 상한 120자는 그대로) | 채워진 슬롯은 `running`/`stopped`, 나머지 `empty` |
| 켜짐, 목록이 빔 | "없음" | "없음" | 모두 `empty` |
| 옵트인 꺼짐(`features`에 `activity` 없음 포함) | "감지 꺼짐" / "Detection off"(계약 C4 — 그냥 "꺼짐"은 멈춘 슬롯의 값과 같아 앱이 꺼진 것처럼 읽혔다) | "꺼짐" | **보내지 않는다**(마지막 값 유지) |
| 옛 서비스(`features` 없음) | "PC 앱 v1.2.0 필요" | "없음" — 목록이 없다. 요약 줄이 이유를 말하므로 같은 문구를 두 번 쓰지 않는다 | **보내지 않는다** |
| PC 응답 없음, 아직 켜짐(첫 실패) | 그대로 | 그대로 | 그대로 |
| PC 꺼짐·절전 / PC 앱 응답 없음(§6.2 "꺼진 PC의 표시 줄") | "PC 꺼짐" / "PC 절전" / "PC 최대 절전" / "PC 앱 응답 없음" | 그대로 | 그대로 |

- **슬롯은 "켜짐"인 status만 움직인다.** 꺼진 PC·옵트인 꺼짐·옛 서비스에서 슬롯을 "꺼짐"으로 칠하면 가짜 "꺼지면" 루틴이 돈다. 기능을 잠시 끈 것은 앱이 꺼진 것이 아니다. 요약·이름 줄만 이유를 말한다.
- **예외: 시스템 종료·재시작**(계약 C3, `push.apply`): `power.stopping`의 reason이 `shutdown`·`restart`면 `running`인 슬롯을 모두 `stopped`로, **강제로**(`state_change`) 보낸다 — 앱이 정말 꺼졌다. `extras.watch`에도 남아 다시 칠하기가 그 값을 쓴다. 이번 구동에 읽은 status가 없고 푸시에 status도 없으면 허브 캐시의 슬롯 값에서 고른다(`rows.kept_watch`). `suspend`·`hibernate`(앱은 PC와 함께 잠든다), `app_stop`(PC와 앱이 그대로), `unknown`, 네트워크 끊김·시간 초과는 슬롯을 그대로 둔다.
- **빈 문자열은 없다.** 한 번도 칠하지 않은 장치(추가 직후, 이전 직후)의 슬롯은 `empty`, 요약·이름은 "없음"이다(`features.initial_rows`).
- **읽기**(`features.apps_of`): slot 순으로 정렬, 1–5 밖·소수·이미 쓴 번호·빈 `id`·중복 `id`는 버린다. `slot`이 아예 없는 항목(계약 v2 이전의 Dev 서비스)은 목록 순서대로 비어 있는 가장 작은 번호를 받는다 — 서비스가 옛 설정을 읽을 때와 같은 규칙. 라벨은 30자, 비면 `id`.
- **첫 스캔 전의 보류**(`features.watch_state`, 계약 C2): 설정을 저장한 직후(그리고 옵트인을 켠 직후, 서비스가 막 시작했을 때) 그 설정의 첫 스캔까지 모든 항목이 `running: false`로 나오고 `activity.scanned`가 `false`다. `scanned == false`인 동안은 **어떤 슬롯도 `running`에서 `stopped`로 옮기지 않는다**(`stopped`→`running`과 새로 채워진 슬롯은 그대로 받는다). `scanned == true`면 값을 그대로 쓴다 — 목록이 방금 바뀌었어도. 결과는 `extras.watch`에 남고 `state.apply_status`가 그것을 내보낸다.
- **`scanned`가 없는 status**(필드 이전의 서비스)는 예전 추측을 쓴다: 목록(slot·id·라벨)이 직전 status와 다르거나 직전이 "켜짐"이 아니었던 status는 "실행 중"인 슬롯을 "꺼짐"으로 옮기지 않고, 목록이 그대로인 다음 status가 정한다. 목록 편집과 겹친 진짜 종료는 status 하나만큼 늦다.
- **줄은 바뀔 때만 나간다.** 모든 줄이 PC 장치의 `emit.rows`를 지나므로 중복 거르기·실행 첫 전송 강제·순환 재전송·재시작의 상태 캐시 시드(§6.1)가 다른 줄과 똑같다. 행 키는 `apps/numbersystem53811.pcwatchlist.<attr>`이고, 요약 줄은 다시 칠하기의 첫 묶음(`emit.PAINT_FIRST`)에 든다.
- **다시 칠하기**(`poll.repaint`)는 슬롯을 마지막 값으로 칠한다: 이번 구동의 `extras.watch` → 이번 실행에서 보낸 값 → 허브 상태 캐시(`get_latest_state`) → 없으면 `empty`(`poll.kept_watch`). 옵트인이 꺼진 동안의 아이콘 전환이 슬롯을 지어내지 않는다.
- **이전**: `pc*.v6`–`pc*.v9` → `pc*.v10`은 스타일·배터리 쪽을 지키고(§6.6), 새 프로필의 기록이 비어 있으므로 일곱 줄을 모두 다시 칠한다(v7–v9 장치의 카드는 옛 id `pcwatch`였으므로 `pcwatchlist`의 줄은 모두 새로 시작한다). 테스트 기준(§6.1의 측정 조건, `pc-monitor.v10` → `pc-monitor.v10`): 줄 48개를 강제로 한 번씩, 9개씩 5초 간격으로 마지막 줄이 25초, 가장 바쁜 10초 18개, 2분 동안 모두 71개.

**남은 자식 장치 정리.** v6(Dev 채널)은 감시 앱마다 `pc-app.v1` 자식(EDGE_CHILD, 키 = 프로세스 이름)을 만들었다. 지금 드라이버는 자식을 만들지 않고, 남은 것을 지운다(`profiles.remove_child`·`remove_children`).

- 자식으로 보는 장치: `parent_assigned_child_key`가 빈 문자열이 아니거나, 프로필 이름이 `pc-app.`·`pc-display`(#81의 옛 모니터 자식)로 시작하는 장치.
- PC의 `init`·`added`가 `driver:get_devices()`에서 그런 장치를 찾아 `driver:try_delete_device(id)`를 부른다. 자식 자신의 `init`·`added`도 같다. 장치마다 **구동당 한 번**이고 pcall로 감싼다. 허브가 거절하면(`nil, "<이유>"`·예외) 경고 로그 한 줄을 남기고 그대로 둔다 — 그 장치는 아무것도 하지 않으므로 사용자가 앱에서 지우면 된다.
- 자식의 lifecycle(`init`·`added`·`removed`·`infoChanged`·`doConfigure`)과 `refresh`는 PC 경로(이전·폴링·푸시·방출)를 하나도 타지 않는다. 오류도 내지 않는다.
- `driver:try_delete_device`가 이 허브에서 자식을 실제로 지우는지는 §12.

### 4.3 사용률 카드 (#188, `features.load_*`)

PC의 CPU·메모리·GPU 사용률과 소비 전력을 컴포넌트 `load`(라벨 "사용률")에 보인다. 서버 프로필에도 있다(`@desktop` 밖).

- **줄 넷 (v21, #199)**: `pcCpuLoad`(`numbersystem53811.pccpuload`, 속성 `usage`) · `pcMemLoad`(`pcmemload`, `usage`, 라벨 "메모리" / "Memory") · `pcGpuLoad`(`pcgpuload`, `usage`) · 표준 `powerMeter`(`power`, W) 순서. 앞의 셋은 문자열 상태 줄 하나, 명령 없음. 메인 화면의 컴포넌트 카드 미리보기가 처음 상태 줄 셋을 1/3 폭씩 나란히 그리므로(플랫폼 노트 "화면 배치") 미리보기는 CPU · 메모리 · GPU이고, 전력(`powerMeter`, 기록 그래프)은 카드를 열었을 때 나온다. v20까지는 CPU · GPU · 전력이었다. 메모리 줄은 모든 OS가 읽으므로 모든 카드에 있다 — 선택 줄(`CARD_ROWS`, 아래)이 아니어서 이름 축이 늘지 않는다. GPU·전력 줄은 그대로 `-nogpu`·`-nowatt`로 빠질 수 있다.
- **추이 줄은 없앴다 (v19)**: v18에 있던 값마다의 추이 줄(`pcCpuTrend` · `pcGpuTrend` · `pcPowerTrend`, 최근 12분 스파크라인 `▂▃▅▇▆▃`)은 앱에서 어색해 보여 v19에서 뺐다(#194 후속). 추이는 표준 `powerMeter`의 기록 그래프가 맡는다. 세 capability는 계정에 남아 있지만 어떤 프로필도 쓰지 않는다.
- **전력 줄은 `powerMeter` 하나 (#194, v20)**: v17–v19는 커스텀 문자열 줄 `pcPowerDraw`(`pcpowerdraw`, `draw`, "85 W"/"—")를 두고 v18부터 `powerMeter`를 그 뒤에 **함께** 두었다. 앱에서 "소비 전력"(우리 줄)과 "소비전력"(삼성 번역, 바꿀 수 없다 — 플랫폼 노트 "표준 capability")이 나란히 같은 값을 보여 v20에서 `pcPowerDraw`를 뺐다. `powerMeter`만 앱의 기록 그래프와 루틴 조건("전력 200 W 이상")을 준다. `pcPowerDraw`만 하던 것: ⑴ "—"(모름) — 이제 와트를 못 읽는 PC는 줄 자체가 없고(`-nowatt`, 아래), 첫 표본 전·앱 응답 없음에는 마지막 값을 둔다. ⑵ 미리보기 셋째 칸 — v17에서 실측한 것은 커스텀 문자열 줄이었고, 표준 숫자 줄이 미리보기 칸을 차지하는지·어떻게 그려지는지는 **모른다**(§12, Dev 채널에서 확인). CPU·GPU 분리 표시는 원래 없었다(합만 보였다). capability는 계정에 남지만 어떤 프로필도 쓰지 않는다. 값은 와트 합의 반올림이고, **읽은 값이 있을 때만 보낸다** — 모름을 뜻하는 0은 기록 그래프에 가짜 0 W를 그리고 "N W 미만" 루틴을 돌린다. 0을 보내는 것은 PC가 꺼짐·절전·최대 절전일 때뿐이다(CPU·GPU가 실제로 전력을 쓰지 않는다, `rows.offline_rows`, 소유자 확인). 앱이 응답하지 않을 때(`app_down`)·첫 표본 전·와트가 빠진 표본에서는 보내지 않고 마지막 값을 둔다. 순환 재전송에서는 뺐다(`emit.DURATION_ROWS`, #174와 같은 이유: 지속 조건, 그리고 기록 그래프의 중복 점).
- **값**: status의 `telemetry`(`{enabled, cpu_percent, mem_percent, gpu_percent, cpu_watts, gpu_watts, …}`, 값마다 null 가능)에서 `"37%"`(반올림, 100 상한) · `"52%"`(메모리, CPU 줄과 같은 규칙) · `"12%"` · `powerMeter` 85(null 아닌 와트의 합). `mem_percent` 키가 없는 옛 클라이언트(v1.3.0)는 메모리 줄만 `"—"`다. 읽지 못한 값, `enabled: false`, `telemetry` 없는 옛 클라이언트(v1.3.0 전), PC가 꺼짐·절전·앱 응답 없음이면 문자열 줄은 `"—"`다(빈 문자열은 "-"가 되고 앱이 경고하므로 쓰지 않는다). `telemetry` 블록이 없는 status는 카드 레코드를 아예 내지 않는다.
- **카드는 텔레메트리가 켜진 PC에만 (프로필 짝)**: `visibleCondition`은 휴대폰이 무시하므로(플랫폼 노트 "상세 화면") 카드를 숨기는 방법은 컴포넌트가 없는 프로필뿐이다. 그래서 현재 이름마다 `-load` 짝이 있다(§6.6). status의 `telemetry.enabled`(없으면 `features`의 `telemetry`, `features.telemetry_on`)가 두 번 연달아 프로필과 다르면 `profiles.apply_load`가 짝으로 옮기고 되돌린다. 텔레메트리를 끈 PC(Linux 기본값)와 옛 클라이언트는 "—"만 있는 카드를 갖지 않는다. **PC가 켜져 있고 앱이 응답할 때만 옮긴다**(`poll.pc_present`): 꺼지거나 닿지 않는 PC는 카드를 그대로 두고 "—"를 보인다. 켤 때 생기는 "꺼짐" 표시는 두지 않았다 — 꺼졌으면 카드가 없다.
- **읽을 수 없는 줄은 없는 카드 (#194 후속, `-nogpu` · `-nowatt`)**: GPU가 없는 서버(Linux 클라이언트는 amdgpu·NVIDIA만 읽으므로 Intel 내장 GPU도)는 GPU 줄이 늘 "—", 전력 카운터(RAPL·Energy Meter)도 NVIDIA GPU도 없는 PC(AMD CPU+GPU 등)는 전력 줄이 늘 비어 있다. 줄이 보이는 것은 프로필이 capability를 나열하기 때문이므로 숨기는 방법은 그 줄이 없는 프로필뿐이다. 카드의 선택 줄(`profiles.CARD_ROWS`: GPU, 전력)마다 접미사가 있어 `-load` 이름 셋마다 카드 모양이 넷이다: `-load`(CPU·GPU·전력) · `-load-nogpu`(CPU·전력) · `-load-nowatt`(CPU·GPU) · `-load-nogpu-nowatt`(CPU). 축이 카드 안에만 있어 카드 없는 이름에는 없다 — 현재 이름은 3 + 3 × 4 = 열다섯(§6.6).
  - **신호**: status의 `telemetry.gpu_readable`·`watts_readable`(§3.2, `features.card_rows_readable`). 서비스가 "이번 실행에서 한 번이라도 읽었다"를 붙들어 두므로 값 하나 빠진 표본으로 바뀌지 않는다. 키가 없는 옛 클라이언트(v1.3.0 rc)는 값(`gpu_percent`, 와트)이 있으면 `true`, 없으면 **표 없음**(`nil`)이라 숨겨지지 않는다 — 값이 가끔 빠지는 PC가 줄을 잃지 않게. 텔레메트리가 꺼져 있으면 표 없음.
  - **옮기기** (`profiles.apply_rows`, `poll.follow_battery`의 마지막 축 — 플랫폼 → 배터리 → 카드 → 카드 줄, status 하나에 하나): 카드가 있는 장치만, **PC가 켜져 있고 앱이 응답할 때만**(`poll.pc_present`). 줄마다 따로 센다. 숨기기는 `false`가 연달아 두 번 이상 **그리고 첫 `false`부터 3분**(`ROW_OFF_SECONDS`) 뒤 — 서비스는 시작하고 첫 표본까지(카운터는 표본 둘이 있어야 값이 나오고, 없던 카운터는 1분 뒤 다시 찾는다) `false`이므로, 재시작한 PC가 잠깐 줄을 잃지 않게. 그 사이 `true`가 하나라도 오면 처음부터 다시 센다. 되돌리기는 `true` 두 번 연달아(`ROW_ON_VOTES`). 두 줄이 같은 status에서 정해지면(GPU도 와트도 없는 PC) 한 번에 옮기고, 하나만 정해지면 그 줄만 옮기고 다른 줄은 세던 것을 이어 센다. 결과는 `fields.NO_GPU`·`fields.NO_WATTS`(영구)에 남아 카드를 다시 붙이거나(`apply_load`) 세대를 옮길 때(`ensure`) 그쪽으로 간다. 다른 축의 이동(`apply_battery`·`apply_platform`)은 지금 이름의 카드 모양을 그대로 가져간다.
  - **보내지 않기**: 줄이 빠진 카드에는 `emit`이 그 capability의 `load` 레코드를 버린다(`profiles.has_component_capability`) — 서버 프로필의 main(`has_main_capability`)과 같은 방식. 꺼진 PC의 "—"와 0 W도 마찬가지다.
  - **사용자에게**: 다 읽는 PC는 CPU · GPU · 전력(기록 그래프). GPU 없는 서버(CPU 전력은 RAPL로 읽음)는 카드가 생기고 약 3분 뒤 CPU · 전력, 전력을 못 읽는 PC는 CPU · GPU, 둘 다 못 읽으면 CPU 한 줄(메인 화면 미리보기도 그만큼). 그 사이 빠질 줄은 "—"이거나(GPU) 비어 있다(전력). 나중에 읽게 되면(NVIDIA 드라이버 설치 등) 두 번의 status 뒤 줄이 돌아온다 — 새 프로필이라 전력 기록 그래프는 그때부터 쌓인다. 두 신호는 새 클라이언트(`gpu_readable`은 이 변경과 함께 나가는 서비스)에서만 온다.
- **이벤트 예산 (#194, v19–v21)**: 보통 폴링은 표시 문자열이 바뀐 줄만, **줄마다 15초에 한 번까지** 보낸다(`features.LOAD_MIN_SECONDS`, `emit.DAMPED`, 기다림의 4/5가 지나면 됨 — 타이머 오차로 14초에 온 폴링이 한 주기를 더 붙잡지 않게). `powerMeter`(`features.meter_moved`)도 같다. #188의 5포인트(5 W) 문턱은 1로 내렸다 — 작은 변화가 끝내 안 보이고 카드가 멈춘 것처럼 보였다. v18의 60초도 카드가 멈춘 듯 보여 기본 폴링 주기와 같은 15초로 줄였다. "—"로/에서 바뀌는 것은 기다리지 않는다. 비교 대상은 이번 실행에서 마지막으로 보낸 값과 그 시각이고, 한 폴링의 레코드는 `emit.rows` 한 번에 함께 간다. 실행의 첫 전송 강제, 다시 칠하기, 명령 응답은 그대로 최신 값을 강제로 보낸다. 텔레메트리는 폴링에서만 새로 읽고 push를 일으키지 않는다(클라이언트 계약). 순환 재전송(§6.1)에는 `powerMeter`만 빼고 다른 줄처럼 들어간다. `RESYNC_ROWS`·`PAINT_FIRST`에는 넣지 않았다.
  - **물러서기**: 예산 경고(10초 20개, `emit.BUDGET_EVENTS`)가 걸린 10초 창마다 카드의 기다림을 두 배로 늘린다(15 → 30 → 60초, `emit.LOAD_BACKOFF_MAX` 2단계). 경고 없이 5분(`emit.LOAD_BACKOFF_SECONDS`)이 지날 때마다 한 단계씩 돌아온다. 경고를 일으킨 것(다시 칠하기, 명령 몰아치기)은 늦추지 않고 카드만 비켜 준다 — 스스로 움직이는 것은 카드뿐이다. 메모리에만 두므로 재시작은 15초에서 시작한다. 보통의 흐름(다시 칠하기는 나눠 보내고, 재시작의 첫 폴링은 약 6개)에서는 걸리지 않는다. 줄을 한꺼번에 보내는 드문 때(아래 "새 장치의 첫 폴링" 45개 등)에는 걸려 카드가 5분쯤 30초 간격이 되고, 경고 로그 줄에 그때의 카드 간격이 찍힌다.
  - **수치(장치 하나, 분당 최악)**: v18(기본 30초)은 카드 7(값 3 + 추이 3 + 전력 1, 60초에 한 번) + `lastSeen` 2 + 순환 6 = **15**, 10초 주기에서 19. v19(기본 15초)는 카드 16(4줄 × 15초) + `lastSeen` 2 + 순환 6 = **24**. **v20은 카드가 많아야 3줄**이라 카드 12(3줄 × 15초) + `lastSeen` 2 + 순환 6 = **20**, 10초 주기는 카드가 20초 간격이라 17, 물러서면 14(30초)·11(60초). 줄이 빠진 카드는 더 적다(`-nogpu`·`-nowatt` 16, `-nogpu-nowatt` 12). **v21(#199)은 메모리 줄이 더해져 카드가 많아야 4줄** — 최악은 v19와 같은 24(10초 창은 카드 4 + 1 + 3 = 8개로 여전히 경고선 아래)이지만, 메모리는 CPU보다 천천히 움직여 실제로는 대개 그보다 적다. 메모리 줄은 CPU 줄과 같은 규칙(`LOAD_ROWS`, `features.load_moved`, 물러서기)을 탄다. 어느 10초 창도 카드 3 + `lastSeen` 1 + 순환 3 = 7개로 경고선(20) 아래다(`load_test` `test_a_busy_pc_on_the_default_poll_…`가 분당 12·10초 3을 본다). **쉬는 PC**(값이 그대로)는 `lastSeen` 2 + 순환 6 = 분당 8개(10분 80개, 주기 10·15·30초 모두 같다, `budget_test` `test_an_idle_pc_costs_the_same_at_any_fast_poll`), 줄이 약 25개인 서버(`pc-server-load`)는 순환이 단계당 2줄이라 분당 약 6개다. 순환과 `lastSeen`을 시간 기준으로 바꾸지 않았다면 15초 기본에서 쉬는 PC도 분당 12개였다.
- **허브에 정의가 아직 없을 때**: `caps.load`가 id마다 pcall이라 셋이 빠져도 나머지는 등록되고, `emit`이 풀리지 않는 capability의 레코드를 건너뛴다. 명령이 없어 등록할 핸들러도 없다.

## 5. 화면 구성

**대시보드** — 타일의 문구는 `pcPower.powerState`("절전 (Sleeping)", "종료 대기 (Shutting down)" …), 토글은 표준 `switch`다(#101).

- `pcPower` 프레젠테이션의 `dashboard.states`는 `{{powerState.value}}` 하나이고, 대안 문구는 enum 일곱 값 모두에 상세 줄과 **같은** "한국어 (English)" 병기를 쓴다 — 타일과 상세 줄이 다른 말을 하지 않게. `dashboard.actions`는 비워 둔다. 토글은 `switch` capability 자신의 프레젠테이션이 준다.
- 다른 커스텀 capability의 `dashboard.states`는 비어 있다. 타일 자리를 다투지 않는다.
- 이 문구는 #83부터 프레젠테이션에 들어 있었다. #101 시점에 타일이 토글만 보였다면 원인은 프레젠테이션 파일이 아니라 **장치 화면 쪽**이다 — 화면은 장치가 올라탄 프로필 이름으로 굳고(플랫폼 노트 "프로필과 화면 생성"), 자동 생성된 화면이 타일에 무엇을 쓰는지는 아직 재지 않았다. 새 장치의 타일에 문구가 없으면(§12) 프로필(capability 순서 또는 화면 정의) 쪽을 고친다.

**상세 화면** — 앱이 상태 줄과 조작 줄을 각각 한 카드로 모은다.

| 상태 카드 | 값 |
|---|---|
| 전원 상태 | `pcPower.powerState` |
| 마지막 실행 | `pcRemote.lastCommand` |
| 예약 요약 | `pcDefer.summary` |
| 세션 | `pcUser.summary` |
| 상태 | `pcInfo.summary` |
| 버전 | `pcVersion.versions` |

| 조작 카드 | 위젯 |
|---|---|
| 명령 | `pcRemote.execute` 목록(깨우기·절전·최대 절전·재시작·종료·잠금·화면 끄기/켜기). 줄이 쉬는 값은 `lastAction`의 "명령 선택… (Select a command)", 전원 전환 중에는 "종료 진행 중… (Shutting down…)" 계열이고 목록에 담기는 항목은 `supportedCommands`가 정한다(#93) |
| 예약할 명령 | `pcDefer.setPlanCommand` 목록 |
| 예약 시간 | `pcDefer.schedule` 목록(#89: 5·10·15·30·45분, 1·1.5·2·3·4·6·8·12시간, 1·2·3일, 그리고 취소). 줄이 쉬는 값은 `minutesPick`의 "시간 선택… (Pick a delay)" |

| 미디어 묶음 (#107 #118, 표준) | 곡 정보(`audioTrackData`) → 재생·일시정지·정지(실제 상태 반영) → 이전·다음 곡 → 볼륨 슬라이더 → 음소거 토글. 기본은 main, 대안은 컴포넌트 `media`(§6.6) |
| 프리셋 (#113) | `pcPreset.run` 목록(등록된 슬롯만, `supportedSlots`). 쉬는 값 "프리셋 선택… (Pick a preset)", 실행 직후 잠깐 "프리셋 3 실행함 (Preset 3 started)". 상태 카드에 이름 줄 `pcPreset.names` |
| 감시 목록 (#123) | 컴포넌트 `apps`의 카드: 요약("Steam 외 1"), "감시 1"–"감시 5"(실행 중 / 꺼짐 / 비어 있음), 이름("1 Steam · 3 OBS"). 메인 화면의 미리보기는 처음 셋. 루틴 조건은 슬롯 번호(§4.2) |
| PC 알림 (#108, `pcToast`) | 문구 입력 줄 하나: "PC에 메시지 보내기"(`send`). `textField`, 1–200자, 값은 `lastMessage`(마지막으로 보낸 문구, 처음엔 "없음"). 루틴 동작에도 같은 것(명령만) |
| 잠들지 않기 (#115) | 컴포넌트 `awake`의 표준 스위치 토글. 루틴 동작·조건에 그대로 쓴다 |
| 배터리 (#116) | 컴포넌트 `battery`의 표준 `battery`(잔량 %)·`powerSource`(전원 공급원). 배터리가 있는 PC(`-battery` 프로필)에만 |

- 카드 안의 순서는 프로필의 capability 목록 순서를 따른다. 그래서 `pcVersion`이 edge-v1.0 capability의 맨 끝이고, v1.2.0 capability는 그 뒤에 media-notify.md §15 "UI 구성" 순서로 온다(미디어 묶음 → 나머지). 표준 capability의 줄이 우리 상태·조작 카드에 섞이는지, 따로 그려지는지는 §12.
- 라벨은 번역 파일(ko/en)의 `{{i18n…}}` 템플릿이고, **값 문구는 프레젠테이션의 `alternatives[].value`에 "한국어 (English)"로 병기**한다. 앱이 값 라벨에 번역을 적용하지 않기 때문이다.
- 모든 상태 줄은 해당 사항이 없을 때도 문구를 갖는다("없음 (None)", 예약 "없음", 세션 "꺼짐", 버전의 서비스 자리에 `v?`). 빈 문자열은 화면에서 "-"로 보인다.
- **값 문구는 줄 라벨을 되풀이하지 않는다**(#87). 라벨이 이미 "예약"·"세션"이라고 말하고 있고, 값 칸은 휴대폰이 잘라 낸다. 각 줄이 말하는 것:
  - `pcInfo.summary` — "연결됨" / "연결 안 됨 · 시크릿 불일치·응답 없음·버전 불일치" / 어댑터 WoL이 꺼져 있으면 "연결됨 · WoL 꺼짐". PC 앱이 드라이버가 바라는 버전보다 낮으면 끝에 " · 앱 업데이트 필요"("Update app")가 붙는다(§10.1). 시크릿 권장과 새 릴리스 안내는 `pcInfo.message`에만 남는다(당장 할 일이 아니라 읽을 거리다).
    - #102 **가동 시간**: 연결됨이면 `status.uptime_seconds`를 붙인다 — "연결됨 · 3일 2시간" / "Connected · 3d 2h". 1분 미만은 붙이지 않고, 1시간 미만은 "N분"("Nm"), 하루 미만은 "N시간 M분"("Nh Mm", 딱 떨어지면 "N시간"), 하루부터는 "N일 M시간"("Nd Mh", 딱 떨어지면 "N일")이다. 예약 요약(#89)과 같은 단위 사다리다.
    - #102 **마지막 확인**: `unreachable`이고 성공한 폴링이 한 번이라도 있었으면 "응답 없음 · 마지막 확인 12분 전" / "No reply · seen 12m ago". 단위는 가장 큰 하나만("N분 전" → "N시간 전" → "N일 전", 1분 미만도 "1분 전"). 한 번도 응답받지 못한 PC는 예전 그대로 "연결 안 됨 · 응답 없음"이고, 시크릿·버전 불일치도 예전 문구다 — 그 PC는 답은 하고 있으므로 "언제 봤나"가 요점이 아니다. 전원 낱말("꺼짐")은 넣지 않는다(#82, 바로 위 전원 상태 줄의 몫). 영어가 "No response" 대신 "No reply"인 것은 24자 때문이다.
    - **PC 앱 응답 없음**: 연결이 거부됐으면(`app_down`, §3.1) 마지막 확인 대신 고정 문구 "PC 앱 응답 없음" / "PC app not responding"이다. PC는 켜져 있으므로 "언제 봤나"가 요점이 아니고, 메시지 줄이 "PC는 켜져 있지만 PC 앱이 응답하지 않습니다 · PC에서 앱을 다시 실행하세요"라고 할 일을 말한다. 명령이 거부돼도 같은 문구다. `unreachable`로 PC가 꺼짐(§6.2)이 된 뒤의 메시지는 "PC가 꺼져 있거나 네트워크에 연결되지 않았습니다" / "The PC is off or offline"이고, 아직 켜짐인 첫 실패는 예전대로 "PC에 연결할 수 없습니다"다.
    - 시각은 `fields.LAST_SEEN`(epoch 초, persist)에 남는다. 성공한 폴링과 모든 푸시가 쓰지만, 저장된 값이 `fields.LAST_SEEN_STEP`(60초)보다 오래됐을 때만 쓴다 — 줄은 분 단위로만 말하고 persist 필드 쓰기는 허브 쓰기다. 실패한 폴링은 읽기만 한다.
    - **24자 예산**(`state.SUMMARY_MAX_CHARS`, 코드 포인트) 안의 우선순위: WoL 꺼짐 경고 > 앱 업데이트 필요 > 어댑터 이름 > 가동 시간. 넘치면 가동 시간을 먼저, 그다음 어댑터 이름을 뺀다("연결됨 · WoL 꺼짐 (이더넷) · 5분" → "연결됨 · WoL 꺼짐 (이더넷)" → "연결됨 · WoL 꺼짐"). 마지막 확인 줄이 넘치면 예전 문구로 돌아간다.
  - `pcUser.summary` — "사용 중" / "잠김"(유휴 1분부터 " · 23분") / 노출을 끄면 "꺼짐". 서비스가 사용자 이름을 보내 줄 때만 " · kim". PC가 꺼져 있거나 PC 앱이 응답하지 않으면 "PC 꺼짐"·"PC 앱 응답 없음" 등(§6.2 "꺼진 PC의 표시 줄").
  - `pcVersion.versions` — "v1.1.0 · 드라이버 1.0". 드라이버는 major.minor까지만, 화면(프로필) 이름은 넣지 않는다. #92: 성공한 폴링마다 `service_version`을 장치 필드(persist)에 남기고, 연결이 끊긴 동안에도 그 값을 그대로 보여 준다 — 꺼진 PC의 버전은 바뀌지 않는다. `v?`는 **한 번도 응답받지 못한** PC에만 쓴다. 업데이트 꼬리말(" · 업데이트 v1.2.0")은 기억하지 않는다. 있다/없다는 살아 있는 응답만 말할 수 있다.
  - `pcDefer.summary` — "없음" / "종료 · 4분 후"(1분 미만이면 "곧"). #89: 1시간부터는 시간으로("종료 · 2시간 후", "종료 · 1시간 30분 후"), 하루부터는 일과 시간으로("종료 · 1일 3시간 후") 읽는다 — "4320분 후"는 아무도 3일로 읽지 못한다. 누가 걸었는지는 `origin` 줄과 `lastCommand`가 말한다.
- 자동화용 조건은 `powerState`, `pcDefer.status`/`active`/`planCommand`, `pcInfo.connection`, `pcUser.locked`, 감시 목록의 `pcWatchList.slotOne`–`slotFive`("감시 1"–"감시 5", 실행 중/꺼짐, #123). 동작은 `execute`·`schedule`·`setPlanCommand`의 `multiArgCommand`다.

## 6. 드라이버 동작

### 6.1 폴링과 health

- `pollInterval` 환경설정(10초/15초/30초/1분/5분, 기본 15초 — #194에서 30초에서 내림, 사용률 카드의 간격)마다 `GET /st/v1/status`. `refresh`와 모든 명령 직후에도 한 번 돈다.
- 장치가 여럿이면 DNI의 FNV-1a 해시로 시작 시각을 주기 안에 흩어, 같은 초에 모든 PC를 찌르지 않는다.
- **health는 언제나 online이다.** offline 장치는 앱이 회색으로 만들어 Wake-on-LAN을 못 쓰게 한다. PC가 꺼진 것은 `powerState`와 `switch`가 말한다.
- `429`는 아무것도 다시 칠하지 않고 넘어간다. PC는 멀쩡하고 너무 자주 물었을 뿐이다.
- **emit은 모두 `emit.rows` 한 곳을 지나고, 거기서 이벤트 예산을 지킨다**(플랫폼 노트 "이벤트 예산(rate limit)"). 플랫폼은 허브가 버리는 중복 이벤트까지 장치 예산으로 세고, 예산을 넘겨 잃은 값은 허브 캐시만 바꿔 놓아 클라우드가 굳는다. 그래서:
  - 폴링·푸시는 상태 전체를 레코드로 만들지만, `emit.rows`는 이번 실행에서 그 줄(`emit.row_key`)에 마지막으로 보낸 값과 같은 **강제 아닌** 레코드를 내보내지 않는다(`fields.ROWS_SENT`, 표는 정규화된 직렬화로 비교). 강제 레코드는 언제나 나가고, 각 줄의 실행 첫 전송은 여전히 강제다(`fields.ROWS_FORCED`). `poll.repaint`(프로필 변경·이전)는 기록을 비운다.
  - 명령의 후속 폴링은 모두 `poll.answer`를 거친다 — v1.2.0 명령(`run_feature`)·프리셋, #129부터 전원 명령(`run_command`, 무동작 목록 포함)·`switch off`·`schedule`·`cancel`도. 첫 명령은 바로 폴링하고, 1.5초 창 안에 온 명령들은 강제할 줄을 합쳐 창이 닫힐 때 한 번만 폴링한다. 바뀐 줄과 강제 응답 줄만 나가고, 안내 문구(`note`, "예약을 취소했습니다")는 창 안의 마지막 명령 것이다. `switch off`는 토글이 묶인 `switch`·`powerState`로 답한다(유예 중에는 값이 "on" 그대로라 강제가 없으면 회전 표시가 남는다).
  - **순환 재전송**(2026-10-01, `poll.rotate_due`): **모든 줄은 10분 안에 한 번 강제로 다시 보낸다.** 한 단계는 **30초에 한 번**(`emit.ROTATE_STEP_SECONDS`, 폴링 주기가 더 길면 폴링마다 — `poll.rotate_step`; 그 4/5가 지났을 때 — 타이머 오차, 명령의 응답 폴링은 단계를 더하지 않는다), 이번 실행에서 보낸 줄 전부(main·컴포넌트, 줄 키 정렬 순서)에서 커서 다음 K줄을 마지막으로 보낸 값 그대로 강제로 보낸다. K = ceil(줄 수 / (600초 ÷ 단계 간격)), 1 이상 `emit.ROTATE_MAX`(5) 이하 — 줄 약 42개면 K = 3, 한 바퀴 약 7분, 분당 6줄. #194 전에는 단계가 폴링마다였다(10초 주기면 K = 1로 분당 6줄은 같았다). 15초 기본에서 폴링마다였다면 분당 8줄이라 시간 기준으로 바꿨다 — 이제 10·15·30초 주기 모두 분당 6줄이다. 1분 주기면 K = 5, 5분 주기는 상한에 걸려 한 바퀴가 10분보다 길다. 이번 폴링이 막 보낸 줄(`lastSeen`, 바뀐 값)은 건너뛴다. PC가 꺼져 실패한 폴링에서도 돈다. 다시 칠하는 동안은 쉰다. 감시 목록 카드(#123)의 줄도 같은 순환에 든다(컴포넌트 줄 키). 그래서 잃은 이벤트는 허브 캐시가 어떻든 한 바퀴 안에 저절로 낫는다. **단, main `switch`와 `pcPower.powerState`는 순환에서 뺀다**(#174, `emit.DURATION_ROWS`): 루틴의 "10분 이상 꺼짐" 같은 지속 조건은 같은 값의 강제 이벤트에 타이머가 다시 시작되는 것으로 보이고(미실측, 플랫폼 노트 "이벤트 예산"), 한 바퀴가 10분보다 짧아 10분 조건이 끝내 차지 않았다. 두 줄은 값이 바뀔 때, 실행의 첫 전송, 다시 칠하기, 명령 몰아치기 뒤의 `emit.resync`에서만 나간다. 대가: 허브 캐시가 받은 뒤 클라우드가 잃은 두 줄의 값은 한 바퀴가 아니라 다음 전환·드라이버 재시작까지 틀린 채로 남는다. 10분마다 여섯 줄을 보내던 `poll.resync_due`는 이것에 흡수됐다. 10초 안에 명령 셋 이상이면 60초 뒤 사용자가 보는 줄 여섯(`emit.resync`)을 한 번 더 보내는 것과 다시 칠하기 후속은 그대로다.
  - **다시 칠하기는 줄마다 강제 한 번, 나눠서**(#129, 2026-10-01, `poll.repaint_soon`·`emit.paint`): `repaint`가 "첫 전송 강제" 세대를 새로 시작하고 status가 싣지 않는 줄과 마지막 status의 줄을 **큐에 넣는다**. 뒤따르는 일반 폴링의 줄도 큐로 간다(아직 안 보낸 줄은 값만 갱신). 폴링이 끝나면(`emit.paint_start`, 아무도 시작하지 않으면 1초 뒤) 사용자가 먼저 보는 줄(`emit.PAINT_FIRST`: switch, powerState, `pcInfo.summary`, 감시 목록 요약 `apps/pcWatchList.summary`, 음소거·볼륨·재생, 잠들지 않기)을 첫 묶음으로, 나머지를 5초마다 9개씩(`PAINT_BATCH`·`PAINT_SECONDS`) 강제로 보낸다 — 줄 약 42개가 20초 안에 끝나고 10초 창에는 많아야 18개. 다시 칠하는 동안 강제 레코드(명령 응답)는 바로 나가고 큐에서 빠진다. 다시 칠하는 중의 두 번째 다시 칠하기(이전 직후 그 착지 `infoChanged`)는 모든 줄을 큐에 다시 넣고 같은 박자를 이어 간다(예전의 "10초 뒤로 미루기"는 없앴다). 30초·90초 후속은 바뀐 줄 + 위 여섯 줄(`resync`)뿐이고, 새 다시 칠하기는 앞의 후속 타이머를 취소한다. `init`에서 `ensure_rows`가 이미 칠했으면 다시 칠하지 않는다. `infoChanged`는 `args.old_st_store`의 프로필이 지금과 다를 때(또는 비교할 수 없을 때)만 다시 칠한다 — 환경설정만 바뀐 것은 1초 뒤 폴링이 바뀐 줄을 보낸다. 드라이버 없이 부르면(테스트) 예전처럼 한 번에 보낸다.
  - **재시작의 첫 폴링**(#129): 프로필·줄 세대가 그대로인 구동에서는 허브가 재시작을 넘어 보존하는 상태 캐시(`device:get_latest_state`)와 값이 같은 줄을 "이미 보냄"으로 친다(`fields.ROWS_SEED_OFF`). 위 여섯 줄은 캐시와 무관하게 실행마다 한 번 강제, 캐시와 다른 값은 그 실행의 첫 전송이라 강제, 다시 칠하기 뒤에는 쓰지 않는다. 캐시는 클라우드가 잃은 값을 들고 있을 수 있다(2026-10-01 이전에서 실제로 `pcApps.summary`가 그랬다 — 예산 손실, 정전으로 잃은 플래시 쓰기). 그래도 이 건너뛰기는 **남긴다**: 순환 재전송이 건너뛴 줄도 한 바퀴(기본 약 7분) 안에 강제로 다시 보내므로 틀린 캐시의 대가는 그 시간으로 묶이고, 없애면 재시작마다 약 40개 묶음 — 이벤트를 잃게 만드는 바로 그것 — 이 돌아온다.
  - 드라이버가 10초에 20개를 넘게 내면 `log.warn`을 한 번 남긴다. 버리지는 않는다. #194부터는 사용률 카드의 간격도 늘린다(§4.3 "물러서기"). 다시 칠하기를 나눈 뒤로는 정상 흐름에서 경고가 찍히지 않아야 한다(드라이버 없이 한 번에 칠하는 경로만 예외).
  - 테스트 기준 방출 수(같은 v1.2.0 status, `tests/budget_test.lua`): 재시작 첫 폴링 42 → 6, v5→v6 이전이 있는 구동 시작은 #129 전 83개 한꺼번에 → #129 47개 한꺼번에(가장 바쁜 10초 48개) → 9개씩 5초 간격(가장 바쁜 10초 18개, 모든 줄 20초 안, 착지 `infoChanged`가 3초 뒤 오면 18개·25초), 환경설정만 바뀐 `infoChanged` 69 → 0. #123의 v6→v7 이전(컴포넌트 `apps`의 일곱 줄이 더해짐)과 v7→v8, v8→v9, v9→v10 이전은 같은 48줄을 9개씩 5초 간격으로, 마지막 줄 25초, 가장 바쁜 10초 18개(2분 동안 모두 71개). 새 장치의 첫 폴링은 45개(모두 강제). 고른 상태의 정기 폴링은 10분에 26개(`lastSeen` 20 + 여섯 줄 6) → 80개(`lastSeen` 20 + 순환 60, 폴링마다 3개 더) → #194의 15초 기본에서도 80개(`lastSeen`은 30초에 한 번까지 `emit.LAST_SEEN_SECONDS`, 순환은 30초 단계). 간격을 둔 음소거 명령 넷은 12 → 8개(`lastSeen`이 명령마다 따라가지 않는다).

### 6.2 전원 상태 머신

| 이벤트 | 전이 |
|---|---|
| `status_ok` | → `on`, 실패 카운터 0 |
| `unreachable` | `waking`이면 유지, `sleeping`/`hibernated`면 유지, 그 밖에는 **연속 2회**에서 `off`(직전 `stopping` 사유가 절전이면 그 상태 유지). `app_down` 표시를 지운다 |
| `app_down`(연결 거부, §3.1) | 실패 카운터 0(**`off` 쪽으로 세지 않는다**), `app_down` 표시. `shuttingDown`이면 유지(Windows가 서비스를 먼저 멈추고, 네트워크가 내려가면 `unreachable` 2회로 `off`), 그 밖에는 → `on` — 켜져 있던 PC는 그대로, `off`·`sleeping`·`hibernated`·`unknown`·`waking`에서는 PC가 올라왔고 앱만 아직이다. `waking`이었으면 깨우기 타이머를 취소한다("깨우기 실패"가 뜨지 않게) |
| `app_answered` | 401·404 등 PC 앱이 (틀리게라도) 답했다: `app_down` 표시만 지운다 |
| `stopping`(reason) | `suspend`→`sleeping`, `hibernate`→`hibernated`, `shutdown`/`restart`/기타→`shuttingDown`. `shutdown`/`restart`면 실행 중이던 감시 슬롯도 `stopped`(강제, §4.2) |
| `stopping`(`app_stop`, 계약 C1) | 서비스만 멈추고 PC는 켜져 있다(업데이트·제거·서비스 재시작·사용자가 멈춤): **전원 전이가 아니다.** `app_down`과 같다 — 실패 카운터 0, `app_down` 표시, `shuttingDown`이 아니면 → `on`, 그리고 `app_stopped` 표시(이 장애는 앱이 스스로 멈춘 것, §3.1의 `closed` 예외). 표시 전용 줄과 pcInfo가 **곧바로** "PC 앱 응답 없음"이 된다(다음 폴링을 기다리지 않는다, `push.apply_to_device`). 푸시에 실린 status는 기억만 하고 그 줄("연결됨")은 내보내지 않는다. 이어지는 거부는 그대로 둔다. **보류 창 10분**(`APP_STOP_HOLD`, push 시각 `app_stopped_at`부터, `shuttingDown` 중이면 창 없음): 그동안 시간 초과를 포함한 전송 오류는 모두 `app_down`(§3.1) — 전원 `on`, 요약·메시지는 앱 응답 없음, `off` 쪽으로 세지 않는다. 창은 `status_ok`(폴링·push)·`app_answered`·다른 `stopping`(`shutdown`/`restart`/`suspend`/`hibernate`는 각자의 처리로)·10분 경과에서 끝나고, 그 뒤 시간 초과는 평소처럼 2회에 `off`. 시작은 push 로그 한 줄(`PC app on <id> stopped (power.stopping app_stop): app_stop hold 600s`), 끝은 `app_stop hold on <id> ended (elapsed / PC app answered / power.stopping <reason>)` 한 줄. push 시각은 영속 필드 `app_stop_at`에도 적어(창 시작·끝에 한 번씩 쓰기) 창 안의 드라이버 재시작이 `init`에서 이어 간다(`poll.restore_app_stop`) |
| `switch_on` | → `waking`, 직전 상태를 기억 |
| `wake_timeout` | `waking`이면 기억해 둔 직전 상태로 |
| `schedule_cancelled` | `shuttingDown`이면 → `on` (유예 취소가 스위치를 되살린다) |

`switch`는 상태에서 파생된다: `on`·`waking`·`shuttingDown`이면 켜짐, 나머지는 꺼짐.

연결 상태별 화면(2026-10-03 이전 → 이후):

| 상황 | `connection` | 전원 | `pcInfo.summary` | `pcInfo.message` | 표시 전용 줄 |
|---|---|---|---|---|---|
| 첫 실패(시간 초과), 켜져 있던 PC | `unreachable` | `on` 유지 → 같음 | "응답 없음 · 마지막 확인 N분 전" → 같음 | "PC에 연결할 수 없습니다" → 같음 | 마지막 값 → 같음 |
| 두 번째 실패(시간 초과) | `unreachable` | `off` → 같음 | 같음 | "PC에 연결할 수 없습니다" → "PC가 꺼져 있거나 네트워크에 연결되지 않았습니다" | 마지막 값("Steam", 곡, "사용 중 · kim") → "PC 꺼짐" |
| 절전·최대 절전 뒤 실패 | `unreachable` | `sleeping`/`hibernated` → 같음 | 같음 | 같음 | 마지막 값 → "PC 절전"·"PC 최대 절전" |
| 연결 거부(PC 켜짐, 앱 멈춤) | `unreachable` | 2회에 `off` → **`on` 유지**(꺼져 있었으면 `on`) | "응답 없음 · 마지막 확인 …" → "PC 앱 응답 없음" | "PC에 연결할 수 없습니다" → "PC는 켜져 있지만 PC 앱이 응답하지 않습니다 · PC에서 앱을 다시 실행하세요" | 마지막 값 → "PC 앱 응답 없음" |
| 서비스 중지 푸시 `power.stopping` `app_stop` (C1) | 그대로 → `unreachable` | `shuttingDown`(그 전 `unknown`) → **`on` 유지** | "연결됨" → "PC 앱 응답 없음"(푸시 즉시) | → "PC는 켜져 있지만 PC 앱이 응답하지 않습니다 · PC에서 앱을 다시 실행하세요" | 마지막 값 → "PC 앱 응답 없음" |
| `app_stop` 뒤 `closed`/`reset` | `unreachable` | `on` 유지(거부와 같다, §3.1) | 같음 | 같음 | 같음 |
| `app_stop` 뒤 10분 안의 시간 초과(보류 창) | `unreachable` | 첫 번째 `on`, 두 번째 `off` → **`on` 유지**(세지 않는다) | "응답 없음 · …" → "PC 앱 응답 없음" | "PC가 꺼져 있거나 …" → "PC는 켜져 있지만 PC 앱이 응답하지 않습니다 · …" | "PC 꺼짐" → "PC 앱 응답 없음" |
| `app_stop` 뒤 10분이 지난 시간 초과 | `unreachable` | 첫 번째 `on`, 두 번째 `off` | "응답 없음 · …" | 두 번째에 "PC가 꺼져 있거나 …" | 두 번째에 "PC 꺼짐" |

#### 꺼진 PC의 표시 줄

`state.offline_mode`가 `off`·`sleeping`·`hibernated`·`app_down`이면(첫 실패, `waking`, `shuttingDown`은 아니다) 실패한 폴링마다(그리고 `power.stopping` `app_stop` 푸시에서 한 번) `rows.emit_offline`이 살아 있는 PC만 설명하는 줄을 그 문구("PC 꺼짐"·"PC 절전"·"PC 최대 절전"·"PC 앱 응답 없음", en "PC off"·"PC asleep"·"PC hibernated"·"PC app not responding")로 보낸다: 감시 목록 카드의 `summary`, `audioTrackData`의 `title`(이번 실행의 status가 `media` 블록을 실었을 때, status를 아직 못 읽었으면 허브 캐시에 값이 있을 때만 — 칠한 적 없는 줄은 되돌릴 status도 없다), `pcUser.summary`.

- **루틴이 읽거나 목록이 쉬는 줄은 건드리지 않는다**: `switch`·`powerState`(위 표), 감시 슬롯 `slotOne`–`slotFive`(꺼진 PC는 마지막 값을 지킨다, §4.2), `playbackStatus`("정지"로 바꾸면 그 값에 걸린 루틴이 PC가 꺼질 때마다 돈다), `audioVolume`·`audioMute`, 잠들지 않기 스위치, `pcUser.locked`·`user`·`idleMinutes`, 감시 목록의 `names`(어느 앱이 어느 번호인지는 바뀌지 않았다).
- 일반 emit이라 같은 값은 **한 번만** 나간다(§6.1 중복 거르기). PC가 다시 답하면 그 status가 실제 값을 보내고, 값이 다르므로 중복 거르기에 막히지 않는다. 순환 재전송은 마지막으로 보낸 값(이 문구)을 그대로 돈다.
- 꺼진 동안 프로필이 바뀌어 다시 칠하면(`poll.repaint`) 마지막 status의 줄 뒤에 이 문구를 큐에 넣어, 큐에는 이 값이 남는다.

### 6.3 푸시

- 드라이버당 리스너 **하나**를 임의 포트에 열고 `POST /pc/evt`만 받는다. 첫 장치의 `init`에서 시작한다.
- 콜백에 쓸 허브 IP는 `driver:get_ip()`, 없으면 PC 쪽으로 UDP 소켓을 connect 해서 커널이 고른 출발 주소를 읽는다(패킷은 보내지 않는다).
- 구독은 폴링이 성공할 때마다 확인하고 **TTL의 80%**에 갱신한다. 실패하면 조용히 폴링만으로 동작한다.
- 들어온 이벤트는 파싱 즉시 `200`으로 답하고 나서 적용한다. 최상위 `machine_id`로 장치를 찾고, 모르는 것은 버린다.
- 적용 경로는 폴링의 후반부와 같다: `type`이 상태 머신을 움직이고, 실린 `status`가 `state.apply_status`를 통과한다.
- 드라이버가 내려갈 때(`driver_lifecycle` shutdown) 모든 구독을 해지하고 리스너를 닫는다.

### 6.4 Wake-on-LAN

- `switch on`과 `execute(wake)`는 같은 시퀀스다: 매직 패킷을 **즉시·2초 뒤·5초 뒤** 세 번, 포트 **7과 9** 양쪽으로 보낸다.
- **MAC은 세 단계로 고른다**(#97): ① `macAddress` 환경설정 — 사용자가 드라이버에 직접 넣은 값이라 무엇도 밀어내지 못한다 ② 마지막 폴링이 기억한 `wol.selected.mac`(없으면 `adapters[].selected`가 가리키는 행) — 서비스가 고른 어댑터다(§3.2) ③ 그것도 없는 옛 서비스면 예전 추측, 즉 `wol.adapters`에서 `wol_enabled`인 첫 어댑터, 아니면 MAC이 있는 첫 어댑터. ②③은 persist 한다: 깨우는 시점은 PC가 꺼져 있는 시점이라 읽을 상태 응답이 없다.
- **"WoL 꺼짐" 안내는 고른 어댑터 하나를 기준으로 한다**(#97). `wol.selected.wol_enabled`가 답이고(`wol_unknown`이면 안내 없음, #190), `selected`가 없는 옛 서비스에서만 `wol.ready`를 쓴다. 다른 랜카드에 WoL이 켜져 있다고 경고가 가려지지도, 고른 어댑터가 멀쩡한데 경고가 뜨지도 않는다. `pcInfo.message`는 어댑터 이름을 넣어 "이더넷 어댑터에 WoL이 꺼져 있습니다 · SmartThings 탭 확인"(#128 전에는 "네트워크 탭")이라고 쓰고, `pcInfo.summary`는 줄이 `state.SUMMARY_MAX_CHARS`(24자) 안에 들어올 때만 "연결됨 · WoL 꺼짐 (이더넷)"까지 쓴다 — 넘치면 이름을 빼고 "연결됨 · WoL 꺼짐"으로 돌아간다(상세 줄은 말없이 잘린다, 플랫폼 노트 "화면 배치"). #102의 가동 시간은 이름보다 먼저 빠진다(§5).
- 보내는 주소는 `wolBroadcast`(기본 `255.255.255.255`). 공유기가 막으면 서브넷 브로드캐스트를 넣는다.
- 상태는 `waking`이 되고, 그동안은 `pollInterval`과 상관없이 **앞 폴링이 끝나고 5초 뒤**마다 폴링한다(#149, `wol.WAKE_POLL_SECONDS`) — 5분 주기에서도 켜짐이 몇 초 안에 보인다. 응답 없는 폴링은 바뀐 값이 없어 이벤트를 보내지 않고, 순환 재전송은 제 박자(주기마다 한 번)를 지킨다. **180초**(`wol.WAKE_TIMEOUT`, 예전 90초는 느린 부팅을 실패로 판정했다) 뒤에 **한 번 더 폴링**하고, 그래도 `waking`이면 직전 상태로 돌아가며 "깨우기 실패"를 `pcInfo.message`에 쓴다. 그 사이 폴링이나 푸시(서비스의 부팅 알림 `power.started`, §3.5)가 성공하면 타임아웃과 빠른 폴링을 함께 끝내고 평소 주기로 돌아간다. 구독이 끊긴 채 받은 푸시면 1초 뒤 다시 구독한다(`push.resubscribe_if_lapsed`).
- 어댑터의 WoL이 꺼져 있다는 것을 이미 알고 있으면 패킷은 그대로 보내되 미리 안내를 띄운다. 마지막 폴링이 어댑터 이름까지 기억해 두므로(persist) PC가 꺼져 있어도 어느 랜카드를 열어야 하는지 말해 준다.

### 6.5 검색과 식별

- **장치 추가는 SSDP 검색이 유일한 경로다. 검색 전에 PC와 PC Control 서비스가 켜져 있어야 한다**(#94). 인바운드 UDP 1900이 허브에서 PC로 닿아야 하고, 네트워크 프로필은 개인이어야 한다.
- [주변 기기 검색]에서 M-SEARCH를 보내고, 응답한 `LOCATION`마다 설명 문서를 받아 `{ip, port, machine_id, hostname, …}`을 만든 뒤 `machine_id`로 병합한다.
- **`machine_id`가 식별자다.** 이미 그 id를 가진 장치가 있으면 새로 만들지 않고 주소만 갱신한다. `ipAddress`를 손으로 채워 쓰는 장치도 첫 성공 조회에서 id를 기억하므로 나중에 검색이 같은 PC를 찾아도 중복되지 않는다.
- **장치의 `model`이 PC id를 나른다**(#94): `PC Control · <machine_id 앞 8자>`(예: `PC Control · 58bff996`). 라벨은 이름(`<호스트> 컴퓨터`)이고 모델이 id이므로, 앱의 장치 정보 화면에서 Windows 앱 SmartThings 섹션(#95)과 같은 값을 맞춰 볼 수 있다. #94 이전에 만들어진 장치는 폴링이 `machine_id`를 배우거나 확인할 때(`poll.remember_identity`) `try_update_metadata`로 한 번 갱신하고, 쓴 id를 장치 필드에 persist 해 장치당 한 번만 돈다. 허브가 거부하면 옛 모델명을 그대로 두고 다음 기회에 다시 시도한다. **실측(2026-09-26)**: 허브는 갱신을 받지만 클라우드의 `deviceModel`은 바뀌지 않았다(플랫폼 노트). 그래서 id는 실질적으로 **생성 시점에** 들어가며, 채널 공개 전 개발 장치를 지우고 다시 추가하는 §11 절차가 이 경로를 대신한다.
- **아무도 응답하지 않으면 아무것도 만들지 않는다**(#94). 예전에는 자리표시 장치(`PC Control (set IP in settings)`)를 만들었지만, 그것은 "PC가 꺼져 있다"를 장치로 굳히는 일이었고 IP가 빈 장치가 하나라도 있으면 다음 검색을 막았으며 다른 기기를 찾는 검색에도 쓸모없는 장치로 끼어들었다. 대신 `discovery_none`(한국어+영어 한 줄)을 info 로그에 남긴다.
- 검색이 안 될 때 진단 순서: ① PC와 PC Control이 켜져 있는지 → ② 인바운드 UDP 1900 방화벽 규칙 *SmartThings PC Control SSDP*(와 네트워크 프로필 개인) → ③ 앱의 SmartThings 섹션에 찍히는 **'마지막 검색 요청'** 시각 — 허브의 M-SEARCH가 PC에 닿았는지를 말해 준다(#95, 서비스 v1.1.1) → ④ `allowed_hubs` 허브 허용 목록.
- `machine_id`는 같은데 호스트 이름이 다르면(이미지 복제) 경고를 `pcInfo.message`에 띄운다.
- `ipAddress` 환경설정이 비어 있고 `followDiscovery`가 켜져 있으면 검색이 알려 온 주소를 따라간다. `unreachable`이 된 장치는 **장치당 5분에 한 번** 표적 검색을 돈다.
- `config.yml`의 `permissions`에는 `lan`과 `discovery`가 모두 필요하다.
- 검색은 **PC가 켜져 있고 PC Control이 돌고 있을 때만** 응답을 받는다. 0대가 나왔을 때 PC 쪽에서 볼 곳은 앱 SmartThings 탭의 검색 상태 줄이고, 그 값은 `GET /api/st/hub`의 `ssdp: {running, firewall_rule, last_search: {ip, at}}`에서 온다(§3.6). 순서는 앱 켜짐 → 방화벽 규칙 → 마지막 검색 요청 시각 → 허브 allow list.

### 6.6 프로필 이전

- 프레젠테이션이나 capability 목록이 바뀌면 프로필 이름 버전을 올린다(`name: pc.vN`). 커스텀 capability의 프레젠테이션이 바뀌면 그 capability도 새 id로 만든다(이름만 올린 v8·v9는 화면이 바뀌지 않았다). **현재는 `pc.v21`** — 첫 공개 때 v1로 초기화했고(#90, §11), 드라이버 1.1.0의 v1.2.0 capability가 v2를 만들었고(#107), 표준 알림 두 capability를 커스텀 `pcMessage`로 바꾼 것이 v3, 읽기를 없애고 `pcNotify`로 바꾼 것이 v4, 입력 줄을 `lastMessage`에 묶은 `pcToast`로 바꾼 것이 v5(#108, §4.1), kind 방식 `pcActivity`를 요약 줄 `pcApps`(+ 앱마다 자식 장치)로 바꾼 것이 v6, 그것을 컴포넌트 `apps`의 감시 목록 카드 `pcWatch`로 바꾼 것이 v7, 그 카드의 미리보기가 한 줄에 들도록 줄 순서와 값 문구만 바꾼 것(정의는 그대로)이 v8이다(#123, §4.2). v9는 v8과 같은 프로필의 새 이름이었다 — capability 프레젠테이션을 갱신한 직후에 패키징한 v8의 화면이 옛 프레젠테이션으로 만들어져서 다시 만들게 했는데, 10분 뒤의 v9도 옛 프레젠테이션이었다. capability 프레젠테이션은 정의처럼 처음 쓰인 내용으로 굳는다(플랫폼 노트 "프로필과 화면 생성", 2026-10-02). 그래서 v10은 카드를 새 capability id `pcWatchList`(`numbersystem53811.pcwatchlist`, 지금의 프레젠테이션으로 처음 만듦)로 옮겼다. v11·v12는 기본 아이콘을 모니터·스위치로 바꿔 본 세대이고, v13은 아이콘 환경설정을 없앴다(#136, 아래). v14–v16은 Dev 채널에만 나갔다가 롤백된 edge-v1.3.0 시험판이고(`profiles.ROLLBACK`), v17이 사용률 카드와 `-load` 짝(#188), v18이 그 카드의 추이 줄과 `powerMeter`(#194), v19가 추이 줄을 다시 뺀 카드(값 셋 + `powerMeter`)와 환경설정 `pollInterval`의 15초·기본값, v20이 전력 글자 줄 `pcPowerDraw`를 뺀 카드(CPU · GPU · `powerMeter`)와 카드 모양 넷(`-nogpu`·`-nowatt`)이고(#194 후속, edge 1.3.0으로 공개), **v21이 카드 둘째 줄에 메모리 `pcMemLoad`를 더한 것(CPU · 메모리 · GPU · `powerMeter`)**이다(#199, §4.3). v20은 공개되었으므로 열다섯 파일이 고정으로 패키지에 남고, 그 이름들은 `profiles.CARD_GENERATIONS`로 `KNOWN`에 들어가 같은 축(서버·배터리·카드·카드 모양)의 v21로 옮겨진다(예: `pc-battery-load-nogpu.v20` → `pc-battery-load-nogpu.v21`). capability 목록이 바뀌었으므로 v19 이름을 그대로 쓸 수 없다 — 허브의 장치는 v19(Dev 채널)에 있고, 같은 이름의 새 내용은 화면이 바뀌지 않는다(v8·v9). v17–v19는 Dev 채널(edge-v1.3.0 rc)에만 나가 파일을 패키지에서 뺐고, 스물한 이름(v17·v18 여섯씩, v19 아홉)은 `profiles.DEV_ONLY`로 `KNOWN`에 남아 같은 축(서버·배터리·카드·카드 모양)의 현재 세대(v21)로 옮겨진다 — 이름의 `-load`·`-nowatt`도 `-battery`처럼 증거로 쓰고, 영구 필드(`HAS_LOAD`·`NO_GPU`·`NO_WATTS`)가 더한다(`migration_for`). 예: `pc-server-load.v19` → `pc-server-load.v21`(그 뒤 GPU 없음이 정해지면 `-nogpu`), `pc-load-nowatt.v19` → `pc-load-nowatt.v21`. v2–v9·v11·v12·v14–v19는 Dev 채널에만 나가 파일이 패키지에 없다(`profiles.UNSHIPPED_VERSIONS`). v13 파일(`pc`·`pc-battery`·`pc-server`)은 공개 장치가 아직 쓰므로 고정으로 패키지에 남고, v13 장치는 `ensure`로 같은 쪽(배터리·서버)의 v21로 옮겨진다(카드는 `HAS_LOAD`가 켜져 있을 때만, v13 장치는 처음엔 없음 → 첫 status 두 번 뒤).
- 옛 프로필 파일은 패키지에 남긴다. 아직 옮겨지지 않은 장치가 참조한다. 지금은 v1의 `profiles/pc.yml`(`pc.v1`)과 `profiles/pc-<style>.yml`(`pc-<style>.v1`) 열 개, edge 1.1.0의 v10 스무 개(`profiles/pc*-v10.yml`), v13 두 개, edge 1.3.0의 v20 열다섯 개(`profiles/pc*-v20.yml`, #199)이고, 고정이다. v6의 앱 자식 프로필 `profiles/pc-app.yml`(`pc-app.v1`)은 지웠다 — 남은 자식 장치는 드라이버가 지운다(§4.2).
- `init`/`added`가 `profiles.ensure`를 불러 알고 있는 옛 이름의 장치를 현재 프로필로 옮긴다(장치당 드라이버 구동 1회). 모르는 이름은 건드리지 않는다. 옮긴 이름은 이번 구동의 "현재 이름"(`profiles.current_name`)이 되므로, 허브가 `device.profile.name`을 늦게 바꿔도 같은 구동의 배터리 이동이 새 이름에서 출발한다. 옮겼으면 `poll.repaint_soon`.
- 이전 직후에는 capability id가 바뀌었거나 새로 생겨 모든 속성이 비어 있다. `poll.ensure_rows`가 세대 스탬프(`poll.ROWS_VERSION` = `profiles.VERSION`, 지금 `"21"`)를 보고 전 줄을 한 번 다시 칠한다.
- **두 개 (#136)**: 현재 프로필은 `pc.v13`과 배터리 카드가 있는 짝 `pc-battery.v13` 둘이다(배터리 카드는 배터리가 있는 PC에만, #116). 둘 다 카테고리 Switch(`profiles.CATEGORY`)다 — 앱의 순정 "아이콘 변경"은 아이콘 세트가 있는 카테고리에만 생기므로(§7) 아이콘은 사용자가 앱에서 고른다. v1–v12에는 축이 하나 더 있었다: 환경설정 `iconStyle`(#100)의 값마다 카테고리만 다른 프로필(`pc-<style>[-battery].vN`, 세대당 스무 개). 이름 없는 `pc.vN`은 그 세대의 기본 스타일이었다: v10까지 `others`, v11 `monitor`, v12 `switch`(`PAST_DEFAULTS`·`default_style_at`) — 그래서 `pc-monitor.v10`은 있고 `pc-others.v10`은 없다. `KNOWN`은 이 옛 이름들을 `name_for`로 만들어 옮길 수 있게 둔다.
- **서버 프로필 (#185)**: Linux 클라이언트(헤드리스 서버, `docs/design/linux-agent.md` §5)의 `pc-server.vN`(v17부터, v13으로는 공개되지 않았다). main 하나에 `switch` `refresh` `pcPower` `pcRemote` `pcDefer` `pcInfo` `pcVersion`만 있고(`profiles.SERVER_MAIN`), 세션·미디어·프리셋·메시지·감시 목록·잠들지 않기·배터리와 환경설정 `잠들지 않기 시간`, 끄기 동작의 잠금·화면 끄기가 없다. 세대 번호를 같이 쓰므로 화면을 바꾸면 함께 이름이 바뀐다. status의 `platform`이 데스크톱 기능(`lock`/`awake`) 없는 `linux`로 두 번 연달아 오면 `profiles.apply_platform`이 현재 프로필(`pc`/`pc-battery`)에서 서버로 옮기고, `linux`가 아닌 값이나 데스크톱 기능이 있는 `linux`가 두 번 연달아 오면 되돌린다(배터리 쪽은 `HAS_BATTERY`). Windows PC와 `platform`이 없는 옛 서비스는 옮기지 않는다. 데스크톱 기능을 한 번이라도 보인 Linux 장치는 `fields.LINUX_DESKTOP`(영구)에 남아 그 뒤로 서버로 옮기지 않는다 — 로그아웃하거나 재부팅 뒤 로그인 화면에 있는 동안 기능이 빠져도 화면이 서버와 PC 사이를 오가지 않게. 검색은 description에 `features`가 없어 Linux를 서버 프로필로 만들고, 데스크톱이면 첫 status 두 번 뒤 PC 화면으로 온다. 옛 이름(v1–v12, 롤백 이름)은 먼저 `ensure`로 현재 프로필에 온 뒤에 옮겨진다. 서버에는 배터리 짝이 없어 `apply_battery`가 건드리지 않는다(나중에 `pc-server-battery`로 열어 둠). 서버 프로필에 없는 main capability의 레코드는 `emit`이 보내지 않고, 없는 기능의 명령은 지금처럼 `features.refusal`이 막는다.
- **`-load` 짝 (#188, v17)**: 현재 이름 셋마다 사용률 카드(컴포넌트 `load`)가 있는 짝 `pc-load.vN` · `pc-battery-load.vN` · `pc-server-load.vN`이 있다(#194 후속의 카드 모양을 더하면 현재 프로필은 열다섯, 아래). 접미사는 배터리 뒤에 붙인다 — 기존 `pc[-<style>][-battery]` 규칙처럼 축마다 접미사 하나. 이름은 `profiles.target(server, battery, load)` 하나가 정하고, `apply_platform`·`apply_battery`·`apply_load`는 각자 자기 축만 바꾸고 나머지 두 축은 지금 이름에서 가져온다(서버에는 배터리 짝이 없다). 한 status에서는 하나만 옮기고(플랫폼 → 배터리 → 카드 순), 다음 축은 다음 status들에서 옮긴다. 기본은 카드 없음이고, 템플릿의 `# @load-begin`…`# @load-end`가 짝에만 남는다.
- **카드 모양 (#194 후속, v20)**: 카드의 선택 줄 둘(`profiles.CARD_ROWS`: GPU `pcGpuLoad`, 전력 `powerMeter`)마다 접미사(`-nogpu`, `-nowatt`)가 있어 `-load` 이름 셋마다 모양이 넷이다 — `pc[-battery|-server]-load[-nogpu][-nowatt].vN`, 현재 프로필은 3 + 3 × 4 = 열다섯(§4.3). 축이 카드 안에만 있어 카드 없는 이름에는 곱하지 않았다(다른 축처럼 곱했으면 스물넷). 템플릿의 `# @gpu-begin`…`# @gpu-end`, `# @power-begin`…`# @power-end`가 그 줄을 숨기는 이름에서 빠지고, 이름은 `profiles.target(server, battery, load, hidden)`(`hidden` = `{ gpu, watts }`, `load`와 함께일 때만 뜻이 있다)이 정한다. 대안으로 본 것: 줄마다 따로 둔 축(GPU 축·전력 축)을 다른 축처럼 이름 전체에 곱하기(스물넷, 카드 없는 이름의 쓸모없는 짝), 선택 줄을 별도 컴포넌트로 빼기(카드가 둘이 되고 미리보기가 갈린다) — 둘 다 버렸다. 줄이 더 생기면 모양이 2^n으로 늘어나므로 그때는 다시 본다. v19의 `-nowatt` 셋은 세대를 올리지 않고 더한 이름이었다(여섯 이름의 내용이 그대로였다). v20은 `pcPowerDraw`를 빼서 기존 이름의 capability 목록이 바뀌었으므로 세대를 올렸다. v21(#199)은 메모리 줄을 모든 카드에 더해 같은 이유로 올렸다 — 모양은 그대로 넷이다.
- **생성기**: 열다섯 개도 손으로 쓰지 않는다. `# @desktop-begin`…`# @desktop-end` 사이는 서버 프로필에서 빠진다(#185). `tools/gen-profiles.js`가 `tools/profile-template.yml` 하나에서 만든다 — 템플릿 머리 주석을 떼고, `__NAME__`·`__CATEGORY__`를 채우고, `# @battery-begin`…`# @battery-end` 사이는 배터리 변형에만 남기고, 생성 머리 주석을 붙인다. CI의 `npm run check-profiles`(`gen-profiles.js --check`)가 디스크의 파일이 생성기 출력과 같은지 보고, `tests/profilegen_test.lua`는 패키지에 드라이버가 아는 프로필만 있는지, 생성기 소스의 `VERSION`·`CATEGORY`가 `profiles.lua`와 같은지, 현재 프로필이 배치 규칙(카테고리·배터리 컴포넌트·미디어 묶음 순서·소리내어 읽기 없음)을 지키는지 본다. 템플릿이 `profiles/` 밖에 있는 이유: 패키저는 그 폴더의 YAML을 모두 프로필로 올리므로 템플릿이 프로필로 올라간다. media-notify.md §13이 적은 "`profiles/pc.yml` 하나에서"는 이것으로 바뀌었다 — `pc.yml`은 v1 장치가 아직 쓰는 고정 파일이다.
- **미디어 묶음의 두 배치(#118)**: 기본은 main 안이다(`# @media-begin`…`# @media-end` 사이가 제자리에 남는다). `bun tools/gen-profiles.js --media-component`는 그 줄들을 main에서 빼 `# @media-component` 자리에 컴포넌트 `media`(label "미디어")로 옮긴 대안 배치를 쓴다 — Dev 채널에서 두 화면을 비교하려고 패키징할 때만 쓰고 **커밋하지 않는다**(동기 테스트는 기본 배치를 지키므로 실패한다. 비교가 끝나면 플래그 없이 다시 생성). 파일 머리의 `media group: main` / `component media`가 어느 쪽인지 말한다. 두 배치는 프로필 이름이 같으므로 비교는 배치마다 새로 추가한 장치로 한다(이미 v12에 올라탄 장치의 화면은 굳어 있다). 드라이버는 둘 다 받는다: `emit.rows`이 미디어 묶음의 이벤트(`features.MEDIA_CAPS`)를 장치 프로필에 `media` 컴포넌트가 있으면 거기로 보내고, 명령은 컴포넌트와 무관하게 같은 핸들러가 받는다. 확정되면 템플릿을 그쪽으로 고치고 프로필 버전을 올린다.
- 아이콘 전환(`apply_style`)은 v13에서 없앴다(#136). 프로필 이동은 이제 세대 이전(`ensure`)과 배터리 이동(`apply_battery`)뿐이고, 새 프로필은 클라우드 기록이 비어 시작하므로 `poll.repaint_soon`으로 다시 칠한다. 이동이 다시 `infoChanged`를 내므로, 이번 구동에서 옮긴 이름을 기억해 `name_of` 대신 쓰고(허브가 `device.profile.name`을 늦게 바꿔도 되풀이하지 않는다), 거절된 대상은 같은 구동에서 다시 요청하지 않는다. 옛 장치에 남은 `iconStyle` 값은 읽지 않는다.
- **버전을 올릴 때**: 템플릿의 내용, 생성기와 `profiles.lua`의 `VERSION`을 함께 올리고 생성기를 돌린다. `KNOWN`은 v1 이름 열 개, v2–v12 이름 스무 개씩, 현재(v13) 이름 두 개 순이다(`name_for`로 만든다). `migration_for(name, battery)`는 알고 있는 옛 이름을 현재 프로필로 옮긴다 — 스타일은 버리고(#136) 배터리 쪽만 지킨다. 배터리 쪽은 이름에 `-battery`가 있으면 그대로(v2부터), 없으면 호출자가 정한다 — v1에는 배터리 변형이 없었으므로 `ensure`는 `BATTERY_FIELD`가 참일 때만 배터리 쪽으로 옮기고, 아니면 status를 본 뒤의 별도 이동이다(#116). 이름을 믿는 것은 그 장치가 status 두 번이 연달아 같아서야 그 프로필에 갔기 때문이다.
- **컴포넌트**: main이 아닌 컴포넌트(`awake` #115, `battery` #116)의 이벤트 레코드는 `component`를 달고 나가고, `emit.rows`이 `device.profile.components[<id>]`를 찾아 `emit_component_event`로 보낸다. 장치의 프로필에 그 컴포넌트가 없으면(아직 v1, 또는 배터리 없는 변형) 조용히 건너뛴다. 강제 줄 키는 `<component>/<cap>.<attr>`(`emit.row_key`)이다.

### 6.7 여러 PC

- 장치 하나 = PC 하나 = `machine_id` 하나. 시크릿·MAC·브로드캐스트·포트는 모두 장치별 환경설정이다.
- 푸시 리스너는 드라이버당 하나이고 `machine_id`로 라우팅한다.
- 폴링은 DNI 해시로 분산한다.

### 6.8 언어

- 프로필·프레젠테이션의 **라벨**은 번역 파일(ko/en)이 담당하고, 값 문구는 병기 문자열이다.
- 드라이버가 만드는 **문장**(`pcInfo.message`, 요약 줄, `lastCommand`, `origin`)만 `language` 환경설정을 따른다. 드라이버는 허브 로케일을 읽을 수 없으므로 `auto`는 한국어다.

### 6.9 전환 중 동작 (#93)

PC가 **전환 중**일 때는 명령 목록이 "진행 중"으로 읽히고, 추가 명령은 서비스로
나가지 않는다. 종료 유예에 들어갔거나 WoL로 켜는 중인데 목록·토글이 평소처럼
열려 있으면, 사용자가 보내는 두 번째 명령은 이미 도는 명령과 경합하거나 이미
없는 PC에 닿는다. 앱에는 줄 비활성화·로딩 상태가 없으므로(플랫폼 노트
"supportedValues") 다음 셋으로 근접시킨다.

**무엇이 전환인가** (`state.is_transitioning`)

- `powerState`가 `shuttingDown` 또는 `waking`.
- **또는** 유예 중. `switch off`(과 `default`/`grace` 모드의 `execute`)는 서비스가 유예만큼 미뤄 두므로 `executed: false`와 함께 **예약으로 돌아온다**(§3.3). 그동안 `powerState`는 여전히 `on`이고, 전환의 유일한 흔적은 곧 실행될 예약뿐이다. 그래서 **`remaining_seconds ≤ 유예 길이`이고 명령이 `shutdown`·`forceshutdown`·`restart`·`suspend`·`hibernate`인 활성 예약**을 전환으로 친다.
- **유예 길이는 서비스가 알려 준다.** status의 `grace.seconds`(§3.2, 기본 5분, 최대 30분)가 그대로 상한이다(`state.grace_limit`). 짐작하면 양쪽으로 다 틀린다 — 5분 유예를 건 PC는 앞의 3분 동안 멀쩡해 보이고, 넉넉히 잡은 고정값은 사용자가 일부러 건 짧은 예약까지 삼킨다. **같은 "4분 남음"이 5분 유예를 쓰는 PC에서는 전환이고 60초 유예를 쓰는 PC에서는 예약**이다. `grace.enabled`는 보지 않는다 — `execute(mode: "grace")`는 기본 설정과 무관하게 유예를 강제하므로 쓸모 있는 절반은 길이다.
- `grace` 블록을 보내지 않는 옛 서비스에만 고정 폴백 `state.GRACE_SECONDS`(120초)를 쓴다. 기본 60초 유예를 여유 있게 덮는 값이다.
- **사용자가 건 예약은 전환이 아니다.** 3일 뒤 종료가 걸린 PC는 평범하게 쓰는 PC다. 유예 길이 상한이 그 둘을 가른다.
- `state.remember_schedule`이 `active`·남은 초·명령·유예 길이 넷을 폴링과 푸시에서 함께 기억한다. 유예 길이는 status가 실어 줄 때만 덮어쓴다(끊긴 푸시 본문 때문에 이미 배운 값을 잃지 않는다). `schedule_cancelled`는 예약 셋을 지우므로 취소하면 전환도 끝난다.

**① 목록이 쉬는 값** — `lastAction`이 `none` 대신 `busy*`가 된다.

| 전환 | 값 | 문구 |
|---|---|---|
| `waking` | `busyWake` | 켜는 중… (Waking…) |
| 재시작(`power.stopping` reason 또는 유예 중인 명령이 `restart`) | `busyRestart` | 재시작 진행 중… (Restarting…) |
| 절전 `suspend` | `busySleep` | 절전 진행 중… (Going to sleep…) |
| 최대 절전 `hibernate` | `busyHibernate` | 최대 절전 진행 중… (Hibernating…) |
| 그 밖의 종료 | `busyOff` | 종료 진행 중… (Shutting down…) |

`busy*`는 `execute`의 인자이기도 하다 — 목록을 고르지 않고 닫으면 그 줄의 현재 값이
나가므로, `none`과 똑같이 **무동작**이어야 한다. 목록의 **명령 쪽 항목은 아니다.**
전환이 끝나면 `none`으로 돌아온다. 폴링뿐 아니라 실패한 폴링·푸시·`switch on`·깨우기
타임아웃도 이 값을 따라 움직인다 — `waking` 동안에는 폴링이 계속 실패하므로 성공
경로만으로는 줄이 멈춰 있다.

`lastAction` 재전송 규칙은 둘뿐이다(2026-09-26 실측으로 다시 좁혔다, 플랫폼 노트
"강제 이벤트 연발"):

- **쉬는 값이 바뀌면** 강제로(`state_change`) 내보내고, **다음 폴링에 한 번 더** 같은 값을 강제로 내보낸다(`fields.LAST_ACTION_CONFIRM`). 반드시 닿아야 하는 것은 전환의 끝을 말하는 `none`이고, 실측에서 잃은 것도 그것이다. 바뀐 값을 강제해도 손해가 없다 — `state_change`는 "같아 보여도 전달하라"는 뜻일 뿐이다.
- **바뀌지 않았으면 아무것도 보내지 않는다.** 예외는 앱이 회전 표시를 띄운 채 기다리는 **명령의 응답**(`rows.answer_action`) 하나뿐이고, 그것이 갚을 재전송이 남아 있으면 같이 갚는다.

한 번의 반복을 타이머가 아니라 장치 필드로 두는 이유: `ensure_action`은 푸시·WoL
경로에서도 불리므로 타이머를 걸 `driver` 핸들을 받지 않고, 다음 폴링은 멀지 않다.

**② 항목 숨김 실험** — `supportedCommands`(string 배열)를 프레젠테이션의
`supportedValues`가 읽는다. 평소에는 메뉴 여덟, 전환 중에는 지금 쉬는 `busy*`
하나뿐이다. 확인 전이고(§12), 먹지 않아도 ①과 ③은 그대로 성립한다. 빈
배열은 쓰지 않는다(플랫폼 노트).

**③ 드라이버 가드** — 전환 중 막히는 것과 통과하는 것:

| | |
|---|---|
| 막힌다 | `execute(<명령>)` 전부(`lock`·화면 켜기/끄기 포함 — 떠나는 PC도, 아직 뜨지 않은 PC도 못 한다), 인자 없는 명령들, `switch off`, `schedule(N>0)`, `setPlanCommand` |
| 통과한다 | `refresh`, `cancel()`, `schedule("0")`(취소)·`schedule("-1")`(무동작), `execute("none")`·`execute("busy*")`, **`switch on`과 `execute("wake")`** |

`switch on`은 언제나 통과한다. `shuttingDown` 중에는 §6.2의 "유예 취소가 스위치를
되살린다"가 바로 그 줄이고, `waking` 중에는 매직 패킷을 한 번 더 보내는 것뿐이다.
`execute("wake")`는 같은 시퀀스이므로 같이 통과한다.

막힌 명령은 ⑴ 그 명령이 들어온 줄을 **쉬는 값으로 강제 재전송**하고(그러지 않으면
앱이 회전 표시 뒤 오류로 끝난다, 플랫폼 노트), ⑵ `pcInfo.message`와
`pcInfo.summary`에 "종료 진행 중 · 끝난 뒤 다시 시도"를 띄운다. 다음 폴링이 원래
문구로 되돌린다. 서비스로는 아무것도 나가지 않는다. `setPlanCommand`는 서비스로
나가는 명령이 아니지만, 지금 돌 예약을 다시 겨누는 것도 "앱은 받았는데 아무 일도
없는" 같은 종류라 막고 줄은 **원래 값**으로 답한다.

표준 `switch` 토글은 회색 처리가 불가하므로 ③으로만 처리한다. `shuttingDown`
동안 스위치는 §6.2에 따라 여전히 `on`이므로, 거부된 끄기는 그 값을 강제로 다시
내보내 토글이 제자리로 튕겨 나간다.

## 7. 환경설정

| 이름 | 종류 | 기본 | 뜻 |
|---|---|---|---|
| `ipAddress` | string | `""` | PC의 IPv4. 비우면 SSDP가 알려 준 주소를 쓴다. 채우면 언제나 우선 |
| `followDiscovery` | bool | 켬 | SSDP가 다른 주소를 알려 오면 따라간다 |
| `port` | integer | `5001` | 서비스 명령 포트 |
| `secret` | string | `""` | `X-PC-Secret`으로 보낼 시크릿. Edge에 비밀번호 입력 타입이 없어 입력 중 보인다 |
| `macAddress` | string | `""` | WoL용 MAC. 비우면 서비스가 보고한 어댑터를 쓴다 |
| `wolBroadcast` | string | `255.255.255.255` | 매직 패킷을 보낼 주소 |
| `pollInterval` | enum | `15` | 10 / 15 / 30 / 60 / 300초 (#194: 기본 30 → 15) |
| `offAction` | enum | `shutdown` | 스위치를 끌 때 보낼 명령 |
| `buttonMode` | enum | `default` | 명령 목록의 유예 처리: 설정된 유예 따름 / 즉시 |
| `language` | enum | `auto` | 문구 언어(auto = 한국어) |
| `awakeMinutes` | integer 0–1440 | `60` | 잠들지 않기 스위치를 켰을 때의 기간(분). 0 = 끌 때까지(#115) |

**아이콘(#100 → #136)**: 장치 아이콘은 프로필의 카테고리로 정해지고, `Computer` 카테고리는 API가 거부한다. 앱의 순정 "아이콘 변경"은 아이콘 세트가 있는 카테고리(Switch · SmartPlug · Light · 센서류 등, 공식 목록 없음)에만 생긴다 — Others와 SmartMonitor에는 없다(v11 실측). 그래서 v1–v12의 환경설정 `iconStyle`(카테고리만 다른 프로필 열 개로 갈아타기)을 v13에서 없애고 카테고리를 Switch 하나로 고정했다. main의 첫 capability가 실제 스위치(켜기 = WoL, 끄기 = `offAction`)라 카테고리도 맞다. 사용자는 앱의 장치 편집에서 아이콘을 고른다(2026-10-14 실측: Switch에서 메뉴가 생김). 안드로이드 앱은 Others로 시작한 장치의 카테고리 전환을 TV · 스위치일 때만 반영했다는 제보도 있었다(#136). 각 카테고리의 실제 아이콘은 §12.

Edge 환경설정에는 로케일별 변형이 없어 제목·설명을 "한국어 (English)"로 병기한다.

## 8. 보안

- 시크릿은 헤더로만 오가고 로그·푸시 본문에 남지 않는다. 이벤트 필드 중 시크릿과 같은 값은 전송 전에 제거한다.
- status는 시크릿의 **설정 여부**만 알린다. 시크릿이 비어 있으면 드라이버가 안내를 띄운다.
- 허브 허용 목록, 콜백 호스트 = 요청 출처 + 사설 대역 검증, 출처별 레이트 리밋.
- `description`은 무인증이지만 버전·호스트 이름·포트만 담고, 허브 접속 기록(GUI의 "연결된 허브")을 갱신하지 않는다.
- 세션 정보는 옵트인이고, 사용자 이름은 한 겹 더 옵트인이다.

## 9. 테스트

- **Go** — `st_api_test.go`(인증·허용 목록·명령 모드·예약·취소·status 스키마), `st_push_test.go`(구독 검증·TTL·연속 실패 제거·`power.stopping` 동기 전송), `service/stapi/ssdp_test.go`(M-SEARCH 파싱·응답·레이트 리밋), `firewall_test.go`.
- **Lua** — `edge/tests/run.lua`가 전 모듈을 돈다. 상태 머신 전이, status→이벤트 매핑, 오류 분류, 푸시 본문 파싱과 갱신 타이밍, WoL 패킷 바이트, 검색 판정, 프로필 이전, i18n.
  `capabilities_test.lua`는 **정의·프레젠테이션·드라이버가 서로 맞는지**를 지킨다: emit 하는 속성이 정의에 있는지, 목록의 키가 인자 스키마를 통과하는지, `state`가 bool에 묶이지 않았는지, 값 라벨이 병기인지, 상태 줄이 빈 문자열로 나가지 않는지.
  `profilegen_test.lua`(#107)는 패키지 내용과 현재 세대 프로필의 배치 규칙을 보고(생성기 출력과의 일치는 CI의 check-profiles), `features_test.lua`(#107~#118, #123)는 v1.2.0 기능의 status → 이벤트, 명령 매핑, 가드와 오류 문구, 컴포넌트 배선, 배터리 프로필 이동, 감시 목록 카드(줄·슬롯 정렬·보류·마지막 값 유지)를 본다. `profiles_test.lua`는 남은 자식 장치 지우기(구동당 한 번, 실패를 견딤)와 v6–v9→v10 이전도, `budget_test.lua`는 방출 수(§6.1)를 본다.
- **다시 칠하기**(`poll.repaint`)는 v1.2.0 줄을 이번 구동에서 마지막으로 읽은 status(`extras.last_status`)로 칠한다. 한 번도 읽지 못했을 때만 쉬는 기본값(잠들지 않기 `off`, 감시 목록 요약 `없음` …)이다 — 강제로 나가는 `off`는 그 스위치를 조건으로 쓰는 루틴을 돌린다. 감시 목록의 슬롯은 마지막 값으로 칠한다(§4.2).
- 실행: `cd edge && npm test`(CI) 또는 `bun tools/lua.js tests/run.lua`. 문법 검사는 `tests/syntax.lua`. `--src build/edge/src`를 붙이면 주석 뗀 패키지 트리로 같은 테스트가 돈다(CI는 lua5.3으로 둘 다).
- 실기 검증: 채널에 올린 뒤 허브에서 검색·스위치·명령·예약·취소·푸시·프로필 이전을 확인한다.

## 10. 배포

- `.github/workflows/edge.yml` — push/PR에서 Lua 테스트·문법 검사(fengari·lua5.3, lua5.3은 빌드 트리로도)·luacheck·프로필 동기 검사. `edge-vX.Y.Z` 태그에서 태그와 `src/driver_version.lua`가 일치하는지 검증한 뒤 `node tools/build.js` → `edge:drivers:package build/edge` → `edge:channels:assign` → 릴리스 자산 첨부. 로컬 배포도 같다: `node tools/build.js && smartthings edge:drivers:package build/edge`.
- 필요한 저장소 시크릿: `SMARTTHINGS_TOKEN`(Devices·Drivers·Channels 권한 PAT), `ST_CHANNEL_ID`.
- 드라이버와 서비스는 **따로 버전을 매긴다.** 드라이버는 채널로, 서비스는 GitHub Release로 나간다.
- capability 정의·프레젠테이션·번역은 드라이버 패키지에 들어가지 않는다. 계정에 올리는 것은 `tools/sync-capabilities.sh`(갱신)와 `tools/create-capabilities.sh`(최초 생성)다.

### 10.1 버전 짝 맞춤

허브의 드라이버는 채널이 자동으로 올리지만 PC 앱(서비스)은 사용자가 올린다. 그래서 드라이버가 PC 앱보다 앞서는 때가 늘 있고, 드라이버는 두 기준으로 그 차이를 말한다(`features.lua` 맨 위, 사용자에게는 "서비스"가 아니라 "PC 앱").

| 상수 | 뜻 | 아래면 |
|---|---|---|
| `MIN_SERVICE_VERSION` (`1.1.0`, `poll.MIN_SERVICE_VERSION`) | 프로토콜 바닥. 이보다 낮으면 말이 통하지 않는다 | **거절**: 연결 "버전 불일치", 안내 "PC 앱 v1.1.0 이상 필요". 드라이버가 낮으면 "드라이버 업데이트 필요 (허브)" |
| `RECOMMENDED_SERVICE_VERSION` (`1.2.0`) | 드라이버가 쓰는 기능의 서비스 버전 | **권유**: 전원·예약은 그대로 되고, 요약 끝 " · 앱 업데이트 필요", 안내 "PC 앱을 v1.2.0 이상으로 업데이트하세요"(`update.latest`가 더 새것이면 " (최신 v1.2.1)"), 새 기능 줄과 거절 "PC 앱 v1.2.0 필요" |

- 비교는 `service_version`의 major.minor.patch만 본다. `v1.2.0-rc14`는 `1.2.0`이라 rc 빌드는 권유를 받지 않는다. `dev`나 빈 값은 판단하지 않는다 — 단 `features`가 아예 없는 status는 v1.2.0 전 서비스이므로 낮은 것으로 본다.
- `pcInfo.message`에서 권유는 오류·불일치 바로 다음, WoL 꺼짐보다 앞이다(`state.MESSAGE_ORDER`의 `app_update`). PC 앱이 충분히 새것인데 새 릴리스가 있으면 예전 자리(WoL 다음)의 "PC 앱 업데이트 v1.2.1 있음"이다.
- **올리는 때**: 드라이버가 새 서비스 기능(새 `features` 이름, 새 명령·블록)을 쓰기 시작하는 커밋에서 `RECOMMENDED_SERVICE_VERSION`을 그 서비스 버전으로 올린다. 문구는 모두 이 상수에서 만들어지므로(i18n에 버전을 적지 않는다, `i18n_test`가 지킨다) 상수 하나만 바꾼다. 그보다 낮은 PC에서 목록에 없는 기능은 "이 PC에서 지원 안 함"이 아니라 "PC 앱 v%s 필요"가 된다. `MIN_SERVICE_VERSION`은 프로토콜(`client.PROTOCOL`)이 바뀔 때만 올린다.
- 릴리스 순서는 앱 먼저다(CONTRIBUTING.md "릴리스 순서"): 권유 문구가 가리키는 버전이 GitHub Latest에 있어야 한다.

## 11. 첫 공개 때 정한 것 (edge-v1.0.0)

- 프로필 이름은 공개 때 `pc.v1`로 초기화했다(#90). 개발 허브의 장치는 지우고 다시 추가했다. 이 절차가 생성 시점에 정해지는 모델명(§6.5)의 갱신도 대신했다. 이후 화면이 바뀌면 v2부터 올린다.
- 공개된 capability id는 바꾸지 않는다. 정의를 바꾸려면 새 id다(플랫폼 노트).
- 채널 이름은 `Protomothis`, 초대 링크 `https://bestow-regional.api.smartthings.com/invite/Kr2zNWYgpp2A`(만료 없음)는 README·edge README·Wiki에 적는다.

## 12. 남은 실측

기기에서 아직 확인하지 않은 것. 확인되면 해당 절과 플랫폼 노트에 결과를 적고 여기서 지운다. 드라이버 1.1.0 항목의 자세한 목록은 media-notify.md §16.

- `supportedValues`로 명령 목록·프리셋 슬롯을 줄이는지(#93, #113, 플랫폼 노트).
- 사용률 카드(컴포넌트 `load`)의 메인 화면 미리보기가 CPU · GPU · 전력 세 칸을 한 줄씩 보이는지, `-load` 짝으로 옮길 때·되돌릴 때 카드가 생기고 사라지는지(#188, §4.3).
- #194(v19): 미리보기가 v17처럼 값 셋(CPU · GPU · 전력)인지 — 표준 `powerMeter`가 카드 앞쪽으로 끌려가지 않는지; v18 → v19 이전 뒤 추이 줄이 상세에서 사라지는지; 컴포넌트 `load`의 `powerMeter` 줄을 누르면 기록 그래프가 나오는지, 루틴 조건에 '전력'이 나오는지; 환경설정을 건드리지 않은 장치의 `pollInterval`이 새 기본값 15초를 따르는지(허브가 옛 기본 30을 값으로 저장해 두었는지 모름); 허브 logcat에 `event budget` 경고가 없는지.
- #194(v20): **표준 `powerMeter` 줄이 컴포넌트 카드 미리보기의 셋째 칸을 차지하는지**, 차지하면 "85 W"처럼 한 줄에 드는지(v17의 실측은 커스텀 문자열 줄이었다, 플랫폼 노트 "화면 배치") — 아니면 미리보기는 CPU · GPU 두 칸이다; `-nogpu` 카드의 미리보기가 CPU · 전력인지; v19 → v20 이전 뒤 "소비 전력"(`pcPowerDraw`) 줄이 상세에서 사라지는지; 이 홈서버(GPU 없음, RAPL 있음)가 새 Linux 클라이언트에서 약 3분 뒤 `pc-server-load-nogpu.v20`으로 가는지.
- #199(v21): 미리보기가 CPU · 메모리 · GPU 세 칸이고 전력(`powerMeter`)은 카드를 열어야 보이는지; `-nogpu` 카드의 미리보기가 CPU · 메모리 · 전력인지; v20 → v21 이전 뒤 메모리 줄이 생기고 옛 클라이언트(v1.3.0)에서는 "—"인지.
- 대시보드 타일에 전원 상태 문구가 보이는지(#101), 카테고리별 실제 아이콘(#100).
- 표준 capability 줄(미디어 묶음)이 상태·조작 카드와 섞이는지, 값이 없는 재생 줄의 모양(`features.PLAYBACK_RESTING`, #107, #118).
- 서비스를 멈춘 PC에 허브가 연결하면 실제로 `connection refused`(또는 `refused`가 든 문구)를 받는지, `closed`로 적히는지, 꺼진 PC는 시간 초과인지(§3.1, `app_down`). logcat의 `transport error: … -> …` 줄로 본다. `app_stop` 뒤 `closed`를 `app_down`으로 읽는 예외가 맞는지도 여기서 정해진다. 플랫폼 노트 "연결 거부와 시간 초과". 2026-10-03(rc15): 서비스를 멈춘 PC에 대한 폴링은 **시간 초과**였다(거부 없음). 같은 날 14:55 문구도 남았다: `transport error: [string "socket"]:98: timeout -> unreachable` — 그래서 `app_stop` 뒤 10분 보류 창(§6.2)을 두었다. 보류 창이 실기에서 "PC 앱 응답 없음"을 10분 지키고 그 뒤 꺼진 PC를 "꺼짐"으로 돌리는지는 다음 실측에서 본다.
- 감시 목록 카드(컴포넌트 `apps`)가 한 카드로 그려지는지, 상태 줄 일곱이 반 폭으로 잘리는지, 루틴 조건 "감시 1"–"감시 5"(#123). v6의 앱 자식 장치가 `driver:try_delete_device`로 지워지는지.
