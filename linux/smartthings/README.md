# SmartThings CPU 전력 카드 연동

이 예제는 Linux 서비스의 `trends.cpuPower`를 기존 Edge 드라이버의 상세 화면에 한 행으로 표시합니다.

1. `cpu-power-capability.json`을 본인 SmartThings 네임스페이스에 등록합니다.
2. 등록 결과로 받은 capability ID의 프레젠테이션으로 `cpu-power-presentation.json`을 등록합니다. 한국어 라벨은 `cpu-power-ko.json`으로 등록할 수 있습니다.
3. Edge 기기 프로필의 `main` 컴포넌트에 등록한 capability(ID와 버전 1)를 추가합니다. 별도 Device Configuration을 사용한다면 `detailView`에도 같은 ID를 넣고 새 프로필을 적용합니다.
4. 드라이버의 상태 처리에서 `body.trends.cpuPower`가 문자열이면 그 값을 새 capability의 `reading`으로 보냅니다. PC가 오프라인이면 `—`를 보냅니다.

기존 SmartThings PC Control Edge 패키지는 여기 있는 카드 정의를 자동으로 등록하지 않습니다.
