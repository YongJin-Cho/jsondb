# 아키텍처 스냅샷 (최종 결정 요약)

상세·근거·엣지케이스는 **`spec/`**, **`arch/adr-*.md`** 원문이 진실이다. 이 파일은 구현 세션에서 빠르게 방향을 맞추기 위한 **최소 bullet**과, 주제별로 무엇을 읽을지에 대한 **인덱스 표**를 함께 둔다.

## 제품

- JSON 문서를 **path 주소**로 저장·조회·부분 갱신하는 에이전트 친화 DB.
- 외부 계약 기본: **REST** (`spec/spec-005-rest-api.md`).

## 저장

- 문서당 파일, **경로 기반** 파일 레이아웃 (`arch/adr-005-storage-layout-filesystem.md`).
- **원자적 교체**: 임시 파일 쓰기 → `rename` (+ fsync 정책) (`arch/adr-009-atomic-document-writes-and-transactions.md`).
- 큰 값은 JSON 인라인 대신 **blob 분리** (`arch/adr-014-large-values-blob-storage-strategy.md`).

## 코드 레이어

- **[UI] → [Client Core] → [Server] → [Engine]** (`arch/adr-018-process-module-layering-engine-server-client-ui.md`).
- 단일 Go 모듈, 코드는 **`src/`** (`arch/adr-019-go-module-vs-packages-for-layering.md`).
- 엔진 내부는 기능별 패키지(`doc`, `fsstore`, `cache`, …) (`arch/adr-020-engine-internal-package-structure.md`).

### 저장소 경로 (구현 시)

- Go 모듈 루트: **`src/`** (`src/go.mod`, `module jsondb`).
- **`internal/engine`** — 도메인·저장.
- **`internal/server`** — REST.
- **`internal/client`** — Client Core.
- **`cmd/*`** — 바이너리·UI 진입점.

## 동시성·캐시·목록

- 프로세스 내: 문서 키 락 + single-flight 등 (`arch/adr-015-thread-safety-and-concurrency-model.md`).
- 캐시·무효화 (`arch/adr-007-cache-policy-raw-and-parsed.md`, `arch/adr-008-cache-consistency-write-strategies.md`).
- `List`: prefix **manifest** 보조 인덱스 (`arch/adr-010-list-acceleration-prefix-manifest-index.md`).

---

## 구현 시 읽을 문서 인덱스 (주제 → spec / adr)

전체 `spec/`·`arch/`를 나열해 읽지 말고, **해당 행의 필수 파일만** 연다.  
선택은 깊이 들어가거나 엣지케이스·성능 이슈가 있을 때 연다.

| 작업 주제 | 필수 | 선택(심화/주변) |
|-----------|------|-----------------|
| 레이어 전반(UI→Client→Server→Engine), 단일 모듈 | `arch/adr-018-process-module-layering-engine-server-client-ui.md`, `arch/adr-019-go-module-vs-packages-for-layering.md` | `doc/go-modules-and-packages.md` |
| 엔진 내부 패키지 나눔 | `arch/adr-020-engine-internal-package-structure.md` | — |
| 논리 모델·용어(path, namespace, id) | `spec/spec-001-mvp-basic-features.md`(§데이터 모델·용어), `arch/adr-001-logical-model-hierarchy.md`, `arch/adr-002-path-key-vs-document-id.md`, `arch/adr-003-document-id-format-uuidv7.md` | `arch/adr-006-logical-path-with-index.md` |
| 문서 API 계약(Put/Get/List/Patch/Delete, 에러) | `spec/spec-001-mvp-basic-features.md` | `spec/spec-005-rest-api.md`(HTTP 매핑) |
| JSON Pointer 프로젝션 | `arch/adr-004-field-selector-json-pointer.md` | `spec/spec-001-mvp-basic-features.md`(Get `fields`) |
| 저장 레이아웃(파일 경로) | `arch/adr-005-storage-layout-filesystem.md` | `spec/spec-002-manifest-and-meta-file-conventions.md` |
| 원자적 쓰기·단일 문서 일관성 | `arch/adr-009-atomic-document-writes-and-transactions.md` | `arch/adr-013-rev-format.md` |
| 캐시 | `arch/adr-007-cache-policy-raw-and-parsed.md`, `arch/adr-008-cache-consistency-write-strategies.md` | — |
| 동시성·락·single-flight | `arch/adr-015-thread-safety-and-concurrency-model.md` | — |
| List 가속·prefix manifest | `arch/adr-010-list-acceleration-prefix-manifest-index.md`, `spec/spec-002-manifest-and-meta-file-conventions.md` | `arch/adr-012-index-catalog-model-mvp-scope-and-minimal-registry.md` |
| JSON Schema 검증 | `spec/spec-003-schema-based-validation.md`, `arch/adr-011-schema-language-choice-json-schema-2020-12.md` | — |
| Blob·큰 값 | `arch/adr-014-large-values-blob-storage-strategy.md` | `spec/spec-001-mvp-basic-features.md`(크기 한도 등) |
| REST API(HTTP) | `spec/spec-005-rest-api.md` | `arch/adr-016-rest-vs-graphql-partial-document-api.md` |
| 관측·로그·메트릭 | `spec/spec-004-observability-logging-and-metrics.md` | — |
| 구현 언어 선택 근거 | `arch/adr-017-implementation-language-go-suitability.md` | — |

### 빠른 시작 (역할별)

- **서버 HTTP 구현**: 위 표 “REST API” + “레이어 전반” + 필요 시 “관측”.
- **엔진 최소 경로(fsstore + doc)**: “저장 레이아웃” + “원자적 쓰기” + “문서 API 계약” 중 해당 오퍼레이션.
- **CLI/클라이언트**: “레이어 전반” + “REST API” + “문서 API 계약”.

## MVP 구현 (현재 상태)

- 엔진 패키지: `src/internal/engine/{doc,edit,fsstore,keylock,cache,manifest,schema,blob}` + 퍼사드 `engine.go`
- REST 서버: `src/internal/server` (`/v1/namespaces/{ns}/docs[/{path...}]`, ETag/If-Match, request_id 로깅, `GET /v1/metrics/snapshot`)
- Client Core: `src/internal/client`
- 진입점: `src/cmd/jsondb-server` (REST 서버), `src/cmd/jsondb` (CLI)
- 빌드/테스트: `cd src && go test ./... -race`
- 실행 예: `go run ./cmd/jsondb-server -addr 127.0.0.1:8080 -root ./data`
