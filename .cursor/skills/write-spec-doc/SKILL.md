---
name: write-spec-doc
description: spec 문서(spec/spec-{nnn}-{title}.md)를 간결하고 작게 작성하도록 안내한다. spec 변경 시 architecture.md와 TODO.md를 함께 갱신해 일관성을 유지한다. Use when the user asks to write a spec, define requirements/behavior, document interfaces, or requests a spec document.
disable-model-invocation: true
---

# Spec 문서 작성 (write-spec-doc)

## 사용자 요구(원문)

1. 장황한 설명보다 간결하게 정리하도록 해줘.
2. 포괄적인 제목으로 하나의 파일에 많은 내용을 명세하기 보다
   구체적인 제목으로 해당 내용만 명세하도록 해줘.
3. 이처럼 adr 또는 spec의 변경에 대해 architecture.md , TODO.md가 갱신되어 일관성이 유지되어야 함.

## 파일 생성 규칙

- 위치: `spec/spec-{nnn}-{title}.md`
- `{nnn}`: `001`부터 시작, 기존 spec 폴더의 최댓값 + 1
- `{title}`: 영문 `kebab-case` 권장, “한 파일 = 한 주제”가 되도록 구체적으로
  - 좋은 예: `spec/spec-007-http-api-create-user.md`
  - 나쁜 예: `spec/spec-007-api.md`

## 분할 규칙 (중요)

- 한 spec에 아래 항목 중 2개 이상 “서로 다른 도메인/흐름”이 섞이면 분할한다.
  - 서로 다른 유스케이스(예: 생성 vs 조회)
  - 서로 다른 API/엔드포인트
  - 서로 다른 데이터 모델/스키마
  - 서로 다른 권한/정책
- 분할 후, 상위 개요가 필요하면 “개요 spec” 1개를 따로 두고 각 세부 spec을 링크한다.

## 작성 템플릿 (복사해서 사용)

```markdown
# spec-{nnn}: {짧고-구체적인-제목}

## 목표
- 

## 비목표
- 

## 배경/컨텍스트 (최소한으로)
- 

## 요구사항
- [MUST] 
- [SHOULD] 
- [MAY] 

## 동작 정의
### 정상 흐름
- 

### 예외/엣지 케이스
- 

## 인터페이스
### API (있으면)
- 요청:
- 응답:
- 오류:

### 데이터 모델/스키마 (있으면)
- 

## 제약/가정
- 

## 테스트/검증 방법
- 
```

## `architecture.md` 동기화 (필수)

`spec/spec-*.md`를 **새로 추가하거나** **제목·범위·상태가 바뀌거나** **파일을 옮기거나·삭제(폐기)** 할 때마다, **같은 작업 흐름 안에서** 저장소 루트의 `architecture.md`를 갱신한다. 명세만 수정하고 요약 표를 그대로 두지 않는다.

- **할 일**
  - **최소 요약만 유지**: `architecture.md`에는 spec의 상세(요구사항/인터페이스/엣지케이스/테스트 플랜)를 옮겨 적지 않는다.
  - **링크 인덱스만 갱신**: `architecture.md`의 “명세(Spec)” 줄은 **현황을 1줄로만** 유지한다. (예: “현재: 없음” 또는 “`spec/spec-*.md` 참고”)
  - **ADR와는 링크로만 연결**: spec이 특정 ADR의 후속 작업이라도, `architecture.md`에는 “후속 spec 목록”을 만들지 않는다. 연결은 ADR 원문/`TODO.md`에서 관리한다.

## `TODO.md` 동기화 (필수)

`spec/spec-*.md`를 **새로 추가하거나** **제목·범위·상태가 바뀌거나** **파일을 옮기거나·삭제(폐기)** 할 때, 관련 작업의 진행 상황을 `TODO.md`에 반영해 백로그가 문서 상태와 어긋나지 않게 유지한다.

- **할 일**
  - **계획 → 실제 파일 생성**: `architecture.md`의 계획 표를 옮기는 것과 함께, `TODO.md`에서 해당 작업이 “작성 완료”로 볼 수 있으면 `- [x]` 처리하고 `→ spec/spec-...` 링크를 남긴다.
  - **범위가 바뀐 경우**: 기존 `TODO.md` 항목이 더 이상 맞지 않으면 문구를 수정하거나, 항목을 쪼개서(하위 항목 추가) 현재 spec 분할 상태와 정렬한다.
  - **폐기/대체된 spec**: `TODO.md`의 근거 링크를 최신 문서로 바꾸고, 필요 시 완료 표시를 되돌리거나(재오픈) “왜”를 한 줄로 적는다.

## 작성 스타일 규칙

- “왜 이게 필요한가”는 **1-3줄**로 제한하고, “무엇을 어떻게”에 집중한다.
- 장문 서술 대신 **불릿/체크리스트/표준 키워드(MUST/SHOULD/MAY)** 를 우선한다.
- 확정되지 않은 부분은 “미정”으로 남기지 말고, 추가 결정을 요구하는 경우 `arch/adr-{nnn}-{title}.md` 작성으로 전환한다.

