# ADR-009: 문서 원자적 쓰기 및 (선택) 트랜잭션 설계

## 상태

승인(Accepted)

## 컨텍스트

- 파일시스템 backend에서 문서는 `<storage_root>/<namespace>/<path>.json`에 “문서당 1파일”로 저장한다. (→ `arch/adr-005-storage-layout-filesystem.md`)
- 논리 API는 `(namespace, path)`를 기본 주소로 사용하며, `expected_rev` 기반 낙관적 락을 제공한다. (→ `spec/spec-001-mvp-basic-features.md`)
- MVP는 “다문서 트랜잭션”을 비목표로 둔다. (→ `spec/spec-001-mvp-basic-features.md`)
- 하지만 다음 위험을 방치할 수 없다.
  - 크래시/강제 종료/디스크 가득 참 등으로 **부분 쓰기(truncated/partial)** 가 발생
  - 동시 쓰기 경쟁으로 **깨진 JSON** 또는 **유실(update loss)** 발생
  - 읽는 쪽이 “중간 상태”를 관찰(원자성 부재)

따라서 MVP에서 최소한 보장해야 할 것은 “단일 문서 단위의 원자적 교체 + 내구성(durability) 가드레일”이며, 다문서 원자성은 후속 확장으로 남겨야 한다.

## 결정

### 1) MVP 보장 범위: “단일 문서 원자적 교체(atomic replace) + 최소 내구성”

- **원자성(Atomicity)**: `Put/Patch/Delete` 성공이 반환되면, 동시 `Get`은 **이전 버전 전체** 또는 **새 버전 전체** 중 하나만 관찰한다(부분 상태 없음).
- **일관성(Consistency)**: 단일 문서의 JSON은 항상 파싱 가능한 유효 JSON이어야 한다(부분 쓰기 방지).
- **격리(Isolation)**: 단일 문서에 대한 동시 쓰기는 `expected_rev`(낙관적 락)를 기본 메커니즘으로 하며, 구현은 동일 문서 키 단위로 직렬화(뮤텍스)할 수 있다.
- **내구성(Durability)**: “성공 응답 이후” 최소한 **rename이 디렉터리 엔트리에 반영되고**, OS 크래시가 아니라 프로세스 크래시 수준에서는 손실 가능성이 낮도록 한다(아래 쓰기 프로토콜).

### 2) 다문서 트랜잭션: MVP에서 미지원, 대신 “배치 API는 best-effort(부분 성공 가능)”로만 허용

- MVP는 다문서 원자성을 보장하지 않는다.
- 다만 UX/효율을 위해 “여러 문서를 한 번에 요청”하는 배치 API가 필요해질 수 있으므로, 이 경우 **각 문서는 단일 문서 원자성만 보장**하며, 배치 전체는 **부분 성공/부분 실패 가능**(에러에 성공/실패 항목을 분리 반환)으로 정의한다.

### 3) 후속 확장(선택): 저널 기반 다문서 트랜잭션은 “명시적 기능”으로 별도 Spec/ADR로 분리

- 다문서 원자성이 필요해지면, “저널(트랜잭션 로그) + 복구(recovery)” 없이는 파일시스템만으로 안전한 all-or-nothing을 제공하기 어렵다.
- 본 ADR은 MVP의 단일 문서 원자성까지만 “승인”하며, 트랜잭션은 후속 ADR로 다룬다.

## 설계: 단일 문서 원자적 쓰기 프로토콜

### 파일 단위 기본 원칙

- **절대 목표 파일에 직접 덮어쓰지 않는다.**
  - 직접 덮어쓰기는 크래시 시 “깨진 파일”을 남긴다.
- 항상 **임시 파일에 완전한 새 내용을 쓴 뒤**, 마지막에 **원자적 교체(rename)** 로 커밋한다.

### Put/Patch 공통: write-temp → fsync → rename → fsync(dir)

문서 파일 경로를 `final = <storage_root>/<namespace>/<path>.json`이라 할 때:

1. **임시 파일**에 새 JSON 전체를 먼저 쓴다. 선택지:
   - **A(권장·참조 구현)**: `spec-002`의 시스템 영역 **`__jsondb__/tmp/`** 에 `unique.tmp.<pid>.<rand>` 형태로 작성한다.
   - **B(대안)**: `final`과 **동일 디렉터리**에 `final.basename + ".tmp.<pid>.<rand>"`로 작성한다(전통적 sibling temp).
   - 같은 로컬 마운트(동일 파일시스템) 내에서 목표까지 `rename`만 하면, A/B 모두 사용자에게 보이는 `final`에 대한 원자 교체 성질은 동일하게 기대된다.
2. `fsync(tmp)` 한다.
3. `rename(tmp, final)`으로 원자적 교체한다.
4. 디렉터리 엔트리 내구성을 위해 `fsync(dir(final))`를 수행한다.

> 메모: Linux/일반 POSIX 환경에서 rename은 동일 파일시스템 내에서 원자 교체로 다룰 수 있다. `fsync`는 프로세스/전원 장애 등에 대한 내구성 가드레일이다.

### Delete: tombstone(선택) vs unlink

- 기본은 `unlink(final)`로 삭제한다.
- 다만 “삭제도 원자적 이벤트로 관측”하거나 복구/감사를 위해 필요하면, 후속으로
  - `rename(final, final + ".deleted.<ts>")` 후 정리(가비지 컬렉션)
  - 혹은 변경 이력/감사 로그(별도 기능)
  를 도입할 수 있다.

### 동시성(같은 문서 키) 처리

- 권장 계약: 클라이언트는 `expected_rev`를 사용한다. (→ `spec/spec-001-mvp-basic-features.md`)
- 구현 가드:
  - 동일 `(namespace, path)`에 대한 `Put/Patch/Delete`를 **프로세스 내부에서 직렬화**하면,
    - `rev` 증가/검사와 파일 쓰기 사이의 경합을 줄일 수 있다.
  - 멀티 프로세스/멀티 에이전트까지 강제하려면 파일 락이 필요하지만, 락의 이식성/데드락/스테일 문제 때문에 MVP에서는 “필수”로 두지 않는다.

### 캐시/인덱스와의 정합성

- 쓰기 성공 후 캐시는 ADR-008의 정책(write-through/invalidate-only/hybrid)을 따른다. (→ `arch/adr-008-cache-consistency-write-strategies.md`)
- 외부 변경(다른 프로세스가 파일을 바꿈)은 `stat` 기반 fingerprint로 감지하고 캐시를 폐기한다. (→ `arch/adr-007-cache-policy-raw-and-parsed.md`)

## 대안

### Option A) 직접 덮어쓰기(truncate + write)

- **장점**: 구현이 단순해 보인다.
- **치명적 단점**: 크래시/디스크 풀 등에서 **깨진 JSON**/부분 쓰기가 남는다. 읽기 API가 안정적으로 동작할 수 없다.

### Option B) write-temp + rename (선택)

- **장점**: 읽는 쪽은 항상 “이전 완전본 또는 새 완전본”만 관찰한다.
- **단점**: 추가 I/O(임시 파일)와 디렉터리 fsync 비용이 있다.
- **결론**: 파일시스템 기반 JSON DB에서 MVP 안정성을 위해 필수.

### Option C) 다문서 트랜잭션(저널/2PC 유사)까지 MVP에 포함

- **장점**: 올바른 all-or-nothing 제공 가능.
- **단점**: 로그/복구/상태 머신/테스트 부담이 급격히 상승하며, MVP 비목표와 충돌. (→ `spec/spec-001-mvp-basic-features.md`)

## 결과

- MVP는 **단일 문서 원자적 교체(write-temp + rename + fsync 가드)** 를 표준 쓰기 규약으로 채택한다.
- 다문서 트랜잭션은 **명시적으로 미지원**이며, 필요 시 별도 ADR/Spec으로 저널 기반 설계를 도입한다.

## 후속 작업

- `TODO.md`의 “6. 트랜잭션·일관성” 항목에 본 ADR을 링크한다.
- (Spec) “파일 쓰기 규약(임시 파일 이름 규칙, fsync 범위, 에러/리트라이, 크래시 후 tmp 정리)”을 별도 spec으로 구체화한다.
