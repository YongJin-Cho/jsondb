# ADR-008: 캐시 일관성(쓰기) 전략 — write-through vs 대안

## 상태

승인(Accepted)

## 컨텍스트

- 문서 캐시는 “raw JSON + parsed object(2계층)”로 운영한다. (→ `arch/adr-007-cache-policy-raw-and-parsed.md`)
- 파일시스템 backend에서 디스크가 진실의 원천(source of truth)이며, 멀티 에이전트/멀티 프로세스가 같은 저장소를 볼 수 있다.
- `Put/Patch/Delete` 같은 **쓰기 경로**에서 “캐시를 어떻게 다룰지”는 성능(특히 tail latency)과 정합성/내구성에 큰 영향을 준다.

## 결정

### 선택: 기본은 write-through, 성능 모드로 invalidate-only를 허용(하이브리드 가능)

- **기본 정책**: 쓰기 성공 시 해당 키의 캐시 엔트리를 **즉시 갱신(write-through)** 한다.
  - 장점: 쓰기 직후의 `Get`/연속 `Patch`가 빠르고, 캐시 정합성이 직관적이다.
- **성능 모드**: 쓰기 성공 시 엔트리를 갱신하지 않고 **폐기(invalidate-only)** 하는 모드를 허용한다.
  - 장점: 쓰기 경로에서 캐시 갱신 비용(메모리 할당/직렬화/락 유지 시간)을 줄여 tail latency에 유리하다.
- **하이브리드**: “`parsed`만 갱신 + `raw`는 폐기” 같은 **부분 write-through** 를 허용한다.
  - 목적: CPU/메모리 비용을 통제하면서, 연속 patch 같은 write-hot 경로의 이점을 유지한다.

## 대안

### Option A) write-through

- 설명: 쓰기 성공 시 캐시도 즉시 갱신한다.

### Option B) invalidate-only (쓰기 후 캐시 폐기)

- 설명: 쓰기 성공 시 캐시를 갱신하지 않고 폐기한다.

### Option C) write-around (캐시를 건드리지 않고 디스크만 갱신)

- 설명: 쓰기는 디스크만 갱신하고 캐시는 그대로 둔다. 다음 접근에서 fingerprint 불일치로 무효화된다.

### Option D) write-back / write-behind

- 설명: 쓰기는 캐시에 먼저 반영하고 디스크 반영은 지연/비동기 처리한다.

## 분석 (장단점/영향)

### 평가 기준

- 쓰기 경로 비용(락 유지 시간, 할당/복사, 직렬화)
- 쓰기 직후 재접근(write-hot)에서의 성능
- 멀티 에이전트에서의 정합성/내구성(durability)
- 구현/운영 복잡도(MVP 적합성)

### Option A: write-through (기본)

- **장점**
  - write-hot 워크로드에서 가장 유리(연속 `Patch`, `Patch` 직후 `Get`).
  - 캐시가 항상 최신 상태라 정합성 모델이 단순하다.
- **단점**
  - 쓰기 경로에 캐시 갱신 비용이 얹혀 tail latency가 악화될 수 있다(문서가 클수록 체감).

### Option B: invalidate-only (성능 모드)

- **장점**
  - 쓰기 경로에서 캐시 갱신 비용을 제거해 tail latency를 낮추기 쉽다.
  - 정합성은 안전하다(캐시를 버리므로 stale risk가 작다).
- **단점**
  - 즉시 재접근 시 재로드/재파싱 비용이 발생한다(write-hot에 불리).

### Option C: write-around

- **장점**
  - 쓰기 경로가 가볍다(캐시 업데이트 없음).
  - 다음 읽기에서 fingerprint 불일치로 자연스럽게 정리된다.
- **단점**
  - 다음 접근 전까지 “쓸모없는 캐시”가 메모리를 점유한다.
  - 연속 patch에서 캐시 재사용이 안 되어 매번 read/parse로 퇴행할 수 있다.

### Option D: write-back / write-behind (비채택)

- **장점**
  - 이론상 쓰기 경로가 매우 빠를 수 있다(디스크 I/O를 뒤로 미룸).
- **단점/리스크(치명)**
  - 크래시/프로세스 종료 시 디스크 반영 누락으로 내구성이 깨진다.
  - 멀티 프로세스에서 디스크가 진실의 원천인데 캐시가 앞서가면, 다른 프로세스 관찰에서 불일치가 발생한다.
  - 복구/재시도/에러 모델이 급격히 복잡해져 저널링/트랜잭션 로그가 사실상 필요하다.
- 결론: 파일시스템 backend MVP에는 부적합.

## 운영 가이드(적용 기준)

- 기본값은 write-through로 두고, 다음 조건에서 invalidate-only를 고려한다.
  - 문서가 매우 크고(직렬화/복사 비용이 큼) write-hot이 낮다.
  - 쓰기 tail latency가 중요한 SLA/UX 병목으로 확인되었다.
- raw/parsed 중 어느 쪽을 write-through 할지는 별도 파라미터로 둔다.
  - 예: `parsed`만 유지하고 `raw`는 폐기하면, 연속 patch는 빠르되 “즉시 전체 반환(raw)” 최적화는 포기한다.

## 후속 작업

- 구현 시 `cache_write_policy`(write-through/invalidate-only/hybrid) 및 raw/parsed 개별 정책 플래그를 구성 파라미터로 노출한다.

