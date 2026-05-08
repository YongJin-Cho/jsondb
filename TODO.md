# JSON DB 검토·결정 작업 목록

---

## 1. 논리 모델·식별

- [x] DB / 네임스페이스 / 컬렉션 / 문서 계층을 몇 단계로 할지 결정
  - → arch/adr-001-logical-model-hierarchy.md
- [x] 문서 정체성 규칙 (path 기반 주소 + 불변 보조 `id` 하이브리드, `$schema`는 선택 필드)
  - → arch/adr-002-path-key-vs-document-id.md
  - → spec/spec-001-mvp-basic-features.md (`$schema`는 선택)
- [x] 문서 id 포맷 선택 (UUIDv7 vs ULID vs UUIDv4)
  - → arch/adr-003-document-id-format-uuidv7.md
- [x] 문서 간 참조 정책 (`id` 기반 참조, 별도 검증 미지원)
  - → arch/adr-003-document-id-format-uuidv7.md (결정 보강)
- [x] 인덱스를 도입하더라도 논리 주소는 path로 유지 (path 중심 API + 내부 인덱스 최적화)
  - → arch/adr-006-logical-path-with-index.md
- [x] 폴더 메타파일(`_meta.json`) 규약 (허용 스키마·인덱스 힌트; 권한은 별도 spec으로 분리)
  - → spec/spec-002-manifest-and-meta-file-conventions.md
- [x] 인덱스 카탈로그 모델 (스키마/폴더 단위 선언, 컬렉션 뷰 정의) — MVP 제외, 필요 시 “뷰 레지스트리”로 최소 도입
  - → arch/adr-012-index-catalog-model-mvp-scope-and-minimal-registry.md

---

## 2. 읽기 계약 (토큰·지연)

- [x] 단건 조회 API 형태 및 “문서 없음” 등 에러 규약
  - → spec/spec-001-mvp-basic-features.md (Get + 에러 모델)
- [x] 프로젝션·필드 선택 방식 (JSON Pointer, 점 경로, `fields=` 등) 및 중첩·배열 규칙
  - → arch/adr-004-field-selector-json-pointer.md
- [x] raw JSON / parsed object 캐시 정책(무효화·LRU·동시성)
  - → arch/adr-007-cache-policy-raw-and-parsed.md
- [x] 목록 쿼리: 정렬 필드, `limit` 상한 (MVP: filter/페이지네이션 미지원)
  - → spec/spec-001-mvp-basic-features.md (List: `limit` 50/200; 사용자 정렬·필터 없음)
- [x] List 성능: prefix 스캔(readdir) 의존을 줄이기 위한 보조 인덱스(매니페스트) 설계/도입
  - → arch/adr-010-list-acceleration-prefix-manifest-index.md
  - → spec/spec-002-manifest-and-meta-file-conventions.md (매니페스트 위치/포맷/원자적 갱신)
- [x] 큰 값 정책: blob 분리 여부, 필드 크기 상한, 스트리밍·청크 필요 여부
  - → arch/adr-014-large-values-blob-storage-strategy.md

---

## 3. 쓰기 계약 (부분 갱신·실수 방지)

- [x] 부분 업데이트: 머지(깊은/얕은), JSON Patch(RFC 6902) 채택 여부, 불변 필드 규칙
  - → spec/spec-001-mvp-basic-features.md (JSON Merge Patch RFC 7396 채택, `id/path/created_at` 불변)
- [x] 쓰기 후 캐시 처리 전략(write-through vs invalidate-only 등)
  - → arch/adr-008-cache-consistency-write-strategies.md
- [x] 조건부 쓰기: 버전 필드명, `If-Match` vs 바디 `expected_version`, 충돌 시 응답 규약
  - → spec/spec-001-mvp-basic-features.md (`rev` + `expected_rev`, `CONFLICT`)
- [x] Upsert 의미 및 멱등 처리(클라이언트 키 vs 서버 생성 키)
  - → spec/spec-001-mvp-basic-features.md (§"Upsert / 멱등성")

---

## 4. 스키마·검증

- [x] 스키마 언어 (예: JSON Schema)
  - → arch/adr-011-schema-language-choice-json-schema-2020-12.md
- [x] 검증 시점(쓰기만 vs 읽기 시 정규화) 및 실패 시 에러 형식
  - → spec/spec-003-schema-based-validation.md
- [x] 스키마 진화 정책: 필드 추가·삭제, 기본값, nullable, 구버전 문서 허용
  - → spec/spec-003-schema-based-validation.md
- [x] 문서에 schema가 정의된 경우 schema 기반 validation 규약 명세
  - → spec/spec-003-schema-based-validation.md

---

## 5. 동시성·멀티 에이전트

- [x] 문서 버전·리비전 모델 (단조 증가 vs 기타), 충돌 시 동작(에러만 vs 병합 힌트)
  - → arch/adr-013-rev-format.md (단조 증가 정수, JSON 문자열 직렬화)
  - → spec/spec-001-mvp-basic-features.md (충돌 시 `CONFLICT`만 반환, 병합 힌트 없음)
- [x] 단일 프로세스 동시 요청 처리 모델(스레드 안전): 문서 키 락 + single-flight + 최소 전역 락
  - → arch/adr-015-thread-safety-and-concurrency-model.md
- [x] (보류) TTL 배타 잠금: MVP에서는 도입하지 않음. 필요 시 별도 spec으로 정의(획득·연장·해제 API, 타임아웃·강제 해제 정책)

---

## 6. 트랜잭션·일관성

- [x] MVP에서 보장할 일관성 범위 (단일 문서 원자성만으로 충분한지)
  - → arch/adr-009-atomic-document-writes-and-transactions.md
- [x] 다문서 갱신: 배치 API, 멀티 문서 트랜잭션 vs 사가/보상 vs best-effort 일괄 중 선택
  - → arch/adr-009-atomic-document-writes-and-transactions.md (MVP: best-effort 배치만, 트랜잭션은 후속)

---

## 7. 관측·감사

- [x] `created_at` / `updated_at` 필드 규약 (에이전트·세션 ID 제외)
  - → spec/spec-001-mvp-basic-features.md (데이터 모델 최소 필드)
- [x] 실행 중 동작 관측을 위한 구조화 로그 + 최소 메트릭 규약 (에이전트 규약 제외)
  - → spec/spec-004-observability-logging-and-metrics.md

---

## 8. 상호운용·운영

- [x] 파일시스템 storage 레이아웃 결정 (문서당 파일 vs id 파일 vs 네임스페이스 단일 파일)
  - → arch/adr-005-storage-layout-filesystem.md
- [x] 덤프·임포트 포맷 (예: JSON Lines), 스키마·인덱스 포함 여부
  - → spec/spec-001-mvp-basic-features.md (비목표: 덤프·임포트)
- [x] 인덱스: 선언 방식(스키마 vs 설정), 필터·정렬에 쓸 필드 목록
  - → spec/spec-001-mvp-basic-features.md (비목표: 인덱스·필드 필터·사용자 정렬; `List`는 prefix 나열만)
- [x] 배포 형태: 단일 파일 vs 서버, 멀티 테넌시, 백업·복구 요구
  - → spec/spec-001-mvp-basic-features.md (MVP: 서버 배포; 덤프·백업·복구는 비목표; 테넌시는 `namespace` 논리 모델은 유지, 운영 격리 SLA는 후속)
- [x] 프로세스 모듈 구분 (Engine / Server / Client Core / UI)
  - → arch/adr-018-process-module-layering-engine-server-client-ui.md
  - → 구현 단위(Go 모듈 vs 패키지): arch/adr-019-go-module-vs-packages-for-layering.md
  - → 엔진 내부 패키지 구분: arch/adr-020-engine-internal-package-structure.md

---

## 9. 에이전트 도구·보안

- [x] 문서 부분 조회·부분 갱신 노출 방식: REST(프로젝션·PATCH) vs GraphQL
  - → arch/adr-016-rest-vs-graphql-partial-document-api.md
- [x] 외부 노출 형태 (REST 등), 호출당 입력·출력 크기 상한
  - → spec/spec-005-rest-api.md
- [x] 인증·권한 (API 키, 컬렉션별 ACL, 읽기 전용 컬렉션)
  - → spec/spec-005-rest-api.md (MVP 내부 사용: 인증/권한 미제공)
- [x] 에러 모델: 재시도 가능한 코드·메시지 규약 (에이전트 파싱 친화)
  - → spec/spec-001-mvp-basic-features.md (`NOT_FOUND/CONFLICT/INVALID_ARGUMENT/LIMIT_EXCEEDED/INTERNAL`)
  - → spec/spec-003-schema-based-validation.md (검증 실패 시 `violations` 포맷)

---

## 10. 산출물·우선순위

- [x] 구현 언어(Go) 적합성·대안 언어 트레이드오프 검토
  - → arch/adr-017-implementation-language-go-suitability.md
- [x] MVP 범위 확정: 위 항목 중 1차 릴리스에 포함할 기능만 고르기
  - → spec/spec-001-mvp-basic-features.md (목표/비목표/기본 API/에러 모델 = MVP 범위)
- [x] 제공해야 하는 기본 기능 spec 작성
  - → spec/spec-001-mvp-basic-features.md

---

## 11. MVP 구현

- [x] 엔진 코어 (`src/internal/engine/{doc,edit,fsstore,keylock,cache,manifest,schema,blob}`)
- [x] 엔진 퍼사드 `Put/Get/List/Patch/Delete` + 에러 모델 (`src/internal/engine/engine.go`)
- [x] REST 서버 (라우팅, ETag/If-Match, 크기 상한, request_id 로깅, `GET /v1/metrics/snapshot`) (`src/internal/server`)
- [x] Client Core (타입 안전 REST 클라이언트) (`src/internal/client`)
- [x] CLI/Server 진입점 (`src/cmd/jsondb`, `src/cmd/jsondb-server`)
- [x] 단위·통합 테스트 (`go test ./... -race` 통과: doc/edit/fsstore/keylock/cache/manifest/schema/engine/server)

---

## 참고
