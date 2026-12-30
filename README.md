# Memos plugin for ihub (Go)

Standalone pure-Go external plugin for ihub: read and write [Memos](https://github.com/usememos/memos)
notes without leaving ihub. Standard library only (`CGO_ENABLED=0`), communicating with the ihub host
via the standard external-plugin HTTP transport (`kit`).

把 Python 插件 `memos` 忠实移植为独立的纯 Go 外部插件：标准库零第三方依赖、单二进制运行，凭据保存在宿主配置根目录的 `.env`
（`IHUB_MEMOS_INSTANCE` / `IHUB_MEMOS_TOKEN`），与旧版路径保持一致。

## Build, test, install

```bash
make vet        # CGO_ENABLED=0 go vet ./...
make test       # CGO_ENABLED=0 go test -race -count=1 ./... (offline httptest mock)
make build      # bundle in dist/memos/ (binary + manifest.json + panel/)
make install    # $(IHUB_BIN) plugin install --force $(CURDIR)/dist/memos (run manually)
```

## Endpoints

- `GET /api/memos/config` — `{ ok, config: { configured, instance, config_path, token_set } }` (token never returned)
- `POST /api/memos/config` — body `{ "instance": "...", "token": "..." }`, validates `http(s)://` scheme and writes `.env`
- `GET /api/memos?day=today&limit=100` — `day` accepts `today`, `yesterday`, `all`, or `YYYY-MM-DD`;
  `limit` is 1–500. Returns `{ ok, day, count, total_fetched, items }`, newest first, with `tags` and `preview`.
- `POST /api/memos` — body `{ "content": "..." }`, posts `{"content", "visibility": "PRIVATE"}` upstream
  and returns `{ ok, memo: { id, content, time } }`.
- `GET /api/memos/assets/{name}` — serves static files from `<IHUB_PLUGIN_DIR>/panel/` with proper MIME.
- `GET /api/settings` — `{ ok, settings: { ui_language } }` for panel language detection.

There are no wall tiles (`wall_cells` is empty in the legacy plugin). Errors follow the legacy bridge
convention: HTTP `400` with `{ "ok": false, "error": "...", "hint": "..." }` (bilingual `en` / `zh-CN`),
and HTTP `422` for invalid query/body parameter types or bounds.

## Configuration

Credentials live in `<config-root>/.env` where `<config-root>` resolves in order:
parent directory of `IHUB_SETTINGS_FILE` > `IHUB_CONFIG_DIR` > `~/.ihub` (`kit.ConfigRoot()`).
Existing keys in `.env` are preserved on save.

## Layout

- `main.go` — HTTP routes, Memos upstream client (pagination, filtering), error envelopes, static assets
- `config.go` — `.env` parsing/writing and credential helpers
- `i18n.go` — embedded `locales/en.json` and `locales/zh-CN.json` translations
- `kit/kit.go` — shared external-plugin transport (`IHUB_LISTEN`, `X-IHub-Token`, `/health`)
- `manifest.json` — external plugin manifest (`api_prefixes: ["/api/memos"]`, `panel: "panel"`)
- `panel/` — self-contained web panel served by the host

## License

MIT (see `LICENSE`).
