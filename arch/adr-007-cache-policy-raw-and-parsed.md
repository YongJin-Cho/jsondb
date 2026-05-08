# ADR-007: raw JSON + parsed object 캐시 운영 정책

## 상태

승인(Accepted)

## 컨텍스트

- JSON DB는 파일시스템 storage를 사용하며, 문서는 `<storage_root>/<namespace>/<path>.json`에 “문서당 1파일”로 저장된다. (→ `arch/adr-005-storage-layout-filesystem.md`)
- 논리 주소/외부 API의 기본 키는 `(namespace, path)`이며, `id`는 정체성/참조용 불변 필드다. (→ `arch/adr-006-logical-path-with-index.md`)
- 워크플로우 상 **`Get` / `Patch` 요청이 매우 빈번**하고, 특히 `Patch`는 “read → parse → merge → stringify → write” 흐름이 반복된다.
- 따라서 다음을 검토해야 한다.
  - raw JSON 문자열/바이트와 파싱된 JSON 객체 중 **무엇을 캐시할지**
  - 캐시의 **무효화/정합성**을 어떻게 운영할지(특히 `Patch` 이후)
  - 메모리 사용을 **어떤 정책(LRU/TTL/바이트 예산)**으로 제한할지
  - 동시 요청에서 **중복 로드/경합**을 어떻게 줄일지

## 결정

### 선택: “2계층 문서 캐시(Parsed 우선 + Raw 보조) + LRU(바이트 예산) + 쓰기-후-갱신 + 외부변경 감지 시 폐기”

- **캐시 키**: 기본 키는 `(namespace, path)`로 한다.
- **캐시 엔트리(최소 구성)**:
  - `rev` (문서 내부 버전 토큰)
  - `fingerprint` (파일 외부 변경 감지용): `(mtime_ns, size_bytes)`의 조합을 기본으로 한다.
  - `parsed`: 파싱된 JSON 객체(서버 내부 표현)
  - `raw`(선택): 직렬화된 JSON 문자열/바이트 (필요 시에만 보관; 기본은 보관하되 정책으로 끌 수 있음)
- **저장 우선순위**:
  - `Patch`/`Put` 경로를 위해 **`parsed` 캐시를 1순위**로 둔다.
  - `raw`는 “즉시 응답/재직렬화 비용 감소”를 위해 **보조 캐시**로 둔다.
- **무효화(정합성) 정책**:
  - 내부에서 쓰기(`Put/Patch/Delete/Move`)가 성공하면, 해당 키의 엔트리를 **즉시 갱신(write-through)** 한다.
  - `Get` 시 파일을 읽기 전에(또는 읽기 직후) `stat`로 `fingerprint`를 비교한다.
    - 동일하면 캐시 사용.
    - 다르면 **외부 변경으로 간주하고 엔트리를 폐기**한 뒤 디스크에서 다시 로드한다.
- **메모리 제한**:
  - 기본 정책은 **LRU(least-recently-used)** + **바이트 예산**(예: raw 바이트 + 추정 parsed 크기) 기반으로 한다.
  - TTL은 기본 비활성(옵션)으로 두고, 외부변경 감지와 LRU로 안정성을 확보한다.
- **동시성/중복 로드 방지**:
  - `(namespace, path)` 단위로 “단일 비행(single-flight)” 로드를 적용해, 동시에 여러 `Get`이 들어와도 **한 번만 디스크 read/parse**하도록 한다.
  - `Patch`는 같은 키에 대해 **직렬화(뮤텍스/락)** 되어야 한다(낙관적 락 `expected_rev`를 보조로 사용).

## 대안

### Option A) raw JSON만 캐시

- 설명: 파일 내용을 문자열/바이트로만 캐시하고, 필요 시마다 parse한다.

### Option B) parsed object만 캐시

- 설명: 파싱 결과만 캐시하고, 응답/쓰기 시마다 stringify한다.

### Option C) raw + parsed를 함께 캐시 (선택)

- 설명: parsed를 우선 캐시하고 raw를 보조로 둔다(정책으로 on/off 가능).

### Option D) 파일시스템 watcher 기반 무효화

- 설명: inotify 등으로 파일 변경 이벤트를 받아 캐시를 적극 무효화한다.

## 분석 (장단점/영향)

### 평가 기준

- `Patch` 비용(파싱/머지/직렬화) 절감 효과
- `Get(fields=...)`/프로젝션과의 궁합
- 무효화/정합성(내부 쓰기 + 외부 변경 가능성)
- 메모리 사용(최악 케이스), 운영 난이도
- 구현 복잡도(MVP 적합성)

### Option A: raw만 캐시

- **장점**: 구현 단순, raw 메모리 크기 예측이 쉽다.
- **단점**: `Patch`가 빈번한 경우 매번 parse가 필요해 CPU 비용이 크다(핵심 병목이 남는다).

### Option B: parsed만 캐시

- **장점**: `Patch`가 매우 빠르다(read/parse 생략 가능).
- **단점**: `Get` 응답 생성 시 stringify 비용이 남는다(특히 “전체 문서 반환”이 잦으면 체감).
- **단점(운영)**: parsed의 실제 메모리 사용량 추정이 어렵다(대략치/샘플링이 필요).

### Option C: raw + parsed (선택)

- **장점**:
  - `Patch` 경로에서 parse 비용을 제거(또는 최소화)하면서, `Get`에서 stringify 비용도 절감 가능.
  - `Get(fields=...)`가 도입되면, parsed가 있으면 필드 선택이 쉬워지고, raw가 있으면 전체 반환이 빠르다.
- **단점**:
  - 엔트리 당 메모리 사용량이 커질 수 있다(특히 raw+parsed 동시 보관 시).
  - 따라서 **바이트 예산 기반 LRU**가 사실상 필수다(운영/가드레일).

### Option D: watcher 기반 무효화

- **장점**: 외부 변경 감지가 빠르고 불필요한 stat 비교를 줄일 수 있다.
- **단점**:
  - 플랫폼/환경 제약(WSL/컨테이너/네트워크 FS)에서 신뢰성이 떨어질 수 있다.
  - 구현/테스트 복잡도가 올라간다.
- 결론: MVP는 watcher 없이도 **fingerprint 비교**로 충분하다. watcher는 후속 최적화로 둔다.

### (참고) 쓰기 시 캐시 일관성 전략

- write-through / invalidate-only / write-around / write-back 등의 비교·결정은 별도 ADR로 분리한다.
  - → `arch/adr-008-cache-consistency-write-strategies.md`

## 운영 규약(구체화)

### 1) `Get(namespace, path)` 처리(캐시 관점)

- 캐시 조회 → 있으면 `stat(file)`로 fingerprint 비교
  - 일치: 캐시 hit
  - 불일치: 캐시 엔트리 제거 후 디스크 read/parse
- 캐시 miss: 디스크 read/parse 후 캐시에 저장
- `fields`가 있으면:
  - parsed에서 프로젝션 결과를 만들고 응답한다.
  - (선택) 프로젝션 결과를 별도 캐시로 두지 않는다(캐시 폭발 방지). 필요해지면 “소수의 핫한 프로젝션만” 옵션으로 고려.

### 2) `Patch(namespace, path, patch, expected_rev?)` 처리(캐시 관점)

- 키 단위 직렬화(뮤텍스) 후,
  - 캐시가 있고 fingerprint가 일치하면 parsed를 사용
  - 아니면 디스크에서 read/parse
- `expected_rev` 검사 후 merge patch 적용, `rev/updated_at` 갱신
- 파일 쓰기는 **원자적 교체(write-temp + rename)** 를 권장한다(후속 spec에서 구체화).
- 쓰기 성공 후 캐시 엔트리를 갱신할지/폐기할지 정책은 별도 ADR에서 결정한다.
  - → `arch/adr-008-cache-consistency-write-strategies.md`

### 3) 캐시 구성 파라미터(기본값은 구현에서 상수/환경변수로)

- `cache_max_bytes`: 전체 바이트 예산
- `cache_max_entries`: 엔트리 상한(바이트 예산과 별개로 폭주 방지)
- `cache_store_raw`: raw 보관 여부(기본 true)
- `cache_ttl_ms`: 기본 0(비활성), 필요 시만 사용

## 결과

- MVP 성능 최적화로 **문서 캐시를 “parsed 우선 + raw 보조”의 2계층**으로 운영한다.
- 정합성은 “Get 시 fingerprint 비교로 외부 변경 감지”를 기본으로 한다.
  - 쓰기 후 캐시 처리(write-through vs invalidate-only 등)는 별도 ADR을 따른다.
  - → `arch/adr-008-cache-consistency-write-strategies.md`
- 캐시 폭주 방지를 위해 **바이트 예산 기반 LRU**를 필수로 둔다.

## 후속 작업

- `TODO.md`에 “raw/parsed 캐시 정책 결정” 항목을 추가하고 본 ADR로 링크한다.
- (Spec) 파일 I/O 원자성(임시파일+rename), rev/mtime 상호작용, 에러/리트라이 규약을 구체화한다.

