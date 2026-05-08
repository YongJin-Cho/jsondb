# jsondb

JSON 문서를 **path 주소**로 저장·조회·부분 갱신하는 에이전트 친화형 저장소입니다. 외부 계약의 기본 형태는 **REST**이며, MVP 범위의 동작·용어·HTTP 매핑은 `spec/` 문서가 근거입니다.

## 요구 사항

- **Go 1.23** 이상 (`src/go.mod` 기준)

## 저장소 구성

| 경로 | 설명 |
|------|------|
| `src/` | Go 모듈 루트 (`module jsondb`). 빌드·테스트는 여기서 실행합니다. |
| `src/cmd/jsondb-server` | REST API 서버 진입점 |
| `src/cmd/jsondb` | `jsondb-server`를 호출하는 CLI |
| `src/internal/engine` | 도메인·파일 저장(fsstore)·캐시·manifest·스키마·blob 등 |
| `src/internal/server` | HTTP 라우팅·핸들러 |
| `src/internal/client` | REST 클라이언트(Client Core) |
| `spec/` | 기능·REST·관측 등 **요구사항 명세** |
| `arch/` | 설계 결정 기록(ADR) |
| `doc/` | 개념·배경 설명 문서 |
| `architecture.md` | 아키텍처 스냅샷과 구현 시 읽을 문서 인덱스 |

레이어 관계는 **UI(CLI) → Client Core → Server → Engine** 입니다. 상세는 `architecture.md`를 참고하세요.

## 빌드

```bash
cd src
go build -o ../bin/jsondb-server ./cmd/jsondb-server
go build -o ../bin/jsondb ./cmd/jsondb
```

(`bin/` 디렉터리는 없으면 미리 만들거나 `-o` 경로를 원하는 위치로 바꿉니다.)

개발 중에는 `go run`으로도 실행할 수 있습니다.

```bash
cd src
go run ./cmd/jsondb-server -help
go run ./cmd/jsondb help
```

## 실행

### 서버 (`jsondb-server`)

기본값: 주소 `127.0.0.1:8080`, 데이터 루트 `./data`, 로그 형식 `jsonl`, 캐시 예산 64MiB.

```bash
cd src
go run ./cmd/jsondb-server -addr 127.0.0.1:8080 -root ./data
```

주요 플래그(일부):

| 플래그 | 의미 |
|--------|------|
| `-addr` | 리슨 주소 |
| `-root` | 저장소 루트 디렉터리(절대 경로로 정규화됨) |
| `-log-level` | `debug` \| `info` \| `warn` \| `error` |
| `-log-format` | `jsonl` \| `text` |
| `-cache-bytes` | 프로세스 내 문서 캐시 예산(바이트) |
| `-slow-ms` | 이 시간(ms)보다 느린 요청을 WARN으로 로깅 |
| `-no-fsync` | 쓰기 시 fsync 비활성화(**테스트 전용**) |

`LOG_LEVEL`, `LOG_FORMAT`, `SLOW_REQUEST_MS` 환경 변수를 설정하면 위 `-log-*`·`-slow-ms`의 **기본값**(플래그를 생략했을 때)으로 사용합니다.

관측용 집계 JSON: **`GET /v1/metrics/snapshot`** (요청 카운터·충돌·캐시 hit/miss 등, 상세는 `spec/spec-004-observability-logging-and-metrics.md`).



```text
/v1/namespaces/{namespace}/docs/{document_path...}
```

상세한 메서드·상태 코드·헤더(`ETag` / `If-Match`, `X-Request-Id` 등)는 `spec/spec-005-rest-api.md`를 참고하세요.

### CLI (`jsondb`)

서버가 떠 있는 상태에서, REST API를 감싼 클라이언트입니다.

```bash
cd src
# 예: 문서 넣기·가져오기
go run ./cmd/jsondb put    -path spec/foo ./sample.json
go run ./cmd/jsondb get    -path spec/foo
go run ./cmd/jsondb patch  -path spec/foo ./patch.json
go run ./cmd/jsondb delete -path spec/foo
go run ./cmd/jsondb list   -prefix spec/
```

전역 플래그: `-base`(서버 URL, 기본 `http://127.0.0.1:8080`), `-ns`(네임스페이스, 기본 `default`), `-timeout`.

## 테스트

```bash
cd src
go test ./... -race
```

엔진·서버 등 패키지별 `_test.go`가 있으며, `cmd/*`와 `internal/client`·`internal/engine/blob` 등에는 현재 테스트 파일이 없을 수 있습니다.

## 문서로 더 보기

- 빠른 방향 정렬: [`architecture.md`](architecture.md)
- MVP 논리 API·데이터 모델: [`spec/spec-001-mvp-basic-features.md`](spec/spec-001-mvp-basic-features.md)
- REST HTTP 규약: [`spec/spec-005-rest-api.md`](spec/spec-005-rest-api.md)
- 작업 백로그: [`TODO.md`](TODO.md)
