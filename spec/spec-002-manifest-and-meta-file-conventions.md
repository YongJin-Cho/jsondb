# Spec-002: 매니페스트/메타 파일 위치·파일명 규약

## 목표

- `List(prefix)` 가속을 위한 **prefix 매니페스트 파일**의 위치/파일명/포맷을 고정한다.
- 폴더 단위 정책(권한/허용 스키마/인덱스 힌트 등)을 담는 **폴더 메타 파일**의 위치/파일명/적용 범위를 고정한다.
- 사용자 문서(path 기반 문서 파일)와 내부 시스템 파일이 충돌하지 않도록 **예약 영역(reserved area)** 을 정의한다.

## 비목표

- 고급 쿼리 인덱스(DB/LSM/SQLite 등) 도입
- watcher(inotify) 기반 실시간 반영
- 다문서 트랜잭션

## 용어

- **user tree**: `<storage_root>/<namespace>/` 아래의 “사용자 문서 경로” 영역. (→ `arch/adr-005-storage-layout-filesystem.md`)
- **system area**: jsondb 내부용 예약 디렉터리.
- **folder meta**: 특정 디렉터리(prefix)에 대한 정책 메타데이터.
- **prefix manifest**: `List(prefix)` 결과를 빠르게 제공하기 위한 보조 인덱스 파일.

## 배경/근거

- `List(prefix)`를 매번 디렉터리 스캔(readdir)에 의존하면 비용이 커질 수 있다.
- 이를 위해 “prefix manifest(보조 인덱스)” 기반 가속을 채택한다. (→ `arch/adr-010-list-acceleration-prefix-manifest-index.md`)

## 저장 위치(예약 영역)

### 1) system area 디렉터리명

- 네임스페이스마다 내부 예약 디렉터리를 둔다.
- **경로**: `<storage_root>/<namespace>/__jsondb__/`
- `__jsondb__` 아래의 파일/디렉터리는 **사용자 문서가 아니다**.
  - `Get/Put/Patch/Delete/List`의 대상 경로로 직접 노출하지 않는다.
  - `List(prefix)` 결과에서도 기본적으로 제외한다.

### 2) system area 하위 구조(최소)

- `<storage_root>/<namespace>/__jsondb__/manifests/` : prefix manifest 저장
- (선택) `<storage_root>/<namespace>/__jsondb__/tmp/` : 인덱스 빌드/원자적 교체용 임시 파일

## 폴더 메타 파일(folder meta)

### 1) 위치/파일명

- 폴더 메타 파일은 user tree 안에서 “해당 디렉터리의 정책”을 표현한다.
- **파일명**: `_meta.json`
- **위치**: `<storage_root>/<namespace>/<prefix>/_meta.json`
  - 예: `prefix=arch/` → `default/arch/_meta.json`

### 2) 적용 범위(상속)

- `_meta.json`은 **해당 디렉터리와 하위 트리**에 적용된다.
- 같은 트리에서 더 깊은 위치에 `_meta.json`이 존재하면, **가장 가까운(가장 깊은) 메타**가 우선한다.
- 병합 규칙은 MVP에서는 단순화한다:
  - “가장 가까운 메타 1개만 적용(override)”을 기본으로 한다.
  - (후속) 키 단위 merge가 필요해지면 별도 spec으로 분리한다.

### 3) 최소 스키마(초안)

MVP에서는 “존재해도 무시 가능”한 형태로 시작한다(확장 여지 확보).

```json
{
  "allow_schemas": ["spec/*", "arch/*"],
  "index_hints": {
    "list_manifest": true
  }
}
```

- `allow_schemas`: (선택) `$schema` 허용 패턴
- `index_hints.list_manifest`: (선택) 이 prefix에 대해 매니페스트 생성을 유도하는 힌트

## prefix 매니페스트(prefix manifest)

### 1) 저장 위치/파일명

- 매니페스트 파일은 system area에 둔다.
- **경로**: `<storage_root>/<namespace>/__jsondb__/manifests/<prefix_key>.json`

#### prefix_key 인코딩(가역, 충돌 회피)

prefix(정규화된 path prefix, trailing `/` 제거 후)를 아래 규칙으로 인코딩한다.

- 입력: `p` (예: `arch/`, `spec/`, `a/b/`)
- 전처리:
  - trailing `/` 제거 (빈 문자열이면 root prefix)
  - root prefix(빈 문자열)는 `"__root__"`로 표현
- 문자 인코딩:
  - `_` → `_u`
  - `/` → `_s`
  - 그 외 문자는 그대로 유지(단, path 정규화 규칙을 따르는 입력만 온다고 가정)

예시:

- `prefix="arch/"` → `prefix_key="arch"`
- `prefix="a/b/"` → `prefix_key="a_sb"`
- `prefix=""`(전체) → `prefix_key="__root__"`

> 주의: prefix 자체에 `_s`/`_u`가 포함될 수 있으므로, 디코딩은 위 규칙의 역변환으로 수행한다.

### 2) 포맷(최소)

- JSON 객체 1개로 저장한다.
- `items`는 매니페스트 빌더가 선택하는 **결정적 순서**(예: `path` 또는 `updated_at` 기준)의 배열로 저장할 수 있다. HTTP `List` 응답 순서를 보장하기 위한 계약은 아니다(MVP는 사용자 정렬 없음 → `spec/spec-001-mvp-basic-features.md`).
- 각 item은 `List` 기본 출력에 필요한 최소 필드를 포함한다.

```json
{
  "version": 1,
  "namespace": "default",
  "prefix": "arch/",
  "built_at": "2026-01-01T00:00:00Z",
  "items": [
    { "path": "arch/adr-010-foo", "rev": "12", "updated_at": "2026-01-01T00:00:00Z" }
  ]
}
```

### 3) 갱신 규약(원자성)

- 매니페스트 갱신은 단일 문서 쓰기와 동일하게 **write-temp → rename(+ fsync 가드)** 로 원자적 교체한다.
  - 임시 단계 파일은 선택 영역 **`__jsondb__/tmp/`** 에 두거나, 목표 파일과 **동일 디렉터리**에 둘 수 있다. 현재 참조 구현은 `__jsondb__/tmp/`를 사용한다(동일 로컬 파일시스템 내 `rename` 원자 교체 유지 — `adr-009`).
  - 구체 프로토콜은 단일 문서 원자적 쓰기 ADR을 따른다. (→ `arch/adr-009-atomic-document-writes-and-transactions.md`)

### 4) 정합성 모델

- 매니페스트는 **보조 인덱스(캐시)** 이다.
  - 누락/손상/외부 변경으로 stale 할 수 있다.
  - 이때 `List(prefix)`는 폴백 스캔으로 결과를 생성하고, (옵션) 매니페스트를 재생성한다.

## List API와의 관계(행동 규칙)

- `List(prefix)`는 기본적으로:
  - `__jsondb__` 아래 파일은 결과에서 제외한다.
  - `_meta.json`은 문서 목록 결과에서 제외한다(메타 전용 파일).
- 사용자가 “메타/시스템 파일까지 포함”을 원하면 별도 플래그로 확장한다(MVP 비범위).

## 검증 방법(테스트 플랜)

- **경로 충돌 방지**
  - `__jsondb__` 아래에 파일이 있어도 `List(prefix="")`에서 기본 제외되는지
- **메타 적용**
  - `a/_meta.json`과 `a/b/_meta.json`이 있을 때 `a/b/...`에 가장 가까운 메타가 선택되는지
- **매니페스트 원자적 갱신**
  - 갱신 중 크래시(시뮬레이션)에도 깨진 JSON 매니페스트가 남지 않는지(이전/새 버전 중 하나만 관측)
