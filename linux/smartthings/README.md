# Linux용 SmartThings Edge 드라이버 설치

Node.js와 [SmartThings CLI](https://developer.smartthings.com/docs/sdks/cli)를 설치한 뒤, SmartThings 계정으로 로그인합니다. CLI 인증이 처음이면 `smartthings devices`를 실행해 로그인하고 목록에서 SmartThings 허브의 기기 ID를 확인합니다.

저장소 루트에서 다음을 실행합니다.

```bash
node linux/smartthings/install-driver.js HUB_ID
```

스크립트는 계정에 Linux 모니터링 카드 4개와 모드 메뉴를 등록하고, **SmartThings PC Control for Linux** 채널과 드라이버를 허브에 설치합니다. 다시 실행하면 같은 이름의 채널과 기존 카드를 재사용합니다. 기존 채널을 지정하려면 허브 ID 뒤에 채널 ID를 붙입니다. 계정에서 네임스페이스를 여러 개 볼 수 있으면 채널 ID 다음에 사용할 네임스페이스도 지정합니다.

PC의 사용자 서비스를 시작한 뒤 SmartThings 앱에서 주변 기기를 검색하고, 기기 설정에 Linux 설치 때 만들어진 시크릿을 입력합니다. 이미 기본 PC Control 드라이버로 추가한 기기는 상세 화면 메뉴의 **드라이버 → 다른 드라이버 선택**에서 **SmartThings PC Control for Linux**로 전환합니다. 상세 화면에서 CPU·GPU 사용률, CPU 패키지 전력, GPU 전력과 **PC 모드**를 볼 수 있습니다.

지원 센서와 스크립트 설정은 [Linux 설치 안내](../README.ko.md)를 참고하세요.
