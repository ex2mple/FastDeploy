# Журнал исполнения плана MVP readiness

План: `docs/superpowers/plans/2026-07-02-mvp-readiness.md` (17 задач, 4 фазы).
Ветка: `mvp-readiness` (от `06aad78` на main). Исполнение: subagent-driven, на каждую задачу — implementer + spec review + quality review.

Ключевые решения владельца (2026-07-02): репозиторий будет публичным; breaking changes до v0.1.0 разрешены; .env→GitHub Secrets отклонено; `fd panel` — пост-MVP.

## Статус задач

| # | Задача | Статус | Коммиты |
|---|--------|--------|---------|
| 1 | git pull при пустом source.ref | ✅ done | `83f17a6` |
| 2 | compose необязателен + автодетект | ✅ done | `1671bac`, `ff07a2b` |
| 3 | Дефолт compose.project = app-target | — | |
| 4 | fd init минимальный конфиг | — | |
| 5 | ANSI-стайлер ui.go | — | |
| 6 | Стайлер в выводе CLI/install | — | |
| 7 | Дружелюбные ошибки конфига | — | |
| 8 | Полировка визарда fd init | — | |
| 9 | fd help <command> | — | |
| 10 | build.sh release матрица | — | |
| 11 | GitHub Actions CI+release | — | |
| 12 | install.sh | — | |
| 13 | Автозагрузка агента из релиза | — | |
| 14 | Репо public + тег v0.1.0 (ЧЕКПОЙНТ) | — | |
| 15 | README | — | |
| 16 | Сверка docs/схемы | — | |
| 17 | E2E на VPS (ЧЕКПОЙНТ: нужны FD_HOST/FD_DOMAIN) | — | |

## Заметки по выполненному

### Task 1 (83f17a6)
`git pull --ff-only` в `syncRepo` вынесен из-под `if ref != ""` — редеплой с пустым ref теперь подтягивает коммиты. Новый тест `TestSyncRepoPullsOnUpdateWithoutRef`; обновлён `TestSyncRepoUsesServerSSHKeyForCloneFetchAndPull` (pull теперь идёт и после свежего clone — безвредный no-op).
Ревью: принято. Отложено в бэклог (Task #18 в трекере): если прошлый деплой был с ref=тег/SHA (detached HEAD), редеплой с пустым ref упадёт на pull — чинить через checkout дефолтной ветки перед pull.

### Task 2 (1671bac)
`compose` необязателен: `DefaultComposeFilenames` + `DetectComposeFile(dir)` в internal/config; `LoadProject` автозаполняет files первым найденным (в baseDir конфига), иначе ошибка «no Docker Compose file found next to … — create docker-compose.yml or list your files under compose.files». Схема: compose/files больше не required. Тесты: detect-успех и no-file-ошибка.
Ревью: два замечания — (a) `DetectComposeFile` матчил директории → исправлено в `ff07a2b` (IsDir-проверка + тест `TestDetectComposeFileSkipsDirectories`); (b) docs/fast-deploy-yaml.md всё ещё называет compose «Required» → перенесено в Task 16 (сверка docs).

## Как продолжить с нуля

1. Прочитай план `docs/superpowers/plans/2026-07-02-mvp-readiness.md` и этот журнал.
2. Возьми первую задачу без ✅ по порядку 1→4, 5→9, 10→13, 15,16, 14, 17 (порядок и зависимости — в конце плана).
3. Перед Task 14 и Task 17 — чекпойнт с пользователем (публикация репо; доступ к VPS).
4. Конвенции: stdlib testing без testify; коммит — короткое повелительное предложение; TDD по шагам плана.
