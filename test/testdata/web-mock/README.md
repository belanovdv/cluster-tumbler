# Web Mock

Статическая заглушка дашборда состояния кластера. Отображает UI идентичный продакшн-странице, но загружает данные из локального снимка JSON вместо SSE-потока. Кнопки управления (promote / demote / enable / disable) не отправляют команды - вызов логируется в консоль браузера.

## Требования

- Python 3.6+

## Запуск

```bash
python test/testdata/web-mock/server.py --mock <путь к json>
```

Параметры:

| Параметр | Обязательный | По умолчанию | Описание |
|----------|:---:|:---:|---------|
| `--mock FILE` | да | - | имя JSON-файла в директории `web-mock/` |
| `--port PORT` | нет | `5081` | порт прослушивания |

Примеры:

```bash
python test/testdata/web-mock/server.py --mock mock_state.json
python test/testdata/web-mock/server.py --mock custom_mock_state.json --port 8080
```

> `--mock` принимает только имя файла, расположенного в директории `web-mock/`.

Открыть в браузере:

```
http://localhost:5081
```

При запуске без параметров выводится справка:

```
python test/testdata/web-mock/server.py --help
```

## Обновление данных

Формат `--mock` файла соответствует ответу эндпоинта `/api/v1/state` живого кластера.

Снять снимок с реального кластера и сохранить в `web-mock/`:

```bash
curl -sk https://<node>:5080/api/v1/state | python -m json.tool > test/testdata/web-mock/my_state.json
python test/testdata/web-mock/server.py --mock my_state.json
```

## Структура

```
web-mock/
├── index.html        # дашборд (идентичен продакшну, SSE заменен на fetch)
├── mock_state.json   # пример снимка состояния (6-узловой кластер)
├── server.py         # dev HTTP-сервер
├── assets/           # иконки (скопированы из internal/web/assets/)
└── README.md
```
