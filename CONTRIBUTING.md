# Contributing · Как помочь проекту

## English

Thanks for wanting to improve Krilvox!

1. Open an issue first for non-trivial changes (bug reproductions, feature
   ideas, screenshots help a lot).
2. Fork the repository and create a branch from `main`:
   `feat/short-name` or `fix/short-name`.
3. Keep changes focused and follow the existing structure:
   `internal/supervisor` for coordination, `internal/platform` for Windows
   networking, `frontend` for UI, `internal/torproxy` for Tor.
4. Run the checks before opening a PR:

   ```sh
   gofmt -w .
   go test ./internal/...
   go vet ./...
   node --check frontend/app.js frontend/i18n.js
   ```

   Windows build check:

   ```sh
   GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -tags production -ldflags "-H windowsgui -s -w" -o Krilvox.exe .
   ```

5. PR description: what changed, why, how it was tested on Windows, and
   screenshots for UI changes. Keep commit messages in English.
6. UI texts must be added to both Russian and English in `frontend/i18n.js`.

By contributing you agree that your changes are licensed under the MIT License.

## Русский

Спасибо, что хочешь улучшить Krilvox!

1. Для существенных изменений сначала открой issue (воспроизведение бага,
   идея, скриншоты очень помогают).
2. Форкни репозиторий и создай ветку от `main`: `feat/кратко` или `fix/кратко`.
3. Держи изменения небольшими и следуй структуре проекта:
   `internal/supervisor` — координация, `internal/platform` — сетевое API
   Windows, `frontend` — интерфейс, `internal/torproxy` — Tor.
4. Перед PR выполни проверки:

   ```sh
   gofmt -w .
   go test ./internal/...
   go vet ./...
   node --check frontend/app.js frontend/i18n.js
   ```

   Проверка сборки под Windows:

   ```sh
   GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -tags production -ldflags "-H windowsgui -s -w" -o Krilvox.exe .
   ```

5. В описании PR: что изменено, зачем, как проверено на Windows, скриншоты
   для изменений интерфейса. Сообщения коммитов — на английском.
6. Тексты интерфейса добавляй сразу на русском и английском в `frontend/i18n.js`.

Отправляя изменения, ты соглашаешься, что они распространяются под лицензией MIT.
