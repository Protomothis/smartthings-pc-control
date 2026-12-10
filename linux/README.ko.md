# SmartThings PC Control — CachyOS / Linux

원본 Windows 앱과 함께 사용할 수 있는 **별도 Linux 구현**입니다. 기존 `edge/` 드라이버의 `/st/v1` 통신 규격을 사용하며 원본 Windows 코드는 변경하지 않습니다. Python 3.10 이상과 systemd를 사용합니다. CachyOS KDE Plasma / Wayland를 우선 대상으로 만들었습니다.

## 지원 범위

- SmartThings SSDP 검색, 시크릿 인증, 상태 조회, 허브 상태 변경 알림
- 종료·재시작·절전·최대 절전·잠금, 기본 5분 유예, 최대 3일 예약 및 취소
- KDE Wayland 화면 끄기/켜기 (`kscreen-doctor`), X11 화면 제어 (`xset`)
- PipeWire 볼륨·음소거 (`wpctl`), MPRIS 미디어 제어 (`playerctl`)
- 데스크톱 알림 (`notify-send`), 로컬에 등록한 프로그램 프리셋
- 자동 유휴 절전 방지, 배터리 정보, 선택한 랜카드의 Wake-on-LAN 상태 조회
- Telegram 허용 채팅의 전원 명령·예약·상태 조회·취소
- 간단한 데스크톱 제어 창, 로그인 시 시작하는 systemd 사용자 서비스

**원본 전체 기능을 동일하게 이식한 버전은 아닙니다.** 트레이 아이콘, 서명 자동 업데이트, 앱 실행 감지, 재생곡 정보 공유, 웹 설정 화면, Telegram 자동 이벤트 알림·인라인 버튼은 제공하지 않습니다. 강제 종료(`forceshutdown`)도 지원하지 않습니다. 로그아웃 상태의 상시 제어를 위한 시스템 서비스는 포함하지 않습니다.

## CachyOS 설치

필수 Python과 데스크톱 창의 Tk, 선택 기능에 필요한 도구를 설치합니다. 이미 설치된 패키지는 건너뜁니다.

```bash
sudo pacman -S --needed python tk wireplumber playerctl libnotify ethtool
```

KDE Plasma의 화면 제어는 `kscreen-doctor`가 필요합니다 (`kscreen` 패키지). GNOME·Hyprland 등 다른 Wayland 환경의 화면 제어는 지원하지 않습니다. X11에서는 `xorg-xset`이 필요합니다.

압축을 푼 폴더에서 다음을 실행합니다. 저장소를 직접 사용하는 경우 먼저 `linux` 폴더로 이동합니다.

```bash
bash install.sh
```

**sudo 없이 설치합니다.** 설치는 사용자 홈에만 파일을 복사하며 서비스를 시작하거나 방화벽·권한 정책을 바꾸지 않습니다. 설정 파일은 처음에만 생성되며 재설치 시 유지됩니다.

기본 경로:

- 프로그램: `~/.local/share/smartthings-pc-control/`
- 설정: `~/.config/smartthings-pc-control/config.json` (소유자만 읽고 쓸 수 있음)
- 서비스: `~/.config/systemd/user/smartthings-pc-control.service`
- 앱 메뉴: **SmartThings PC Control**

설정 파일의 `secret`을 SmartThings 장치 설정에도 동일하게 입력합니다. `allowed_hubs`에는 허브 IP를 배열로 넣어 접속 원본을 제한할 수 있습니다. 비어 있으면 시크릿을 아는 LAN 클라이언트를 허용합니다. 설정 변경 후에는 서비스를 재시작합니다.

```bash
systemctl --user enable --now smartthings-pc-control.service
systemctl --user status smartthings-pc-control.service
```

Plasma 세션에서 로그인 중 동작합니다. 전원 명령은 현재 사용자의 logind/Polkit 권한을 사용하며 비밀번호 창을 띄우지 않습니다. 권한이 부족하면 실패로 응답합니다. 다른 사용자가 로그인해 있거나 종료 방지 프로그램이 실행 중이면 전원 명령이 거절될 수 있습니다. 최대 절전은 운영체제의 스왑·resume 설정이 준비되어 있어야 합니다.

## SmartThings 연결

1. [Linux용 Edge 드라이버 설치 안내](smartthings/README.md)에 따라 허브에 Linux용 드라이버를 올립니다. 이미 추가한 기기라면 그 기기의 드라이버를 전환합니다.
2. PC와 허브를 같은 LAN에 두고 서비스를 시작합니다.
3. 방화벽을 사용한다면 허브로부터 PC의 TCP 5001과 UDP 1900(SSDP)을 허용합니다. 인터넷에 포트를 공개하지 않습니다. 이 규격은 TLS가 없는 LAN HTTP입니다.
4. SmartThings → 기기 추가 → 주변 기기 검색에서 PC를 추가합니다.
5. 장치 설정에 위 설정 파일의 `secret`을 입력합니다.

여러 랜카드가 있을 때 검색이 안 되면 `ssdp_interface`를 허브와 연결된 PC의 IPv4 주소로 지정합니다. 기본값 `0.0.0.0`은 운영체제 기본 멀티캐스트 인터페이스를 사용합니다. VPN·게스트 Wi-Fi·서브넷 분리는 검색을 막을 수 있습니다.

Wake-on-LAN은 허브가 매직 패킷을 보내는 방식입니다. 설정의 `wol_interface`에 유선 랜카드 이름(예: `enp5s0`)을 지정하면 MAC과 `ethtool` 상태를 보고합니다. BIOS/UEFI 및 NetworkManager에서 WoL을 별도로 켜야 하며, 프로그램은 이를 자동 변경하지 않습니다. 조회 권한이 없으면 준비 상태를 확인하지 못할 수 있습니다. SmartThings 장치에 MAC을 직접 입력해도 됩니다.

## 시험 실행과 사용

실제 전원이나 데스크톱 동작 없이 통신을 시험하려면, 일반 서비스가 중지된 상태에서 실행합니다.

```bash
python3 pccontrol.py init  # 설치 스크립트가 이미 설정을 만들었다면 생략
python3 pccontrol.py --dry-run run
```

다른 터미널에서 상태 조회·예약 취소:

```bash
python3 pccontrol.py status
python3 pccontrol.py cancel
```

`--dry-run`은 OS 명령 실행을 막습니다. HTTP·SSDP 통신과 설정된 Telegram 봇 통신은 실제로 동작합니다. 실사용은 `--dry-run` 없이 실행합니다. 데스크톱 창은 `python3 desktop.py` 또는 앱 메뉴로 엽니다.

원격 전원 명령의 기본 유예는 `grace_seconds: 300`입니다. 명시적인 예약 시간은 유예를 추가하지 않습니다. 예약은 하나만 유지되고 새 예약이 이전 예약을 대체합니다. 프로세스 종료·재시작 시 예약은 사라집니다. 잠자기에서 복귀한 시점에 예약 시간이 지났다면 즉시 실행될 수 있습니다. 유예 알림 팝업은 없으므로 앱에서 예약 상태를 확인하고 취소합니다.

`awake`는 systemd의 유휴 동작을 방지합니다. 데스크톱별 정책에 따라 별도의 절전 설정이 필요할 수 있고, 명시적인 절전·종료 명령까지 차단하지는 않습니다.

## Telegram

설정 파일의 `telegram`에 봇 토큰과 허용 채팅 ID를 입력합니다.

```json
"telegram": {
  "bot_token": "BotFather에서 발급받은 토큰",
  "allowed_chat_ids": ["본인의 채팅 ID"]
}
```

사용 명령: `/status`, `/shutdown 30`, `/restart 10`, `/suspend`, `/hibernate`, `/lock`, `/cancel`.

토큰과 채팅 ID가 모두 있어야 활성화됩니다. 시작 시 대기 중이던 과거 메시지는 버리며 2분 이상 지난 명령은 실행하지 않습니다. 하나의 봇 토큰은 하나의 실행 인스턴스에서 사용합니다. 예약 실패 기록은 `/status`의 `last_command`와 서비스 로그에서 확인합니다.

## 프리셋

설정 파일의 `presets`에 최대 10개의 슬롯을 등록할 수 있습니다. HTTP 요청은 슬롯만 지정하며 명령어나 경로를 전송할 수 없습니다.

```json
"presets": [
  {"slot": 1, "name": "Steam", "argv": ["steam", "-bigpicture"]},
  {"slot": 2, "name": "브라우저", "argv": ["xdg-open", "https://example.com"]}
]
```

로그인 사용자 권한으로 실행합니다. 프리셋의 `argv`를 셸 문자열로 합치지 않습니다.

## SmartThings 모니터링과 PC 모드

Linux 서비스는 기본으로 CPU·GPU 사용률과 CPU 패키지·GPU 전력을 수집합니다. Linux용 Edge 드라이버가 설치된 기기 상세 화면에는 카드 4개가 자동으로 표시됩니다. 이전 설정에 `"telemetry_enabled": false`가 있으면 그 값을 `true`로 바꾸고 서비스를 재시작합니다.

CPU 사용률은 `/proc/stat`, GPU 카드 두 개는 NVIDIA의 `nvidia-smi`, CPU 패키지 전력은 Linux powercap의 `intel-rapl:0/energy_uj`를 사용합니다. 센서가 없거나 읽기 권한이 없는 카드에는 `—`가 표시됩니다. RAPL을 관리자만 읽을 수 있는 PC에서는 서비스 계정에 해당 카운터의 읽기 권한을 별도로 부여해야 합니다.

서비스 사용자의 기본 그룹이 그 사용자 전용 그룹이라면 다음 명령으로 해당 카운터 하나를 읽게 할 수 있습니다. 재부팅 시 권한이 원래대로 돌아갈 수 있습니다.

```bash
counter=/sys/class/powercap/intel-rapl:0/energy_uj
sudo chgrp "$(id -gn)" "$counter" && sudo chmod g+r "$counter"
```

**PC 모드**에서 AI 또는 데스크톱을 선택하면 사용자가 지정한 로컬 프리셋을 실행합니다. 직접 만든 실행 가능한 스크립트의 경로를 다음처럼 기존 JSON 설정에 추가하고 서비스를 재시작합니다. 이미 쓰는 프리셋이 있으면 비어 있는 슬롯을 선택합니다.

```json
{
  "presets": [
    {"slot": 3, "name": "AI 모드", "argv": ["/absolute/path/to/ai-mode.sh"]},
    {"slot": 4, "name": "데스크톱 모드", "argv": ["/absolute/path/to/desktop-mode.sh"]}
  ],
  "mode_presets": {"ai": 3, "desktop": 4}
}
```

`mode_presets`의 값은 실제 프리셋 슬롯 번호입니다. 명령 인자는 `argv`에 각각 별도 원소로 넣습니다. 실행 권한과 데스크톱 전환에 필요한 환경은 각 스크립트에서 관리합니다. 메뉴의 실행 요청 표시는 스크립트가 시작됐다는 뜻입니다.

## 로그·중지·삭제

```bash
journalctl --user -u smartthings-pc-control.service -n 100
systemctl --user restart smartthings-pc-control.service
systemctl --user disable --now smartthings-pc-control.service
```

삭제하려면 중지한 뒤 위 프로그램·서비스·앱 메뉴 파일을 제거하고 `systemctl --user daemon-reload`를 실행합니다. 설정 파일은 필요에 따라 보관하거나 제거합니다. `XDG_CONFIG_HOME`/`XDG_DATA_HOME`을 지정한 경우 해당 위치를 사용합니다.

## 검증 및 알려진 한계

```bash
python3 -m unittest discover -s tests -v
```

가짜 전원 실행기로 인증, 유예, 예약 교체·취소, 범위 검사, 미디어 명령 변환, 실행 실패, 푸시 수신, 설정 권한을 검사합니다. 실제 SmartThings 허브·Telegram 봇·절전·종료·WoL은 실기 검증하지 않았습니다. 데스크톱 창은 Tk 설치가 필요하며 현재 개발 환경에서는 Tk가 없어 실제 렌더링을 확인하지 못했습니다.

외부에서 발생한 OS 절전·종료 이벤트를 구독하지 않으며, 현재 실행 중 상태와 이 프로그램을 통한 명령을 보고합니다. 앱을 통하지 않은 화면·잠금 상태 및 이전 부팅의 정상 종료 여부는 추정하지 않습니다. 허브 푸시는 최대 4개 구독, 대상당 1초 제한의 동기 전송이므로 허브가 응답하지 않으면 명령 응답이 지연될 수 있습니다.

기반 원본: `Protomothis/smartthings-pc-control`, commit `d040e66708206b9d7dd403ed2398b9a81b9a4beb`. Linux 추가 구현은 동일한 MIT 라이선스를 따릅니다.
