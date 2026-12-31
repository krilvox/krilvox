# Security Policy · Политика безопасности

## English

Please do not report security vulnerabilities in public issues. Use GitHub
**Security → Report a vulnerability** (private security advisory) for the
repository [krilvox/krilvox](https://github.com/krilvox/krilvox/security/advisories/new).

Include the affected version, Windows version, reproduction steps and, if
possible, logs from `%ProgramData%\Krilvox\logs\` with secrets removed.
We will acknowledge the report and keep you updated on the fix.

Krilvox stores profiles, keys and runtime configs in
`%ProgramData%\Krilvox\`, which is restricted to SYSTEM and Administrators.
Never attach private keys or full configs to public reports.

## Русский

Пожалуйста, не сообщайте об уязвимостях в публичных issues. Используйте
GitHub **Security → Report a vulnerability** (приватный security advisory)
в репозитории [krilvox/krilvox](https://github.com/krilvox/krilvox/security/advisories/new).

Укажите затронутую версию, версию Windows, шаги воспроизведения и, если
возможно, логи из `%ProgramData%\Krilvox\logs\` без секретов. Мы подтвердим
получение и будем держать в курсе исправления.

Krilvox хранит профили, ключи и runtime-конфиги в `%ProgramData%\Krilvox\`
с доступом только для SYSTEM и Administrators. Не прикладывайте приватные
ключи и полные конфиги к публичным сообщениям.
