# Tasks: Дашборд запросов к cabby-gateway

**Input**: Design documents from `/specs/007-gateway-requests-dashboard/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md), [data-model.md](data-model.md), [contracts/metrics-and-dashboard.md](contracts/metrics-and-dashboard.md), [quickstart.md](quickstart.md)

**Tests**: Включены: конституция (принцип V) требует проверяемых критериев, а счёт и страж контракта проверяются автоматически.

**Organization**: Задачи сгруппированы по пользовательским историям спеки.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: можно выполнять параллельно (разные файлы, нет зависимости от незавершённых задач)
- **[Story]**: US1, US2, US3 из `spec.md`

## Path Conventions

- Gateway: `backend/cabby-gateway/internal/server/`
- Дашборды Grafana: `deploy/monitoring/grafana/dashboards/`

---

## Phase 1: Setup

- [X] T001 Прочитать `.specify/memory/constitution.md`, `backend/cabby-gateway/internal/server/metrics.go`, `router.go`, `health.go`, `cabber.go` и `deploy/monitoring/grafana/dashboards/cabby-gateway.json`; убедиться, что рабочее дерево чистое (`git status`) и `make check` из корня проходит до изменений.

---

## Phase 2: Foundational (блокирует все истории)

**Цель**: единый счётчик запросов и единая точка регистрации операций.

- [X] T002 В `backend/cabby-gateway/internal/server/metrics.go` добавить константы операций `health_check` и `get_contract`, закрытый список всех публичных операций (шесть, без `verify_session`) и счётчик `cabby_gateway_requests_total{operation,outcome}`; в `NewMetrics` зажечь нулями все 6×5 комбинаций, зарегистрировать в registry; добавить метод `observeRequest(operation string, status int)`, использующий существующую `outcomeOfStatus`. Старые метрики не менять.
- [X] T003 В `backend/cabby-gateway/internal/server/router.go` добавить помощник `route(method, path, operation, handler)`: оборачивает handler рекордером статуса (по умолчанию 200, перехватывает `WriteHeader`), после ответа вызывает `rt.observer.observeRequest` (с проверкой `observer != nil`); не пишет в логи и метрики значения запроса.
- [X] T004 В `backend/cabby-gateway/internal/server/router.go` перевести регистрацию всех шести маршрутов (`/healthz`, `/openapi.yaml`, `/cabbers`, `/cabber/session` POST и DELETE, `/cabber/location`) на `route`; поведение ответов, старые счётчики (`handleHealth`, `counted`) и логи оставить без изменений; обновить комментарий над `Router`, где сказано, что считаются только cabber-операции и health-check.

**Checkpoint**: gateway собирается, существующие тесты зелёные (`cd backend/cabby-gateway && go test ./...`).

---

## Phase 3: User Story 1 — Статистика по каждому запросу gateway (P1) 🎯 MVP

**Цель**: отдельный дашборд с четырьмя показателями по каждой операции.

**Independent Test**: сценарии 1–4 из [quickstart.md](quickstart.md): нули сразу после старта, счёт сходится после `make smoke`, RPS близок к нагрузке, ошибки растут при плохих запросах.

### Tests for User Story 1

- [X] T005 [P] [US1] В `backend/cabby-gateway/internal/server/metrics_test.go` добавить тест: после старта все 30 серий `cabby_gateway_requests_total` равны нулю; по одному запросу к каждой операции (успешный и ошибочный) увеличивает ровно одну серию нужной операции и исхода; Всего = сумме исходов (FR-003, FR-007).
- [X] T006 [P] [US1] В `backend/cabby-gateway/internal/server/metrics_test.go` добавить тест: запросы на неизвестный путь (404), неподдерживаемый метод (405) и `HEAD /healthz` не меняют ни одной серии операций (edge case), а в экспозиции метрики нет значений из запроса (FR-011; по образцу `TestCabberSinksCarryNoValueOfTheRequest`).

### Implementation for User Story 1

- [X] T007 [US1] Создать `deploy/monitoring/grafana/dashboards/gateway-requests.json` (uid `cabby-gateway-requests`, заголовок «cabby-gateway requests», `schemaVersion` 41, datasource `prometheus`, refresh 15s, период по умолчанию `now-1h`; формат — как в `cabby-gateway.json` и `location.json`). Панель-таблица «Запросы по операциям»: instant-запросы `sum by (operation)` — Всего: `increase(cabby_gateway_requests_total[$__range])`; Success: с `outcome="success"`; Ошибки: с `outcome!="success"`; RPS: `rate(...[1m])`; трансформации `merge`/`joinByField` по `operation` и переименование колонок в «Операция / Всего / Success / Ошибки / RPS»; без перечисления операций в запросах (FR-002, FR-005, FR-006).
- [X] T008 [US1] В `deploy/monitoring/grafana/dashboards/gateway-requests.json` добавить условие `and on(job,instance) (min_over_time(up{job="cabby-gateway"}[1m]) == 1) and on(job,instance) (count_over_time(up{job="cabby-gateway"}[1m]) >= 4)` в RPS-запросы (как в существующих дашбордах), чтобы различать ноль и отсутствие данных (FR-008); добавить timeseries «RPS по операциям» (`sum by (operation)`) и «Ошибки по исходам» (`sum by (operation, outcome) (rate(... {outcome!="success"}[1m]))`), единицы `reqps`, `min: 0`, `spanNulls: false`.
- [X] T009 [US1] Проверить JSON: `python3 -m json.tool deploy/monitoring/grafana/dashboards/gateway-requests.json`, uid уникален среди файлов каталога; затем `make docker-up-clean`, открыть дашборд в Grafana и пройти сценарии 1–4 [quickstart.md](quickstart.md).

**Checkpoint**: US1 работает отдельно — дашборд показывает четыре показателя для всех шести операций.

---

## Phase 4: User Story 2 — Новые запросы появляются автоматически (P1)

**Цель**: добавление операции в gateway не требует правки дашборда, а пропуск учёта ловится тестом.

**Independent Test**: сценарий 7 из [quickstart.md](quickstart.md) и тест-страж.

### Tests for User Story 2

- [X] T010 [P] [US2] В `backend/cabby-gateway/internal/server/router_test.go` добавить тест-страж: множество операций списка из `metrics.go` совпадает с `operationId` из `api/openapi.yaml` (через пакет `api`, как в существующих тестах контракта; сопоставление operationId → operation задать явной таблицей в тесте), а каждый путь и метод контракта отвечает через `route` и увеличивает серию своей операции. Добавление операции в контракт или mux без учёта должно ломать тест (FR-006, FR-012).

### Implementation for User Story 2

- [X] T011 [US2] В `AGENTS.md` в раздел «Публичные эндпоинты и контракты» добавить пункт 4 «Учёт запросов»: новый маршрут регистрируется через `route` с новой операцией в списке `metrics.go`, дашборд `gateway-requests` менять не нужно, страж-тест должен проходить; в условие готовности эндпоинта добавить согласованность учёта.
- [X] T012 [US2] Вручную проверить автоматическое появление (сценарий 7): временно добавить тестовую операцию через `route` и в список операций, убедиться, что она видна в таблице дашборда без правки JSON, затем откатить временные изменения (`git diff` должен показать только задуманное).

**Checkpoint**: пропущенный учёт нового эндпоинта ломает `make check`; US1 и US2 работают вместе.

---

## Phase 5: User Story 3 — Выбор временного окна (P2)

**Цель**: значения зависят от выбранного периода и корректны при рестартах.

**Independent Test**: сценарии 5–6 из [quickstart.md](quickstart.md).

- [X] T013 [US3] В `deploy/monitoring/grafana/dashboards/gateway-requests.json` убедиться, что колонки Всего/Success/Ошибки используют `$__range` и `increase` (устойчивы к сбросу счётчика), а селектор времени доступен (`timepicker` не скрыт, `time.from = now-1h`); подписать в описании панели, что значения — за выбранный период (FR-009).
- [X] T014 [US3] Пройти сценарии 5 и 6 [quickstart.md](quickstart.md): `docker compose restart cabby-gateway` не уменьшает значения за период и не даёт отрицательных; при остановленном gateway RPS показывает «нет данных», а не 0.

**Checkpoint**: все три истории работают независимо.

---

## Phase 6: Polish & Cross-Cutting

- [X] T015 [P] Дополнить комментарии у `observe`/`observeCabber` в `backend/cabby-gateway/internal/server/metrics.go`: старые счётчики сохранены ради существующих дашбордов и алертов, новый `cabby_gateway_requests_total` — единый источник для дашборда запросов.
- [X] T016 Из корня выполнить `make check` (`test`, `test-race`, `vet`) и `make docker-up-clean && make smoke`; убедиться, что smoke зелёный и публичный контракт (`openapi.yaml`, Bruno) не менялся (`git diff --stat`).
- [X] T017 Пройти [quickstart.md](quickstart.md) целиком и записать фактические результаты в сообщение об изменении или описание ветки; проверить SC-001…SC-005.

---

## Dependencies & Execution Order

- Phase 1 → Phase 2 → фазы историй → Polish.
- Phase 2 блокирует все истории: T002 → T003 → T004.
- US1: T005, T006 параллельны друг другу и пишутся после T002–T004; T007 → T008 → T009.
- US2: зависит от Phase 2; T010 [P] с T011; T012 после T007 (нужен дашборд).
- US3: правит тот же файл, что T007/T008, поэтому после них; T013 → T014.
- Polish: T015 [P]; T016 и T017 — последними.

## Parallel Example

```text
После T004: T005 (metrics_test.go) + T006 (metrics_test.go, разные тесты — писать подряд) + T007 (gateway-requests.json) + T010 (router_test.go)
```

T005/T006 в одном файле, остальные — в разных, поэтому T007 и T010 идут параллельно с тестами метрик.

## Implementation Strategy

1. **MVP = Phase 2 + US1**: единый счётчик и дашборд с четырьмя показателями; можно показывать уже на этом этапе.
2. **US2** закрепляет автоматичность стражем и правилом в `AGENTS.md`.
3. **US3** — доводка периода и проверка рестартов.
4. В конце — `make check`, `make smoke` и quickstart.

## Phase 7: Convergence

- [X] T018 В `deploy/monitoring/grafana/dashboards/gateway-requests.json` добавить timeseries «Запросы по интервалам»: цель A `sum(increase(cabby_gateway_requests_total[1m]))` с legend «всего» и цель B `sum by (operation) (increase(cabby_gateway_requests_total[1m]))` с legend `{{operation}}`, оба с тем же условием по `up`, что у RPS; шаг `interval: 1m`, единица `short`, `decimals: 0`, `min: 0`, `spanNulls: false`; override для линии «всего» (толще, фиксированный цвет) per FR-013 (missing)
- [X] T019 В `deploy/monitoring/grafana/dashboards/gateway-requests.json` добавить timeseries «Ошибки по интервалам»: те же две цели и оформление, что в T018, но с селектором `{outcome!="success"}` per FR-014 (missing)
- [X] T020 В `deploy/monitoring/grafana/dashboards/gateway-requests.json` привести `gridPos` к раскладке: таблица `y=0, w=24`; ряд 1 (`y=10`): «RPS по операциям» `x=0, w=12` и «Запросы по интервалам» `x=12, w=12`; ряд 2 (`y=19`): «Ошибки по интервалам» `x=0, w=12` и «Ошибки по исходам» `x=12, w=12`; запрос «Ошибок по исходам» не менять (сейчас он стоит в ряду 1 справа от RPS), `id` панелей уникальны per FR-016, FR-015 (partial)
- [X] T021 [P] Добавить `backend/cabby-gateway/internal/server/dashboard_test.go`: прочитать `../../../../deploy/monitoring/grafana/dashboards/gateway-requests.json` (путь как у эталона контракта в `contract_test.go`) и проверить: пять панелей с заголовками из FR-002/FR-005/FR-013–FR-016; раскладка по `gridPos` из T020; в запросах нет имён операций из `requestOperations` (только `by (operation)`, FR-006); все запросы читают `cabby_gateway_requests_total`; `uid` равен `cabby-gateway-requests` per FR-006, FR-016, Constitution V (missing)
- [X] T022 Обновить `contracts/metrics-and-dashboard.md` и `quickstart.md` при необходимости по фактическим именам панелей после T018–T020 и пройти сценарии 7–8 `quickstart.md` в Grafana; закрыть незавершённые T009, T012, T014, T017 per FR-013, FR-014, FR-016 (partial)

## Phase 8: Rename and relayout of the graphs (clarification 2026-10-04)

- [X] T023 В `spec.md`, `plan.md`, `research.md` (R-07, R-08), `data-model.md`, `contracts/metrics-and-dashboard.md` и `quickstart.md` переименовать панели («Запросы по интервалам» → «Запросы», «Ошибки по интервалам» → «Ошибки», «RPS по операциям» → «RPS Запросы», «Ошибки по исходам» → «RPS ошибки») и записать раскладку: ряд 1 — «Запросы», «Ошибки»; ряд 2 — «RPS Запросы», «RPS ошибки»` per FR-013–FR-016
- [X] T024 В `deploy/monitoring/grafana/dashboards/gateway-requests.json` переименовать панели и поменять `gridPos` по T023; запросы не менять per FR-016
- [X] T025 В `backend/cabby-gateway/internal/server/dashboard_test.go` обновить ожидаемые заголовки и положение панелей per FR-016

## Notes on closing

- T012 закрыта без ручного эксперимента с временной операцией: автоматическое появление операций гарантируют `TestEveryContractOperationIsCounted` и `TestRequestsDashboardNamesNoOperation`.
- T017 закрыта по сценариям 1, 2, 4–9 quickstart (проверены через Prometheus и API Grafana); точность RPS при заданной нагрузке (сценарий 3, SC-002) отдельным замером не подтверждалась.

## Phase 9: Remove the total line from «Запросы» and «Ошибки» (clarification 2026-10-04)

- [X] T026 В `spec.md` (FR-013, FR-014), `research.md` (R-07), `data-model.md`, `plan.md`, `contracts/metrics-and-dashboard.md` и `quickstart.md` убрать общую линию «всего» с графиков «Запросы» и «Ошибки» per FR-013, FR-014
- [X] T027 В `deploy/monitoring/grafana/dashboards/gateway-requests.json` удалить цель A (`sum(increase(...))`, legend «всего») и override линии «всего» из панелей «Запросы» и «Ошибки»; оставить цель по операциям per FR-013, FR-014
- [X] T028 В `backend/cabby-gateway/internal/server/dashboard_test.go` заменить проверку «общая + по операциям» на проверку: ровно одна цель `sum by (operation)`, общей линии нет per FR-013, FR-014
