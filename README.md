## Лабораторная работа 4 - Push Service

Push-гейтвей переведён с HTTP на gRPC.
HTTP-реализация удалена.

Для взаимодействия используется метод SendPush
из контракта contracts/proto/push/v1/push.proto.

Соединение создаётся при запуске сервиса,
переиспользуется и закрывается при shutdown.

Конфигурация:
- PUSH_GRPC_ADDR - адрес Push Service;
- PUSH_REQUEST_TIMEOUT - таймаут запроса.

Коды ошибок gRPC различаются в логах и метрике
tripgo.push.requests.

Интерфейс PushGateway, usecase и пул воркеров
не изменены.

В рамках лабораторной работы сервис дополнен gRPC API,
асинхронным взаимодействием через Kafka и распределённой
трассировкой.

### gRPC API

| Метод | Назначение |
|---|---|
| CreateTrip | Создание поездки |
| GetTrip | Получение информации о поездке |
| FinishTrip | Завершение поездки |
| AddPosition | Сохранение координат |
| ListPositions | Получение истории координат |
| WatchTripPositions | Подписка на новые координаты |

HTTP и gRPC используют общий слой бизнес-логики.

### Обработка ошибок

| Ошибка | gRPC status |
|---|---|
| Некорректные данные | INVALID_ARGUMENT |
| Поездка не найдена | NOT_FOUND |
| Поездка завершена | FAILED_PRECONDITION |
| Водитель уже занят | ALREADY_EXISTS |
| Внутренняя ошибка | INTERNAL |

Добавлены interceptors для логирования, метрик,
трассировки и восстановления после паник.
Поддерживаются health check, reflection и graceful shutdown.

Взаимодействие с Push Service переведено с HTTP на gRPC
без изменения бизнес-логики воркеров.

### Kafka

| Топик | Назначение | Ключ |
|---|---|---|
| trip.events.v1 | События завершения поездок | trip_id |
| trip.commands.v1 | Команды создания поездок | driver_id |
| trip.commands.v1.dlq | Некорректные команды | Исходный ключ |

Consumer group: trip-service.

При завершении поездки публикуется событие trip.completed.
Сообщение содержит заголовки event_type, event_id,
content-type и контекст трассировки.

Команды обрабатываются с ручным подтверждением offset.
Идемпотентность обеспечивается таблицей processed_commands.
Сохранение идентификатора команды и создание поездки
выполняются в одной транзакции.

Обработка сообщений внутри партиции последовательная,
разные партиции могут обрабатываться параллельно.

Некорректные команды направляются в DLQ с сохранением
исходного сообщения и диагностических заголовков:

- dlq.reason
- dlq.error
- dlq.original_topic
- dlq.original_partition
- dlq.original_offset
- dlq.occurred_at

Если публикация в DLQ не удалась, offset не подтверждается.

### Гарантии доставки

При ошибке публикации события завершение поездки
не откатывается. Ошибка фиксируется в логах и метриках.

Событие может быть потеряно между коммитом транзакции
в PostgreSQL и успешной публикацией в Kafka.
Для устранения этой проблемы необходим Transactional Outbox.

Повторная доставка команд не приводит к повторному
созданию поездки благодаря механизму идемпотентности.

### Наблюдаемость

Метрики лабораторной работы:

- rpc.server.duration
- rpc.client.duration
- messaging.publish.duration
- tripgo.events.published
- tripgo.commands.consumed
- tripgo.consumer.lag

Контекст трассировки передаётся через W3C TraceContext
в gRPC metadata и Kafka headers.

### Дополнительные задания

Реализован server-streaming метод WatchTripPositions.
Клиенты получают новые координаты после сохранения в БД.

Поддерживаются несколько подписчиков, ограниченные
буферы, отключение медленных клиентов и завершение
подписки при завершении поездки.

Для проверки сквозной трассировки добавлен интеграционный
сценарий передачи контекста между публикацией события
и обработкой новой команды через Kafka.

### Запуск

    tripgoctl connect
    make generate
    make migrate
    make run

### Проверки

    go build ./...
    make lint
    make test

Тесты gRPC, Kafka и streaming:

    go test -race -v ./internal/grpc/...
    go test -race -v ./internal/infra/kafka/...
    go test -race -v ./internal/consumer/...
    go test -race -v ./internal/infra/positionstream/...

### Инструменты наблюдаемости

- Grafana: http://localhost:24300
- Jaeger: http://localhost:24686
- Prometheus: http://localhost:24909
- Redpanda Console: http://localhost:24081

