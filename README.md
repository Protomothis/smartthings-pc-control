<div align="center">

<img src="assets/logo/png/logo-128.png" alt="" width="96">

# SmartThings PC Control

**SmartThings와 텔레그램으로 Windows PC와 Linux 서버를 켜고, 끄고, 조절하세요.**

침대에서 PC 끄기, 외출 중에 원격 종료 예약, 루틴으로 아침마다 PC 깨우기까지.<br>
exe 하나로 설치하고, 로그인하지 않아도 항상 대기해요.

[![최신 버전](https://img.shields.io/github/v/release/Protomothis/smartthings-pc-control?style=flat-square&label=최신%20버전&color=3182f6)](https://github.com/Protomothis/smartthings-pc-control/releases/latest)
[![Windows 10 · 11](https://img.shields.io/badge/Windows-10%20·%2011-0078D6?style=flat-square&logo=windows)](#설치)
[![MIT](https://img.shields.io/github/license/Protomothis/smartthings-pc-control?style=flat-square&label=라이선스)](LICENSE)
[![후원](https://img.shields.io/github/sponsors/Protomothis?style=flat-square&logo=githubsponsors&label=후원&color=EA4AAA)](https://github.com/sponsors/Protomothis)

[**⬇ 내려받기**](https://github.com/Protomothis/smartthings-pc-control/releases/latest) · [설치 방법](#설치) · [위키](https://github.com/Protomothis/smartthings-pc-control/wiki) · [English](README.en.md)

<br>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/readme/home-wide-dark.png">
  <img src="docs/readme/home-wide.png" alt="PC Control 앱 홈 화면: 바로 실행, 미디어, 예약, 프리셋, 연결, 설정 카드" width="100%">
</picture>

</div>

<br>

## 이런 걸 할 수 있어요

| 기능 | 설명 |
|---|---|
| ⚡ **전원** | 종료 · 재시작 · 절전 · 최대 절전 · 잠금 · 화면 끄기/켜기. 원격 종료는 유예(기본 5분) 동안 어디서든 취소할 수 있어요. |
| 📡 **진짜 전원 상태** | SmartThings 앱에 켜짐 · 절전 · 최대 절전 · 꺼짐 · 깨우는 중 · 종료 대기가 그대로 보여요. |
| ⏰ **깨우기와 예약** | 스위치를 켜면 Wake-on-LAN으로 PC를 깨워요. 앱에서는 7일 뒤까지(SmartThings 앱에서는 3일) 예약하고, PC를 재부팅해도 예약이 남아요. 언제든 취소할 수 있어요. |
| ☀️ **잠들지 않기** | 정한 시간 동안 자동 절전을 막아요. 직접 보낸 종료 · 절전은 그대로 실행돼요. |
| 🔊 **볼륨 · 미디어** | 볼륨 · 음소거, 재생 · 일시정지 · 이전/다음 곡. 재생 정보 공유는 켤 때만 보내요. |
| 💬 **PC 알림** | SmartThings 루틴이나 텔레그램 `/say`로 PC 화면에 문구를 띄워요. |
| 🚀 **프리셋** | 앱에 등록한 프로그램 · URL · 스크립트(최대 10개)를 원격에서 슬롯 번호로 실행해요. |
| 👀 **실행 중 앱 감지** | 감시 목록(최대 5개)의 프로그램이 켜져 있는지 루틴 조건으로 써요. 켤 때만 동작해요. |
| 🔋 **노트북 배터리** | 잔량과 충전 상태를 SmartThings · 텔레그램 · 앱에서 봐요. |
| ✈️ **텔레그램** | 봇으로 알림을 받고 `/status` `/shutdown 30` 같은 명령으로 제어해요. 포트 개방은 필요 없어요. |
| 🔒 **서명된 자동 업데이트** | 서명이 확인된 릴리스만 설치하고, 실패하면 이전 버전으로 되돌려요. 정식만 받을지 시험판(rc)까지 받을지 골라요. |
| 🖥️ **Linux 서버** | Proxmox 호스트 · 홈 서버 · NAS도 끄기 · 재시작 · 예약 · WoL · 텔레그램으로 다뤄요(v1.3.0부터, 베타). |

> [!NOTE]
> 볼륨 · 미디어 · PC 알림 · 프리셋은 PC에 로그인한 사용자가 있을 때 트레이 앱이 실행해요. 트레이가 꺼져 있으면 서비스가 다시 띄워요.

<br>

## 화면 둘러보기

설정 앱은 홈 한 장에 자주 쓰는 걸 모으고, 나머지는 카드를 눌러 들어가요. 창을 넓히면 카드가 2열 · 3열로 펼쳐지고, Windows 다크 모드를 따라가요.

<table>
  <tr>
    <td width="50%" valign="top"><img src="docs/readme/smartthings.png" alt="SmartThings 화면: 허브 연결과 이 PC의 ID"><br><sub><b>SmartThings</b> · 허브 연결 상태와 이 PC의 ID</sub></td>
    <td width="50%" valign="top"><img src="docs/readme/telegram.png" alt="텔레그램 화면: 봇 토큰과 Chat ID"><br><sub><b>텔레그램</b> · 봇 연결과 Chat ID</sub></td>
  </tr>
  <tr>
    <td valign="top"><img src="docs/readme/presets.png" alt="프리셋 목록"><br><sub><b>프리셋</b> · 원격으로 실행할 프로그램 · URL · 스크립트</sub></td>
    <td valign="top"><img src="docs/readme/sharing.png" alt="공유 화면: SmartThings로 보낼 정보"><br><sub><b>공유</b> · SmartThings로 보낼 정보 고르기</sub></td>
  </tr>
</table>

<br>

## 어떻게 동작하나요

<p align="center"><img src="docs/readme/how-it-works.svg" alt="SmartThings 앱 → 허브의 Edge 드라이버 → 같은 LAN의 PC Control 서비스 → 트레이 앱. 텔레그램 봇은 인터넷으로 서비스에 명령을 전달" width="100%"></p>

- **서비스**는 Windows가 켜져 있으면 로그인 전에도 항상 대기하면서 전원 명령 · 예약 · 상태를 맡아요.
- **트레이 앱**은 로그인한 사용자의 화면에서 볼륨 · 미디어 · 알림 · 프리셋을 실행해요.
- 전용 **Edge 드라이버**는 클라우드를 거치지 않고 허브 안에서 PC와 바로 이야기해요.

<br>

## 설치

### Windows PC

1. [Releases](https://github.com/Protomothis/smartthings-pc-control/releases/latest)에서 설치 프로그램 `SmartThingsPCControl-Setup-<버전>.exe`를 받아 실행하세요(UAC 승인). exe 하나만 받아 쓰는 방법도 있어요.
2. 앱 홈의 **설정 → 서비스 설정**에서 **시크릿**을 정하고 [저장]하세요.

> [!WARNING]
> 아직 코드 서명이 없어서 SmartScreen이 경고할 수 있어요. **추가 정보 → 실행**을 누르면 설치돼요.

### Linux 서버 (v1.3.0부터, 베타)

```sh
curl -fsSL https://raw.githubusercontent.com/Protomothis/smartthings-pc-control/main/packaging/linux/get.sh | sudo sh
sudo smartthings-pc-control setup     # 시크릿 정하기
```

화면 없는 서버(amd64 · arm64, systemd)에서 끄기 · 재시작 · 예약 · WoL · 상태 · 텔레그램 · WebUI가 돼요. `.deb` · tar.gz 설치도 있어요.

### SmartThings에 연결하기

1. [채널 초대 링크](https://bestow-regional.api.smartthings.com/invite/Kr2zNWYgpp2A)를 열고 **[Enroll]** → 허브를 고른 뒤, **SmartThings PC Control** 드라이버를 **[Install]** 하세요.
2. PC가 켜진 상태에서 SmartThings 앱 **[+] → 기기 추가 → 주변 기기 검색**을 누르세요.
3. 새 장치의 설정에 같은 **시크릿**을 넣으면 끝이에요. 허브와 PC는 **같은 서브넷**에 있어야 해요.

자세한 설치 · 업데이트 · 제거 · 문제 해결은 위키의 [**Windows 설치**](https://github.com/Protomothis/smartthings-pc-control/wiki/Windows-설치)와 [**Linux 설치**](https://github.com/Protomothis/smartthings-pc-control/wiki/Linux-설치)에 있어요. 텔레그램 연결은 [텔레그램](https://github.com/Protomothis/smartthings-pc-control/wiki/텔레그램)을 보세요.

문제가 생기면 위키 [문제 해결과 FAQ](https://github.com/Protomothis/smartthings-pc-control/wiki/문제-해결과-FAQ)(Defender 오탐, 검색, WoL, 로그 위치)를 보거나, 앱 홈의 **설정 → 문제 보내기**로 알려 주세요.

<br>

## 보안

- 드라이버는 시크릿을 `X-PC-Secret` 헤더로 보내요. **시크릿이 비어 있으면 LAN의 누구나 PC를 제어할 수 있으니** 꼭 정하세요.
- 로컬 API는 `127.0.0.1`에만 열리고, 브라우저 WebUI는 시크릿을 정하고 원격 접속을 켰을 때만 LAN에 열려요.
- 시크릿이 든 설정 파일은 관리자(root)만 읽어요. 자동 업데이트는 서명과 SHA-256을 확인한 뒤에만 설치해요. 자세한 내용은 위키 [보안](https://github.com/Protomothis/smartthings-pc-control/wiki/보안)에 있어요.

<br>

## 개인정보

PC Control은 사용자가 정한 곳 말고는 정보를 보내지 않고, 사용 통계 · 분석 수집도 없어요(사용률 카드는 켤 때만 같은 LAN의 허브로 가요). 밖으로 나가는 연결은 아래가 전부예요.

| 연결 | 언제 | 보내는 것 | 끄는 법 |
|---|---|---|---|
| SmartThings 허브 (같은 LAN) | 허브와 연결했을 때 | PC 상태와 이벤트, 명령 응답 | 연결하지 않으면 없어요 |
| 텔레그램 (`api.telegram.org`) | 봇 토큰을 넣었을 때 | 알림과 명령 응답 | **연결 → 텔레그램**에서 끄기 |
| GitHub (`api.github.com`, `github.com`) | 업데이트 확인(시작할 때와 하루에 한 번), 업데이트를 받을 때 | 릴리스 목록을 읽는 요청만, 설치 정보나 식별자는 없어요 | 앱의 **업데이트 → 시작 시 업데이트 자동 확인**. 서비스의 새 버전 알림 확인은 아직 끌 수 없어요 |
| `api.ipify.org` | 서비스가 시작할 때, WoL 상태를 볼 때 | 공인 IP를 알아내는 요청만, 결과는 시작 알림과 WoL 화면에만 써요 | 아직 끌 수 없어요 |

**문제 보내기** 보고서는 개인 정보를 가린 뒤 사용자가 직접 GitHub 이슈에 올리거나 zip으로 저장할 때만 나가요.

<br>

## 문서와 개발

- [위키](https://github.com/Protomothis/smartthings-pc-control/wiki): [Windows 설치](https://github.com/Protomothis/smartthings-pc-control/wiki/Windows-설치) · [Linux 설치](https://github.com/Protomothis/smartthings-pc-control/wiki/Linux-설치) · [SmartThings Edge 드라이버](https://github.com/Protomothis/smartthings-pc-control/wiki/SmartThings-Edge-드라이버) · [CLI와 API 레퍼런스](https://github.com/Protomothis/smartthings-pc-control/wiki/CLI와-API-레퍼런스)
- 변경 이력: [CHANGELOG](CHANGELOG.md) · [드라이버 CHANGELOG](edge/CHANGELOG.md)
- 개발: [CONTRIBUTING.md](CONTRIBUTING.md) · 드라이버 [`edge/README.md`](edge/README.md) · 설계 [`docs/design/`](docs/design/)
- Go와 [Gio](https://gioui.org)로 만들었어요. 지원 환경은 Windows 10 · 11과 systemd Linux(amd64 · arm64)예요.

<br>

## 응원하기

이 프로젝트는 무료이고, 모든 기능은 앞으로도 무료예요. 도움이 됐다면 ⭐ **Star**나 [GitHub Sponsors](https://github.com/sponsors/Protomothis)로 응원해 주세요. 후원은 테스트용 안드로이드 기기와 SmartThings 허브처럼 실제 환경 검증에 써요. 버그 제보와 위키 개선도 큰 힘이 돼요.

<br>

<div align="center">
<sub><a href="LICENSE">MIT 라이선스</a> · SmartThings는 Samsung Electronics의 상표이며, 이 프로젝트는 Samsung과 관계없는 개인 프로젝트예요.</sub>
</div>
