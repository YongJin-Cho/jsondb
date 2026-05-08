# LLM 구현 시 adr/spec 오버헤드 줄이기

## 문제·배경

저장소에는 요구사항과 결정이 `spec/`, `arch/`, `doc/`에 나뉘어 있다. 구현 세션마다 이 전부를 읽으면 **토큰·시간 비용이 크고**, 실제로 특정 작업에는 **소수의 파일만** 관련된다.

## 핵심 개념

### 점진적 컨텍스트(progressive disclosure)

1. **먼저** 작업이 속한 주제를 정한다(예: “REST 에러 모델”, “엔진 원자적 쓰기”).
2. **저장소 루트 `architecture.md`**를 연 뒤, 하단 **「구현 시 읽을 문서 인덱스」** 표에서 그 주제 행의 **필수** 문서만 연다(동작은 Cursor **constitution** 규칙「구현·문서 일치」와 같다).
3. 구현 중 모호함이 생기면 같은 표에서 **선택** 열을 추가로 연다.
4. 디렉터리 전체 검색·전량 목록 읽기는 **기본 피한다.**

### 문서 역할 (요약)

| 파일 | 역할 |
|------|------|
| `architecture.md` | **스냅샷 bullet** + **코드 레이어·저장소 경로** + 하단 **주제별 필수/선택 읽기 표**(구현 시 실제로 여는 `spec`/`adr` 목록). 상세는 원문 링크. |
| Cursor constitution (`.cursor/rules/constitution.mdc`) | 산출물 규칙과 함께, **구현 전 `architecture.md` 열기·필수 문서만 열기·원문 우선** 등 구현·문서 일치 절차를 강제한다. |

이들은 `spec`/`adr` **본문을 대체하지 않는다.** 요약·표가 오래되면 `architecture.md`를 고친다.

### 과제 프롬프트에 넣으면 좋은 한 줄

- 예: `작업 범위: internal/engine/fsstore — 원자적 쓰기(ADR-009), 경로 매핑(ADR-005). 인덱스: architecture.md 표 “저장 레이아웃”·“원자적 쓰기”.`

## 운영 규칙

- **결정·계약이 바뀌면**: 해당 `spec`/`adr`를 수정한 뒤, **`architecture.md`**의 스냅샷 bullet과 인덱스 표에서 **관련 행만** 갱신한다.
- **새 주제가 생기면**: `architecture.md` 인덱스 표에 행을 추가한다.

## 참고 링크

- [Organizing a Go module](https://go.dev/doc/modules/layout) — 코드 레이아웃은 `doc/go-modules-and-packages.md`와 `src/go.mod` 기준.
