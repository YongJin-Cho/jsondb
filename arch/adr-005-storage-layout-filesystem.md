# ADR-005: 파일시스템 storage 레이아웃(문서당 파일 vs id 파일 vs 네임스페이스 단일 파일)

## 상태

승인(Accepted)

## 컨텍스트

- 논리 주소/탐색은 `(namespace, path)`를 기본으로 한다. (→ `arch/adr-001-logical-model-hierarchy.md`)
- 문서 정체성/참조용으로 불변 `id`(UUIDv7)를 문서 필드로 둔다. (→ `arch/adr-002-path-key-vs-document-id.md`, `arch/adr-003-document-id-format-uuidv7.md`)
- 이제 “storage에 실제로 어떻게 저장되는가(물리 레이아웃)”를 결정해야 한다.
- 사용자가 제시한 후보:
  - A) `/namespace/.../filename.json` 처럼 **경로 기반 파일**로 저장
  - B) `filename.json` 대신 **`id.json`** 같은 **id 기반 파일**로 저장
  - C) 실제 저장은 **`/namespace.json` 단일 파일**에 몰아서 저장(내부에 여러 문서 포함)

본 ADR은 “파일시스템(로컬 디렉터리) 기반 storage 엔진”을 전제로 한다.

## 결정

### 선택: Option A — 문서당 1파일, 경로(path) 기반 파일 레이아웃

- 저장 루트: `<storage_root>/`
- 네임스페이스 디렉터리: `<storage_root>/<namespace>/`
- 문서 파일 경로: `<storage_root>/<namespace>/<path>.json`
  - `path`는 논리 주소의 `path`이며, 파일시스템 경로로 직접 매핑한다.
  - 예: `namespace=default`, `path=spec/spec-001-mvp-basic-features` → `default/spec/spec-001-mvp-basic-features.json`
- 문서 내용: Spec-001의 시스템 필드(`id,path,rev,created_at,updated_at`)를 포함하는 JSON 객체
  - `id`는 파일명/경로가 아니라 **문서 내부 불변 필드**로 유지한다.

## 대안

### Option A) 경로 기반 파일(`/namespace/.../filename.json`) (선택)

- 설명: 논리 주소 `(namespace, path)`를 그대로 파일 경로로 매핑해 문서당 1파일 저장

### Option B) id 기반 파일(`/namespace/<id>.json`)

- 설명: 문서는 id로만 저장하고, `(namespace, path)`는 별도 인덱스/카탈로그로 id를 찾는다.

### Option C) 네임스페이스 단일 파일(`/namespace.json`)

- 설명: namespace마다 하나의 큰 JSON(또는 JSONL) 파일로 모든 문서를 저장하고 내부에서 키로 구분한다.

## 분석 (장단점/영향)

### 평가 기준

- **MVP 구현 복잡도**(최소 구성요소로 동작)
- **목록화(List) / prefix 탐색**의 자연스러움
- **동시성/경합**(다수 에이전트가 동시에 읽고 쓰기)
- **부분 실패 격리**(한 문서 손상/쓰기 실패가 전체에 미치는 영향)
- **운영성**(백업/복구/디버깅/수동 점검)

### Option A: 경로 기반 파일 (선택)

- **장점**
  - 논리 주소와 물리 주소가 1:1이라 **추가 카탈로그 없이** Get/Put/List가 단순하다.
  - prefix List가 파일시스템 디렉터리 스캔과 맞물려 **가장 자연스럽다**.
  - 문서 단위로 파일이 분리되어 **동시성 경합이 낮고**, 실패 격리가 좋다.
  - 수동 디버깅/백업이 쉽다(문서 파일을 직접 열어 확인 가능).
- **단점/리스크**
  - rename/move는 곧 파일 이동이다. 다만 본 프로젝트는 `id`를 함께 보유하므로 “정체성 추적”은 가능하다.
  - “path가 곧 파일 경로”이므로, path 규약(정규화/허용 문자/디렉터리 탈출 방지)을 엄격히 지켜야 한다. (Spec-001의 path 정규화 참고)

### Option B: id 기반 파일

- **장점**
  - path rename/move가 파일 이동 없이 메타 변경으로 가능해질 여지가 있다(카탈로그에서 path만 바꾸면 됨).
  - 파일명이 고정 길이/균일해서 디렉터리 분산(샤딩)이 쉬울 수 있다.
- **단점/리스크**
  - `(namespace, path) → id` 해석을 위한 **필수 카탈로그(인덱스)** 가 필요해 MVP 복잡도가 상승한다.
  - prefix List는 결국 카탈로그를 스캔해야 하므로 “파일시스템 감각”과 멀어진다.
  - 카탈로그와 문서 파일의 **일관성 유지 문제**(부분 실패/복구)가 생긴다.

### Option C: 네임스페이스 단일 파일

- **장점**
  - 파일 개수가 적어 관리가 단순해 보일 수 있다.
- **단점/리스크**
  - 문서 단위 쓰기에도 단일 파일을 갱신해야 해 **경합/락**이 커진다.
  - 파일이 커질수록 읽기/쓰기 비용이 커지고, 손상 시 영향 범위가 커진다.
  - “부분 갱신”을 하더라도 결국 큰 파일의 read-modify-write가 되어 구현/성능/안정성 모두 불리해지기 쉽다.

## 결과

- 파일시스템 backend의 MVP는 **Option A(경로 기반 문서당 파일)** 로 간다.
- 추후 필요해지면, Option B의 장점(경로 이동의 값싼 처리)을 위해 “카탈로그(인덱스)”를 **선택적으로 도입**할 수 있다. 그때도 문서 파일을 id 기반으로 즉시 바꾸기보다, 먼저 **보조 인덱스**로 시작하는 쪽이 롤백/이행에 안전하다.

## 후속 작업

- `TODO.md`에 “파일시스템 storage 레이아웃 결정” 항목을 추가하고 본 ADR로 링크한다.
- (Spec) 파일시스템 backend의 저장 루트/확장자/임시파일+원자적 교체(write-then-rename) 같은 쓰기 규약을 명세한다.

