# AGENTS

## Workflow Rules

1. Before starting any new requirement, read this file first.
2. After finishing a requirement, append/update the "Experience Log" section.
3. Keep default behavior backward-compatible unless the requirement explicitly says otherwise.
4. For security-sensitive routing/auth changes, add tests before claiming completion.

## Iterative upgrades (patch-style)

- Treat new behavior as **additive patches**: small, reviewable diffs, one concern per change when possible.
- **Compatibility first**: existing configs and default-off code paths must keep working; gate new behavior behind config flags or explicit opt-in when breaking risk exists.
- Prefer extending existing modules (`app/config`, `app/router`, `app/admin/...`) over parallel implementations; avoid copy-paste handlers.
- After each patch: run `go test ./...`, `go test -tags=integration ./...`, and `go vet ./...` before merge.

## Test strategy

### Unit tests

- **Config**: `app/config/*_test.go` — validation, defaults, admin entry safety.
- **Admin domain**: `app/admin/bootstrap/*_test.go`, `app/admin/service/*_test.go` — DB bootstrap, auth, RBAC resolution in isolation.
- **Service lookups**: `app/service/*_test.go` — `httptest` fakes for the `services.*` backends (permissions/open_id), asserting call counts and that the request path never blocks on `time.Sleep`.

### Integration tests

- **Router + HTTP**: `app/router/*_test.go` — `httptest` against `router.New` + `defaults.Application()`; covers route registration, auth middleware interaction, admin on/off.
- **Full app wiring** (build tag `integration`): `app/connect_integration_test.go` — `Connect.Setup` then `TestHTTPHandler()` (see `export_test.go`) to exercise the same path as production **except listening** (OAuth2 register, embed loading, bootstrap, router).

Run integration-only file with the Go **`-tags`** flag (plural), not `-tag`:

```bash
go test -tags=integration ./...
```

Default `go test ./...` still runs unit + router tests; tagged tests are skipped unless you pass `-tags=integration`.

### Naming

- Prefix full-stack checks with `TestIntegration_` in `connect_integration_test.go`.
- Keep regression tests for **default mode** (`admin.enabled` false) whenever touching router or admin.

## Experience Log

### 2026-04-09 - Connect.Setup + integration tests

- Added `Connect.Setup` so tests can run full wiring without `Run` (listen).
- `app/connect_integration_test.go` locks default-mode backward compatibility and admin-mode login + API after `Setup`.
- `TestSetup_RejectsAdminEnabledWithoutCredentials` uses `Setup` (fails before listen).

### 2026-04-09 - Integration build tag

- `app/connect_integration_test.go` is behind `//go:build integration`; run with `go test -tags=integration ./...`.

### 2026-04-09 - Admin package layout

- Built-in admin code lives under `app/admin/`. Import path: `github.com/go-zoox/connect/app/admin/...`.
- `app/router` and `app/app` import `app/admin/bootstrap`, `app/admin/api`, `app/admin/static`.

### 2026-04-08 - Built-in Admin + DB rollout

#### What worked

- Keep built-in admin strictly config-gated (`admin.enabled`) and default-off.
- Fail fast at startup for invalid admin config (root credentials, DB driver/DSN, unsafe admin entry).
- Use `gormx` + `AutoMigrate` + idempotent root-user seed for fast bootstrap.
- Add route-switch tests for `admin.enabled=true/false` to prevent regressions.

#### Pitfalls found and fixed

- Do not expose admin data APIs on public built-in prefix (`/api/_/*`).
- Do not allow `admin.entry` to overlap `/api` tree, auth paths, `/`, or backend prefix; otherwise auth ignore rules can bypass protection.
- RBAC resolution must ignore soft-deleted roles/groups.
- Admin login cannot be a stub success path; it must validate credentials.

#### Implementation guardrails for future requirements

- When introducing a new path that may be ignored by auth middleware, validate path safety in config.
- Any new admin endpoint must be tested in both modes:
  - `admin.enabled=false` (legacy behavior unchanged)
  - `admin.enabled=true` (admin behavior active)
- Public-prefix APIs should only expose explicitly safe endpoints.
- Document user-facing changes in `README.md` and add focused docs under `docs/`.

### 2026-09-11 - Permissions inside X-Connect-Token

#### What worked

- `user.User.Encode/Decode` now carries the `permissions` claim, so upstream services behind the gateway resolve authorization from the token instead of calling back into the permissions service.
- Permissions are filled by `fillPermissions` right before each `X-Connect-Token` is signed (routes with `backend.secret_key`, upstream mode, frontend + backend mode), reusing the cached `service.GetPermission`.
- Tests: `user/user_test.go` locks the claim round trip; `app/router/router_upstream_token_test.go` asserts the header received by the upstream really contains the permissions.

#### Pitfalls found and fixed

- A permissions lookup failure must not break the request: it is logged and leaves permissions empty, which upstream services treat as deny-by-default.
- Proxy handlers cannot be exercised with `httptest.NewRecorder()` — the proxy needs a `http.CloseNotifier` capable `ResponseWriter`, use `httptest.NewServer`.

### 2026-09-11 - Where permissions come from

- `user.User.Permissions` was already filled by `service.GetUser`: the user service response (`result`) is unmarshalled into the user struct, and doreamon's resource service answers `result.permissions` (its `/oauth/user`, reached as `api.zcorky.com/user`, returns `{...user, permissions}`).
- The permissions service (`services.permissions.service`, default `https://api.zcorky.com/permissions`) is a second source and is only asked when the user service answered no permission. In the doreamon gateway (`config/gateway.yml`) no `permissions` service is mounted at all, so that default URL 404s; the app scoped endpoint is `https://api.zcorky.com/oauth/app/permissions` (gateway `oauth` service -> resource `/oauth`).
- The doreamon permission values are application scoped codes built from `role.permissions` + `role.menuPermissions` (for example `global.system.permissions`), not literals like `ADMIN`.
- `@znode/connect` (the Node side decoding `x-connect-token`, used by the doreamon resource service) only reads `id/nickname/avatar/email/username`, the extra `permissions` claim is additive and does not break it.

### 2026-10-13 - Request path latency: permission negative cache + no sleeps

#### Context (measured on a production gateway)

- On a connect gateway in upstream mode, connect's own endpoints (`/api/user`, `/api/config`, `/api/_/built_in_apis`) answered in 52-68ms, while **every** request going through the upstream fallback took 0.6-0.7s. `/api/permissions` (which only performs the permissions lookup) took 0.57-0.69s and failed with 401 every time.
- Root cause: that account answered `permissions: []` from the user service, so `fillPermissions` resolved permissions for every proxied request, and a **failed lookup was never cached** — one extra external round trip per request. Accounts with inline permissions short-circuit at `router.fillPermissions` and never pay it ("only my account is slow").

#### What worked

- `service.GetPermission` now negative-caches failures (`permissions:failed:<token>`, `permissionFailureCacheTTL` = 30s): a broken permissions service costs at most one external lookup per token per window instead of one per request.
- `service.GetUser` no longer `time.Sleep(3s)` on the request path, and skips the feishu open id lookup when the session has no oauth2 provider (`GetProvider(ctx) == ""`, password/none mode) — that lookup could never succeed there. The lookup is kept for oauth2 sessions.
- Removed the three 1s sleeps in `app/middleware/auth.go` (token/user/app check failures) and the 1s sleep in `app/middleware/oauth2.go` (state mismatch): throttling sleeps must not live on the request path.
- Tests (all three fail on the previous code): `app/service/permission_test.go` (one external call for 3 lookups, failure and success), `app/service/user_test.go` (open id skipped without provider, still resolved with one, `GetUser` does not block), `app/router/router_permission_lookup_test.go` (3 proxied requests of one account => 1 permissions call).
- `startConnect` in `app/router/router_upstream_token_test.go` now accepts `options ...func(*zoox.Application)`, so tests can inject session setup/SecretKey before the router is mounted.

#### Pitfalls found and fixed

- Only remote failures are negative-cached (`fetch` error, non-200, unmarshal error). A local `oauth2.Get(provider)` error stays uncached: it is instant and caching it could hide a provider registered later.
- When probing a live gateway, `/api/permissions` returning 401 makes the handler call `service.DelToken(ctx)` and invalidate that session — do not reuse a real browser session for repeated probes of that endpoint.

### 2026-12-02 - Configurable 哆啦A梦 login site base url (`DOREAMON_BASE_URL`)

#### What worked

- One new optional setting drives the **whole** doreamon login flow: `oauth2[].base_url` in YAML or `DOREAMON_BASE_URL` (env wins; also `connect doreamon --base-url`). Default stays the legacy `https://login.zcorky.com`, so unset behavior is byte-identical.
- `app/config`: `AuthOAuth2.BaseURL`, `NormalizeBaseURL` (absolute http/https, trims trailing `/`, rejects query/fragment/userinfo), `ValidateAuthOAuth2` (base_url is doreamon-only), `Config.DoreamonBaseURL()`; `ApplyDefault` applies the env var to every `doreamon` entry and normalizes all entries.
- `app/service/oauth2.go`: `BuildOAuth2Config` derives `/v2/authorize`, `/token`, `/user`, `/v2/logout`, `/register` from the base url and builds a complete generic `oauth2.Config` (incl. `IDAttributeName=email`, scope `openid email profile`); `CreateOAuth2Client` uses `oauth2.New` when explicit urls exist and falls back to `oauth2/create` for other providers; `GetOAuth2Client(provider)` is now the single resolution point used by `app/middleware/oauth2.go` (login/callback/logout/register) and `app/service/user.go` (refresh token).
- QR device login (`app/api/core/qrcode`) follows `cfg.DoreamonBaseURL()` instead of the hardcoded const, so `{base}/api/qrcode/device/uuid|status|token` moves together with the login site.
- `app/app.go` fails fast: `handle()` runs `cfg.ValidateAuthOAuth2()` and returns `config validation failed: ...`; `registerOauth2()` registers via `service.BuildOAuth2Config`.
- Single source of truth (2026-12-02 follow-up, connect v1.21.1): `service.BuildOAuth2Config` no longer derives the doreamon endpoints itself — it calls `doreamon.NewConfig` from `github.com/go-zoox/oauth2` v1.10.0 (same derivation upstream) and only keeps the provider name as the registry key; the builder now returns `(*oauth2.Config, error)` and `registerOauth2` logs a warning and skips an entry it cannot build.

#### Pitfalls found

- `oauth2/create.Create` ignores URL fields for `doreamon` and rebuilds the hardcoded provider, so registering a config with a custom base url needs `oauth2.New` + a full `oauth2.Config`; `oauth2.New` returns an error (sometimes panic in older paths) when AuthURL/TokenURL/UserInfoURL/RedirectURI/ClientID/ClientSecret are empty.
- `oauth2.Register` is a **process-global** registry keyed by provider name and errors on duplicates (callers ignore it), so a second `Connect.Setup` in the same process kept the endpoints of the first registration. **Fixed**: connect now has its own provider registry — `service.RegisterOAuth2Config` / `service.GetOAuth2Config` (`app/service/oauth2.go`), filled by `app/app.go` `registerOauth2` and used by `GetOAuth2Client`, `service/{app,users,permissions,menu,openid}.go` and the login-provider metadata API; the upstream `oauth2.Register` call is kept best effort for external readers. A later setup now wins, and tests no longer need unique provider names just to vary endpoints (still useful to avoid cross-test coupling).
- `OAuth2` middleware needs a real `httptest.NewServer` (session cookie round trips) — `httptest.NewRecorder()` is not enough; use a cookie jar and `CheckRedirect: http.ErrUseLastResponse` to assert the 302 `Location`.
- Docs: `conf/config.yml.example` keeps the legacy single `oauth2:` mapping (no per-provider list), so `base_url` is documented only in `conf/config.oauth.yml.example` / `conf/config.full.example`.

#### Tests added

- `app/config/auth_test.go`: defaults, env-over-yaml precedence, trim/normalize table, `ValidateAuthOAuth2` table.
- `app/service/oauth2_test.go`: default urls equal the legacy `oauth2/doreamon` provider output (authorize/logout/register url parity), custom-base url derivation, provider-factory fallback.
- `app/middleware/oauth2_test.go`: e2e against a fake login site — `/login/doreamon` redirect, callback token+user exchange, session token, `/logout/doreamon`, `/register/doreamon`.
- `app/api/core/qrcode/qrcode_test.go`: the three device endpoints hit `{base}/api/qrcode/device/*`.
- `app/app_test.go`: `Setup` rejects an invalid base url and accepts a valid one.
- `app/service/oauth2_test.go`: `TestRegisterOAuth2Config_LastSetupWins` locks the "later setup wins" behavior of connect's registry.
- `app/connect_doreamon_e2e_test.go` (build tag `integration`): the end-to-end layer.
  - `TestIntegration_DoreamonBaseURL_LoginFlow`: real YAML file -> `config.Load` -> `DOREAMON_BASE_URL` override -> `Connect.Setup` -> real `httptest` gateway. Asserts the `/login/doreamon` redirect (base url, client_id, escaped redirect_uri, scope, state), the callback code exchange and userinfo call against a fake login site (`/token` form + `/user` Authorization header), the resulting session (`GET /api/user` 200 with the local user), the qrcode device API (`/api/_/qrcode/device/uuid`), and the logout/register redirects.
  - `TestIntegration_DoreamonBaseURL_Process`: builds `./cmd/connect` and runs `connect doreamon` as a real process three times — `DOREAMON_BASE_URL` env, `--base-url` flag, and neither (asserts the legacy `https://login.zcorky.com` default). Skipped with `-short`.
  - Run just this layer: `go test -tags=integration -run 'TestIntegration_DoreamonBaseURL' -v ./app/`.
  - Pitfall: `/v2/logout` and `/register` are **browser hops** — connect only builds the redirect, so a fake login site never receives them; assert the `Location`, not the site's received path list.

### 2026-12-19 - Path-level auth passthrough for self-authenticated upstreams

#### What worked

- New optional config `auth.passthrough_paths` / `AUTH_PASSTHROUGH_PATHS` (regex, empty by default) marks paths that must bypass Connect completely while preserving the original `Authorization` header. Intended for endpoints that validate their own bearer token, such as an MCP server.
- The Auth middleware skips login for matching paths; every forwarding path (upstream fallback, frontend+backend backend proxy and `routes` with `backend.secret_key`) checks the same matcher before reading a Connect token or injecting `X-Connect-Token`. Existing `AUTH_IGNORE_PATHS` semantics stay unchanged, so `is_ignore_paths_disabled` does not disable passthrough.
- Tests: `app/config/auth_test.go` covers env parsing; `app/router/router_auth_passthrough_test.go` covers upstream mode, backend mode, custom routes, exact matching, optional-auth compatibility and the authorization header round trip.

#### Pitfalls

- `AUTH_IGNORE_PATHS` only allows anonymous access when no Connect token can be read; a request carrying its own bearer token is still validated by Connect. Do not use `AUTH_IS_IGNORE_WHEN_HEADER_AUTHORIZATION_FOUND` as a path-level substitute because it bypasses auth globally.
- The passthrough paths are security-sensitive: the upstream must authenticate matching requests. Do not add Connect's own login, admin, built-in API or static paths to the list.
