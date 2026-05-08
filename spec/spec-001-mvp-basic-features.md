# Spec-001: JSON DB MVP 기본 기능

## 목표

- LLM 에이전트 워크플로우에서 “파일 대신 JSON 문서”를 **경로로 지정**하여 저장/조회/부분 갱신할 수 있게 한다.
- “필요한 일부만 읽기/바꾸기”가 가능하도록 **부분 조회(프로젝션)**, **부분 갱신(Patch)** 을 제공한다.
- rename/move에 대비해 문서 간 참조의 정체성으로 **불변 `id`(UUIDv7)** 를 제공한다.
- 에이전트가 파싱/재시도하기 쉬운 **일관된 에러/응답 규약**을 제공한다.

## 비목표 (MVP 제외)

- 조인/복잡 쿼리/집계(aggregation)
- 참조 무결성 자동 검증(존재/타입 강제)
- 다문서 트랜잭션
- 강한 인덱스/최적화(초기에는 prefix 스캔·매니페스트 보조 인덱스 수준)
- 인증/권한(별도 spec로 분리)
- **덤프·임포트**: 일괄 내보내기/가져오기 포맷(JSON Lines 등), 스키마·보조 인덱스 포함 여부
- **백업·복구**: 운영 백업 절차, 스냅샷/PITR, 재해 복구 요구
- **인덱스·쿼리 확장**: 인덱스 선언 방식(스키마 vs 설정), 필드 조건 필터, 사용자 지정 정렬(아래 `List`의 prefix 나열과 구분)
- **배포 형태**: MVP는 **서버 프로세스(네트워크 API 제공)** 로 배포·운영한다. 단일 임베디드 파일·로컬 전용 라이브러리 형태의 제품화는 MVP 범위 밖이다.

## 근거(선행 결정)

- 논리 모델/주소 체계: `arch/adr-001-logical-model-hierarchy.md`
- path vs document id: `arch/adr-002-path-key-vs-document-id.md`
- document id 포맷: `arch/adr-003-document-id-format-uuidv7.md`

## 용어

- **namespace**: 프로젝트/테넌트 단위의 최상위 구획.
- **path**: 파일 시스템 감각의 문서 주소. `dir/subdir/name` 형태의 문자열(슬래시 `/` 구분).
- **document**: 저장되는 JSON 객체.
- **document id (`id`)**: 문서 정체성을 위한 불변 식별자. UUIDv7 문자열.
- **revision (`rev`)**: 동시성 제어를 위한 버전 토큰(낙관적 락).
- **JSON Pointer**: JSON 내부 필드 선택을 위한 표기법. `/a/b/0` 형태. (→ `arch/adr-004-field-selector-json-pointer.md`)

## 데이터 모델(최소)

문서는 저장 시 다음 필드를 가진 JSON 객체여야 한다(키 이름은 고정).

- **`id`**: UUIDv7 문자열 (필수, 불변)
- **`path`**: 현재 위치를 나타내는 경로 문자열 (필수, 변경 가능)
- **`rev`**: 서버가 발급/증가시키는 버전 토큰 (필수, 변경 시 갱신). 문자열로 직렬화된 단조 증가 정수(예: `"1"`, `"2"`, …)이며, 비교는 문자열 동등성으로만 한다. (→ `arch/adr-013-rev-format.md`)
- **`created_at`**: ISO-8601 UTC 문자열 (필수, 불변)
- **`updated_at`**: ISO-8601 UTC 문자열 (필수, 변경 시 갱신)
- **`$schema`**: (선택) 적용 스키마 식별자. 스키마 검증이 도입되면 필수로 승격 가능.
- **나머지 사용자 데이터**: 임의의 JSON 값(객체/배열/문자열/숫자/불리언/null)

### `path` 정규화(최소 규칙)

- 구분자는 `/`만 사용한다.
- 빈 세그먼트(`//`)는 금지한다.
- `.`/`..` 세그먼트는 금지한다.
- 후행 `/`는 금지한다.
- 선행 `/`는 **허용**하되, 저장/표준 표현은 선행 `/`를 제거해 **항상 `a/b/c` 형태로 정규화**한다.

## 기본 기능(외부 인터페이스) — 논리 API

아래는 구현 형태(REST/CLI/MCP 등)와 무관한 **논리 API** 계약이다.

### 1) Put (생성/대체 저장)

- **입력**
  - `namespace`
  - `path`
  - `document` (JSON 객체)
  - (선택) `expected_rev` (조건부 쓰기용)
- **동작**
  - 해당 `(namespace, path)`에 문서가 없으면 **생성**한다.
  - 있으면 **대체 저장**한다(전체 문서 교체).
  - `id/created_at`은 최초 생성 시점에만 설정되며 이후 불변이다.
  - `rev/updated_at`은 저장 성공 시 갱신된다.
  - `expected_rev`가 제공되면 **문서가 이미 존재할 때** 현재 `rev`와 일치할 때만 성공한다(낙관적 락). 문서가 없는데 `expected_rev`만 주어진 경우(조건부로 “이미 존재하는 버전 위에만 쓴다”고 기대했으나 리소스가 없음)에는 **`NOT_FOUND`**로 실패한다(REST에선 `404`). `expected_rev` 없이 저장하면 업서트 규약대로 신규 **생성**된다.
- **출력**
  - 저장된 문서(또는 최소: `id, path, rev, updated_at`)

### 2) Get (단건 조회 + 부분 조회)

- **입력**
  - `namespace`
  - `path`
  - (선택) `fields` (프로젝션)
    - 의미: 문서에서 필요한 필드만 반환
    - 표현: JSON Pointer 배열(예: `["/title", "/meta/tags"]`)을 사용한다
    - 항상 시스템 필드(`id,path,rev,created_at,updated_at`)는 반환한다
    - 참고: 문서 `path`와 `fields`는 서로 다른 필드이므로, 혼동 방지를 위해 표기법을 억지로 분리하지 않는다 (→ `arch/adr-004-field-selector-json-pointer.md`)
- **동작**
  - 문서가 없으면 `NOT_FOUND` 에러.
- **출력**
  - 문서(프로젝션 적용 결과)

### 3) List (prefix 경로로 나열)

- **입력**
  - `namespace`
  - `prefix` (예: `spec/`, `arch/` 등 — trailing `/` 허용)
  - (선택) `limit` (기본 50, 상한 200)
- **출력**
  - `items`: 문서 요약 목록(기본: `id,path,rev,updated_at` + 필요 시 `fields`)
- **MVP 제약**
  - 경로 `prefix`와 일치하는 문서만 반환한다. 필드 조건 필터·정렬 옵션은 제공하지 않으며, **반환 순서는 구현 정의**(문서화 가능)이다.
- **구현 노트(성능)**
  - naïve 한 디렉터리 스캔(readdir)에만 의존하면 비용이 커질 수 있으므로, prefix 매니페스트(보조 인덱스) 기반 가속을 기본으로 한다.
  - → `arch/adr-010-list-acceleration-prefix-manifest-index.md`

### 4) Patch (부분 갱신)

- **입력**
  - `namespace`
  - `path`
  - `patch` (JSON Merge Patch, RFC 7396)
  - (선택) `expected_rev`
- **동작**
  - 대상 문서가 없으면 `NOT_FOUND`.
  - `patch`는 문서에 머지되며, `null`은 해당 키 삭제 의미로 해석한다(RFC 7396).
  - 시스템 필드(`id, path, created_at`)는 Patch로 변경할 수 없다(시도 시 `INVALID_ARGUMENT`).
  - `expected_rev`가 제공되면 일치할 때만 성공(`CONFLICT`).
- **출력**
  - 갱신된 문서(또는 최소: `id,path,rev,updated_at`)

### 5) Delete (삭제)

- **입력**
  - `namespace`
  - `path`
  - (선택) `expected_rev`
- **동작**
  - 문서가 없으면 `NOT_FOUND`.
  - `expected_rev`가 제공되면 일치할 때만 성공(`CONFLICT`).
- **출력**
  - 삭제 확인(예: `{"deleted": true}`)

## 에러 모델(최소)

모든 실패는 아래 구조를 반환한다.

```json
{
  "error": {
    "code": "NOT_FOUND",
    "message": "document not found",
    "details": {
      "namespace": "default",
      "path": "spec/spec-001-mvp-basic-features.json"
    }
  }
}
```

### 에러 코드 집합(MVP)

- **`NOT_FOUND`**: 문서 없음
- **`CONFLICT`**: `expected_rev` 불일치(낙관적 락 실패)
- **`INVALID_ARGUMENT`**: 입력 형식 오류(예: path 정규화 위반, 시스템 필드 변경 시도)
- **`LIMIT_EXCEEDED`**: 요청 크기/limit 상한 초과
- **`INTERNAL`**: 기타 서버 오류

## Upsert / 멱등성

- `Put`은 의미상 “Upsert”이다(없으면 생성, 있으면 대체).
- **키 책임 분리**:
  - `path`(문서 주소)는 **클라이언트가 지정**한다. 동일한 `(namespace, path)`로 호출하면 동일한 대상에 작용한다.
  - `id`(불변 정체성)는 **서버가 생성**한다. 최초 생성 시점에만 발급/저장되며, 이후 `Put/Patch`로 절대 변경되지 않는다.
- **재시도 멱등성**:
  - `Put`을 동일한 입력으로 재시도해도 **결과 상태는 안정적**이다. 단, 매 성공마다 `rev`/`updated_at`은 갱신되므로 “바이트 단위로 동일한 응답”을 보장하지는 않는다(정상 동작).
  - 네트워크 단절로 응답을 못 받은 경우, 동일한 `Put`을 재시도해 결과 상태를 수렴시킬 수 있다.
- **조건부 멱등성(권장)**:
  - 멱등성을 강하게 보장하고 싶은 클라이언트는 `expected_rev`를 사용한다. 이미 적용된 변경에 대해 같은 `expected_rev`로 재시도하면 `CONFLICT`로 거절되어, 클라이언트는 “이미 적용됨”을 안전하게 식별할 수 있다.

## 엣지 케이스

- **동일 path에 동시 쓰기**: `expected_rev`를 사용하지 않으면 “마지막 write wins”가 될 수 있다. 에이전트 워크플로우에서는 기본적으로 `expected_rev` 사용을 권장한다.
- **`Put` + `expected_rev` + 비존재 문서**: 위 Put “동작” 절 참고 — `NOT_FOUND`. Patch/Delete는 문서 없으면 `NOT_FOUND`; 문서 있으나 `rev` 불일치면 `CONFLICT`이다.
- **path 변경( rename/move )**: MVP 기본 기능에는 포함하지 않는다. 필요 시 “새 path로 Put + 기존 path Delete”로 모델링하되, `id`를 유지하는 진짜 move는 별도 spec로 정의한다.
- **참조 정책**: 문서 간 참조는 `id` 기반을 원칙으로 하며, 참조 무결성 검증은 MVP에서 지원하지 않는다(상위 계층 책임).

## 검증 방법(테스트 플랜)

- **CRUD 기본**
  - Put(생성) → Get → Patch → Get → Delete → Get(404)
- **프로젝션**
  - Get에 `fields`를 주면 선택 필드만 반환되는지(시스템 필드는 항상 포함)
- **낙관적 락**
  - 오래된 `expected_rev`로 **존재하는 문서**에 대해 Put/Patch/Delete 시 `CONFLICT`가 나는지
  - 존재하지 않는 경로에 대해 **`Put`에 `expected_rev`만 지정**했을 때 `NOT_FOUND`(HTTP `404`)인지
- **path 정규화**
  - `//`, `..`, 선행 `/` 등의 입력이 `INVALID_ARGUMENT`인지
