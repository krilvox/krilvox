<p align="center"><img src="assets/branding/logo.png" width="120" alt="Krilvox"></p>

<h1 align="center">Krilvox</h1>

<p align="center">WireGuard · AmneziaWG 3.1 · Xray · Tor — VPN-клиент для Windows в одном окне.</p>

<p align="center">
  <a href="https://github.com/krilvox/krilvox/releases/latest"><img src="https://img.shields.io/github/v/release/krilvox/krilvox?label=release&color=e11d2d" alt="Последний релиз"></a>
  <a href="https://github.com/krilvox/krilvox/releases"><img src="https://img.shields.io/github/downloads/krilvox/krilvox/total?label=downloads&color=e11d2d" alt="Загрузки"></a>
  <a href="https://github.com/krilvox/krilvox/actions/workflows/release.yml"><img src="https://github.com/krilvox/krilvox/actions/workflows/release.yml/badge.svg" alt="Сборка"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/krilvox/krilvox?color=e11d2d" alt="Лицензия"></a>
  <img src="https://img.shields.io/badge/platform-Windows%2010%2F11-0078d4" alt="Платформа">
</p>

<p align="center"><a href="README.md">English</a> · <b>Русский</b></p>

![Превью Krilvox](assets/branding/preview.png)

Krilvox — клиент для Windows 10/11 с **WireGuard**, **AmneziaWG 3.1** и **Xray** и встроенным режимом **Tor** в одном окне. Несколько туннелей могут работать одновременно: единый координатор управляет маршрутами, метриками, DNS, kill switch и переключением, чтобы движки не мешали друг другу.

## Возможности

- **Три движка в одном окне.** WireGuard и AmneziaWG работают в службе Windows (`kr-…`) с адаптером Wintun; Xray — с TUN-инбаундом (`krxNN`) и локальным SOCKS5. Внешние `xray.exe`, `tunnel.dll` и службы WireGuard не нужны.
- **Единый план маршрутов.** Приоритеты профилей, основной туннель для DNS, bypass-маршруты к серверам через физический шлюз, проверка конфликтов (второй туннель с тем же префиксом не подключается с понятной ошибкой, а не тихо перекрывает) и полное покрытие устройства (`0.0.0.0/0`), включая WSL2 в NAT-режиме.
- **Split-туннели и маски хостов.** Переопределение маршрутов на профиль и `Host masks` вида `*.example.com`: IP-адреса разрешаются и направляются в туннель, список периодически обновляется.
- **Прозрачный режим Tor.** Включи тумблер Tor при подключённом полноценном VPN — весь трафик устройства пойдёт VPN → Tor через TUN-интерфейс, без настройки прокси в приложениях. Локальный SOCKS5 остаётся доступен на `127.0.0.1:19050` (или следующем свободном порту). Tor работает только через VPN и останавливается сразу при выключении Tor или VPN.
- **Цепочки Tor с флагами.** Карточка Tor показывает построенные цепочки guard → middle → exit с флагами стран и позволяет перестроить их одной кнопкой.
- **Kill switch.** Правила firewall и снятие физических маршрутов по умолчанию; активен только при туннеле с полным покрытием и снимается автоматически, если туннель пропал.
- **Импорт чего угодно.** WireGuard / AmneziaWG `.conf`, Xray JSON, share-ссылки (`vless://`, `vmess://`, `trojan://`, `ss://`), вставка текста или файлов.
- **Подписки.** Форматы Happ / v2rayN / Clash, base64-списки ссылок, массивы Xray JSON, Clash YAML, автообновление при старте и каждые 6 часов, выбор и подключение сервера прямо в подписке.
- **AmneziaWG 3.1.** `S3/S4`, ключи защиты заголовков и пакетов, padding, таймеры rekey и keepalive, `I1–I5` и другие параметры AWG.
- **Удобство.** Счётчики трафика и график скорости, тест скорости (работает на медленных каналах), редактор конфигов с подсветкой и живой проверкой, история из 48 точек, журнал, диагностика маршрутов/движков/WSL.
- **Два языка.** Русский и английский интерфейс, светлая и тёмная темы, пять акцентных цветов, выбор эмодзи в редакторе.
- **Самообновление**, автовосстановление туннелей после перезапуска, чистый выход с уборкой «сирот» (службы, адаптеры, маршруты, DNS, правила firewall) и watchdog, сохраняющий диагностику при зависании интерфейса.

## Загрузка

| Платформа | Файл | Примечание |
|---|---|---|
| **Windows 10/11 x64** | [`Krilvox-<version>-win64-setup.exe`](https://github.com/krilvox/krilvox/releases/latest) | Установщик с ярлыками и деинсталлятором; движки встроены |
| Linux x64 | `Krilvox-<version>-linux-amd64` | Превью: интерфейс работает, сетевой слой только для Windows |
| macOS arm64 / x64 | `Krilvox-<version>-macos-*.dmg` | Превью: интерфейс работает, сетевой слой только для Windows |

Контрольные суммы приложены к каждому релизу в `SHA256SUMS.txt`.

## Быстрый старт

1. Скачай и запусти `Krilvox-<version>-win64-setup.exe`. Установщик ставит Krilvox в `C:\Program Files\Krilvox`. Права администратора запрашиваются манифестом (нужны для туннелей, маршрутов, DNS и firewall).
2. Добавь туннель: **Добавить туннель ▾ → Импорт из файла…**, **Вставить конфиг…** или **Добавить подписку…**.
3. Выбери туннель в списке слева и нажми **Подключить** (двойной клик переключает, правая кнопка — действия).
4. **Редактировать** открывает редактор конфига; **Журнал** показывает лог приложения. Язык, тема и акцент — в **Добавить туннель ▾ → Kill Switch & WSL…** или в шапке.

Закрытие окна сворачивает Krilvox в трей; туннели продолжают работать. Полный выход — в меню трея.

### Tor

1. Подключи профиль с полным покрытием устройства (`0.0.0.0/0`).
2. Включи тумблер **Tor** в карточке Tor.
3. Когда статус станет **Активен: VPN → Tor**, весь системный трафик идёт через Tor, а в карточке появятся цепочки. Кнопка **Обновить цепочки** перестраивает их.
4. Локальный SOCKS5-прокси `127.0.0.1:19050` (или показанный порт) доступен отдельным приложениям:
   `curl -x socks5h://127.0.0.1:19050 https://api.ipify.org`

Tor работает только при подключённом полноценном VPN; для split-профилей карточка Tor не показывается.

## Как это устроено

```
main.go                    точка входа: KVService, режим --tunnel-service
service_windows.go         диспетчер режима службы SCM
internal/awgtunnel/        служба AmneziaWG/WireGuard: Wintun, UAPI, конфиг
internal/engine/           запуск/остановка туннелей: служба SCM, встроенный Xray, копия хоста службы
internal/supervisor/       координатор: подключение, маршруты, DNS, kill switch, Tor TUN, подписки, обновления
internal/platform/         сетевой снимок (winipcfg), операции с маршрутами/DNS/firewall, WSL
internal/torproxy/         встроенный клиент Tor: SOCKS5, цепочки, кэш консенсуса
internal/wgcfg/            разбор WireGuard/AmneziaWG INI и runtime-конфиг
internal/xraycfg/          разбор Xray JSON и сборка runtime (TUN + SOCKS + DNS + правила)
internal/sub/              подписки и разбор share-ссылок
internal/profiles/         профили: метаданные, разбор, имена туннелей, маски хостов, маршруты, DNS
internal/routing/          план маршрутов по приоритетам и проверка конфликтов
internal/store/            %ProgramData%\Krilvox: профили, настройки, подписки
internal/updater/          манифест обновлений, загрузка, sha256, установка ZIP
internal/geoip/            встроенная таблица IP→страна для флагов цепочек Tor
internal/model/            общие типы состояния для интерфейса
frontend/                  интерфейс (HTML/CSS/JS встроен в exe; i18n, темы, флаги)
packaging/                 манифест Windows, ресурсы, установщик NSIS
```

- **AWG/WG:** runtime-конфиг с `Table = off`; служба SCM с именем туннеля запускает тот же `Krilvox.exe --tunnel-service`, создаёт адаптер Wintun, назначает адреса/MTU; маршруты, метрики и DNS применяет супервизор.
- **Xray:** runtime-конфиг с TUN-инбаундом, локальным SOCKS5, DNS-outbound и правилом порта 53; ядро работает внутри процесса, ждёт появления адаптера и затем добавляет маршруты.
- **Tor:** встроенный клиент строит цепочки через VPN и поднимает SOCKS5; прозрачный режим запускает TUN-роутер Xray с маршрутом по умолчанию в Tor и закрепляет соединения Tor к узлам за VPN-интерфейсом `/32`-маршрутами.

## Сборка из исходников

Требуется инструментарий из `go.mod`; Node.js — только для необязательной проверки синтаксиса JS.

```sh
# Windows (кросс-компиляция)
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -tags production -ldflags "-H windowsgui -s -w" -o Krilvox.exe .

# Linux (нужны libgtk-3-dev, libwebkit2gtk-4.1-dev, pkg-config)
CGO_ENABLED=1 go build -tags production -ldflags "-s -w" -o Krilvox .

# macOS
CGO_ENABLED=1 go build -tags production -ldflags "-s -w" -o Krilvox .

# Тесты
go test ./internal/...
go vet ./...
```

Ресурсы Windows (манифест администратора, иконка, версия) собираются из `packaging/win/rsrc.rc` в `rsrc_windows_amd64.syso`:

```sh
(cd packaging/win && x86_64-w64-mingw32-windres -i rsrc.rc -O coff -o ../../rsrc_windows_amd64.syso)
```

CI (`.github/workflows/release.yml`): тесты на каждый push/PR; по тегу `v*` (или ручному запуску с версией) собирает установщик Windows, сборки Linux и macOS, затем создаёт GitHub Release с `SHA256SUMS.txt`.

## Данные и приватность

`%ProgramData%\Krilvox\` (доступ только у SYSTEM и Administrators):

| Путь | Назначение |
|---|---|
| `profiles\<id>\meta.json`, `config.conf` / `config.json` | профили и конфиги |
| `subscriptions.json` | подписки (URL, профили, время обновления, автообновление) |
| `runtime\<id>\` | runtime-конфиг активного туннеля |
| `engines\<component>\` | ассеты движков и `VERSION` |
| `service\<hash>\` | копия хоста службы туннеля (`Krilvox.exe`, `wintun.dll`) |
| `state\killswitch.json` | сохранённое состояние kill switch для восстановления |
| `logs\` | `krilvox.log` (+ копия в `%LOCALAPPDATA%\Krilvox\logs`), `crash.log`, `tunnel-<name>.log`, `tor.log`, `hang.txt` |
| `settings.json` | настройки (kill switch, выбранный профиль, язык, тема, акцент, тумблер Tor) |

Телеметрия не собирается. Krilvox обращается только к твоим адресам (VPN-серверы, подписки, манифест обновлений) и узлам сети Tor. Флаги GeoIP определяются локально по встроенной таблице.

## Как помочь проекту

Issues и pull requests приветствуются — см. [CONTRIBUTING.md](CONTRIBUTING.md). Для сообщений об уязвимостях — [SECURITY.md](SECURITY.md). История изменений — в [CHANGELOG.md](CHANGELOG.md).

## Лицензия и благодарности

Krilvox распространяется под [лицензией MIT](LICENSE).

- Код службы AmneziaWG основан на `amneziawg-windows` (MIT).
- Xray-core встроен как модуль (MPL-2.0).
- Клиент Tor основан на `tor-go`.
- Флаги стран из `flag-icons` (MIT); данные геолокации IP — [DB-IP](https://db-ip.com) Lite (CC BY 4.0).
