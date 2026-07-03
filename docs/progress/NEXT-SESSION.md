# Next session — FastDeploy MVP readiness

Обновлено: 2026-07-03.

## Где мы

Цель: довести FastDeploy до MVP по плану `docs/superpowers/plans/2026-07-02-mvp-readiness.md` (17 задач, 4 фазы). **Все 15 реализуемых задач выполнены и прошли ревью; остались только чекпойнты владельца (Task 14, Task 17).**

Ветка `mvp-readiness` (от `06aad78` на main), дерево чистое. Проверено на финальном чекпойнте: `go build ./...` OK, `go test ./... -count=1` — все 11 пакетов ok. Финальное ревью всей ветки: **Ready to merge** (после фикс-коммита `fedbd58`, перепроверен ревьюером).

Сделано в этой сессии (2026-07-03), детали по каждой задаче — в журнале `docs/progress/2026-07-02-mvp-readiness-progress.md`:

- Task 6 ревью пройдено (spec ✅, quality ✅) — было единственным долгом прошлой сессии.
- **Task 7** `0e812be` — человекочитаемые ошибки конфига, `fd init`-подсказка при отсутствии файла.
- **Task 8** `9f200c7` — полировка визарда `fd init`: note-пояснения, автодетект compose как дефолт, валидация host/domain/port, Next steps.
- **Task 9** `de70b5b` — `fd help <command>` (12 топиков), новая общая справка, удалён мёртвый `notImplemented`.
- **Task 10** `fac7ffd` — `build.sh release`: матрица fd (darwin/linux × amd64/arm64, tar.gz с fd+fast-deploy) + fastdeployd (linux × 2) + checksums.txt.
- **Task 11** `1b3e0e3` — `.github/workflows/ci.yml` + `release.yml` (тег `v*` → релиз с артефактами).
- **Task 12** `01293f1` — `install.sh` (curl | sh, POSIX, latest или FD_VERSION).
- **Task 13** `aa785ba` — `fd server install` скачивает агента из GitHub Releases (probe `uname -m` по SSH, dev-guard до сети, `InstallOptions.Step`).
- **Task 15** `010e2ee` — README переписан (питч, install, quick start, честность каждого утверждения сверена с кодом).
- **Task 16** `52fa4da` — `docs/fast-deploy-yaml.md` сверен с кодом, Basics/Advanced, таблица дефолтов; схема правок не потребовала.
- **Финальное ревью** → фиксы `fedbd58`: README без линка на внутренний план, «SSH and web (80/443)», валидация service/compose-промптов визарда (`promptValidatedDefault`).

## Что осталось

**Решения владельца перед Task 14 (репо публичный + тег v0.1.0; само решение публиковаться принято 2026-07-02):**

1. **Переименовать Go-модуль?** `go.mod` объявляет `module fastdeploy` → `go install github.com/ex2mple/FastDeploy/...` не работает (поэтому README его не обещает). Переименование в `github.com/ex2mple/FastDeploy` бесплатно только ДО тега v0.1.0.
2. **Внутренние доки в публичном репо:** `RUNTIME-API-CONFIG-PLAN.md` (корень), `docs/progress/*` (журналы сессий), `docs/e2e.md`, `docs/superpowers/plans/*` — оставить/переместить/убрать из трекинга. Секретов нет (проверено финальным ревьюером).
3. **Task 14 (ЧЕКПОЙНТ):** сделать репо публичным, тег v0.1.0, `gh run watch` за release-workflow (token у action-gh-release неявный — первый прогон под наблюдением), затем install.sh на чистой машине.
4. **Task 17 (ЧЕКПОЙНТ):** e2e на живом VPS — запросить FD_HOST/FD_DOMAIN у пользователя. Обязательно прогнать `fd server install` БЕЗ локального `bin/fastdeployd`: цепочка probe→download→ELF-валидация — единственный крупный новый путь без live-проверки.

Бэклог post-MVP (полный список с контекстом — в секции «Финальное ревью ветки» журнала): dimWriter mid-line chunks; динамический тотал `[n/4]`; IPv6-host в визарде; checksum-верификация в install.sh; `os.MkdirTemp` для скачанного агента + тест dev-guard; нестилизованные stderr default-ветки Main и unknown-help-topic; honesty-pass по Command Semantics; cli.go ~1300 строк; detached HEAD при пустом ref (журнал, Task 1); `fd logs --follow`; `fd panel`.

## Как здесь работать

- План: `docs/superpowers/plans/2026-07-02-mvp-readiness.md`; журнал со всеми деталями и ревью-находками: `docs/progress/2026-07-02-mvp-readiness-progress.md`; леджер SDD: `.superpowers/sdd/progress.md` (git-ignored).
- Владелец решил (2026-07-02): репо публичный; breaking changes до v0.1.0 свободны; .env→GitHub Secrets отклонено; новых Go-зависимостей не добавлять (stdlib + yaml.v3).
- Конвенции: stdlib testing, table-driven, без testify; коммиты — короткое повелительное предложение + trailer `Co-Authored-By: Claude Fable 5 <noreply@anthropic.com>`; после каждой задачи — обновить журнал и закоммитить.
- Гейты: `go build ./... && go test ./...`; смоук CLI: `go build -o /tmp/fd-smoke ./cmd/fd`.
- Ревью-цикл: implementer (haiku — транскрипция, sonnet — механика, opus — интеграция) → task reviewer (spec+quality одним агентом, sonnet/opus по размеру диффа) → фиксы тем же агентом → ре-ревью; финал — whole-branch review на самой сильной модели.
