## ADR-014: 큰 값(Blob) 저장 전략 — JSON 본문 분리 + 참조

## 상태

승인(Accepted)

## 컨텍스트

- JSON DB는 “문서당 1 JSON 파일”을 기본 저장 단위로 삼는다. (→ `arch/adr-005-storage-layout-filesystem.md`)
- MVP 논리 API는 `Get/List/Put/Patch/Delete` 중심이며, 응답/요청 크기 상한은 `LIMIT_EXCEEDED`로 거절할 수 있다. (→ `spec/spec-001-mvp-basic-features.md`)
- 사용자는 이미지/오디오/대형 바이너리 등 “큰 값”을 저장·관리해야 할 수 있다.
- 큰 값을 JSON 본문에 `base64`로 인라인 저장하면 다음 문제가 즉시 발생한다.
  - 용량이 약 \( \frac{4}{3} \)로 증가(패딩/메타 포함 시 더 큼)하고, 파싱/복사 비용이 커진다.
  - 부분 조회/부분 갱신의 장점이 희석된다(한 필드가 곧 전체 비용).
  - 캐시( raw / parsed )에 큰 payload가 올라가 메모리 압박이 커진다.
  - 스트리밍 전송이 어렵고, 작은 변경에도 전체 재쓰기 비용이 발생한다.

따라서 “큰 값”은 JSON 문서와 동일한 저장/캐시/전송 모델로 다루지 않는 것이 합리적이다.

## 결정

### 1) 원칙: 큰 값은 JSON 본문에 인라인 저장하지 않는다

- “큰 값(Blob)”은 **별도 저장소(파일)** 에 저장하고, JSON 문서는 이를 **참조(reference)** 한다.
- JSON 본문에 `base64`를 넣는 방식은 **MVP 기본 경로로 채택하지 않는다**.

### 2) 저장 위치: namespace별 system area에 blob 영역을 둔다

- Blob은 user tree가 아니라 system area에 둔다.
  - 위치: `<storage_root>/<namespace>/__jsondb__/blobs/`
- user tree의 “논리 path”와 충돌하지 않도록, blob은 `Get/Put/Patch/Delete/List`의 `path`로 직접 노출하지 않는다.
  - (MVP) Blob은 문서 API의 대상이 아니라 **문서의 참조 대상**이다.

### 3) 식별자: content-addressed(내용 해시) + 메타데이터

- Blob은 내용 해시(digest) 기반으로 식별한다.
  - 예: `sha256:<hex>`
- 참조 형태(문서 내 표현)는 아래 구조를 권장한다(키 이름은 예약 영역으로 간주).

```json
{
  "$blob": {
    "digest": "sha256:…",
    "bytes": 12345,
    "mime": "image/png",
    "filename": "avatar.png"
  }
}
```

- `digest`는 필수, 나머지는 선택(검색/다운로드 UX를 위한 힌트).
- 동일 digest는 중복 저장하지 않고 재사용 가능(자연스러운 dedupe).

### 4) 크기 상한(가드레일): 문서와 Blob을 분리해 제한한다

- (MVP) 문서(JSON) 요청/응답에는 **상대적으로 낮은 상한**을 둔다.
  - 초과 시 `LIMIT_EXCEEDED`.
- Blob은 별도의 업로드/다운로드 경로를 갖고, **스트리밍**을 우선한다.
  - 이 ADR은 “분리 저장”까지만 결정하며, 구체 API는 spec으로 분리한다.

## 대안

### Option A) JSON 인라인 base64

- **장점**: 단일 문서에 모든 것이 들어가 백업/이동이 단순해 보인다.
- **단점(치명적)**:
  - \( \frac{4}{3} \) 팽창 + 파싱/복사/캐시 비용 증가
  - 부분 조회/패치 이점 감소, 작은 변경에도 큰 I/O
  - 응답 크기 제한과 에이전트 호출 비용에 직접 타격
- **결론**: MVP 기본 정책으로는 부적합.

### Option B) user tree에 “파일로 저장” + 문서가 상대 경로 참조

- **장점**: 사람이 직접 다루기 쉬운 경로 기반.
- **단점**: user tree의 논리 주소(path)와 충돌/노출 문제가 생기고, List/인덱스 규약과 섞이기 쉽다.
- **결론**: system area로 격리하는 편이 안전.

### Option C) 외부 오브젝트 스토리지(S3 등) 사용

- **장점**: 대용량/스트리밍/ACL/수명주기/서명 URL 등 운영 기능이 풍부.
- **단점**: 로컬 파일시스템 기반 MVP의 범위를 넘어설 수 있다.
- **결론**: 후속 확장 경로로 열어두되, MVP는 로컬 `__jsondb__/blobs/`로 시작.

## 결과

- JSON 문서는 “구조/메타/참조”에 집중하고, 대형 payload는 blob으로 분리한다.
- 캐시/인덱스/리비전/원자적 쓰기 등의 문서 모델을 blob에 그대로 강제하지 않는다(별도 spec에서 정의).

## 후속 작업

- (Spec) Blob 업로드/다운로드(스트리밍), 참조 스키마, GC(참조 없는 blob 정리) 정책을 별도 spec으로 정의한다.
