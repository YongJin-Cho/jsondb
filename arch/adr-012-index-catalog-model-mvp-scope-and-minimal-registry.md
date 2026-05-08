# ADR-012: 인덱스 카탈로그 모델 — MVP 범위 제외, 필요 시 “뷰 레지스트리”로 최소 도입

## 상태

승인(Accepted)

## 컨텍스트

- 저장소는 collection-document가 아니라 “path-document(문서당 1파일, path 기반 주소)” 모델이다. (→ `arch/adr-002-path-key-vs-document-id.md`, `arch/adr-006-logical-path-with-index.md`)
- 동일 “유형”의 문서만 한 폴더에 존재한다는 보장이 약하다. 즉, 임의의 JSON field(속성) 하나를 기준으로 범용 인덱스를 제공하는 것은 비용 대비 효용이 불확실하다.
- 한편, 목록 성능을 위해 `List(prefix)` 가속은 **prefix manifest(보조 인덱스)** 로 해결한다. (→ `arch/adr-010-list-acceleration-prefix-manifest-index.md`)
- 내부 시스템 파일/메타 규약은 이미 다음을 제공한다. (→ `spec/spec-002-manifest-and-meta-file-conventions.md`)
  - system area: `__jsondb__/manifests/` (prefix manifest 저장)
  - folder meta: `_meta.json` (폴더 정책/힌트 선언의 최소 형태)

따라서 “인덱스 카탈로그 모델(스키마/폴더 단위 선언, 컬렉션 뷰 정의)”을 MVP에 포함할지 여부를 결정해야 한다.

## 결정

### 1) MVP에서는 “범용 인덱스 카탈로그 모델”을 도입하지 않는다

- MVP에서 제공하는 인덱스 관련 구조는 다음으로 충분하다.
  - **folder meta**: `_meta.json` (정책/힌트의 최소 선언)
  - **prefix manifest**: `__jsondb__/manifests/<prefix_key>.json` (List 가속용 보조 인덱스)
- 특히 “임의 JSON field 인덱스(필터/정렬/쿼리용)”는 MVP 범위에서 제외한다.

### 2) 다만, 인덱스가 늘어나면 “뷰 레지스트리(view registry)” 형태의 최소 카탈로그를 후속으로 도입한다

MVP 이후 “여러 개의 List 뷰/가속 구조가 공존”하기 시작하면, 그때의 카탈로그는 아래처럼 **field 인덱스 카탈로그가 아니라 ‘path 기반 뷰/가속 구조의 레지스트리’** 로 정의한다.

- 카탈로그의 목적(최소):
  - 어떤 뷰가 존재하는지(발견 가능성)
  - 해당 뷰가 어떤 prefix(또는 규칙)를 대상으로 하는지
  - 어떤 인덱스 아티팩트(prefix manifest 등)에 의해 구현되는지
  - 인덱스 포맷 버전/호환성(마이그레이션 기준점)
- 저장 위치 후보(후속):
  - `<storage_root>/<namespace>/__jsondb__/index-catalog.json`
  - 또는 “카탈로그도 캐시 취급(재생성 가능)”을 전제로 한 `__jsondb__/catalog/` 하위 구조

> 이 레지스트리는 “쿼리 엔진”이 아니라 “가속 뷰의 존재/계약”을 기록하는 메타데이터다.

## 대안

### Option A) 지금 당장 “인덱스 카탈로그 모델”을 MVP에 포함 (비채택)

- **장점**: 추후 확장(여러 인덱스/뷰) 대비가 빨라 보인다.
- **단점**:
  - MVP에서 실제 소비/검증되는 범위가 작아 “정의만 있고 쓰지 않는 구조”가 되기 쉽다.
  - path-document 환경에서 field 인덱스는 타입 혼재로 효용이 불확실하며, 잘못 설계하면 오히려 혼란을 키운다.

### Option B) 카탈로그 없이 prefix manifest만 운용 (MVP 채택, 장기적으로는 보완)

- **장점**: MVP 복잡도 최소.
- **단점**: 뷰/인덱스가 늘어나면 “어디에 뭐가 있고 무엇을 위해 존재하는지”가 분산된다.
- **결론**: MVP에서는 이 옵션을 채택하되, 필요 시 view registry를 추가하는 경로를 열어 둔다.

## 분석

- path-document에서 “컬렉션”은 흔히 schema/type이 아니라 **경로 규칙(prefix, naming convention)** 으로 정의된다.
- 따라서 인덱스/가속의 주 대상도 field보다 **path 기반 List 뷰**에 가깝다.
- 이미 `_meta.json`과 prefix manifest가 “폴더 단위 선언 + 목록 가속”의 핵심을 충족하므로, MVP에서 별도의 카탈로그 계층을 추가하는 것은 중복 가능성이 높다.

## 결과

- MVP는 `_meta.json` + prefix manifest로 “폴더 단위 선언 + List 가속”을 제공한다.
- 인덱스 카탈로그 모델은 MVP 범위에서 제외한다.
- 후속으로, 필요해지는 시점에 “뷰 레지스트리” 형태의 최소 카탈로그를 도입한다(별도 ADR/Spec).

