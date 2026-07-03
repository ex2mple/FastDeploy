# Журнал исполнения плана MVP readiness

План: `docs/superpowers/plans/2026-07-02-mvp-readiness.md` (17 задач, 4 фазы).
Ветка: `mvp-readiness` (от `06aad78` на main). Исполнение: subagent-driven, на каждую задачу — implementer + spec review + quality review.

Ключевые решения владельца (2026-07-02): репозиторий будет публичным; breaking changes до v0.1.0 разрешены; .env→GitHub Secrets отклонено; `fd panel` — пост-MVP.

## Статус задач

| # | Задача | Статус | Коммиты |
|---|--------|--------|---------|
| 1 | git pull при пустом source.ref | ✅ done | `83f17a6` |
| 2 | compose необязателен + автодетект | ✅ done | `1671bac`, `ff07a2b` |
| 3 | Дефолт compose.project = app-target | ✅ done | `242e847`, `b154ee8` |
| 4 | fd init минимальный конфиг | ✅ done | `cdbe7ef` |
| 5 | ANSI-стайлер ui.go | ✅ done | `5615eed` |
| 6 | Стайлер в выводе CLI/install | ✅ done | `ac3718f` |
| 7 | Дружелюбные ошибки конфига | ✅ done | `0e812be` |
| 8 | Полировка визарда fd init | ✅ done | `9f200c7` |
| 9 | fd help <command> | ✅ done | `de70b5b` |
| 10 | build.sh release матрица | ✅ done | `fac7ffd` |
| 11 | GitHub Actions CI+release | ✅ done | `1b3e0e3` |
| 12 | install.sh | ✅ done | `01293f1` |
| 13 | Автозагрузка агента из релиза | ✅ done | `aa785ba` |
| 14 | Репо public + тег v0.1.0 (ЧЕКПОЙНТ) | — | |
| 15 | README | ✅ done | `010e2ee` |
| 16 | Сверка docs/схемы | ✅ done | `52fa4da` |
| 17 | E2E на VPS (ЧЕКПОЙНТ: нужны FD_HOST/FD_DOMAIN) | — | |

## Заметки по выполненному

### Task 1 (83f17a6)
`git pull --ff-only` в `syncRepo` вынесен из-под `if ref != ""` — редеплой с пустым ref теперь подтягивает коммиты. Новый тест `TestSyncRepoPullsOnUpdateWithoutRef`; обновлён `TestSyncRepoUsesServerSSHKeyForCloneFetchAndPull` (pull теперь идёт и после свежего clone — безвредный no-op).
Ревью: принято. Отложено в бэклог (Task #18 в трекере): если прошлый деплой был с ref=тег/SHA (detached HEAD), редеплой с пустым ref упадёт на pull — чинить через checkout дефолтной ветки перед pull.

### Task 2 (1671bac)
`compose` необязателен: `DefaultComposeFilenames` + `DetectComposeFile(dir)` в internal/config; `LoadProject` автозаполняет files первым найденным (в baseDir конфига), иначе ошибка «no Docker Compose file found next to … — create docker-compose.yml or list your files under compose.files». Схема: compose/files больше не required. Тесты: detect-успех и no-file-ошибка.
Ревью: два замечания — (a) `DetectComposeFile` матчил директории → исправлено в `ff07a2b` (IsDir-проверка + тест `TestDetectComposeFileSkipsDirectories`); (b) docs/fast-deploy-yaml.md всё ещё называет compose «Required» → перенесено в Task 16 (сверка docs).

### Task 3 (242e847, b154ee8)
Дефолт `compose.project` в `Plan()` теперь `<app>-<target>` (изоляция таргетов на одном сервере), с санитизацией точек (`composeProjectDefault`: `my.api` → `my-api-production`, Docker Compose не допускает точки в project name). Явный `compose.project` (top-level и target-level) уважается. Тесты: дефолт, override оба уровня, изоляция двух таргетов, санитизация. Схема аннотирована.
Ревью: принято. В docs осталось устаревшее «Default: app.name» (fast-deploy-yaml.md:600) — уже учтено в Task 16.

### Task 4 (cdbe7ef) — Фаза 1 завершена
`fd init` генерирует ~13 строк: version/app/targets.production.host/source/routes; composeBlock опционален (template → build:true+pull:never; нестандартный файл → files:[...]); routes на верхнем уровне; убраны authMethod/pull/build/project/env/ref из генерации. Тесты: точное сравнение файла + негативные ассерты + LoadProject round-trip; смоук с fd info подтвердил дефолты.
Ревью: принято. Follow-ups перенесены в Task 8: валидация ввода промптов (YAML-инъекция через host/domain даёт ошибку загрузки, не тихую порчу — не блокер, но UX), тест на «введён несуществующий compose при существующем стандартном».

### Task 5 (5615eed)
`internal/cli/ui.go`: styler (heading/step/ok/fail/dim/note), `stepf`, `stylingEnabled` (NO_COLOR → TERM=dumb → *os.File → Stat → ModeCharDevice), без новых зависимостей. Тесты: non-TTY plain, forced-ANSI, NO_COLOR; проходят с `-race`, vet чистый.
Ревью: spec ✅, quality ✅ (ready to merge). Заметки для Task 6: в `internal/server` передавать метод-значение `s.dim` (`func(string) string`), а не структуру styler (она неэкспортируемая — план «передай стайлер параметром» буквально не сработает через границу пакета); опционально сделать `stepf` методом для симметрии; добавить в Task 6 тест, что вывод dimWriter через `s.dim` остаётся plain при выключенном стайлинге.

### Task 6 (ac3718f)
Стайлер вплетён в CLI: ошибки `Main` через `errs.fail` (красный ✗), connecting-строки через `st.stepf`, визард `fd server init` (heading/step/note, `st.ok("Server is ready")`), `dimWriter` + `InstallOptions.Dim func(string) string` (через границу пакета — метод-значение `newStyler(trace).dim`), шаги бутстрапа `[1/4]..[4/4]`. Тесты: `TestDimWriterPrefixesEachLine`, `TestDimWriterWithDisabledStylerStaysPlain`.
Ревью (2026-07-03): spec ✅, quality Approved. Minor-замечания для финального ревью ветки: (a) `dimWriter.Write` предполагает целые строки в каждом Write — чанк SSH-stderr, оборванный посреди строки, ломает префиксы (косметика); (b) пустой/`"\n"`-write даёт лишнюю строку `  │ `; (c) прыжок нумерации `[2/4]`→`[4/4]` при пропуске verify-шага читается как пропавший шаг — лучше динамический тотал; (d) `stepf` получает writer дважды (через receiver и аргумент) — унаследованная форма, можно сложить в styler.

### Task 7 (0e812be)
`LoadProject`: отсутствующий файл → «no fast-deploy.yaml found in this directory — run `fd init` to create one» (через `errors.Is(err, os.ErrNotExist)`, прочие I/O-ошибки не маскируются). Все 6 мест с `namePattern.String()`/`secretPattern.String()` (app.name, target, compose.project, route, auth.secret, env.required) заменены на `nameHint`/`secretKeyHint`; тексты version/host/pull — по брифу дословно. Тесты: `TestLoadProjectMissingFileSuggestsInit`, `TestValidateAppNameErrorIsHuman`, table-driven `TestValidationErrorsAreHumanReadable` (8 мест, позитив+негатив на утечку regexp).
Ревью (2026-07-03): spec ✅, quality Approved, Important-замечаний нет.

### Task 8 (9f200c7)
Визард `fd init`: note-пояснение перед каждым из 7 промптов (тексты из брифа дословно), анонс нормализации имени (`Using app name "my-app" …`), дефолт compose из `DetectComposeFile(".")` (один вызов, результат переиспользуется для решения о compose-блоке — убран дублирующий Stat), port инициализируется пустым и присваивается явно в обеих ветках, финал `st.ok("Wrote …")` + heading «Next steps» (fd server init / fd deploy production). Follow-ups Task 4: `promptValidated`+`forbidYAMLSpecialChars` — host/domain отвергают `:`/`#` с повторным промптом, `promptValidatedPort` — int 1..65535; несуществующий compose-файл → non-blocking warning, значение пишется. 7 новых тестов, re-prompt-тесты проверяют, что в файл попало повторно введённое значение.
Ревью (2026-07-03): spec ✅, quality Approved. Minor для финального ревью: IPv6-host с `:` отвергается без escape hatch; warning «not found» печатается и при permission-ошибке Stat; cli.go ~1300 строк (разросся ещё до задачи).

### Task 9 (de70b5b) — Фаза 2 завершена
`commandHelp` (12 команд), `helpTopics()` (sort.Strings — детерминированный список), `printCommandHelp`; ветка `case "help", "--help", "-h"` с exit 2 + список тем для неизвестного топика; новый `printHelp` с Quick start; мёртвый `notImplemented` удалён (grep: вызовов не было). Тексты — из плана дословно (проверено ревьюером посимвольно). 3 новых теста.
Ревью (2026-07-03): spec ✅, quality Approved. Minor: `fd help deploy extra-junk` молча игнорирует хвост (так в плане); тест unknown-topic проверяет `available:` подстрокой, не весь список.

### Task 10 (fac7ffd)
`scripts/build.sh release`: dist/ пересоздаётся, матрица fd darwin/linux × amd64/arm64 (в каждом tar.gz — `fd` + `fast-deploy`, копия корректна: main.go байт-идентичны), fastdeployd linux amd64/arm64 голыми бинарями, `shasum -a 256 -- * > checksums.txt` (чистые имена без `./`, без self-reference — пригодно для `shasum -c` в install.sh). Обычная сборка без аргументов не изменилась. Makefile: цель `release` + .PHONY. `.gitignore`: `/dist/`. Прогнано: `VERSION=v0.0.0-test make release` → 7 файлов, `shasum -c` OK.
Ревью (2026-07-03): spec ✅, quality Approved. Minor: `shasum` — perl-скрипт (на ubuntu-latest есть); `rm -r` без `-f`.

### Task 11 (1b3e0e3)
`.github/workflows/ci.yml` (build+test на push в main / PR) и `release.yml` (тег `v*` → test → `build.sh release` с `VERSION=github.ref_name` → softprops/action-gh-release@v2 с dist-артефактами, generate_release_notes). Дословная транскрипция из плана; ревьюер сверил согласованность с build.sh (VERSION из env уважается, глобы files совпадают с реальными артефактами, без коллизий).
Ревью (2026-07-03): spec ✅, quality Approved. Minor: action-gh-release без явного token (полагается на дефолт + permissions: contents: write — так в плане); проверить на первом реальном теге.

### Task 12 (01293f1)
`install.sh` в корне (755): POSIX sh, детект OS/arch, latest-версия через GitHub API (или FD_VERSION), скачивание `fd_${version}_${os}_${arch}.tar.gz`, установка fd+fast-deploy в /usr/local/bin либо ~/.local/bin, PATH-подсказка, Get started. Байт-в-байт из плана; ревьюер сверил имена артефактов с build.sh/release.yml и REPO с origin (ex2mple/FastDeploy) — всё сходится; башизмов нет.
Ревью (2026-07-03): spec ✅, quality Approved. Minor (унаследовано из плана, не дефект задачи): ошибка curl в пайпе даёт generic-сообщение; нет проверки checksums.txt при установке — кандидат на будущую ревизию.

### Task 13 (aa785ba) — Фаза 3 завершена
`internal/server/agentdownload.go`: `agentDownloadURL` (совпадает с ассетами build.sh байт-в-байт), `DownloadAgentBinary` (httptest-тестируемый baseURL, 0755, 404 с подсказкой --agent-binary), `mapAgentArch` (x86_64→amd64, aarch64→arm64, trim). Fallback-цепочка в `resolveReleaseAgent`: dev-guard ПЕРВЫМ (до SSH/сети), затем probe `uname -m` через ssh.Client, затем download → существующая ELF-валидация. Прогресс через новую опцию `InstallOptions.Step` (зеркало `Dim` из Task 6); server не импортирует cli. Адаптация: `version.Version` вместо `version.Build()` из плана (Build() — форматированная строка, не тег).
Ревью (2026-07-03): spec ✅, quality Approved. Minor для финального ревью: (a) скачивание в фиксированный `os.TempDir()/fastdeployd` без cleanup и O_EXCL (так в плане; follow-up — MkdirTemp+RemoveAll); (b) dev-guard дёшево юнит-тестируется, но не покрыт — стоит добавить; (c) probe/download проверить в e2e (Task 17).

### Task 15 (010e2ee)
README переписан по структуре плана: питч дословно, Install (curl | sh), Quick start (4 команды с однострочными описаниями из реальных commandHelp), пример fast-deploy.yaml байт-идентичен эталону `TestInitWritesMinimalConfig`, How it works сжат, Build from source, ссылки на docs (все существуют). Запрещённые обещания отсутствуют. Отклонение от брифа (обоснованное): `go install`-альтернатива выброшена — `go.mod` объявляет `module fastdeploy`, не github-путь, команда бы не работала. **Follow-up в бэклог: переименовать модуль в `github.com/ex2mple/FastDeploy` до/при v0.1.0, если хотим go install.**
Ревью (2026-07-03): spec ✅, quality Approved. Minor: «no open ports beyond SSH and HTTPS» — Traefik слушает и :80 (точнее «SSH and web 80/443»); «installs Compose» подтверждается косвенно.

### Task 16 (52fa4da)
`docs/fast-deploy-yaml.md`: все 4 пункта плана + 3 накопленных расхождения исправлены (unknown fields → strict parser; source.ref → default branch; список template-файлов = frontendTemplateFiles; compose optional + project `<app>-<target>`); реструктуризация Basics/Advanced с таблицей «Fields You Can Omit» (каждая строка с file:line-подтверждением из config.go — ревьюер выборочно сверил, всё точно); бонус-фикс: ложное «fd init updates carefully» → реальное «refuses when file exists». Схема правок не потребовала (compose уже не в required — проверено).
Ревью (2026-07-03): spec ✅, quality Approved. Minor: остальной «Command Semantics» (кроме fd init) всё ещё содержит aspirational-язык — кандидат на будущий honesty-pass.

### Финальное ревью ветки (2026-07-03, диапазон 06aad78..2700491)
Вердикт после фиксов (ре-ревью `fedbd58`): **Ready to merge** — все code-level находки закрыты и перепроверены на зелёном полном прогоне; фикс-коммит попутно дедуплицировал re-prompt-цикл (`promptValidatedPort` → `promptValidatedDefault`), регрессий нет. Исходный вердикт: **With fixes** — код technically sound (полный прогон `go build ./... && go test ./... -count=1` — все 11 пакетов ok; release-конвейер сквозно согласован по именам артефактов/версии/slug; границы пакетов чистые). Публикационные пробелы исправлены коммитом `fedbd58`: (1) из README убран линк на внутренний docs/implementation-plan.md; (2) «no open ports beyond SSH and HTTPS» → «SSH and web (80/443)»; (3) промпты service-name и compose-file визарда валидируются через forbidYAMLSpecialChars (+ `promptValidatedDefault`, тест `TestInitRejectsColonInServiceNameAndReprompts`).

**Решения владельца перед Task 14 (публикация + тег):**
1. Переименовать `module fastdeploy` → `github.com/ex2mple/FastDeploy` (включит `go install`)? Бесплатно только ДО тега v0.1.0.
2. Судьба внутренних доков в публичном репо: `RUNTIME-API-CONFIG-PLAN.md` (корень), `docs/progress/*` (русские журналы сессий), `docs/e2e.md`, `docs/superpowers/plans/*` — оставить/переместить/убрать из трекинга. Секретов нет (проверено ревьюером).
3. На первом теге: `gh run watch` за release-workflow (token у action-gh-release дефолтный) и прогон install.sh на чистой машине.
4. Task 17 e2e должен прогнать `fd server install` БЕЗ локального bin/fastdeployd (probe→download→ELF — единственный крупный новый путь без live-проверки).

Остальной бэклог (post-MVP, из per-task ревью): dimWriter mid-line chunks; динамический тотал шагов `[n/4]`; IPv6-host в визарде; checksum-верификация в install.sh; `os.MkdirTemp` для скачанного агента + тест dev-guard (и guard на не-точный тег вида `v0.1.0-3-g…`); нестилизованные stderr-пути default-ветки Main и unknown-help-topic; honesty-pass по Command Semantics; cli.go ~1300 строк.

## Как продолжить с нуля

1. Прочитай план `docs/superpowers/plans/2026-07-02-mvp-readiness.md` и этот журнал.
2. Возьми первую задачу без ✅ по порядку 1→4, 5→9, 10→13, 15,16, 14, 17 (порядок и зависимости — в конце плана).
3. Перед Task 14 и Task 17 — чекпойнт с пользователем (публикация репо; доступ к VPS).
4. Конвенции: stdlib testing без testify; коммит — короткое повелительное предложение; TDD по шагам плана.
