# Implementation Plan: Дашборд запросов к cabby-gateway

**Branch**: `feature/grafana_gateway` | **Date**: 2026-10-03 (обновлён 2026-10-04 после /speckit-clarify) | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/007-gateway-requests-dashboard/spec.md`

## Summary

Оператору нужен отдельный Grafana-дашборд с четырьмя показателями на каждую публичную операцию gateway: всего, success, ошибки, RPS. Сейчас счётчики разрознены: health-check считается в `cabby_gateway_health_checks_total`, cabber-операции — в `cabby_gateway_cabber_requests_total`, а `GET /openapi.yaml` не считается вовсе. Подход:

1. В gateway вводится **единый счётчик** `cabby_gateway_requests_total{operation,outcome}`, который увеличивает одна общая обёртка маршрута в роутере по фактическому HTTP-статусу ответа. Все шесть операций контракта регистрируются через один помощник, поэтому новая операция автоматически получает учёт; её серии зажигаются нулями при старте.
2. Дашборд `gateway-requests.json` пишется один раз и использует только агрегаты `sum by (operation)` без перечисления операций, поэтому новые операции появляются сами. Состав (FR-002, FR-005, FR-013–FR-016): таблица «Запросы по операциям» на всю ширину; ряд 1 — «Запросы» и «Ошибки» (число за минуту); ряд 2 — «RPS Запросы» и «RPS ошибки». Графики числа запросов и ошибок показывают число за каждую минуту (не накопленную сумму), по одной линии на операцию без общей.
3. Тест-страж связывает контракт, регистрацию маршрутов и серии метрики: операция из контракта без учёта ломает `make check`. Правило добавляется в `AGENTS.md`.

Существующие метрики и дашборды (`cabby-gateway health-check`, `cabby-location records`) не меняются, поэтому совместимость сохраняется; новый счётчик дублирует их по смыслу, их сворачивание — отдельная задача.

## Technical Context

**Language/Version**: Go (модуль `backend/cabby-gateway`), JSON-дашборд Grafana (schemaVersion 41, как у существующих)

**Primary Dependencies**: `prometheus/client_golang` (уже используется), Prometheus и Grafana 13.2.2 из `compose.yaml`

**Storage**: N/A (Prometheus TSDB, существующий)

**Testing**: `go test`, `go test -race`, `go vet` (`make check`); `make smoke` для проверки, что gateway продолжает отвечать по контракту; ручная проверка дашборда по [quickstart.md](quickstart.md)

**Target Platform**: Linux-контейнеры через docker compose

**Project Type**: backend web-service + инфраструктура мониторинга

**Performance Goals**: накладные расходы учёта — один `Inc()` на запрос; нагрузка gateway не меняется (ориентир плана 200 rps, пик 600 для `record_location`)

**Constraints**: кардинальность фиксирована: 6 операций × 5 исходов = 30 серий; значения запросов, координаты, пароли и токены в метрики и логи не попадают

**Scale/Scope**: 6 текущих операций, рост — по одной операции на новый эндпоинт

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| Принцип | Оценка |
|---------|--------|
| I. Границы | Учёт остаётся внутри gateway, дашборд читает только Prometheus. Pass |
| II. Совместимые контракты | Публичный HTTP-контракт не меняется, `openapi.yaml` и Bruno не затрагиваются; старые метрики сохранены. Pass |
| III. Устойчивость и наблюдаемость | Это сама наблюдаемость; зависимости и таймауты не меняются; нулевые серии отличают «нет запросов» от «нет данных». Pass |
| IV. Безопасность и данные | Метки — закрытые множества имён операций и исходов; никаких данных запроса (FR-011). Pass |
| V. Проверяемость | Тесты счётчика, тест-страж контракта, ручная проверка дашборда; затронут только backend (web/iOS/Android — нет). Pass |

Нарушений нет, раздел Complexity Tracking не нужен. Повторная оценка после Phase 1: без изменений.

## Project Structure

### Documentation (this feature)

```text
specs/007-gateway-requests-dashboard/
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   └── metrics-and-dashboard.md
└── tasks.md             # создаётся командой /speckit-tasks
```

### Source Code (repository root)

```text
backend/cabby-gateway/internal/server/
├── metrics.go           # новый счётчик cabby_gateway_requests_total, список операций, зажигание нулей
├── router.go            # единый помощник регистрации маршрута со счётчиком по статусу
├── health.go, cabber.go # без смены поведения; счёт старых метрик остаётся
├── metrics_test.go      # счёт по исходам, 404/405 не приписываются операции
└── router_test.go       # страж: операции контракта = операции с учётом
deploy/monitoring/grafana/dashboards/
└── gateway-requests.json  # дашборд (uid cabby-gateway-requests): таблица + 4 графика
AGENTS.md                # правило: новый эндпоинт регистрируется через помощник учёта
```

**Structure Decision**: изменения только в `backend/cabby-gateway` и `deploy/monitoring`. Каталог дашбордов уже монтируется в Grafana и подхватывается провайдером `cabby-gateway`, так что `compose.yaml` и provisioning не меняются.

## Complexity Tracking

Не требуется.
