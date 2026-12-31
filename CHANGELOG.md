# Changelog · История изменений

## 1.0.0 — 2026-12-31

First public release. · Первый публичный релиз.

### English

- One desktop client for **WireGuard**, **AmneziaWG 3.1** and **Xray** with a
  unified routing plan, priorities, split tunneling, host masks and kill switch.
- **Transparent Tor mode**: with a full-device VPN (`0.0.0.0/0`) connected and
  the Tor switch on, all device traffic is routed VPN → Tor through a TUN
  interface; Tor's own relay connections stay pinned to the VPN interface.
  The Tor card shows active circuits with country flags and can rebuild them.
- Local SOCKS5 proxy on `127.0.0.1:19050` (or the next free port) for apps.
- Subscriptions (Happ / v2rayN / Clash), share links, config editor with syntax
  highlighting, live validation, route/DNS overrides.
- Traffic counters, speed chart, speed test (works on slow links), bilingual
  Russian/English UI, light/dark themes and accent colors.
- Clean exit, orphan cleanup, auto-restore of tunnels after restart, built-in
  self-update, hang watchdog diagnostics.

### Русский

- Единый клиент для **WireGuard**, **AmneziaWG 3.1** и **Xray** с общим планом
  маршрутов, приоритетами, split-туннелями, масками хостов и kill switch.
- **Прозрачный режим Tor**: при подключённом полноценном VPN (`0.0.0.0/0`) и
  включённом тумблере Tor весь трафик устройства идёт VPN → Tor через
  TUN-интерфейс; соединения самого Tor к узлам закреплены за VPN-интерфейсом.
  Карточка Tor показывает активные цепочки с флагами стран и позволяет их
  перестроить.
- Локальный SOCKS5 `127.0.0.1:19050` (или следующий свободный порт) для приложений.
- Подписки (Happ / v2rayN / Clash), share-ссылки, редактор конфигов с
  подсветкой синтаксиса и проверкой, переопределение маршрутов/DNS.
- Счётчики трафика, график скорости, тест скорости (работает на медленных
  каналах), интерфейс на русском и английском, светлая/тёмная темы и акценты.
- Чистый выход, уборка «сирот», автоподключение туннелей после перезапуска,
  встроенное самообновление, watchdog-диагностика зависаний.
