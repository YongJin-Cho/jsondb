# ADR-011: 스키마 언어 선택 — JSON Schema 2020-12 채택

## 상태

제안(Proposed)

## 컨텍스트

- JSON DB는 “문서당 1 JSON 파일”을 저장/조회/부분 갱신한다. (→ `spec/spec-001-mvp-basic-features.md`)
- 문서에 `$schema`가 정의된 경우, 그 스키마를 기준으로 `Put/Patch` 결과를 검증해야 한다. (→ `spec/spec-003-schema-based-validation.md`)
- 폴더 메타 `_meta.json`의 `allow_schemas`로 `$schema`를 제한할 수 있다. (→ `spec/spec-002-manifest-and-meta-file-conventions.md`)

따라서 스키마 언어는 다음을 만족해야 한다.

- **표준/상호운용성**: 문서 자체가 스키마를 참조할 때(예: `$schema`) 타 도구/생태계와의 호환성이 높을 것
- **런타임 검증**: `Put/Patch` 경로에서 안정적으로 검증 가능할 것(구현체 존재/성숙도)
- **표현력**: 객체/배열/유니온/nullable 등 일반적인 데이터 모델링을 커버할 것
- **운영 가능성**: 스키마 배포/버전/참조(ref) 관리가 과도하게 복잡해지지 않을 것

## 결정

### 선택: JSON Schema (Draft 2020-12) 를 스키마 언어로 채택한다

- 기본 스키마 언어는 **JSON Schema 2020-12** 로 한다.
- 문서의 `$schema`는 “적용 스키마의 식별자(schema id)”로 사용하며, JSON Schema의 `$id`와 매핑 가능한 문자열을 권장한다.
- 런타임 검증 구현은 (예: Node 환경이라면) **검증기(validator) 라이브러리**를 사용해 수행한다.

## 대안

### Option A) JSON Schema 2020-12 (선택)

- JSON 문서 생태계의 사실상 표준에 가까우며, 다수의 validator/도구가 존재한다.

### Option B) JSON Schema (구 Draft-07 등) (비선호)

- 레거시 호환은 좋지만, 최신 스펙에서 정리된 부분(동적 참조/어휘 분리 등)과 도구의 기본값이 갈릴 수 있다.
- 새 프로젝트 기준으로는 2020-12를 기본으로 두는 편이 깔끔하다.

### Option C) TypeScript 타입 / Zod / io-ts 등 “코드 기반 스키마” (비채택)

- 장점: 앱 내부 코드와 타입 일치가 쉬움.
- 단점: 스키마가 “문서/저장소의 계약”이 아니라 “특정 런타임 코드”에 종속되기 쉽고, 언어/런타임이 달라지면 공유가 어려움.

### Option D) OpenAPI Schema (부분 대안, 비채택)

- OpenAPI의 schema는 JSON Schema와 유사하지만, API 계약 중심이다.
- 저장 문서 계약을 독립적으로 운용할 때는 JSON Schema를 직접 채택하는 편이 단순하다.

### Option E) Protobuf/Avro 같은 바이너리/IDL 중심 스키마 (비채택)

- JSON 문서 저장소라는 현재 컨텍스트와 맞지 않으며, 도입 비용이 크다.

## 분석

### 왜 JSON Schema 2020-12 인가

- **상호운용성**: 문서 자체에 스키마를 붙이고 외부 도구로 검증/생성/문서화를 하기 쉬움.
- **런타임 검증 용이**: 성숙한 validator가 많고, 오류를 “경로(pointer) + 메시지”로 뽑아내기 용이(→ `spec/spec-003-schema-based-validation.md`의 `violations`).
- **표현력**: 일반적인 JSON 문서 모델에 필요한 대부분의 제약을 커버.
- **운영**: `$id`/`$ref`를 통해 스키마를 분리/재사용 가능.

### 리스크/완화

- **스키마 참조(`$ref`) 해석/원격 로드**가 복잡해질 수 있음
  - 완화: MVP에서는 “스키마는 로컬 레지스트리에서만 로드”를 기본으로 하고, 원격 URL 로드는 금지/옵션으로 둔다(후속 Spec로 명세 가능).
- **스키마 버전 진화**(하위 호환/비호환)
  - 완화: 스키마 id에 버전을 포함하고(예: `/v1`, `/v2`), 문서의 `$schema`로 명시적 선택을 강제한다(후속 Spec).
- **validator 구현체마다 에러 포맷이 다름**
  - 완화: 내부 구현에서 `violations` 포맷으로 정규화해 외부에 반환한다(→ `spec/spec-003-schema-based-validation.md`).

## 결과

- 스키마 언어는 JSON Schema 2020-12를 기본으로 한다.
- 구체적인 “스키마 배포 위치/레지스트리/`$ref` 허용 범위/캐시”는 후속 spec에서 다룬다.

## 후속 작업

- `TODO.md`의 “스키마 언어 및 적용 방식” 항목에 본 ADR을 링크한다.
- (Spec) 스키마 레지스트리/해석 규칙(로컬 경로, 허용 스킴, `$ref` 제한, 캐시)을 별도 spec으로 분리한다.
