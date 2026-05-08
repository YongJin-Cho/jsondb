# ADR-020: 엔진 내부 패키지 구분 — 기능별 경계와 의존 방향

## 상태

승인(Accepted)

## 컨텍스트

- `arch/adr-018-process-module-layering-engine-server-client-ui.md`에 따라 **Engine**은 저장·검증·동시성 등 **도메인/저장소 로직**을 담고, Server/Client/UI는 상대적으로 단순한 어댑터 역할을 한다.
- 엔진 단에서는 이미 다음이 **별도 결정·명세**로 쪼개져 있다.
  - 저장 레이아웃·파일 경로 매핑 (`arch/adr-005-storage-layout-filesystem.md`)
  - 단일 문서 원자적 쓰기 (`arch/adr-009-atomic-document-writes-and-transactions.md`)
  - 캐시(raw/parsed)·무효화 (`arch/adr-007-cache-policy-raw-and-parsed.md`, `arch/adr-008-cache-consistency-write-strategies.md`)
  - 스레드 안전·키 락·single-flight (`arch/adr-015-thread-safety-and-concurrency-model.md`)
  - List 가속 prefix manifest (`arch/adr-010-list-acceleration-prefix-manifest-index.md`)
  - JSON Schema (`arch/adr-011-schema-language-choice-json-schema-2020-12.md`)
  - 대용량 Blob 분리 저장 (`arch/adr-014-large-values-blob-storage-strategy.md`)
  - 문서 모델·path/rev 규약 (`spec/spec-001-mvp-basic-features.md`, `arch/adr-013-rev-format.md` 등)
- 질문: 엔진을 **기능(관심사)별 Go 패키지**로 나눌 때, **어디까지 쪼개고 어떤 의존 관계를 두는 것이 적절한가?**

## 결정

### 1) 쪼개는 기준: “언어 기능”이 아니라 **엔진 하위 도메인 경계**

적절한 패키지 경계는 다음을 동시에 만족할 때다.

| 기준 | 설명 |
|------|------|
| **단일 책임** | 한 패키지가 바뀌는 이유가 한 종류(예: 쓰기 프로토콜 변경 vs 캐시 정책 변경)에 가깝다. |
| **의존 방향(DAG)** | 상위(오케스트레이션)가 하위(저장·순수 연산)를 부르고, **순환 의존이 없다.** |
| **테스트 단위** | 디스크 없이 단위 테스트하기 쉬운 코드(포인터/패치·정규화·스키마 검증 등)는 I/O 패키지와 분리한다. |
| **재사용** | 동일 로직이 List/Put/Get 여러 경로에서 쓰이면 **한 곳**에 둔다(복제 방지). |

“기능별”을 **HTTP 핸들러 단위**처럼 얇게 쪼개기보다, 위 **저장소·일관성·인덱스·검증** 축에 맞추는 것이 이 프로젝트에 맞다.

### 2) 권장 패키지 스케치(이름은 구현 시 조정 가능)

모두 **`internal/engine/…`** 아래에 두어 Server만 엔진 진입점을 import하고, 외부 모듈은 가져가지 못하게 한다(`internal` 규칙).

아래는 **권장 분리 단위**이며, MVP 초기에는 일부를 **한 디렉터리에 합쳤다가** 줄 수가 늘면 나누는 것도 허용한다(§5).

| 패키지(예시 경로) | 책임 | 주요 근거 산출물 |
|-------------------|------|------------------|
| **`doc`** (또는 `model`) | 문서/system 필드 타입, `path` 정규화, `rev` 해석 등 **I/O 없는 도메인 규약** | spec-001, adr-002·003·013 |
| **`edit`** (선택: 더 쪼개면 `pointer` + `patch`) | JSON Pointer 프로젝션, Merge Patch 적용 등 **문서 내 편집 연산** | adr-004, spec-001 Patch/Get |
| **`fsstore`** | 네임스페이스·path→파일 경로, 읽기/쓰기, **write-temp→fsync→rename** 원자 프로토콜 | adr-005, adr-009 |
| **`cache`** | raw/parsed 캐시, fingerprint·예산·무효화 정책 | adr-007, adr-008 |
| **`keylock`** (이름 예시; **`sync`는 표준 라이브러리와 충돌**) | `(namespace, path)` 키 락, single-flight 표/조율(구현 세부는 패키지 내부) | adr-015 |
| **`manifest`** | prefix manifest 유지·갱신·폴백 스캔과의 연계 | adr-010 |
| **`schema`** | JSON Schema 로드·문서 검증(실패 시 엔진 에러 모델로 매핑) | adr-011, spec-003 |
| **`blob`** | 큰 값 파일 저장·참조 해석(system area 경로) | adr-014 |

**오케스트레이션(얇은 퍼사드)**:

- **`internal/engine`** (루트 패키지 이름도 `engine` 등): `Put/Get/List/Patch/Delete` 등 **프로세스 내부 API**를 노출하고, 위 패키지들을 **조립**한다.
- HTTP·라우팅·관측은 여기 두지 않는다(`adr-018`).

### 3) 의존 방향(원칙)

아래 방향만 허용하는 것을 목표로 한다.

```text
           ┌─────────┐
           │ engine  │  (퍼사드: 유스케이스 조립)
           └────┬────┘
                │
    ┌───────────┼───────────┬──────────┬─────────┐
    ▼           ▼           ▼          ▼         ▼
 manifest   fsstore     cache    keylock    schema
    │           │           │          │         │
    └───────────┴───────────┴────┬─────┴─────────┘
                                 ▼
                               doc
                                 ▼
                               edit
```

- **`doc` / `edit`**: 가능한 한 **하위**에 둔다. 다른 엔진 패키지가 필요하면 이들을 import하고, 반대로 `doc`가 `fsstore`를 import하면 안 된다.
- **`fsstore`**: 파일·원자적 쓰기만; 비즈니스 규칙 전체를 알 필요가 없게 유지하고, 시스템 필드 검증 등은 상위 또는 `doc`에서 호출해 주입할 수 있다.
- **`manifest`**: 저장 경로 규약·메타 모델에 의존; **진실은 파일 트리**이므로 `fsstore`·`doc`와 맞물린다.
- **`cache`**: 저장소에서 읽은 바이트/파싱 결과를 캐시하므로 `doc`/파싱 경계와 명확히 연결한다.
- **`keylock`**: 락/single-flight만; **디스크 I/O를 잡지 않고** 오래 걸리는 작업은 퍼사드에서 락 범위와 함께 설계한다(`adr-015`).

순환이 생기면 **타입만 공유하는 작은 패키지(`doc`)로 끌어 내리거나**, 퍼사드에서만 두 패키지를 동시에 호출하도록 바꾼다.

### 4) “기능별”을 과하게 나누지 않기 위한 가드레일

- **`Put`/`Get`/`List` 파일 하나씩** 같은 수준으로 패키지를 쪼개지 않는다. 그것은 **유스케이스 분할**이고, 변경 시 여러 패키지를 동시에 수정하게 되기 쉽다.
- **작은 순수 함수 묶음**은 한 패키지(`edit`, `doc`)에 두고, 디렉터리만 `pointer.go`, `patch.go`로 나누는 것으로 충분한 경우가 많다.
- **`testdata/`**, **통합 테스트**는 `engine` 퍼사드 또는 `internal/engine/testutil`(선택)로 모을 수 있다.

### 5) 단계적 도입(MVP에 맞춤)

1. **1단계(가장 작게 시작)**: `doc` + `fsstore` + `engine` 퍼사드만으로 Get/Put 최소 경로를 연 다음, Patch/List·캐시·락·manifest를 순서대로 붙인다.
2. **2단계**: 캐시·동시성·manifest가 커지면 §2 표대로 디렉터리를 분리한다.
3. **스키마·blob**: 명세상 필요 시점에 `schema` / `blob` 패키지를 추가하고, 퍼사드에서만 연결한다.

## 대안

### 대안 A) 엔진을 “유스케이스 패키지”로만 분할 (`put`, `get`, `list`, …)

- **장점**: 디렉터리 이름이 API와 1:1이라 찾기 쉽다.
- **단점**: 원자적 쓰기·캐시 무효화·manifest 갱신처럼 **여러 유스케이스가 공유하는 로직**이 흩어져 중복·순환 의존이 나기 쉽다.
- **판단**: 본 프로젝트 엔진에는 부적합한 기본안이다.

### 대안 B) 거의 분리하지 않고 `internal/engine` 단일 패키지(거대 파일)

- **장점**: 초기 파일 수가 적다.
- **단점**: 수백~수천 줄이 되면 리뷰·테스트·병렬 개발이 어렵고, ADR별 책임이 코드에서 보이지 않는다.
- **판단**: MVP 첫 커밋 한두 주만 허용하고, 곧 §2의 최소 세트(`doc`, `fsstore`, 퍼사드)로는 나누는 것을 권장한다.

## 분석 (장단점)

**장점**

- 기존 **스펙·ADR의 용어·경계**와 코드 구조가 대응되어, 온보딩과 변경 영향 분석이 쉬워진다.
- I/O와 순수 로직 분리로 **테스트 피라미드**를 만들기 좋다.
- 엔진만 복잡도가 높을 때, Server/Client는 얇게 유지할 수 있다(`adr-018`).

**단점·주의**

- 패키지 수가 늘면 **보일러플레이트·import 관리** 비용이 있다. §5 단계적 분리로 완화한다.
- 퍼사드 없이 서브패키지만 두면 진입점이 흐려질 수 있으므로 **`internal/engine` 퍼사드를 명시**한다.

## 관련

- `arch/adr-018-process-module-layering-engine-server-client-ui.md`
- `arch/adr-019-go-module-vs-packages-for-layering.md`
- `doc/go-modules-and-packages.md`
