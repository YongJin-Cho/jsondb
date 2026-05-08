# Spec-005: REST API 규약

## 목표

- `spec/spec-001-mvp-basic-features.md`의 논리 API를 HTTP REST API로 노출한다.
- 문서 단건 조회, prefix 목록, 생성/대체, 부분 갱신, 삭제를 일관된 URL/메서드/상태 코드로 정의한다.
- MVP가 내부 사용을 전제로 하므로, 인증/권한 없이도 오용을 줄일 수 있는 기본 크기 상한과 입력 제한을 둔다.

## 비목표

- 인증/권한(API 키, OAuth, 컬렉션별 ACL, 읽기 전용 컬렉션)은 MVP에서 제공하지 않는다.
- GraphQL, gRPC, MCP 전용 프로토콜, 배치 API는 본 스펙 범위가 아니다.
- 공개 인터넷 노출을 전제로 한 보안 기능(rate limit, tenant isolation, WAF 연동, audit log)은 후속 스펙으로 분리한다.
- 다문서 트랜잭션과 복합 쿼리/집계는 제공하지 않는다.

## 배경/연관 문서

- MVP 논리 API와 에러 모델: `spec/spec-001-mvp-basic-features.md`
- 스키마 기반 쓰기 검증: `spec/spec-003-schema-based-validation.md`
- 관측 로그와 `request_id`: `spec/spec-004-observability-logging-and-metrics.md`
- REST vs GraphQL 결정: `arch/adr-016-rest-vs-graphql-partial-document-api.md`

## 용어

- **namespace**: 최상위 저장 구획. URL path parameter로 전달한다.
- **document path**: namespace 내부 문서 경로. 슬래시(`/`)를 포함할 수 있는 catch-all path parameter로 전달한다.
- **revision (`rev`)**: 낙관적 락에 쓰는 버전 토큰. HTTP에서는 `ETag`와 `If-Match`로 매핑한다.
- **projection**: 필요한 필드만 읽기 위한 JSON Pointer 목록.

## 공통 HTTP 규약

### Base URL

MVP 기본 경로는 `/v1`이다.

```text
/v1/namespaces/{namespace}/docs
/v1/namespaces/{namespace}/docs/{document_path...}
```

- `{namespace}`는 URL path segment 1개로 전달한다.
- `{document_path...}`는 나머지 path를 모두 문서 경로로 해석한다.
- 클라이언트는 URL 예약 문자를 percent-encoding해야 한다.
- 서버는 decode 후 `spec-001`의 path 정규화 규칙을 적용한다.

### Content-Type

- JSON 요청 본문은 `Content-Type: application/json`을 사용한다.
- Merge Patch 요청은 `Content-Type: application/merge-patch+json`을 사용한다.
- JSON 응답은 `Content-Type: application/json; charset=utf-8`을 사용한다.

> 구현 계약(컨포메이션):
> Put의 요청 `Content-Type`은 media type이 `application/json`이어야 한다.
> Patch의 요청 `Content-Type`은 media type이 `application/merge-patch+json`이어야 한다.
> 헤더가 누락되었거나(빈 값 포함), media type이 불일치하면 `INVALID_ARGUMENT`로 실패한다.
> `; charset=utf-8` 같은 파라미터는 `media type` 비교에서 무시하고(허용), media type이 같으면 성공으로 본다.

### Revision 헤더

- 성공한 단건 문서 응답은 현재 `rev`를 `ETag`로 함께 반환한다.
  - 예: `ETag: "42"`
- 조건부 쓰기(`Put`, `Patch`, `Delete`)는 `If-Match`로 `expected_rev`를 전달한다.
  - 예: `If-Match: "42"`
- `If-Match`가 없으면 `spec-001`과 동일하게 마지막 쓰기 승리(last write wins)가 가능하다.

### 요청 식별자

- 서버는 모든 응답에 `X-Request-Id`를 반환한다.
- 에러 응답의 `error.details.request_id`에도 같은 값을 포함한다.

## 유스케이스

### U1. 문서 생성 또는 대체 저장

에이전트가 `spec/foo` 문서를 JSON 객체로 저장한다. 이미 존재하면 전체 문서를 대체하고, 없으면 새 문서를 만든다.

### U2. 필요한 필드만 조회

큰 문서에서 `/title`, `/status`만 읽어 컨텍스트 사용량을 줄인다.

### U3. 문서 일부만 갱신

문서 전체를 다시 쓰지 않고 JSON Merge Patch로 `/status`에 해당하는 키만 바꾼다.

### U4. prefix 목록 조회

`spec/` 아래 문서 목록을 최근 수정 순으로 가져온다.

## API

### 1) Put Document

```http
PUT /v1/namespaces/{namespace}/docs/{document_path...}
Content-Type: application/json
If-Match: "{rev}"   # 선택
```

요청 본문은 저장할 JSON 객체다.

성공 응답:

- `201 Created`: 새 문서 생성
- `200 OK`: 기존 문서 대체
- 본문: 저장된 문서 전체
- 헤더: `ETag`, `X-Request-Id`

### 2) Get Document

```http
GET /v1/namespaces/{namespace}/docs/{document_path...}?fields=/title&fields=/meta/tags
```

- `fields`는 반복 가능한 query parameter다.
- 각 값은 JSON Pointer여야 한다.
- `fields`가 없으면 문서 전체를 반환한다.
- `fields`가 있더라도 시스템 필드(`id`, `path`, `rev`, `created_at`, `updated_at`)는 항상 포함한다.

성공 응답:

- `200 OK`
- 본문: 문서 전체 또는 projection 적용 결과
- 헤더: `ETag`, `X-Request-Id`

### 3) List Documents

```http
GET /v1/namespaces/{namespace}/docs?prefix=spec/&limit=50&fields=/title
```

Query parameters:

- `prefix`: 선택. 기본값은 빈 prefix.
- `limit`: 선택. 기본 50, 최대 200.
- `fields`: 선택. 목록 item에 포함할 사용자 필드의 JSON Pointer 반복값.

MVP에서는 **정렬·필드 조건 필터 query를 제공하지 않는다**. `items` 반환 순서는 구현 정의이며, 클라이언트는 정렬을 가정하지 않는다(→ `spec/spec-001-mvp-basic-features.md` 비목표·List).

성공 응답:

```json
{
  "items": [
    {
      "id": "018f...",
      "path": "spec/spec-001-mvp-basic-features",
      "rev": "42",
      "updated_at": "2026-05-07T12:34:56Z"
    }
  ],
  "limit": 50,
  "next_cursor": null
}
```

- `next_cursor`는 MVP에서 `null`만 반환해도 된다.
- cursor 기반 페이지네이션은 후속 확장으로 둔다.

### 4) Patch Document

```http
PATCH /v1/namespaces/{namespace}/docs/{document_path...}
Content-Type: application/merge-patch+json
If-Match: "{rev}"   # 선택
```

요청 본문은 RFC 7396 JSON Merge Patch 객체다.

성공 응답:

- `200 OK`
- 본문: 갱신된 문서 전체
- 헤더: `ETag`, `X-Request-Id`

### 5) Delete Document

```http
DELETE /v1/namespaces/{namespace}/docs/{document_path...}
If-Match: "{rev}"   # 선택
```

성공 응답:

```json
{
  "deleted": true
}
```

- 상태 코드: `200 OK`
- 헤더: `X-Request-Id`

## 에러 응답과 상태 코드

모든 실패 응답 본문은 `spec-001`의 에러 모델을 따른다.

```json
{
  "error": {
    "code": "INVALID_ARGUMENT",
    "message": "invalid document path",
    "details": {
      "request_id": "01J...",
      "namespace": "default",
      "path": "spec//bad"
    }
  }
}
```

HTTP status mapping:

- `400 Bad Request`: `INVALID_ARGUMENT`
- `404 Not Found`: `NOT_FOUND`
- `409 Conflict`: 조건부 헤더가 아닌 논리 충돌
- `412 Precondition Failed`: `If-Match` 기반 `CONFLICT`
- `413 Payload Too Large`: `LIMIT_EXCEEDED` 중 요청 본문 상한 초과
- `414 URI Too Long`: URL/path/query 상한 초과
- `422 Unprocessable Content`: `INVALID_ARGUMENT`이면서 `error.details.violations` 배열이 **비어 있지 않은** 경우(예: 스키마 검증 실패). 순수 형식 오류는 `400` 유지.(구현 선택이었던 항목; 참조 서버에서는 채택)
- `500 Internal Server Error`: `INTERNAL`

에이전트는 HTTP status보다 `error.code`를 우선해 분기한다.

## 크기 상한과 입력 제한

MVP 기본값은 아래와 같다. 설정으로 더 낮추거나 높일 수 있지만, 기본 구현은 최소한 이 제한을 강제해야 한다.

- 요청 본문 크기: 1 MiB
- 저장 후 단일 문서 크기: 1 MiB
- 응답 본문 크기: 2 MiB
- namespace 길이: 128 bytes
- document path 길이: 1024 bytes
- path segment 길이: 255 bytes
- query string 전체 길이: 4096 bytes
- `fields` 개수: 100
- 단일 JSON Pointer 길이: 512 bytes
- JSON nesting depth: 64
- List `limit`: 기본 50, 최대 200

제한을 초과하면:

- 본문/문서/limit 초과는 `LIMIT_EXCEEDED`로 응답한다.
- URL/path/query 초과는 `INVALID_ARGUMENT` 또는 `LIMIT_EXCEEDED`로 응답할 수 있다.
- `Patch`는 patch 본문뿐 아니라 patch 적용 후 문서 크기도 상한을 넘으면 실패한다.
- 실패한 쓰기는 저장소 상태를 변경하지 않아야 한다.

## 인증/권한

MVP REST API는 내부 사용만 전제하므로 인증과 권한을 제공하지 않는다.

- API 키, 사용자 인증, 컬렉션별 ACL, 읽기 전용 컬렉션은 모두 비목표다.
- 운영 시에는 localhost 바인딩, 사설 네트워크, reverse proxy 등 배포 레벨 통제로 보호한다.
- 공개 네트워크 노출이 필요해지면 인증/권한/감사 로그를 별도 spec과 ADR로 먼저 정의한다.

## 엣지 케이스

- **문서 path가 빈 값**: 단건 API에서는 `INVALID_ARGUMENT`로 거부한다. 목록 API의 빈 `prefix`는 허용한다.
- **`fields` 중 존재하지 않는 pointer**: 해당 필드는 생략한다. 모든 pointer가 없더라도 시스템 필드는 반환한다.
- **`fields` 형식 오류**: JSON Pointer가 아니면 `INVALID_ARGUMENT`.
- **잘못된 `If-Match` 형식**: quoted ETag 형식이 아니면 `INVALID_ARGUMENT`.
- **`If-Match` 불일치**: 저장소 상태를 변경하지 않고 `CONFLICT`/`412`로 응답한다.
- **시스템 필드 변경 시도**: `Put/Patch` 모두 `spec-001`의 불변 규칙을 따른다.
- **`Content-Type` 불일치**: Put은 `application/json`, Patch는 `application/merge-patch+json`이 아니면 `INVALID_ARGUMENT`.
- **스키마 검증 실패**: `spec-003`의 `violations` 포맷을 포함하고, 해당 경우 HTTP는 `422`(위 상태 표)를 할당할 수 있다.
- **`Put` + `If-Match` + 문서 미존재**: `NOT_FOUND`/`404`(→ `spec-001`).
- **응답이 2 MiB를 넘는 projection 없는 Get**: `LIMIT_EXCEEDED`로 실패시키고, 클라이언트가 `fields`를 사용하도록 유도한다.

## 검증 방법(테스트 플랜)

- **CRUD HTTP 매핑**
  - `PUT → GET → PATCH → GET → DELETE → GET` 흐름에서 상태 코드와 본문이 기대와 일치한다.
- **ETag/If-Match**
  - 성공 응답에 `ETag`가 포함된다.
  - 오래된 `If-Match`로 `PUT/PATCH/DELETE`를 호출하면 `412`와 `CONFLICT`가 반환된다.
- **Content-Type**
  - Put 요청에 잘못된 `Content-Type`이 오면 실패한다.
  - Patch 요청에 잘못된 `Content-Type`이 오면 실패한다.
  - `; charset=utf-8` 파라미터가 있어도 media type이 일치하면 성공한다.
- **Projection**
  - 반복 `fields` query parameter가 JSON Pointer 배열로 해석된다.
  - 시스템 필드는 projection 여부와 무관하게 포함된다.
- **List 제한**
  - `limit` 기본값 50과 최대값 200이 적용된다.
  - `prefix`가 지정된 경우 해당 prefix 문서만 반환된다.
- **크기 상한**
  - 1 MiB 초과 요청 본문은 `413`/`LIMIT_EXCEEDED`.
  - patch 적용 후 문서가 1 MiB를 넘으면 저장하지 않고 실패한다.
  - 응답이 2 MiB를 넘으면 `LIMIT_EXCEEDED`.
- **인증 없음**
  - MVP 기본 서버는 인증 헤더 없이 호출 가능하다.
  - 인증 관련 설정이나 ACL이 REST 동작의 필수 조건이 아니다.
