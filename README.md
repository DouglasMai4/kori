# Kori

[![CI](https://github.com/douglasmai4/kori/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/douglasmai4/kori/actions/workflows/ci.yml)

> A Go toolkit for `net/http` — inspired by [Hono](https://hono.dev), made idiomatic in Go.

Kori adds four things to the standard library:

1. **Error return** — handlers return `error` instead of writing 500 by hand
2. **Binding helpers** — `BindQuery`, `BindJSON`, `BindPath`, `BindHeader`, `BindForm`, `BindMultipart`
3. **Response helpers** — `JSON`, `Text`, `NoContent`
4. **Route groups** — prefixes, middlewares, and shared options

`w http.ResponseWriter` and `r *http.Request` stay explicit. Kori registers routes on a plain `http.ServeMux`, and [works with Chi](#using-chi) too.

📖 **Documentation:** [kori.douglasmaia.dev.br](https://kori.douglasmaia.dev.br) · [Português](https://kori.douglasmaia.dev.br/pt-br/)

---

## Installation

```bash
go get github.com/douglasmai4/kori
```

Go 1.26+. Kori v1 keeps its API stable: see [what can change between versions](https://kori.douglasmaia.dev.br/introduction/compatibility/), including for `kori/openapi`, which is still v0.

Coming from v0.7 or earlier? See the [migration guide](./MIGRATION.md).

---

## Quick start

```go
package main

import (
    "net/http"

    "github.com/douglasmai4/kori"
)

func main() {
    mux := http.NewServeMux()

    kori.GET(mux, "/health", func(w http.ResponseWriter, r *http.Request) error {
        return kori.Text(w, http.StatusOK, "ok")
    })

    kori.GET(mux, "/users/{id}", getUser)
    kori.POST(mux, "/users", createUser)

    http.ListenAndServe(":8080", mux)
}

func getUser(w http.ResponseWriter, r *http.Request) error {
    id := r.PathValue("id") // net/http directly, no abstraction
    user, err := db.Get(id)
    if err != nil {
        return kori.NotFound("user not found")
    }
    return kori.JSON(w, http.StatusOK, user)
}

type CreateBody struct {
    Name  string `json:"name"  validate:"required,min=2"`
    Email string `json:"email" validate:"required,email"`
}

func createUser(w http.ResponseWriter, r *http.Request) error {
    var body CreateBody
    if err := kori.BindJSON(r, &body); err != nil {
        return err // 400 or 422 automatically
    }
    user, err := db.Create(body.Name, body.Email)
    if err != nil {
        return kori.Conflict("email already in use")
    }
    return kori.JSON(w, http.StatusCreated, user)
}
```

---

## Handler

```go
type Handler func(w http.ResponseWriter, r *http.Request) error
```

It's a normal Go function with one difference: it can return `error`.

- `nil` → nothing happens (you already wrote the response)
- `*kori.HTTPError` → JSON response with the error's status code
- any other `error` → 500 Internal Server Error

`http.ResponseWriter` and `*http.Request` are always yours. You can call any stdlib function, any third-party helper, any `net/http` middleware — everything works as usual.

---

## Binding

### `kori.BindQuery(r, &dst)`

Populates a struct from query params using the `query` tag.

```go
type Params struct {
    Page   int      `query:"page"  validate:"min=1"`
    Limit  int      `query:"limit" validate:"min=1,max=100"`
    Search string   `query:"q"`
    Tags   []string `query:"tags"` // ?tags=a&tags=b  or  ?tags=a,b
}

func listUsers(w http.ResponseWriter, r *http.Request) error {
    var p Params
    if err := kori.BindQuery(r, &p); err != nil {
        return err
    }
    // p.Page, p.Limit, p.Search, p.Tags populated and validated
}
```

### `kori.BindPath(r, &dst)`

Populates a struct from the route's path params using the `path` tag.

```go
type Params struct {
    ID   string `path:"id"   validate:"required,uuid4"`
    Slug string `path:"slug" validate:"required"`
}

func getPost(w http.ResponseWriter, r *http.Request) error {
    var p Params
    if err := kori.BindPath(r, &p); err != nil {
        return err
    }
    // p.ID, p.Slug populated
}
```

> **For a single path param, prefer `r.PathValue` directly.** `BindPath` is worth it when there are multiple params or validation.

### `kori.BindHeader(r, &dst)`

Populates a struct from headers using the `header` tag.

```go
type Params struct {
    Token   string `header:"X-Auth-Token" validate:"required"`
    Version string `header:"X-Api-Version"`
}

func handler(w http.ResponseWriter, r *http.Request) error {
    var p Params
    if err := kori.BindHeader(r, &p); err != nil {
        return err
    }
}
```

### `kori.BindJSON(r, &dst)`

Decodes the JSON body and validates the struct.

```go
type Body struct {
    Title    string `json:"title"    validate:"required,min=1,max=200"`
    Priority string `json:"priority" validate:"required,oneof=low medium high"`
    Done     *bool  `json:"done"`    // pointer = optional field
}

func createTodo(w http.ResponseWriter, r *http.Request) error {
    var body Body
    if err := kori.BindJSON(r, &body); err != nil {
        return err // 400 if invalid JSON, 422 if validation fails
    }
}
```

### `kori.Bind(r, &dst)`

Combines path, query, and header in a single call. Useful when a struct mixes sources.

```go
type Params struct {
    ID   string `path:"id"`
    Page int    `query:"page"`
    Auth string `header:"Authorization"`
}

func handler(w http.ResponseWriter, r *http.Request) error {
    var p Params
    if err := kori.Bind(r, &p); err != nil {
        return err
    }
}
```

### `kori.BindForm(r, &dst)`

Populates a struct from URL-encoded form values using the `form` tag.

```go
type ContactInput struct {
    Name      string `form:"name"      validate:"required,min=2,max=100"`
    Email     string `form:"email"     validate:"required,email"`
    Message   string `form:"message"   validate:"required,min=10,max=1000"`
    Subscribe bool   `form:"subscribe"`
}

func handleContact(w http.ResponseWriter, r *http.Request) error {
    var input ContactInput
    if err := kori.BindForm(r, &input); err != nil {
        return err
    }
}
```

### `kori.BindMultipart(r, &dst)`

Decodes `multipart/form-data` — both form values and file uploads — using the `form` tag.

```go
type ProfileInput struct {
    DisplayName string                `form:"display_name" validate:"required,min=2,max=50"`
    Avatar      *multipart.FileHeader `form:"avatar"       validate:"required"`
}

type GalleryInput struct {
    Title  string                    `form:"title"  validate:"required"`
    Tags   []string                  `form:"tags"`
    Photos []*multipart.FileHeader   `form:"photos" validate:"required,min=1"`
}

func handleProfile(w http.ResponseWriter, r *http.Request) error {
    var input ProfileInput
    if err := kori.BindMultipart(r, &input); err != nil {
        return err
    }
    // input.Avatar is *multipart.FileHeader
}

func handleGallery(w http.ResponseWriter, r *http.Request) error {
    var input GalleryInput
    if err := kori.BindMultipart(r, &input); err != nil {
        return err
    }
    // input.Photos is []*multipart.FileHeader
}
```

File fields must be `*multipart.FileHeader` (single upload) or `[]*multipart.FileHeader` (multiple uploads). Non-file fields follow the same rules as `BindForm`.

### Body limits

JSON bodies are limited to 4 MB, and URL-encoded forms to 10 MB. Multipart bodies have no limit unless you set one. Larger bodies return 413 for JSON and wherever `MaxBodyBytes` is set.

`kori.MaxBodyBytes` sets the limit of a router, group, or route, for every kind of body, uploaded files included:

```go
api := kori.With(mux, kori.MaxBodyBytes(1<<20)) // 1 MB
kori.POST(api, "/users", createUser)
kori.POST(api, "/avatar", uploadAvatar, kori.MaxBodyBytes(20<<20)) // 20 MB
```

`kori.MaxMultipartMemory` sets how much of a multipart body stays in memory (32 MB by default). The rest goes to temporary files.

`kori.SetMaxBodyBytes` (JSON only) and `kori.SetMaxMultipartMemory` change the defaults for the whole process.

These limits apply to the `Bind` functions. If a handler reads `r.Body` itself, use `http.MaxBytesReader`.

### Supported types

`string`, `int` / `int8-64`, `uint` / `uint8-64`, `float32` / `float64`, `bool`, any type implementing `encoding.TextUnmarshaler` (`time.Time` in RFC 3339, `netip.Addr`, UUID types), pointers to any of these, and slices (query and form).

Fields of embedded structs are bound as well. `dst` must be a non-nil pointer to a struct; otherwise binding returns `kori.ErrInvalidBindTarget`.

### Validation tags

Kori validates with its own small validator, which reads the same tags as [go-playground/validator](https://github.com/go-playground/validator):

```go
validate:"required"
validate:"required,min=2,max=100"
validate:"required,email"
validate:"required,uuid4"
validate:"omitempty,oneof=low medium high"
validate:"min=1,max=100"
```

| Rules | Applies to |
|---|---|
| `required`, `omitempty`, `omitnil` | Any type |
| `min`, `max`, `len`, `gt`, `gte`, `lt`, `lte`, `eq`, `ne` | Value of numbers, length of strings, slices, and maps. Without a parameter, `gt`, `gte`, `lt`, and `lte` compare a `time.Time` with now |
| `oneof=a b 'c d'` | Strings and integers |
| `email`, `url`, `uri`, `http_url`, `uuid`, `uuid3`, `uuid4`, `uuid5`, `ip`, `ipv4`, `ipv6`, `e164`, `datetime=2006-01-02` | Strings and types with a `String` method |
| `alpha`, `alphanum`, `numeric`, `number`, `boolean`, `lowercase`, `uppercase`, `contains`, `excludes`, `startswith`, `endswith` | Strings and types with a `String` method |
| `unique` | Slices and maps |
| `dive`, `keys`, `endkeys` | Rules after `dive` validate each element: `max=10,dive,max=30` |
| `eqfield`, `nefield`, `gtfield`, `gtefield`, `ltfield`, `ltefield` | Another field of the same struct |
| `required_if`, `required_unless`, `required_with`, `required_with_all`, `required_without`, `required_without_all` | Other fields of the same struct |

Join rules with `|` to accept any of them: `email|e164`. Nested structs are always validated, and slices of structs only with `dive`.

An unknown rule, or one that does not support the field's type, panics the first time the struct is bound, so it is never silently ignored. For other rules, plug in your own validator with `kori.SetValidator`; [`examples/validator`](./examples/validator/main.go) does it with go-playground/validator.

Validation errors return 422 with per-field details:

```json
{
  "message": "validation failed",
  "details": [
    { "field": "email", "pointer": "/email", "tag": "email", "message": "email must be a valid email address" },
    { "field": "name",  "pointer": "/name",  "tag": "min",   "param": "2", "message": "name must be at least 2" }
  ]
}
```

---

## Responses

All are simple functions that take `w`:

```go
kori.JSON(w, http.StatusOK, v)           // application/json
kori.JSON(w, http.StatusCreated, v)
kori.RawJSON(w, http.StatusOK, []byte{}) // pre-serialized JSON (cache, etc.)
kori.Text(w, http.StatusOK, "pong")      // text/plain
kori.NoContent(w)                        // 204, no body
kori.Redirect(w, r, http.StatusSeeOther, "/login")
```

---

## Errors

```go
// Ready-made constructors
return kori.BadRequest("invalid input")
return kori.Unauthorized("missing token")
return kori.Forbidden("insufficient permissions")
return kori.NotFound("user not found")
return kori.Conflict("email already in use")
return kori.UnprocessableEntity("validation failed")
return kori.InternalServerError("unexpected error")

// With optional details
return kori.NewError(http.StatusTooManyRequests, "rate limit exceeded", map[string]int{
    "retry_after": 60,
})

// Generic error → 500 automatically
return fmt.Errorf("db.Query: %w", err)
```

### Custom error handler

`kori.OnError` sets the error handler of a router, group, or route:

```go
api := kori.With(mux, kori.OnError(writeAPIError))
web := kori.With(mux, kori.OnError(renderErrorPage))

kori.GET(api, "/api/users/{id}", getUser)
kori.GET(web, "/users/{id}", userPage)
```

The most specific one wins: route, then group, then the process-wide default, which `kori.SetErrorHandler` replaces.

The 404 and 405 responses for requests that match no route come from the router, as plain text. `kori.MuxErrors` writes them in the same format as the others:

```go
http.ListenAndServe(":8080", kori.MuxErrors(mux, nil))           // default error handler
http.ListenAndServe(":8080", kori.MuxErrors(mux, writeAPIError)) // or your own
```

On Chi, use [its own hooks](#using-chi).

In middlewares, `kori.HandleError` writes an error with the handler of the current route:

```go
func requireToken(next http.Handler) http.Handler {
    return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        if r.Header.Get("Authorization") == "" {
            kori.HandleError(w, r, kori.Unauthorized("missing token"))
            return
        }
        next.ServeHTTP(w, r)
    })
}
```

An error handler is a plain function:

```go
kori.SetErrorHandler(func(w http.ResponseWriter, r *http.Request, err error) {
    var he *kori.HTTPError
    if !errors.As(err, &he) {
        he = kori.InternalServerError("unexpected error")
        slog.Error("unhandled", "err", err, "path", r.URL.Path)
    }

    // RFC 7807 Problem Details
    w.Header().Set("Content-Type", "application/problem+json")
    w.WriteHeader(he.Status)
    json.NewEncoder(w).Encode(map[string]any{
        "type":   "https://api.example.com/errors",
        "status": he.Status,
        "detail": he.Message,
    })
})
```

---

## Route registration

```go
kori.GET(mux, "/users", listUsers)
kori.POST(mux, "/users", createUser)
kori.PUT(mux, "/users/{id}", replaceUser)
kori.PATCH(mux, "/users/{id}", updateUser)
kori.DELETE(mux, "/users/{id}", deleteUser)
kori.HEAD(mux, "/users/{id}", headUser)
kori.OPTIONS(mux, "/users", optionsUsers)
```

All take a `kori.Router`, which `*http.ServeMux` already implements:

```go
type Router interface {
    Handle(pattern string, h http.Handler)
}
```

Patterns reach the router unchanged, so the [`http.ServeMux` rules](https://pkg.go.dev/net/http#hdr-Patterns-ServeMux) apply. Two that often surprise:

- `/` matches every path that no other route does. Use `/{$}` for the home page only.
- `GET` routes also answer `HEAD`.

---

## Groups

```go
// Prefix only
api := kori.Group(mux, "/api/v1")
kori.GET(api, "/users", listUsers)

// Prefix + group middlewares
admin := kori.Group(mux, "/admin", AuthMiddleware, AuditMiddleware)
kori.DELETE(admin, "/users/{id}", deleteUser)

// Nested
v2 := kori.Group(api, "/v2")
kori.GET(v2, "/users", listUsersV2)

// Default options for every route on a router (same prefix).
// Route options run after them, and nested groups inherit them.
authed := kori.With(api, kori.Use(AuthMiddleware))
kori.GET(authed, "/me", me)

// Standard handlers
api.Handle("GET /files/{path...}", fileServer)
```

`/` inside a group is the prefix itself: `kori.GET(users, "/", list)` on a `/users` group serves `/users`, not `/users/`.

Group middlewares run only on the group's routes, not on unmatched paths under the prefix. Middlewares that must see every request, such as CORS, should wrap the whole router.

---

## Middlewares

```go
// Global: wrap the router
http.ListenAndServe(":8080", logging(cors(mux)))

// Per-route (applied only to this route)
kori.DELETE(mux, "/admin/users/{id}", deleteUser,
    kori.Use(AuthMiddleware, AuditMiddleware),
)

// Per-group
admin := kori.Group(mux, "/admin", AuthMiddleware)
```

Any `func(http.Handler) http.Handler` works, including the ones in `chi/middleware`.

---

## Options

`Option` is Kori's extension point. It is a function executed at route registration time, receiving `*RouteInfo` with method and pattern.

```go
type Option func(*RouteInfo)

// Internal use — kori.Use()
// External use — kori/openapi, route logging, etc.

// Example: log all routes at startup
func LogRoute(log *slog.Logger) kori.Option {
    return func(ri *kori.RouteInfo) {
        log.Info("route registered",
            "method", ri.Method,
            "pattern", ri.Pattern,
        )
    }
}

kori.GET(mux, "/users", listUsers, LogRoute(log))
```

[`kori/openapi`](./openapi/README.md) uses it to document routes, and can [fail your tests](./openapi/README.md#checking-the-documentation-in-tests) when a handler and its documentation disagree.

---

## Coexistence with plain net/http

Standard handlers and Kori handlers share the same mux:

```go
mux := http.NewServeMux()

mux.HandleFunc("GET /legacy", func(w http.ResponseWriter, r *http.Request) {
    w.Write([]byte("legacy"))
})

kori.GET(mux, "/users", listUsers)
```

---

## Using Chi

A `chi.Router` is a `kori.Router`, so you can pass one wherever a mux goes. Chi's own features keep working, including regex patterns and sub-routers:

```go
r := chi.NewRouter()
r.Use(middleware.Logger)

kori.GET(r, "/users/{id:[0-9]+}", getUser)

r.Route("/admin", func(r chi.Router) {
    kori.GET(r, "/stats", stats)
})
```

To write Chi's 404 and 405 responses in Kori's error format:

```go
r.NotFound(func(w http.ResponseWriter, r *http.Request) {
    kori.HandleError(w, r, kori.NotFound("not found"))
})
r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
    kori.HandleError(w, r, kori.NewError(http.StatusMethodNotAllowed, "method not allowed"))
})
```

Chi sends the `Allow` header only with its default 405 response.

Kori itself does not depend on Chi. Path params are read with `r.PathValue`, which Chi fills in; Kori is tested against Chi v5.3. See [`examples/chi`](./examples/chi/main.go).

---

## Examples

- [`examples/todos/main.go`](./examples/todos/main.go) — a TODOs API with `BindQuery`, `BindJSON`, per-route middleware, groups, and implicit error handling.

- [`examples/forms/main.go`](./examples/forms/main.go) — a form demo with `BindForm` (contact form) and `BindMultipart` (profile + gallery uploads with `*multipart.FileHeader` and `[]*multipart.FileHeader`).

- [`examples/sse/main.go`](./examples/sse/main.go) — server-sent events with `NewSSEWriter`.

- [`examples/chi/main.go`](./examples/chi/main.go) — Kori on a Chi router, in its own module.

- [`examples/validator/main.go`](./examples/validator/main.go) — go-playground/validator in place of the built-in validator, in its own module.

```bash
cd examples/todos && go run .

curl http://localhost:8080/health
curl "http://localhost:8080/api/todos?page=1&page_size=10"
curl -X POST http://localhost:8080/api/todos \
     -H "Content-Type: application/json" \
     -d '{"title":"Ship Kori"}'
curl http://localhost:8080/api/todos/1
curl -X PATCH http://localhost:8080/api/todos/1 \
     -H "Content-Type: application/json" \
     -d '{"completed":true}'
curl -X DELETE http://localhost:8080/api/todos/1
```

---

## License

MIT
