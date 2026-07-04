<div align="center">

<img src="docs/assets/logo.svg" alt="FastDeploy logo" width="104">

# FastDeploy

**Деплой Docker Compose приложения на собственный VPS за $5 тремя командами.**<br>
HTTPS, Git pull'ы и секреты — из коробки. Без Kubernetes, без CI.

[![CI](https://github.com/ex2mple/FastDeploy/actions/workflows/ci.yml/badge.svg)](https://github.com/ex2mple/FastDeploy/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/ex2mple/FastDeploy)](https://github.com/ex2mple/FastDeploy/releases/latest)
[![Go](https://img.shields.io/github/go-mod/go-version/ex2mple/FastDeploy)](go.mod)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

[English](README.md) · **Русский**

</div>

CLI поставляется под именем `fd`; `fast-deploy` — тот же бинарник, но под более длинным именем.

## Установка

```bash
curl -fsSL https://raw.githubusercontent.com/ex2mple/FastDeploy/main/install.sh | sh
```

Эта команда скачивает готовый бинарь `fd` (и алиас `fast-deploy`) для macOS
или Linux из GitHub Releases и устанавливает его в `/usr/local/bin` (или в
`~/.local/bin`, если туда нет прав на запись).

Либо, если у вас установлен инструментарий Go:

```bash
go install github.com/ex2mple/FastDeploy/cmd/fd@latest
```

либо соберите из исходников (см. раздел «[Сборка из исходников](#сборка-из-исходников)» ниже).

## Быстрый старт

```bash
fd init
```
Создаёт `fast-deploy.yaml` в текущем проекте через короткий интерактивный
визард (имя приложения, сервер, Git-репозиторий, compose-файл, сервис,
домен). Добавьте `--template <angular|react|vue>`, чтобы заодно
сгенерировать production Dockerfile, `docker-compose.yml` и конфиг nginx
для статического фронтенда.

```bash
fd server init root@YOUR_SERVER_IP
```
Готовит новый сервер по SSH: устанавливает Docker, Compose, Traefik для
HTTPS и агент FastDeploy.

```bash
fd env push production .env.production   # optional
```
Загружает переменные окружения в хранилище секретов сервера; они никогда
не проходят через Git и подставляются в ваши сервисы при деплое.

```bash
fd deploy production
```
Забирает ваш репозиторий на сервере, генерирует HTTPS-роутинг для ваших
маршрутов и выполняет `docker compose up -d`. Ничего не собирается и не
загружается с вашего ноутбука. После успешного деплоя выводит рабочий URL
каждого маршрута.

## Пример `fast-deploy.yaml`

Вот что пишет `fd init` для проекта с одним HTTP-сервисом:

```yaml
version: "1"

app:
  name: myapp

targets:
  production:
    host: my-vps

source:
  type: git
  repo: git@github.com:me/app.git

routes:
  - host: example.com
    service: web
    port: 3000
```

`port` — это порт, который ваш сервис слушает *внутри* контейнера (у образа
nginx это `80`, у типичного Node-приложения — `3000`). Публичный трафик всегда
входит через Traefik на 80/443 — это значение лишь говорит ему, куда
форвардить.

Всё остальное — разумные значения по умолчанию: compose-файл находится
автоматически (`docker-compose.yml`, `docker-compose.yaml`, `compose.yml`
или `compose.yaml`), HTTPS выпускается через Let's Encrypt, а имя
Compose-проекта по умолчанию — `<app>-<target>`.

## Как это работает

- На сервере устанавливается stateless-бинарь-помощник, который вызывается
  по SSH под каждую команду отдельно — никакого постоянно работающего
  демона, никаких открытых портов, кроме SSH и web (80/443).
- Один общий инстанс Traefik на сервер обрабатывает роутинг и TLS для всех
  развёрнутых на нём приложений.
- Каждое приложение/target работает как отдельный изолированный Docker
  Compose проект.
- Код проекта забирается на сервере через Git, а не загружается с вашей
  машины.
- Секреты хранятся вне Git, в хранилище секретов сервера (`fd env push`,
  `fd secret set`).

Доступ по SSH по умолчанию использует вашу локальную настройку OpenSSH
(`~/.ssh/config`, SSH agent или явные флаги `--ssh-user`/`--identity-file`).
`fd server init` также поддерживает первичный доступ по паролю для
серверов, на которых ещё не настроен ключ; пароль используется только в
рамках этой сессии и никогда не сохраняется.

Выполните `fd help` или `fd help <command>`, чтобы увидеть полный список
команд и подробности.

## Сборка из исходников

```bash
make build
```

Создаёт:

- `bin/fd`
- `bin/fast-deploy`
- `bin/fastdeployd` (агент сервера, для `linux/amd64`)

При необходимости можно переопределить метаданные релиза:

```bash
VERSION=v0.1.0 make build
```

`fd server init`/`fd server install` автоматически скачивают подходящий
релиз `fastdeployd`. У бинаря, собранного из исходников без релизной
`VERSION`, нет соответствующего релиза для скачивания, поэтому укажите
свою сборку явно:

```bash
bin/fd server install root@example.com --agent-binary bin/fastdeployd
```

## Документация

- [Архитектура и спецификация `fast-deploy.yaml`](docs/fast-deploy-yaml.ru.md) ([English](docs/fast-deploy-yaml.md))
- [JSON Schema](schemas/fast-deploy.schema.json)
