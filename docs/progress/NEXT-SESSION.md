# Next session — FastDeploy MVP readiness

Обновлено: 2026-07-02.

## Где мы

Цель: довести FastDeploy до MVP по плану `docs/superpowers/plans/2026-07-02-mvp-readiness.md` (17 задач, 4 фазы). Исполнение — subagent-driven (на задачу: implementer → spec review → quality review). Пошаговый журнал с деталями по каждой задаче: `docs/progress/2026-07-02-mvp-readiness-progress.md`.

Ветка `mvp-readiness` (от `06aad78` на main), дерево чистое. Проверено на этом чекпойнте: `go build ./...` OK, `go test ./...` — все 11 пакетов ok.

Сделано в этом блоке (Фаза 1 целиком + начало Фазы 2):

- **Task 1** `83f17a6` — багфикс: `git pull --ff-only` при пустом `source.ref` (редеплой не обновлял код).
- **Task 2** `1671bac`+`ff07a2b` — `compose` в конфиге необязателен; `config.DetectComposeFile` (autodetect docker-compose.yml и др., пропускает директории).
- **Task 3** `242e847`+`b154ee8` — дефолт `compose.project = <app>-<target>` с санитизацией точек (`composeProjectDefault`).
- **Task 4** `cdbe7ef` — `fd init` пишет минимальный конфиг ~13 строк (без certResolver/auth/env/pull/project/ref; composeBlock только для template или нестандартного файла).
- **Task 5** `5615eed` — `internal/cli/ui.go`: styler (step/ok/fail/dim/note/heading, stepf), NO_COLOR/TERM=dumb/TTY-детект, без новых зависимостей.

## Что осталось

**Первым делом: Task 5 закоммичен, но НЕ прошёл ревью** — прогнать spec review + quality review по циклу из плана (диапазон `7b2fb70..5615eed`, файлы `internal/cli/ui.go`, `ui_test.go`), при замечаниях — доработать, затем отметить в журнале.

Дальше по порядку плана (полный текст каждой задачи — в плане):

1. **Task 6** — вплести styler в вывод: ошибки Main красным ✗, trace-строки деплоя через stepf, визард `fd server init` (heading/step/note-пояснения), dimWriter для стены бутстрап-логов в `internal/server/install.go`, шаги `[1/4]`.
2. **Task 7** — дружелюбные ошибки конфига (нет файла → «run fd init», humanize regexp-тексты) — `internal/config/config.go`.
3. **Task 8** — полировка визарда `fd init` (пояснения к вопросам, DetectComposeFile как дефолт промпта, унификация дефолта порта, notice нормализации имени, Next steps). ⚠️ В задачу добавлены follow-ups из ревью Task 4: лёгкая валидация ввода (host/domain без YAML-ловушек `:`/`#`, port — число) и тест «введён несуществующий compose при существующем стандартном».
4. **Task 9** — `fd help <command>` + новая общая справка + удалить мёртвый `notImplemented`.
5. **Фаза 3**: Task 10 (build.sh release-матрица) → 11 (GitHub Actions ci.yml+release.yml) → 12 (install.sh) → 13 (автозагрузка fastdeployd из релиза).
6. **Фаза 4**: Task 15 (README) → 16 (сверка docs; в описании таски в трекере накоплены 3 находки ревью: compose «Required», Default: app.name, unknown fields) → **Task 14 (ЧЕКПОЙНТ: сделать репо публичным + тег v0.1.0 — решение владельцем принято 2026-07-02, момент подтвердить)** → **Task 17 (ЧЕКПОЙНТ: e2e на живом VPS — запросить FD_HOST/FD_DOMAIN у пользователя)**.

Бэклог вне MVP: detached HEAD при пустом ref после ref-деплоя (журнал, Task 1); длина project >63; `fd logs --follow`; `fd panel` (план 2026-06-24-fd-panel.md).

## Как здесь работать

- Прочитай план `docs/superpowers/plans/2026-07-02-mvp-readiness.md` и журнал `docs/progress/2026-07-02-mvp-readiness-progress.md` — в них всё: точные шаги TDD, код, зависимости задач.
- Владелец решил (2026-07-02): репо будет публичным; breaking changes до v0.1.0 свободны; .env→GitHub Secrets отклонено; новых Go-зависимостей не добавлять (только stdlib + yaml.v3).
- Конвенции: stdlib testing, table-driven, без testify; коммиты — короткое повелительное предложение + trailer `Co-Authored-By: Claude Fable 5 <noreply@anthropic.com>`; после каждой задачи — обновить журнал прогресса и закоммитить (просьба пользователя).
- Гейты: `go build ./... && go test ./...` (быстро, <10 сек. на кэше); смоук CLI: `go build -o /tmp/fd-smoke ./cmd/fd`.
- Ревью-цикл: implementer (sonnet для механики, opus для интеграции) → spec reviewer (sonnet, «не верь отчёту») → quality reviewer (opus) → фиксы тем же implementer-агентом через SendMessage.
