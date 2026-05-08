# Verification: ADR/Spec 기반 구현 점검

## 점검 범위

- `architecture.md`의 **MVP 구현(현재 상태)** 항목 기준으로, 아래를 `spec/`·`arch/adr-*` 원문 계약과 코드 동작을 대조했습니다.
- 대상
  - `spec/spec-001-mvp-basic-features.md`
  - `spec/spec-002-manifest-and-meta-file-conventions.md`
  - `spec/spec-003-schema-based-validation.md`
  - `spec/spec-004-observability-logging-and-metrics.md`
  - `spec/spec-005-rest-api.md`
  - 필수 ADR(원문에 명시된 구현 계약/경계)
    - `arch/adr-001-logical-model-hierarchy.md`
    - `arch/adr-002-path-key-vs-document-id.md`
    - `arch/adr-003-document-id-format-uuidv7.md`
    - `arch/adr-004-field-selector-json-pointer.md`
    - `arch/adr-005-storage-layout-filesystem.md`
    - `arch/adr-007-cache-policy-raw-and-parsed.md`
    - `arch/adr-008-cache-consistency-write-strategies.md`
    - `arch/adr-009-atomic-document-writes-and-transactions.md`
    - `arch/adr-010-list-acceleration-prefix-manifest-index.md`
    - `arch/adr-011-schema-language-choice-json-schema-2020-12.md`
    - `arch/adr-013-rev-format.md`
    - `arch/adr-014-large-values-blob-storage-strategy.md`
    - `arch/adr-015-thread-safety-and-concurrency-model.md`
    - `arch/adr-017-implementation-language-go-suitability.md`
    - `arch/adr-018-process-module-layering-engine-server-client-ui.md`
    - `arch/adr-019-go-module-vs-packages-for-layering.md`
    - `arch/adr-020-engine-internal-package-structure.md`
    - `arch/adr-021-rest-put-patch-content-type-validation.md`

## 검증 방법

1. 테스트 실행(기능/회귀 + race):
   - `cd src && go test ./... -race` (전 패키지 통과)
2. 코드-계약 대조(핵심 계약 지점 위주):
   - REST 라우팅/헤더/상태코드(`src/internal/server/server.go`)
   - 데이터 모델/정규화/시스템 필드/Rev(`src/internal/engine/doc/doc.go`, `arch/adr-013`)
   - JSON Pointer projection(`src/internal/engine/edit/edit.go`)
   - JSON Merge Patch(`src/internal/engine/edit/edit.go`)
   - 스키마 검증 시점/에러 포맷(`src/internal/engine/engine.go`, `src/internal/engine/schema/schema.go`)
   - 저장 레이아웃 및 write-temp→fsync→rename→fsync-dir(`src/internal/engine/fsstore/fsstore.go`)
   - 캐시/지문 기반 무효화 및 single-flight(`src/internal/engine/cache/cache.go`, `src/internal/engine/keylock/keylock.go`, `src/internal/engine/engine.go`)
   - prefix manifest(List 가속)/폴백 스캔(`src/internal/engine/manifest/manifest.go`, `src/internal/engine/engine.go`)
   - Put/Patch `Content-Type` 검증(`arch/adr-021`, `src/internal/server/server.go`, `src/internal/server/server_test.go`)

## 결과 요약

- **대부분 PASS**: MVP 필수 계약(REST/ETag/If-Match, Put/Get/List/Patch/Delete, path 정규화, 시스템 필드 불변, JSON Pointer projection, RFC7396 merge patch, JSON Schema 검증(쓰기 경로 only + allow_schemas 제약), write-temp→fsync→rename→fsync(dir), fingerprint 기반 캐시 무효화, key 단위 락 + single-flight, prefix manifest 폴백 스캔, 구조화 로그/메트릭)은 코드에 대응됨을 확인했습니다.
- **PASS(수정 반영)**: Put/Patch 요청의 `Content-Type` 계약 검증이 구현 및 테스트로 고정되었습니다.

## 계약별 점검 결과

### 1) REST API 계약 (spec-005, spec-001, spec-004)

- PASS
  - 기본 경로: `/v1/namespaces/{namespace}/docs` 및 `docs/{document_path...}` 라우팅 존재
  - `ETag` / `If-Match` 처리 및 `412` 매핑 로직 존재
  - 에러 응답 포맷(`error.code/message/details`) 및 `details.request_id` 포함 존재
  - HTTP 상태코드 매핑(404/412/400 또는 422/413/414/500) 로직 존재
  - 크기 상한/쿼리 길이 상한 처리 존재

### 2) 데이터 모델 / path 정규화 / 시스템 필드 / rev (spec-001, adr-002/003/013)

- PASS
  - `id`(UUIDv7), `path`, `rev`(monotonic integer, 문자열), `created_at`, `updated_at` 시스템 필드 모델 존재
  - path 정규화 규칙(`/` 구분, `.`/`..` 금지, trailing `/` 금지, leading `/` 허용 후 제거 등) 일치
  - Put/Patch에서 시스템 필드 변경 불변 규칙 적용

### 3) JSON Pointer projection (adr-004 + spec-001)

- PASS
  - `Get?fields=...`에서 JSON Pointer 문법 검증/제한 적용
  - projection 시 시스템 필드는 항상 포함하도록 구현(lookup 결과가 없더라도 시스템 필드는 포함)

### 4) JSON Merge Patch (RFC7396; spec-001 Patch semantics)

- PASS
  - `null` 값 삭제 의미 반영
  - Patch가 시스템 필드 변경을 시도하면 `INVALID_ARGUMENT`로 거부

### 5) 스키마 기반 검증 (spec-003 + adr-011)

- PASS
  - 검증은 `Put/Patch` 쓰기 경로에서만 수행
  - `$schema` 선언 시에만 검증 수행
  - folder meta `_meta.json`의 `allow_schemas` 제약 적용(깊이 우선/override 규칙)
  - `violations` 포맷/`pointer="/$schema"` 에러 모양 제공(스키마 로드 실패 포함)

### 6) 저장 레이아웃 및 원자적 쓰기 (arch-005, spec-002, arch-009)

- PASS
  - user document: `<root>/<namespace>/<path>.json`
  - system area: `<root>/<namespace>/__jsondb__/` 아래에 `tmp/` 사용
  - 문서 쓰기 프로토콜: `tmp`에 write → `fsync(tmp)` → `rename(tmp, final)` → `fsync(dir(final))`

### 7) 캐시/정합성 (adr-007, adr-008)

- PASS
  - fingerprint(`mtime_ns`, `size`) 기반 cache hit/miss 무효화 존재
  - 쓰기 성공 후 캐시를 갱신(write-through 형태)

### 8) 동시성 모델 (adr-015)

- PASS
  - `(namespace,path)` 단위 per-key exclusive lock
  - `Get/List` 로드 경로의 single-flight(read deduplication) 존재
  - 글로벌 락은 공유 구조 보호에만 최소 범위로 사용

### 9) List prefix manifest 가속 (adr-010 + spec-002)

- PASS
  - prefix manifest 위치: `<root>/<namespace>/__jsondb__/manifests/<prefix_key>.json`
  - manifest는 atomic protocol로 갱신
  - manifest 미존재/손상 시 폴백 스캔으로 결과 생성 후 manifest 생성
  - `_meta.json` 및 `__jsondb__`는 List 결과에서 제외

### 10) Blob 분리 저장 (adr-014)

- PASS(준비 단계)
  - `src/internal/engine/blob/blob.go`에 system-area blob 저장(참조 구조/경로 규칙)이 구현되어 있으나,
  - MVP REST에서 blob 업로드/다운로드 엔드포인트는 본 범위에 포함되지 않는 점을 확인했습니다(따라서 “코드 준비” 수준).

### 11) 계층/Go 모듈 구분 (adr-017~020)

- PASS
  - 단일 Go 모듈(`src/go.mod`) 구조
  - `internal/engine`, `internal/server`, `internal/client`, `cmd/*` 레이어링 일치

### 12) Put/Patch Content-Type 검증 (adr-021, spec-005)

- PASS
  - Put은 media type `application/json`, Patch는 `application/merge-patch+json`만 허용(`mime.ParseMediaType`, charset 등 파라미터 허용)
  - 누락/불일치 시 `INVALID_ARGUMENT` / HTTP 400
  - Content-Type 검증 실패 응답에도 `X-Request-Id` 헤더와 `error.details.request_id`가 동일 값으로 포함됨(`TestRESTXRequestIDOnContentTypeValidationErrors`)

## 테스트 근거

- `cd src && go test ./... -race` : 전 패키지 통과
