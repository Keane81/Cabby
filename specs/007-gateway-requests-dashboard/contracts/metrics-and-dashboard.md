# Contract: метрика и дашборд запросов gateway

Публичный HTTP-контракт gateway (`openapi.yaml`) не меняется: новых эндпоинтов, путей и схем нет, Bruno-коллекция и smoke-сценарий остаются прежними.

## Метрика (порт `/metrics` gateway, `9091`)

```text
cabby_gateway_requests_total{operation="<op>",outcome="<outcome>"}  counter
```

- `operation` ∈ {`health_check`, `get_contract`, `register`, `create_session`, `delete_session`, `record_location`}
- `outcome` ∈ {`success`, `rejected`, `unauthorized`, `unavailable`, `failure`}
- Увеличивается один раз на запрос по статусу, который прочитал клиент.
- Совместимость: `cabby_gateway_health_checks_total`, `cabby_gateway_cabber_requests_total` и `cabby_gateway_cabber_dependency_duration_seconds` не меняются.

## Дашборд

- Файл: `deploy/monitoring/grafana/dashboards/gateway-requests.json`, `uid: cabby-gateway-requests`, заголовок «cabby-gateway requests».
- Панели и раскладка (сверху вниз): таблица «Запросы по операциям» (Операция, Всего, Success, Ошибки, RPS) на всю ширину; ряд 1: «Запросы» (слева) и «Ошибки» (справа); ряд 2: «RPS Запросы» (слева) и «RPS ошибки» (справа).
- «Запросы» и «Ошибки»: число за каждую минуту (`increase(...[1m])`), не накопленная сумма; на каждом графике общая линия «всего» и линия на каждую операцию.
- Запросы агрегируют `sum by (operation)` и не содержат списка операций.
- Период — селектор времени Grafana (по умолчанию последний час), окно RPS — 1 минута.
