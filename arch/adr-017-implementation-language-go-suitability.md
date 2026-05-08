# ADR-017: 구현 언어로서 Go의 적합성 검토

## 상태

승인(Accepted)

## 컨텍스트

- 본 프로젝트(jsondb)는 **파일시스템 기반 저장소**, **REST API**, **JSON 문서의 읽기/쓰기/부분 갱신(Merge Patch)**, **JSON Schema 검증**, **프로세스 내부 동시성(문서 키 락 + single-flight)** 를 MVP 범위로 둔다.
- 논리·운영 요구는 다음 산출물에 정리되어 있다.
  - `spec/spec-001-mvp-basic-features.md`, `spec/spec-003-schema-based-validation.md`, `spec/spec-005-rest-api.md`, `spec/spec-004-observability-logging-and-metrics.md`
  - `arch/adr-005-storage-layout-filesystem.md`, `arch/adr-009-atomic-document-writes-and-transactions.md`, `arch/adr-015-thread-safety-and-concurrency-model.md`
- “구현 언어”는 위 계약을 만족시키면서 **개발 속도, 운영(배포), 동시성 모델 표현력, 생태계** 사이의 트레이드오프다.

## 결정

### 선택: **Go를 1차 구현 언어로 채택하는 것이 적절하다**

- MVP 범위(단일/소수 바이너리, 로컬·소규모 서버, 파일 I/O 중심, REST, 구조화 로그·최소 메트릭)에서 **Go가 요구사항과 잘 정렬**된다.
- 아래 “대안”에서 언급한 언어들도 **불가능하지 않으나**, 팀이 Go에 익숙하거나 “빠른 MVP + 단순 배포”를 우선할 때 **기회비용이 상대적으로 낮은 편**이 Go다.
- **전제(주의점)**: JSON 숫자 정밀도·`encoding/json` 동작, JSON Schema 구현체 선택, 멀티프로세스 동시 접근 시 파일 락(OS) 보강 등은 **별도 구현 세부 spec/코드 규약**으로 다룬다(본 ADR은 “언어 적합성”만).

## 대안

| 대안 | 한 줄 요약 |
|------|------------|
| **Rust** | 성능·메모리 안전성·제로(또는 낮은) 런타임 오버헤드에 강점. 다만 러닝 커브·개발 속도·비동기/생태계 선택 비용이 MVP에 부담될 수 있음. |
| **JVM(Kotlin/Java)** | 성숙한 라이브러리·툴링. 런타임·메모리·배포 단위( fat JAR / 컨테이너)는 Go 대비 무거울 수 있음. |
| **.NET(C#)** | 서버·툴링 우수. 배포·런타임 의존성 관리는 팀/환경에 따라 Go보다 무거울 수 있음. |
| **Node.js/TypeScript** | JSON·HTTP 생태계 친화적. CPU·동기화 집약적 파일 프로토콜·단일 정적 바이너리 운영은 Go 대비 불리한 경우가 많음. |

## 분석(장단점)

### Go가 본 프로젝트 요구와 맞는 이유

1. **파일시스템 + 원자적 쓰기**  
   `os`, `io`, `path/filepath`, 임시 파일 + `Rename` 패턴은 Go 표준 라이브러리와 관용구가 잘 맞고, ADR-009의 “원자적 교체” 모델을 직관적으로 구현하기 쉽다.

2. **동시성 모델(ADR-015)**  
   문서 키 단위 `sync.Mutex` / stripe 락, `golang.org/x/sync/singleflight` 등으로 “키드 락 + single-flight”를 **명시적이고 검증 가능한 형태**로 구현하기 좋다. (async/await 단일 스레드 모델과 달리, 락 범위를 코드로 드러내기 쉽다는 점이 이 프로젝트에는 유리할 수 있다.)

3. **네트워크 서비스(REST)**  
   `net/http`만으로도 MVP 가능하고, 라우팅·미들웨어는 소형 서드파티로 보강 가능하다. `spec-005`의 동기 요청·에러 JSON 모델과 궁합이 좋다.

4. **배포·운영**  
   단일 정적 바이너리, 크로스 컴파일, 상대적으로 단순한 의존성 관리는 “에이전트 옆 프로세스/로컬 서버” 운용에 유리하다.

5. **관측(spec-004)**  
   구조화 로그(`log/slog` 등), Prometheus/OpenTelemetry 연동용 성숙한 라이브러리가 있다.

### Go의 한계·보완이 필요한 지점

1. **JSON 처리**  
   `encoding/json`은 편의성이 높지만, **대형 페이로드·최고 성능**이 필요하면 스트리밍/제로카피·별도 파서를 검토해야 한다. MVP 상한이 명시되어 있으므로(`spec-005` 등) **단계적 최적화**로 충분한 경우가 많다.

2. **JSON 숫자**  
   Go의 `json.Unmarshal` → `interface{}` 경로는 **숫자가 `float64`로 올라가는** 등 JSON-Go 타입 불일치 이슈가 있다. 스키마 검증·문서 저장은 **원문 바이트 보존 + 검증 전용 경로**로 설계하면 완화 가능하다(구현 세부).

3. **JSON Schema**  
   언어 내장이 아니므로 **검증 라이브러리 선택·버전 고정·성능 측정**이 필요하다. (이는 대부분의 언어에서 공통이다.)

4. **멀티프로세스**  
   ADR-015는 단일 프로세스 내부를 전제로 한다. **동일 데이터 디렉터리에 프로세스가 여러 개** 붙는 배포는 OS 수준 파일 락/단일 리더 등 **추가 ADR**이 필요하며, 이는 Go만의 문제는 아니다.

### Rust를 대안으로 두는 경우

- **최고 성능·메모리 예측 가능성**이 1순위이거나, 팀에 Rust 역량이 이미 있다면 Rust가 경쟁력 있다.
- MVP 일정·학습 비용을 감수하지 않는 한, **동일 기능을 더 빨리 안전하게** 가져가려는 목표에는 Go가 유리한 경우가 많다.

## 근거·참고

- Go 공식 문서: [The Go Programming Language Specification](https://go.dev/ref/spec), [Package syscall / os](https://pkg.go.dev/os) (파일·rename 패턴)
- 동시성 보조: [golang.org/x/sync/singleflight](https://pkg.go.dev/golang.org/x/sync/singleflight)
- 본 저장소 선행 결정: `arch/adr-005`, `arch/adr-009`, `arch/adr-015`, `spec/spec-005`

## 결과

- 구현 언어로 **Go 채택을 “적절하다”고 판단**하고, MVP 구현의 기본 가정으로 삼는다.
- 성능 한계·JSON 정밀도·멀티프로세스 같은 세부는 **구현 단계 spec 또는 후속 ADR**로 분리한다.
