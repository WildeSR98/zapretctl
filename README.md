# zapretctl — Go-обёртка для zapret-discord-youtube

Обёртка не заменяет движок: `winws.exe` и драйвер WinDivert остаются в `bin\`.
Go-код заменяет `general*.bat`, меню `service.bat` и тесты `utils\test zapret.ps1`.

## Быстрый старт

1. Скачайте последний релиз дистрибутива — архив
   `zapret-discord-youtube-*.zip` на [странице релизов
   Flowseal](https://github.com/Flowseal/zapret-discord-youtube/releases) — и
   распакуйте его в удобное место.
2. Скачайте `zapretctl-<версия>-windows-amd64.zip` из [релизов
   zapretctl](https://github.com/WildeSR98/zapretctl/releases) и распакуйте
   `zapretctl.exe` и `zapretctl-gui.exe` в корень распакованного дистрибутива —
   рядом с `general.bat`.
3. Запустите `zapretctl-gui.exe`.
4. На вкладке «Главная» выберите стратегию и нажмите «Запустить»: обход
   работает, пока запущен движок. Чтобы обход начинался вместе с Windows —
   «Установить службу с выбранной стратегией».
5. Если стратегия не помогает — вкладка «Тесты»: прогоните тесты и нажмите
   «Применить лучшую».

Берите zapretctl только из релизов этого репозитория и сверяйте контрольные
суммы с `SHA256SUMS.txt` из архива.

## Не работает

- **SmartScreen или антивирус ругается на файлы.** Драйвер WinDivert
  перехватывает трафик, и часть защитников считает это подозрительным. В
  SmartScreen: «Подробнее» → «Выполнить в любом случае». В антивирусе:
  добавьте папку дистрибутива в исключения. Файлы — только из официальных
  релизов, архивы из других мест могут быть чем угодно.
- **Окно не открывается: «Не удалось запустить WebView2».** Нужен Microsoft
  Edge WebView2 Runtime — в Windows 11 и в обновлённой Windows 10 он обычно уже
  есть; иначе поставьте Evergreen Standalone Installer со [страницы
  Microsoft](https://developer.microsoft.com/microsoft-edge/webview2/).
- **Windows 10 старее 1809.** Не поддерживается: окну нужен WebView2, а логу
  движка — псевдоконсоль (`CreatePseudoConsole` появилась в 1809), поэтому
  `run` на такой системе завершится ошибкой.
- **Что приложить к сообщению о проблеме:** вывод `zapretctl version` и
  `zapretctl status`, последний лог со вкладки «Главная» и отчёт с вкладки
  «Диагностика».

## Запуск

| Файл | Что это |
|---|---|
| `zapretctl-gui.exe` | **графическое приложение** (WebView2-окно, без TCP-портов). Двойной щелчок. |
| `zapretctl.exe` | консольный CLI; без аргументов открывает терминальное меню (`menu`). |

GUI проверяет, запущен ли он уже (single-instance mutex). Если окно запущено
без прав администратора, внизу слева есть кнопка «Запустить от администратора»,
а при попытке выполнить привилегированное действие появляется предложение
перезапуститься через UAC. Данные WebView2 хранятся в `utils\webview2`
(запасные пути: `%LOCALAPPDATA%\zapretctl\webview2`, `%APPDATA%`, `%TEMP%`).

Нужен Go 1.26+ (проверено на Go 1.26.1, Windows amd64) и Microsoft Edge
WebView2 Runtime (на Windows 11 уже установлен; проверено на 159.0.4402.72).

```powershell
cd zapretctl
go build -o zapretctl.exe .\cmd\zapretctl
go build -tags gui -ldflags "-H=windowsgui -s -w" -o zapretctl-gui.exe .\cmd\zapretctl
```

Тег `gui` включает запуск окна без аргументов для GUI-сборки; консольная
сборка без аргументов по-прежнему показывает терминальное меню.

Такая сборка остаётся без иконки и версии в свойствах файла — их добавляет
`go-winres` (`cmd/zapretctl/winres/`). Чтобы собрать как в релизе, перед
сборкой выполните в `cmd\zapretctl`:

```powershell
go run github.com/tc-hib/go-winres@v0.3.3 make --arch amd64 --product-version 0.3.1 --file-version 0.3.1.0
```

Версия zapretctl лежит в `cmd/zapretctl/version.go` (`appVersion`), её
показывают `zapretctl version` и строка состояния GUI.

Корень zapret ищется так: `--root`, затем `ZAPRET_ROOT`, затем текущий каталог,
каталог exe и его родитель. Корнем считается каталог, где есть `bin\winws.exe`.
Если положить exe в корень zapret рядом с `general.bat`, флаг `--root` не нужен.

## Графический интерфейс

- **Главная** — статус службы zapret, WinDivert, процесса winws.exe, права;
  выбор стратегии, «Запустить» / «Остановить», установка/удаление службы;
  переключатели Game Filter, IPSet Filter, Auto-Update Check; папка логов winws.
- **Стратегии** — 20 стратегий из `general*.bat` с кратким описанием
  (multisplit / fake / fake TLS / fake QUIC / seqovl), поиск и предпросмотр
  реальных аргументов `winws.exe`.
- **Тесты** — Standard или DPI checkers, выбор стратегий, пауза/таймаут/потоки,
  прогресс с отменой, живой лог, итоговая таблица, «Применить лучшую»,
  история отчётов в `utils\test results`.
- **Сайты** — проверка списка адресов: если сайт не загружается, домен
  добавляется в `lists\list-general-user.txt`, а его IP — в `lists\ipset-all.txt`
  и `lists\ipset-auto-user.txt`. Есть переключатель «добавлять» и таймаут;
  результаты показываются таблицей с причиной и добавленными IP.
- **Обновления и hosts** — проверка версии, скачивание zip-архива последнего
  релиза, обновление ipset, кнопка «Обновить все списки» (ipset + hostlist и
  исключения из репозитория), проверка и обновление блока hosts между маркерами
  (с резервной копией), ссылки на релиз.
- **Диагностика** — неразрушающие проверки: BFE, системный прокси, Adguard,
  Killer, Intel Connectivity Network, Check Point, SmartByte, VPN-службы,
  драйвер WinDivert, Secure DNS, hosts и YouTube, зависший WinDivert,
  конкурирующие обходы (GoodbyeDPI/discordfix_zapret/winws1/winws2).
- Внизу — панель фоновой задачи: прогресс-бар, отмена, лог, «Скрыть».
- Все длительные операции (тесты, обновления, установка службы) идут в
  горутинах; UI опрашивает их состояние, поэтому окно не подвисает.
- Вспомогательные `sc.exe`, `tasklist.exe`, `ping.exe`, `taskkill.exe`
  запускаются с `HideWindow` и `CREATE_NO_WINDOW` (пакет `internal/winproc`).
  Без этого GUI-процесс без консоли при каждом опросе статуса (раз в 3 секунды)
  открывал бы новое мигающее окно консоли.

Связь окна с Go — один привязанный вызов `zret(method, payloadJSON)`,
возвращающий JSON. Страница загружается через `NavigateToString`, **HTTP-сервер
и TCP-порт не создаются**. Никакого отношения к прокси на `127.0.0.1` (например
TgWsProxy на 1080) GUI не имеет. Ссылки из интерфейса открываются только на
`github.com`; изменение hosts и запуск winws.exe выполняются только по явному
действию пользователя.

## Команды CLI

| Команда | Что делает |
|---|---|
| `list` | стратегии из `general*.bat`, режимы фильтров |
| `dump ИМЯ` | развёрнутые аргументы `winws.exe` |
| `run ИМЯ` | запуск `winws.exe` (проверяет, что он ещё не запущен и служба не установлена; пишет лог в `utils\logs`) |
| `stop` | остановить службу zapret (если запущена) и все `winws.exe` |
| `status` | службы `zapret`, `WinDivert` и процесс `winws.exe` |
| `version` | версия zapretctl |
| `install ИМЯ` / `uninstall` | служба `zapret` поверх `winws.exe` (нужен админ) |
| `game-filter [off\|all\|tcp\|udp]` | показать/сменить Game Filter |
| `ipset-filter [loaded\|none\|any\|cycle]` | показать/переключить IPSet Filter |
| `auto-update-check [on\|off\|toggle]` | авто-проверка обновлений при `run` |
| `update-ipset` | скачать `lists\ipset-all.txt` (атомарная замена) |
| `update-lists` | обновить ipset и репозитарные `list-general.txt`, `list-google.txt`, `list-exclude.txt`, `ipset-exclude.txt`, вернуть автоIP (всё или ничего: файлы заменяются, только если скачались все) |
| `check-site [-timeout 10s] [-no-add] URL...` | проверить сайты; если не загружается — добавить домен/IP в списки (`-no-add` — только проверка) |
| `update-hosts [-apply]` | проверить hosts; `-apply` — поставить или заменить на месте блок между маркерами zapretctl (резервная копия `hosts.zapretctl.bak`) |
| `check-updates [-open]` | `LOCAL_VERSION` из `service.bat` против `.service/version.txt` |
| `download-update` | скачать zip последнего релиза в `utils\updates\` + `.sha256` (без установки) |
| `auto-update` | автоматически скачать, проверить и установить новую версию (бэкап + перезапуск + откат) |
| `rollback-update` | откатить последнее автообновление |
| `test [-all] [-dpi] [-init 5s] [-timeout 5s] [-workers 8] [-host ХОСТ] [ИМЯ...]` | тесты стратегий |
| `diagnose` | неразрушающая диагностика |
| `gui` | открыть WebView2-окно из консольной сборки |
| `menu` | терминальное меню |
| `help` | справка |

`run`, `install`, `stop` службы, `test`, `update-hosts -apply` требуют прав
администратора. `install`/`uninstall`/`test` проверяют Elevated.

### Стратегии

Единственный источник правды — существующие `general*.bat`: парсер склеивает
продолжения строк через `^`, вырезает командную строку после `winws.exe`,
убирает кавычки и заменяет переменные на плейсхолдеры. Прочие `*.bat` в корне
без строки запуска `winws.exe` (например, `service.bat`) пропускаются с
предупреждением; ошибка — только если стратегий не осталось совсем.

Переменные заменяются так:

| В .bat | В шаблоне | При запуске |
|---|---|---|
| `%BIN%` | `{BIN}` | `<корень>\bin\` |
| `%LISTS%` | `{LISTS}` | `<корень>\lists\` |
| `%GameFilterTCP%` | `{GAME_TCP}` | диапазон из `utils\game_filter.enabled` |
| `%GameFilterUDP%` | `{GAME_UDP}` | диапазон из `utils\game_filter.enabled` |

Game Filter: `all` → оба диапазона `1024-65535`, `tcp`/`udp` → только
соответствующий, нет файла → оба `12` (как в `service.bat`). После смены
режима нужен перезапуск zapret.

В `general*.bat` 2.x группы аргументов внутри `^`-продолжения разделены
пустыми строками — парсер их пропускает, как и `cmd.exe`.

### Фильтры, обновления, hosts

- **IPSet Filter** — состояние по `lists\ipset-all.txt`: пусто → `any`,
  есть `203.0.113.113/32` → `none`, иначе `loaded`. Переключение циклическое
  `loaded → none → any → loaded`; список в `none` лежит в `ipset-all.txt.backup`.
  Если резервной копии нет, переход `any → loaded` вернёт ошибку с подсказкой.
- **Auto-Update Check** — наличие `utils\check_updates.enabled`. При `run`
  выполняется мягкая проверка версии (ошибка сети не мешает запуску).
- **update-ipset** — тот же URL, что в `:ipset_update`; пустой ответ отклоняется.
- **update-lists** — `update-ipset` + `list-general.txt`, `list-google.txt`,
  `list-exclude.txt`, `ipset-exclude.txt` из ветки main (пользовательские
  `*-user.txt` не трогаются). Сначала скачиваются и проверяются все файлы;
  если хотя бы один не скачался/пуст — ни один файл не заменяется. После
  обновления возвращаются авто-добавленные IP из `ipset-auto-user.txt`.
- **check-updates / auto-update** — версия читается из `service.bat`;
  архив скачивается через GitHub API (только ассеты `zapret-discord-youtube-*.zip`)
  и сверяется с `digest` (SHA-256) из GitHub API; без `digest` архив не
  принимается. `auto-update` устанавливает
  обновление: останавливает запущенный zapret (службу или ручной `winws.exe`),
  сохраняет резервную копию перезаписываемых файлов в
  `utils\backups\auto-update-<версия>-<время>\`, распаковывает архив, пропуская
  пользовательские файлы (`lists\*-user.txt`, `auto-sites.json`,
  `ipset-auto-user.txt`, `lists\ipset-all.txt*`, настройки, `utils\game_filter.enabled`,
  `utils\check_updates.enabled`, hosts-файл, логи, updates, backups, webview2),
  возвращает автоIP и запускает zapret снова. Если была установлена служба —
  она пересоздаётся с новыми движком и аргументами стратегии (командная строка
  службы хранится в SCM и сама не обновляется): работавшая служба запускается
  снова, остановленная остаётся остановленной; если работал ручной winws — он
  восстанавливается из снимка WMI. Для остановки запущенного zapret нужны права
  администратора; если ничего не запущено — обновление идёт без UAC.
  `rollback-update` возвращает файлы из манифеста последнего обновления,
  удаляет добавленные им новые файлы (например `lua\`) вместе с опустевшими
  каталогами, возвращает `game_filter.enabled` к формату восстановленной версии
  и так же пересоздаёт службу. `download-update` — ручной режим только скачать
  архив. Неизменённые файлы не переписываются
  (загруженный драйвер `WinDivert64.sys` заменить нельзя). При сбое посреди
  наката манифест всё равно сохраняется — `rollback-update` вернёт уже
  заменённые файлы.
- **update-hosts** — скачивает `.service/hosts`, проверяет в системном `hosts`
  первую и последнюю непустые строки блока (как оригинал). Если нет — блок
  сохраняется в `utils\hosts.update.txt`; с `-apply` (или подтверждением в GUI)
  и правами администратора ставится в `hosts` между маркерами
  `zapret-discord-youtube hosts (added by zapretctl)`: уже стоящий блок
  заменяется на месте, дубля не возникает; прежний файл сохраняется как
  `hosts.zapretctl.bak`. В GUI перед записью показывается подтверждение.

### Поддержка zapret 2.x

После автообновления на 2.0.0 лаунчер сам переключается на новый движок:
`Layout.IsV2()` определяет `bin\winws2.exe`, `WinwsPath()` выбирает его вместо
`winws.exe`, парсер `general*.bat` понимает `winws2.exe` и переменные
`%LUA%`, `%YoutubeWSOptions%`, `%YoutubeWSProfile%` (значения последних двух
строятся из `utils\youtube_ws.enabled` по режимам 2.x: `ws-fake`,
`ws-disorder`, `ws-disorder2`, `disabled`). `game_filter.enabled` старого
формата (`all`) автоматически переводится в `mode=all`, как ждёт service.bat 2.x.
`winws.Running/StopAll` и снимок WMI работают с обоими процессами
(`winws.exe`, `winws2.exe`). В тестовой копии 2.0.0 разобрались все 24
стратегии, `dump general` подставил Lua-init/YouTube WS без оставшихся
плейсхолдеров.

### Автодобавление сайта в списки

Модуль `internal/sitelist` (CLI `check-site`, вкладка GUI «Сайты»):

1. Нормализует ввод: принимает `https://Example.com/path`, `example.com:8443`,
   `sub.example.com`, IP-литерал и IDN (Unicode → punycode).
2. Делает прямой HTTPS-GET (без системного прокси). Любой HTTP-ответ означает,
   что сайт доступен — списки не меняются.
3. Если сайт не загружается и добавление включено:
   - домен дописывается в `lists\list-general-user.txt` (если его ещё нет в
     `list-general.txt`, `list-general-user.txt` или `list-google.txt`); вместе
     с ним добавляется парный `www.`/apex-вариант (например `example.com` ↔
     `www.example.com`);
   - IP-адреса из DNS (A/AAAA) дописываются в `lists\ipset-all.txt` (если ещё
     не покрыты существующим CIDR) и сохраняются в `lists\ipset-auto-user.txt`;
   - домены из `list-exclude*.txt` и IP из `ipset-exclude*.txt` не добавляются;
   - существующие строки и комментарии сохраняются, дубликаты не создаются,
     запись атомарная (временный файл + переименование).
   - если домен уже есть в hostlist — IP не добавляются, сообщение прямо
     говорит, что причина, вероятно, в стратегии; приватные, loopback,
     multicast и link-local IP отбрасываются.
4. После добавления нужен перезапуск zapret. В GUI кнопка «Починить доступ к
   сайту» делает это сама: проверка → добавление → перезапуск (служба /
   запущенный winws / выбранная стратегия) → повторная проверка. Если после
   перезапуска сайт всё ещё не открывается — подсказка запустить тесты.
   Каждое авто-добавление пишется в `lists\auto-sites.json`; в GUI вкладки
   «Сайты» есть журнал и кнопка «Удалить» (убирает добавленные домены и IP).
   Кнопка «Проверить цели targets.txt» прогоняет все URL из targets.txt.
5. `ipset-auto-user.txt` переживает `update-ipset`/`update-lists`: после
   скачивания списка автоIP возвращаются в `ipset-all.txt` (`ReapplyAutoIPs`).

Проверка модуля:

```powershell
go test ./internal/sitelist ./internal/update ./internal/winproc -v
.\zapretctl.exe --root .. check-site -no-add -timeout 8s https://example.com
.\zapretctl.exe --root .. check-site -timeout 8s https://www.youtube.com
```

В GUI вкладка «Сайты» даёт то же самое: поле адресов, флажок добавления,
таймаут, таблица «загружается / добавлен / исключён / не загружается» и что
именно изменено. Модуль проверяется юнит-тестами с подменёнными Probe и
LookupIP (без сети), а также вручную в изолированной копии каталога.

### Тесты

`test` — порт `test zapret.ps1`. Перед началом через WMI (`Win32_Process`)
сохраняется список запущенных `winws.exe` (PID, путь, командная строка). Для
каждой стратегии: `taskkill winws.exe`, запуск, пауза `-init`, проверки,
остановка. В конце (через `defer`, в том числе при ошибке или отмене) ранее
работавшие экземпляры запускаются снова; дубликаты пропускаются. Экземпляр,
запущенный zapretctl из стратегии, стартует по текущим аргументам стратегии и с
логом (процессу `loghost` передаётся имя стратегии, снимок находит его по PID
родителя), прочий — с прежней командной строкой. Если служба `zapret`
установлена, тесты отказываются работать —
как и PowerShell-версия. Отмена из GUI прерывает ожидание и проверки, затем
выполняет восстановление.

- **standard** — цели из `utils\targets.txt`: HTTP(S) через `Range: bytes=0-0`,
  плюс ICMP для `PING:...` через системный `ping.exe -n 1 -w <таймаут>`.
  Проверки идут параллельно (`-workers`), таймаут `-timeout`.
- **DPI checkers** (`-dpi`) — suite `hyperion-cs.github.io/dpi-checkers/ru/tcp-16-20/suite.v2.json`
  (или один хост через `-host`). Для каждой цели POST 64 КБ случайных данных
  через HTTP/1.1, TLS 1.2 и TLS 1.3. Статусы: `OK` (получен HTTP-ответ),
  `FAIL`, `UNSUP` (сервер не поддерживает протокол), `LIKELY_BLOCKED` (часть
  данных ушла, ответа нет, таймаут). Это эвристика, как и в PowerShell-версии.

Отчёт с аналитикой и лучшей стратегией сохраняется в
`utils\test results\test_results_<дата>_<время>.txt`.

### Служба и логи

`install` повторяет `service.bat`: удаляет старую службу `zapret`, создаёт
новую с `binPath = "<корень>\bin\winws.exe" <аргументы>`, автозапуск,
запускает; если службу не удалось запустить, она удаляется. Путь и аргументы
экранирует `mgr.CreateService` (`syscall.EscapeArg`). Стратегия, из которой
установлена служба, запоминается там же, где её пишет `service.bat`
(`HKLM\SYSTEM\CurrentControlSet\Services\zapret`, значение
`zapret-discord-youtube`) — по нему автообновление и откат пересоздают службу
с новыми аргументами, а `service.bat` и zapretctl понимают установки друг
друга. `status` читает состояние через SCM API — не зависит от языка Windows и
работает без администратора. Службы `WinDivert`/`WinDivert14` не удаляются.
`run` не даёт запустить второй winws.exe и не запускает вручную, если
установлена служба zapret. Пути к Lua-файлам в `%YoutubeWSOptions%`
подставляются абсолютные: у службы рабочим каталогом не `bin`, и относительный
`..\lua\` она не найдёт. `run` и `install` создают отсутствующие
пользовательские списки `lists\*-user.txt` (в релизе их нет — их создаёт
`service.bat`, а стратегии на них ссылаются).

Вывод движка, запущенного через `zapretctl`/GUI, пишется в
`utils\logs\winws-<дата>-<время>.log` через псевдоконсоль (ConPTY): сборка
winws сделана в cygwin и при выводе в файл буферизует весь вывод, поэтому лог
оставался пустым. Движок запускает служебный процесс `zapretctl loghost` — он
держит псевдоконсоль, убирает из потока последовательности терминала и живёт,
пока работает движок. При запуске через службу SCM вывод не перехватывается.
В Windows 11 Insider 26300 у `CreatePseudoConsole` пять параметров вместо
документированных четырёх (`fiveArgABI` в `internal/winws/console.go` различает
такую сборку по коду переходника).

### Диагностика

`diagnose` и вкладка «Диагностика» в GUI выполняют только чтение. В отличие
от исходного `service.bat`, они **не** удаляют WinDivert/конфликтующие службы,
не очищают кэш Discord и не включают TCP timestamps — только сообщают о
проблемах и дают ссылки.

## Структура

```
zapretctl/
  cmd/zapretctl/main.go         CLI: команды и вывод
  cmd/zapretctl/version.go      версия zapretctl (appVersion)
  cmd/zapretctl/winres/         иконка и версия для свойств exe (go-winres)
  cmd/zapretctl/menu.go         терминальное меню
  cmd/zapretctl/tests.go        прогон стратегий, отчёты, DPI/standard
  cmd/zapretctl/gui.go          окно WebView2, single-instance, UAC-перезапуск
  cmd/zapretctl/gui_api.go      JSON-API для окна, фоновые задачи, фильтры
  cmd/zapretctl/gui_assets/     index.html, style.css, app.js (embed)
  cmd/zapretctl/gui_default_*   выбор поведения без аргументов (тег gui)
  internal/zapret/layout.go     корень, пути, Game Filter, IPSet Filter, авто-проверка
  internal/strategy/bat.go      разбор general*.bat → Strategy{Name, Args}
  internal/winservice/          служба через SCM API (статус, команда из реестра, стратегия, Install/Uninstall)
  internal/winws/               запуск/остановка, псевдоконсоль и лог (console.go), снимок Win32_Process
  internal/update/              ipset, hosts, проверка версии, скачивание релиза
  internal/probe/               targets.txt, HTTP и ICMP-проверки
  internal/dpi/                 DPI checkers (suite.v2.json)
  internal/diag/                неразрушающая диагностика
  internal/fileutil/            атомарная запись файлов (временный файл + переименование)
  internal/sitelist/            проверка сайтов и автодобавление в hostlist/ipset
  internal/winproc/             скрытие консольных окон дочерних процессов
  third_party/go-webview2/      форк go-webview2 (исправлена проверка HRESULT)
```

### Почему в проекте форк go-webview2

В `third_party/go-webview2/pkg/edge/chromium.go` исправлена проверка HRESULT:
библиотека проверяла `int64(res) < 0`, из-за чего 32-битный код ошибки
`0x8000xxxx` выглядел положительным и вместо сообщения об ошибке был nil-pointer
panic. Теперь проверяется `int32(res) < 0` и выводятся реальные коды. Подключён
через `replace github.com/jchv/go-webview2 => ./third_party/go-webview2`.

## Известные ограничения

- GUI/CLI только для Windows: WinDivert, SCM, WMI, WebView2.
- Автообновление не перезаписывает пользовательские данные и при ошибке
  наката пытается перезапустить ранее работавший zapret; ручной откат —
  `rollback-update`.
- Диагностика не исправляет ничего сама: исправления (WinDivert, конфликтующие
  службы, TCP timestamps, кэш Discord) запускаются только по кнопке с
  подтверждением и требуют прав администратора.
- Тесты останавливают запущенный вручную winws.exe; при отмене/ошибке он
  восстанавливается, но если процесс был запущен службой — тесты не стартуют.
- Живой тест DPI обращается к сети: `ZAPRETCTL_LIVE_DPI=1 go test ./internal/dpi -run TestLiveSuite -v`.

## Настройки, темы, журнал

- `zapretctl.json` в корне zapret: выбранная стратегия, `autoInstallUpdates`,
  тема (`dark`/`light`), `testInit`, `testTimeout`, `testWorkers`,
  `siteTimeout`, `siteAdd`. Файл читается/пишется через Go-API, поэтому выбор
  сохраняется между запусками (localStorage в WebView2 data:-странице недоступен).
  Автообновление включено по умолчанию: GUI проверяет версию при запуске и раз
  в 6 часов; при найденной новой версии запускается задача `auto-update`.
- Светлая тема переключается кнопкой в боковой панели; горячие клавиши
  Ctrl+1…6 переключают вкладки.
- Трей: иконка с меню «Открыть окно», «Свернуть окно», «Выход»; в боковой
  панели есть кнопка «Свернуть в трей». Если в среде нет доступа к
  Shell_NotifyIcon, сворачивание отключается, чтобы окно нельзя было потерять.
  Закрытие окна крестиком, как и раньше, завершает приложение.
- Домашняя вкладка показывает фактическую команду службы (`ImagePath` из
  раздела службы в реестре: `QueryServiceConfig` для командных строк полной
  стратегии, 5–7 КБ, завершается ошибкой 1734), кнопку «Показать
  последний лог» (последние ~64 КБ `utils\logs\winws-*.log`); старые логи
  (свыше 30) удаляются при запуске.
- Диагностика: кнопка «Сохранить отчёт» пишет текст в
  `utils\test results\diagnostics-<дата>.txt`.
- CI: `.github/workflows/ci.yml` (go vet, go test, сборка CLI и GUI).

### Релиз

1. В `cmd/zapretctl/version.go` обновите `appVersion`, в `CHANGELOG.md`
   добавьте раздел `## X.Y.Z` — по нему собираются заметки о релизе.
2. Закоммитьте и поставьте тег: `git tag vX.Y.Z && git push origin vX.Y.Z`.
3. `.github/workflows/release.yml` проверит, что версия в коде совпадает с
   тегом, прогонит тесты, соберёт оба exe с иконкой и версией и приложит к
   релизу `zapretctl-X.Y.Z-windows-amd64.zip` вместе с `SHA256SUMS.txt`.

## Лицензия

Код zapretctl распространяется по MIT (файл `LICENSE`, © WildeSR98). Входит
форк `third_party/go-webview2` — MIT, © его авторы (см. `LICENSE` в его
каталоге). Сам дистрибутив zapret-discord-youtube и движок zapret — отдельные
проекты со своими лицензиями; zapretctl их только запускает.
