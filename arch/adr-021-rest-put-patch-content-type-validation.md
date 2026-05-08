# ADR-021: Put/Patch 요청의 Content-Type 엄격 검증

## 상태

승인(Implemented)

## 컨텍스트

- `spec/spec-005-rest-api.md`는 Put 요청은 `Content-Type: application/json`,
  Patch 요청은 `Content-Type: application/merge-patch+json`을 사용한다고 정의한다.
- 기존 MVP 구현은 요청 `Content-Type`을 명시적으로 검증하지 않았다.
- 사용자/클라이언트 실수(예: 잘못된 MIME 타입) 시 서버가 올바른 에러를 주지 못하면,
  연동 테스트/재현이 어려워질 수 있다.

## 결정

1. Put(`PUT /v1/.../docs/{path...}`)과 Patch(`PATCH ...`)는 요청 `Content-Type`을 검증한다.
2. 검증 기준은 “미디어 타입(media type) 문자열”이며,
   `mime.ParseMediaType`으로 파라미터(`; charset=utf-8` 등)를 분리한 뒤 비교한다.
   - Put 기대값: `application/json`
   - Patch 기대값: `application/merge-patch+json`
3. `Content-Type` 헤더가 누락되었거나, 파싱이 실패했거나, 기대값과 다르면
   `engine.Error{Code: INVALID_ARGUMENT, Message: ...}`로 실패한다.
4. 매핑은 `spec/spec-005-rest-api.md`의 상태코드 규칙을 따른다:
   - `violations`가 없으므로 기본적으로 HTTP `400 Bad Request`를 반환한다.

## 대안

1. `Content-Type`을 “사용”만 하고, 불일치여도 그대로 처리한다.
   - 장점: 기존 동작과 호환
   - 단점: 계약 위반이 조용히 통과하여 디버깅/검증 비용이 증가

2. 파라미터까지 포함해 문자열을 완전히 일치시키는 “더 엄격한” 비교
   - 장점: 엄격성
   - 단점: `charset` 파라미터 등 합법적 변형이 모두 거부될 수 있음

## 분석

- MVP 환경에서 `Content-Type`은 클라이언트가 실수하기 쉬운 입력이며,
  이 규칙을 고정하면 테스트 작성과 연동 재현성이 크게 좋아진다.
- `mime.ParseMediaType` 기반 비교는 합법적 파라미터 변형을 허용하면서도,
  핵심 미디어 타입 불일치는 확실히 잡는다.

## 결과

- Put/Patch 요청에서 MIME 타입 불일치/누락을 명시적으로 실패시키도록 구현 및 테스트를 추가한다.
