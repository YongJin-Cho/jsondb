# ADR-010: List 성능 가속 — prefix manifest 인덱스(보조) 도입

## 상태

승인(Accepted)

## 컨텍스트

- 저장은 `<storage_root>/<namespace>/<path>.json` 형태의 “문서당 1파일, path 기반”이다. (→ `arch/adr-005-storage-layout-filesystem.md`)
- 논리 주소는 `(namespace, path)`를 유지하고, 인덱스는 내부 최적화로 둔다. (→ `arch/adr-006-logical-path-with-index.md`)
- `Get/Patch`는 캐시로 가속할 수 있지만, `List(prefix)`는 naïve 하게 구현하면 매번 `readdir`/트리 스캔이 필요해 비용이 커진다.
  - 특히 문서 수가 늘거나, 호출 빈도가 높아지면 tail latency와 I/O가 급격히 나빠질 수 있다.
- 파일시스템은 진실의 원천이며, 외부 프로세스가 파일을 변경할 수 있다. (→ 캐시의 외부변경 감지는 fingerprint 기반; `arch/adr-007-cache-policy-raw-and-parsed.md`)

따라서 `List(prefix)`는 다음을 만족하는 형태로 최적화가 필요하다.

- **빠른 prefix 목록화**: 매번 전체 트리 스캔/대량 readdir에 의존하지 않기
- **정합성 모델 단순화**: 인덱스를 “언제든 재구축 가능한 캐시”로 취급
- **원자적 쓰기와 호환**: 문서 write-temp→rename 프로토콜과 충돌하지 않기 (→ `arch/adr-009-atomic-document-writes-and-transactions.md`)

## 결정

### 선택: “prefix manifest(매니페스트) 파일” 기반 List 보조 인덱스를 도입한다

`List(prefix)`는 기본적으로 “보조 인덱스(매니페스트)”를 사용하고, 인덱스가 없거나 신뢰할 수 없으면 **폴백으로 디렉터리 스캔**을 수행한다.

#### 1) 인덱스 형태(최소)

- 인덱스는 **prefix 단위 매니페스트 파일**로 둔다.
  - 예: `namespace=default, prefix=arch/`에 대한 매니페스트를 별도 파일로 유지
- 매니페스트가 포함하는 값(최소):
  - `path` (정규화된 path)
  - `rev`
  - `updated_at`
  - (선택) `size_bytes`, `mtime_ns` (빠른 stale 검증/디버깅용)

> 메모: `List`의 기본 출력이 `id,path,rev,updated_at`이므로, List를 위해서는 **문서 전체 로드 없이**도 반환 가능한 메타가 필요하다.

#### 2) 인덱스 정합성/운영 정책

- 인덱스는 **캐시로 간주**한다.
  - 언제든 삭제/손상될 수 있으며, 그 경우 스캔으로 재생성 가능해야 한다.
- 기본 정책은 **write-through 갱신**이다.
  - `Put/Patch/Delete` 성공 시, 해당 문서가 속한 관련 prefix 매니페스트를 갱신한다.
  - 쓰기 경로의 tail latency가 문제가 되면, 성능 모드로 “invalidate-only(폴백 스캔 유도)”를 허용한다.
  - (정책 프레임은 캐시 일관성 ADR과 동일한 정신을 따른다. → `arch/adr-008-cache-consistency-write-strategies.md`)
- 외부 변경(다른 프로세스가 파일을 수정) 가능성을 전제로 한다.
  - 매니페스트 기반 List 결과는 “최종적으로 디스크가 진실”이라는 모델 하에 **best-effort**로 제공한다.
  - 필요 시(옵션) List 결과의 일부 엔트리에 대해 `stat`으로 빠른 검증을 수행할 수 있다.

#### 3) 페이지네이션/정렬과의 관계

- 매니페스트는 `updated_at` 및 `path`를 포함하므로, 나중에 정렬·페이지네이션을 추가할 때 재사용하기 좋다.
- MVP에서는 **사용자 지정 정렬·필드 필터를 API로 제공하지 않는다**(`spec/spec-001-mvp-basic-features.md`). List 반환 순서는 구현 정의이다.
- MVP에서는 커서/페이지네이션을 제공하지 않으며, 전체 목록(또는 `limit` 제한) 반환을 기본으로 한다.

## 대안

### Option A) 매번 디렉터리 스캔(readdir + 재귀)으로 List 구현 (비채택)

- **장점**: 인덱스가 없어 구현이 단순해 보인다.
- **단점**:
  - 문서 수가 늘수록 `List`가 구조적으로 느려진다.
  - 빈번한 호출에서 스캔 비용이 고정적으로 발생한다.
  - 정렬/페이지네이션을 위해 더 많은 메타 수집이 필요해 오히려 구현이 커질 수 있다.

### Option B) 단일 전역 인덱스 DB(예: sqlite/rocksdb)로 List 가속 (후순위)

- **장점**: 다양한 쿼리/정렬/필터 확장에 유리.
- **단점**: 별도 스토어의 도입(락/복구/마이그레이션)으로 MVP 복잡도가 급상승.
- 결론: 필요가 확인되면 후속 ADR로 도입 검토.

### Option C) 파일시스템 watcher(inotify)로 변경을 추적해 인덱스 유지 (후순위)

- **장점**: 외부 변경 감지/반영을 더 빠르게 할 수 있다.
- **단점**: 환경 제약(WSL/컨테이너/네트워크 FS) 및 테스트 복잡도 상승.
- 결론: MVP에서는 watcher 없이도 동작하도록 설계.

## 분석

### 왜 prefix manifest인가

- `List(prefix)`는 사용 패턴 상 “특정 디렉터리(또는 그 하위)의 파일들을 반복 조회”하는 형태가 많다.
- prefix 단위로 매니페스트를 두면,
  - 읽기 경로는 “작은 파일 1개 read”로 고정되고,
  - 업데이트 경로는 “해당 prefix 매니페스트 갱신”으로 국소화된다.
  - 특히 “전체 리스트를 요청하는 경우가 일반적”이면, 결과(파일 메타 목록)를 JSON 형태로 유지/캐시해 **즉시 반환**하는 것이 성능 측면에서 가장 유리하다.

### 리스크와 완화

- **인덱스 부정합**: 외부 변경/부분 실패로 stale 가능
  - 완화: 인덱스를 캐시로 취급, 폴백 스캔/재구축 제공
- **쓰기 경로 비용 증가**: write-through 갱신으로 tail latency 악화 가능
  - 완화: invalidate-only 모드 제공(스캔 비용을 읽기 쪽으로 이동)
- **“어떤 prefix 매니페스트를 갱신해야 하나?”**
  - MVP는 `List` 입력이 `prefix`이므로, 구현은 우선 “요청된 prefix에 대해서만 매니페스트를 만든다(온디맨드)”로 시작한다.
  - 즉, 쓰기 시 “존재하는 매니페스트들 중 영향을 받는 것만” 갱신한다.

## 결과

- MVP에서 `List(prefix)`의 기본 구현은 **prefix manifest 인덱스**를 사용한다.
- 인덱스는 **보조/캐시**이며, 손상/누락 시 폴백 스캔으로 동작을 유지한다.

## 후속 작업

- (Spec) 매니페스트/메타 파일의 저장 위치·파일명·포맷 및 원자적 갱신 규약을 명세한다.
  - → `spec/spec-002-manifest-and-meta-file-conventions.md`
- (Spec) 커서 토큰 정의(정렬키, tie-breaker, 안정성) 및 filter(eq) 적용 위치(인덱스 vs 문서 로드)를 명세한다.
