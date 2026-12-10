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