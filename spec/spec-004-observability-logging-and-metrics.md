# Spec-004: 관측(Observability) — 구조화 로그 + 최소 메트릭 (에이전트 규약 제외)

## 목표

- jsondb의 동작을 **실행 중에 확인**할 수 있도록, 서버(프로세스) 측에서 **구조화 로그**를 출력한다.
- 장애/성능 문제를 빠르게 국소화하기 위해, 요청 단위 **상관관계 ID**와 핵심 구간의 **지연/카운터 메트릭**을 제공한다.
- 본 스펙은 **클라이언트/에이전트 규약(에이전트 ID, 세션 ID 등)** 을 포함하지 않는다.

## 비목표

- 분산 트레이싱(OTel export) 필수화
- 감사 로그(변경 이력 보관, 되돌리기 API) 정책 결정 (→ TODO의 “변경 이력·감사 로그” 항목으로 분리)
- 로그 백엔드/수집기(ELK, Loki, Datadog 등) 특정

## 전제/연관 문서

- 시스템 필드: `created_at`, `updated_at`, `rev` 등은 이미 데이터 모델에 포함된다. → `spec/spec-001-mvp-basic-features.md`
- 동시성 모델/락: 요청 병렬성 및 문서 키 락 모델 → `arch/adr-015-thread-safety-and-concurrency-model.md`
- 캐시 정책: raw/parsed, fingerprint 무효화 → `arch/adr-007-cache-policy-raw-and-parsed.md`
- 쓰기 후 캐시 일관성 → `arch/adr-008-cache-consistency-write-strategies.md`

## 용어

- **request_id**: 단일 요청을 식별하는 ID(서버가 생성). 로그/메트릭/에러에 포함해 상관관계를 만든다.
- **op**: 논리 API 작업명. `put|get|list|patch|delete` 중 하나.
- **doc_key**: `(namespace, path)` 조합.

## 로그 출력 규약

### 1) 형식

- 기본 출력은 **한 줄 JSON(= JSON Lines)** 을 권장한다.
- 사람이 읽기 편한 텍스트 포맷은 **옵션**(개발 모드 등)으로만 제공한다.
- 모든 로그 이벤트는 최소한 아래 필드를 포함한다.

```json
{
  "ts": "2026-05-07T12:34:56.789Z",
  "level": "INFO",
  "event": "request.end",
  "request_id": "01J... (opaque)",
  "op": "get",
  "namespace": "default",
  "path": "spec/spec-001-mvp-basic-features",
  "status": "ok",
  "duration_ms": 12
}
```

### 2) 레벨

- **ERROR**: 요청 실패(반환 에러), 저장소 손상 의심, 불변식 위반, 예외(패닉) 등.
- **WARN**: 외부 변경 감지로 캐시 무효화, 예상보다 큰 payload/지연, 리트라이성 충돌 빈발 등(운영 주의).
- **INFO**: 요청 시작/종료, 중요한 상태 전이(쓰기 성공, 삭제 성공 등).
- **DEBUG**: 내부 단계(캐시 hit/miss, single-flight 합류, 파일 IO 세부 등). 기본 비활성.

### 3) 민감정보/부피 제약

- 문서 본문(JSON) 전체를 로그로 찍지 않는다.
- 필요 시 아래처럼 **크기/해시/필드 요약**만 남긴다.
  - `payload_bytes`, `patch_ops_count`(RFC7396 특성상 “ops” 대신 “keys_count” 등), `doc_size_bytes`
- path/namespace는 원칙적으로 로그에 포함하되, 운영 환경에서 필요하면 마스킹 옵션을 둔다(구현 선택).

## 로그 이벤트(최소 집합)

### 요청 수명주기

- `request.start` (INFO)
  - 필드: `request_id, op, namespace, path|prefix, expected_rev?(존재 여부만)`
- `request.end` (INFO|ERROR)
  - 필드: `status=ok|error`, `duration_ms`, `error_code?`

### 핵심 내부 이벤트(옵션/DEBUG 기본)

- `lock.wait` (DEBUG 또는 wait가 임계치 초과 시 WARN)
  - 필드: `doc_key`, `wait_ms`
- `storage.read` / `storage.write` (DEBUG)
  - 필드: `bytes`, `duration_ms`
- `cache.hit` / `cache.miss` / `cache.invalidate` (DEBUG, invalidate는 WARN 가능)
  - 필드: `reason=fingerprint_mismatch|capacity|write_invalidate|other`
- `manifest.update` (DEBUG)
  - 필드: `prefix`, `duration_ms`, `status`
- `validation.fail` (INFO 또는 WARN)
  - 필드: `schema_id?`, `violations_count`

### 에러 로그

- 모든 에러는 `request.end`에 `error_code`를 포함한다.
- 내부 예외 스택은 **DEBUG/ERROR에만**, 그리고 옵션으로 제어한다(운영 환경에서는 스택 노출을 최소화).

## 상관관계(request_id) 규약

- 서버는 각 요청에 대해 **새 request_id**를 생성한다.
- request_id는:
  - 로그의 모든 이벤트에 포함
  - 에러 응답의 `details.request_id` 로 포함(클라이언트가 에러를 보고 서버 로그를 찾을 수 있게)

## 최소 메트릭(관측 지표) 규약

메트릭 백엔드가 없더라도, 아래 항목을 “내부 카운터/히스토그램”으로 수집하고, 최소한 **주기적 로그** 또는 **관리용 엔드포인트/명령**으로 노출할 수 있어야 한다.

**구현 상태(MVP 참조 서버)**

- **`GET /v1/metrics/snapshot`**: 다음을 JSON으로 제공한다 — `requests_ok_by_op`, `requests_err_by_op`, `errors_total`(에러 코드별), `conflicts_total`, 프로세스 캐시 히트/미스/무효화 합계, `gauge_cache_*`, `gauge_inflight_requests` 등.(상세 필드 이름은 버전과 함께 확장 가능)

### 카운터

- `requests_total{op,status}`
- `errors_total{error_code}`
- `conflicts_total` (`expected_rev` 불일치)
- `cache_hits_total`, `cache_misses_total`, `cache_invalidations_total{reason}`

### 지연(히스토그램/요약)

- `request_duration_ms{op}`
- `storage_read_duration_ms`, `storage_write_duration_ms`
- `lock_wait_duration_ms`

### 게이지(선택)

- `cache_entries`, `cache_bytes`
- `inflight_requests`

## 설정(구현 시 요구)

아래 설정은 **`LOG_LEVEL`, `LOG_FORMAT`, `SLOW_REQUEST_MS` 환경 변수**로 줄 수 있다(값이 설정되어 있으면 `jsondb-server` 명령의 `-log-level` / `-log-format` / `-slow-ms` 플래그 기본값이 된다; 명시된 플래그는 해당 값을 사용).

- `LOG_LEVEL` (기본 `INFO`; 대소문자 무시 `debug|info|warn|error`)
- `LOG_FORMAT` (`jsonl` 기본, `text` 옵션)
- `SLOW_REQUEST_MS` (예: 200; 초과 시 `request.end`를 WARN으로 올리고 처리 지연 시간이 임계를 넘었다고 판단)

추가로 **설정 파일** 후보가 있어도 되나, MVP 참조 서버는 위 env + 플래그 조합만 제공한다.

## 검증 방법(테스트 플랜)

- **요청 로그**
  - Put/Get/Patch/Delete를 수행하면 각 요청마다 `request.start`/`request.end`가 1쌍 생성된다.
  - `request_id`로 start/end를 매칭할 수 있다.
- **에러 로그**
  - NOT_FOUND/CONFLICT/INVALID_ARGUMENT 상황을 만들면 `request.end`에 `error_code`가 찍힌다.
  - 에러 응답 `details.request_id`로 로그를 역추적 가능하다.
- **메트릭 스냅샷**
  - `GET /v1/metrics/snapshot` 이 200으로 JSON을 반환하고, 문서 API 요청 처리에 따른 집계 필드(요청 ok/err, 캐시 hit/miss 등)를 포함하는지.
- **성능/내부 이벤트(옵션)**
  - DEBUG 켠 상태에서 cache hit/miss, fingerprint invalidate, lock wait 이벤트가 조건에 맞게 출력된다.