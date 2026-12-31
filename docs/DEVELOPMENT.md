# Разработка

## Инструменты

- Go **1.27.5**, Python 3, Node.js **24**.
- Vue 3, TypeScript и Vite закреплены точными версиями в `web/package-lock.json`.
- Для браузерных сценариев — Playwright из `tools/browser/package-lock.json` и Chromium.

Типы в `.ts` и шаблонах `.vue` проверяет `vue-tsc` через `typescript-native-bridge`.
Мост использует движок TypeScript 7.1.2 и предоставляет JavaScript API TypeScript 6,
который нужен `vue-tsc`. Переопределения в `web/package.json` фиксируют один и тот
же мост для зависимостей Vue и Volar. Vite 8 использует `build.rolldownOptions`.

Проверка типов учитывает отсутствующие элементы массивов и словарей
(`noUncheckedIndexedAccess`) и различает пропущенное свойство и явное
`undefined` (`exactOptionalPropertyTypes`). `erasableSyntaxOnly` ограничивает
синтаксис TypeScript конструкциями, которые можно удалить при сборке.

Node.js нужен для разработки и сборки. Роутер запускает один Go-бинарник со встроенными сжатыми ресурсами; Vue выполняется в браузере. Внешних Go-модулей, CDN, удалённых шрифтов и серверного Node.js нет.

## Собрать интерфейс

Из корня репозитория:

```sh
npm ci --prefix web
npm run --prefix web build
```

Команда проверяет TypeScript, собирает `web/dist` через Vite и обновляет `web/assets_generated.go`. В нём находятся только gzip-представления пяти ресурсов (HTML, JS, CSS и два набора символов Inter) и отпечатки исходников. `web/dist` и `node_modules` не коммитятся; `assets_generated.go` коммитится вместе с исходниками.

После редактирования компонентов:

```sh
npm run --prefix web format
npm run --prefix web build
gofmt -w web/assets_generated.go
```

Отдельные команды: `npm run --prefix web typecheck` и `npm run --prefix web format:check`.

При изменении исходных корневых сертификатов выполни `go generate ./assets` и закоммить
PEM и его gzip-копию. В бинарник встраивается только сжатая копия; Go-тест проверяет
её байты против исходника и загрузку сертификатов.

## Локальный интерфейс и тестовая панель

```sh
DARKLS_BROWSER_PREVIEW=1 go test -run '^TestBrowserHarness$' -v ./internal/panel
```

Тестовая панель доступна на `http://127.0.0.1:18088`, пароль `preview-password`; данные временные, реальный VPN не используется. Для HMR в другом терминале запусти `npm run --prefix web dev`: локальный Vite проксирует `/api` на эту тестовую панель. Эта настройка не попадает в production-пакет.

`npm run --prefix web preview` показывает статическую production-сборку; для полноценной работы с авторизацией нужен Go-сервер и его API.

## Логика экранов

Состояние формы, запросы и действия нового раздела помещай в `web/src/composables/use<Раздел>.ts`. Вызывай composable один раз из `setup` компонента; возвращай refs без оборачивания в `reactive`, чтобы их можно было деструктурировать. Не выноси пароли и изменяемое состояние формы на уровень модуля.

В `.vue` оставляй отображение, привязки полей и вызовы именованных действий. API-клиент импортируется в composable; шаблон не должен знать endpoint или собирать запрос. Общий черновик и ревизия остаются в `stores/draft.ts`; сеанс, VPN и обновления имеют отдельных владельцев. Внешний контракт экрана — `defineExpose({ refresh })`: сохраняй загрузку только нужной вкладки.

Регистрация `usePolling` и хуков очистки выполняется синхронно внутри composable. После переноса проверяй не только успешную кнопку, но и отказ, повторное открытие формы, переход между вкладками и выход из сеанса во время запроса.

## Проверки

Сначала собери интерфейс, затем:

```sh
python3 tools/build_assets.py --check
go test -race ./...
go vet ./...
python3 -m unittest discover -s tools -p 'test_*.py'
```

Go-тесты проверяют раздачу именно `web/dist`: gzip/identity, HEAD, ETag, отсутствие кеширования API и точный список публичных ресурсов. Сервер не раздаёт `.vue`, TypeScript, исходный HTML или произвольные пути под `/assets`.

Для браузерных проверок:

```sh
npm ci --prefix tools/browser
tools/browser/node_modules/.bin/playwright install --with-deps chromium
NODE_PATH="$PWD/tools/browser/node_modules" python3 tests/integration/run_browser.py
```

`CHROME_PATH` задаёт другой Chromium; `GO_BIN` и `NODE_BIN` — пути к инструментам. Можно передать имена отдельных сценариев после `run_browser.py`. Тестовый сервер компилируется один раз на весь запуск. Каждый сценарий получает новый процесс и временные данные; сеансы и настройки между сценариями не разделяются. Тесты работают через пользовательский интерфейс и HTTP, не через глобальные функции старого приложения.

Проверки gzip, ETag и отсутствия кеширования API выполняются в Go, без повторного запуска браузера. Браузером проверяются каталог, группы и предпросмотр, выбор устройств, черновики, редактор XHTTP/gRPC с сохранением незнакомых полей, очищение секретов, обновления и откат, темы, уведомления поверх диалогов, мобильная вёрстка и завершение сеанса во время запросов.

## Установка и сеть

Установочные сценарии принимают пути к двум исполняемым бинарникам для архитектуры тестовой машины:

```sh
export DARKLS_BASELINE_BINARY=/tmp/darkls-baseline-bin
export DARKLS_CURRENT_BINARY=/tmp/darkls-current-bin
sudo --preserve-env=DARKLS_BASELINE_BINARY,DARKLS_CURRENT_BINARY python3 tests/integration/test_installer.py
sudo --preserve-env=DARKLS_BASELINE_BINARY,DARKLS_CURRENT_BINARY python3 tests/integration/test_ota.py
sudo --preserve-env=DARKLS_BASELINE_BINARY,DARKLS_CURRENT_BINARY python3 tests/integration/test_recovery_mode.py
python3 tests/integration/test_supervisor.py
```

Файлы и команды роутера заменены временными фикстурами. Сценарии проверяют пароль, выбор сайтов, состав пакета, запуск новой версии и возврат прежней.

`sudo python3 tests/integration/test_network.py` требует Linux, iproute2, iptables и разрешение на network namespaces. Создаются изолированный bridge/router и три клиента: параллельные TCP-передачи, медленный DNS, отказ backend и возврат NAT-hook. Файрвол хоста не меняется. В CI тест обязателен; ограниченные контейнеры без CAP_NET_ADMIN не могут выполнить его локально.

Проверка XHTTP и прошивки ASUS на настоящем устройстве описана в [ROUTER_SOAK.md](ROUTER_SOAK.md).

## Пакет и выпуск

```sh
python3 tools/build_release.py
```

По умолчанию версия берётся из `release-version.txt`, архитектура — `arm64`. `--arch amd64` предназначен для тестов. `--version` меняет версию только этой сборки; `--output-dir` задаёт выходной каталог. Перед Go-сборкой проверяются отпечатки frontend-исходников. Сборщик не загружает зависимости самостоятельно: `npm ci` и `npm run build` выполняются заранее.

ZIP содержит ровно шесть файлов: бинарник, четыре shell-скрипта и `manifest.json`. `node_modules`, исходники и файлы разработки в пакет не входят. Ключ подписи — `assets/github-public-key.txt`; приватный ключ хранится только в GitHub Actions secret `RELEASE_SIGNING_KEY`.

Перед выпуском согласуй `release-version.txt`, версию в `internal/panel/cli.go`, `web/package.json` и раздел `CHANGELOG.md`. GitHub Release получает описание из CHANGELOG. README остаётся руководством.

## CI

`ci.yml` запускает reusable `validate.yml` один раз на коммит. Интерфейс проходит `npm ci`, `vue-tsc` и production-сборку до Go-тестов. При изменении версии на main reusable `release.yml` публикует только успешно проверенный коммит: скачивает подготовленный валидацией пакет и подписывает его без повторной сборки.

Все Actions закреплены по SHA и используют Node.js 24. npm-кеш учитывает оба lockfile. Браузерные сценарии используют Chrome из образа Ubuntu и версию Playwright из lockfile. Сетевые инструменты устанавливаются только при отсутствии; ошибки тестов не маскируются повторами.

## Предварительные выпуски

Для предварительного выпуска увеличь числовую версию и запиши `preview` в `release-channel.txt`. Workflow подпишет канал и создаст GitHub prerelease, не меняя stable/latest. Для следующего стабильного выпуска снова увеличь версию и верни `stable`; не меняй только флаг уже опубликованного тега — подписанный канал должен совпадать с GitHub. При ручной подписи используй `PANEL_RELEASE_CHANNEL=preview` вместе с соответствующим файлом канала.

`Extended network stability` запускается вручную с длительностью 1–180 минут. В обычном CI выполняется 120-секундная серия, затем проверяются отказ upstream и восстановление hook. JSON-отчёт содержит число раундов, ожидаемые/неожиданные ошибки и память имитированного upstream; он не измеряет RSS настоящего Xray. Методика реального роутера — в `ROUTER_SOAK.md`.

## Один проверенный пакет на выпуск

Работа ведётся напрямую в `main`. `ci.yml` запускается только при push в main:
один полный прогон проверок, без отдельного повторения после PR. Если тег версии из
`release-version.txt` ещё не опубликован, в конце успешной валидации собирается ARM64-пакет и
публикуется временный Actions-артефакт (7 дней) с commit SHA, tree SHA, run ID,
версией, каналом и SHA-256 архива. Рабочее дерево при записи этих данных должно
быть чистым.

Задание выпуска скачивает артефакт только из того же workflow run, проверяет
все привязки через `tools/tested_package.py verify` и подписывает ровно этот ZIP.
Повторной установки Node/Vue-зависимостей и сборки интерфейса перед подписью нет.
При несовпадении коммита, дерева, запуска, канала, версии или checksum публикация
останавливается. Подпись Ed25519 остаётся в отдельном задании с доступом к ключу.
