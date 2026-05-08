# Harness Engineering Practice

## Basic Harness for Removing Cognitive Debt

```md
/create-rule 다음 내용으로 constitution 규칙을 추가해줘.
---
핵심 규칙: 내가 모르는 상태로 개발되는 것을 절대 원하지 않아.
- 개념이나 기술에 대한 질문은 doc/{title}.md 파일로 명세해서 설명해줘.
- 사양은 spec/spec-{nnn}-{title}.md 파일로 명세해서 검토할 수 있도록 해줘.
- 검토 요청은 arch/adr-{nnn}-{title}.md 파일로 명세해줘.
- 작은 단위 업무로 분할해서 진행해줘.
```

```md
doc, spec, adr에 대해서 명확히 하는게 좋겠어.
---
1. 일반적인 사실, 기술, 개념 등은 doc에 정리해줘. doc은 사용자를 위한 문서임. XXX에 대해 알려줘/설명해줘라는 요청은 doc으로 정리해줘.
2. 과제의 요구 사항은 spec에 정리해줘. 과제에 대해서 XXX로 해줘라는 요청은 spec으로 정리해줘.
3. adr은 선택 사항을 비교/분석/검토하고 결정하는 내용을 정리해줘. XXX에 대해 검토해줘, 솔루션은? 방법은? 이런 요청은 adr에 정리해줘.

즉, 과제는 spec + adr 결정 사항을 근거로 개발됨.
---
constitution 규칙에 반영해줘.
```

```md
/create-skill spec 문서를 작성하는 스킬을 추가해줘.
---
1. 장황한 설명보다 간결하게 정리하도록 해줘.
2. 포괄적인 제목으로 하나의 파일에 많은 내용을 명세하기 보다
   구체적인 제목으로 해당 내용만 명세하도록 해줘.
```

```md
/create-skill ADR 문서를 작성하는 스킬을 추가해줘.
---
1. 장황한 설명보다 간결하게 정리하도록 해줘.
2. 포괄적인 제목으로 하나의 파일에 많은 내용을 명세하기 보다
   구체적인 제목으로 해당 내용만 명세하도록 해줘.
3. 최적 설계를 위해 최소한 2~3개의 대안을 제시해서,
   비교/분석하고 결정할 수 있도록 해줘.
```

## Project Definition

```md
LLM 에이전트를 사용한 워크플로우에서 파일을 사용하는 것은 장점도 있지만 단점도 있지.
특히, 일부 내용이 필요하거나 수정해야 하는 경우에도 전체 파일을 읽어 가면서 분석해야 하므로, token 사용량도 증가하고 성능도 떨어지게 됨.
이를 개선하기 위해서, 파일 대신에 JSON 형식의 구조화된 산출물을 DB로 관리하도록 하려고 해.
---
LLM 에이전트가 file I/O와 structued(json) DB를 이용하는 것에 관한 내용을 doc 폴더에 명세해줘.
json DB 개발 과제의 배경을 설명하는 문서가 될 거야.
```

## TODO Management

```md
@doc/json-db-for-llm-agent-workflow.md 에 명세된 것처럼 llm agent가 파일 대신에 사용하는 json DB를 개발하려고 해.
검토하고 결정해야 할 사양/설계 항목은 무엇이 있을까?
```

```md
검토해야 할 사항을 작업 목록으로 TODO.md 파일에 정리해줘.
```

```md
/create-rule TODO.md 파일을 이용해서 작업을 관리하는 todo 규칙을 추가해줘.
```

## Architecture

```md
구현하면서 모든 adr/spec 문서를 읽고 처리하는 것은 오버헤드가 크다.
전부 읽지 않고 필요한 것만 단계적으로 참고할 수 있도록 adr/spec을 architecture.md 파일에 정리해줘.
```

```md
구현하기 전에 architecture.md 파일을 읽도록 constitution 규칙을 보완해줘.
```

```md
adr/spec 문서의 추가/변경 시에 architecture.md 파일도 갱신해서 일치시키도록
adr/spec 작성 스킬 문서를 보완해줘.
```

## Verification

```md
adr/spec 파일에 결정된 것과 구현이 일치하는 지를 검증하고 결과를 verification.md 파일에 정리해줘.
```
