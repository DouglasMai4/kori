# kori/openapi

> OpenAPI 3.1 spec generation via [`kori.Option`](https://github.com/douglasmai4/kori) — zero-reflection at runtime, full type safety at build time.

`kori/openapi` generates your OpenAPI 3.1 spec from the same Go structs you use for binding and validation. It hooks into Kori's `Option` system, so spec registration lives next to route registration — no CLI step, no YAML files, no duplication.

📖 **Documentation:** [kori.douglasmaia.dev.br/openapi](https://kori.douglasmaia.dev.br/openapi/)

---

## Installation

```bash
go get github.com/douglasmai4/kori/openapi
```

Requires `github.com/douglasmai4/kori` v1. Go 1.26+.

---

## Quick start

```go
package main

import (
    "net/http"

    "github.com/douglasmai4/kori"
    kopenapi "github.com/douglasmai4/kori/openapi"
)

type Todo struct {
    ID    int    `json:"id"`
    Title string `json:"title"`
    Done  bool   `json:"done"`
}

func main() {
    spec := kopenapi.NewSpec(kopenapi.Config{
        Title:   "Todo API",
        Version: "1.0.0",
    })

    mux := http.NewServeMux()

    kori.GET(mux, "/todos", listTodos,
        spec.Route(kopenapi.RouteConfig{
            Summary: "List todos",
            Tags:    []string{"todos"},
            Params:  ListParams{},
            Responses: map[int]any{
                200: []Todo{},
            },
        }),
    )

    // Serve the spec
    mux.Handle("GET /openapi.json", spec.JSONHandler())
    mux.Handle("GET /docs", spec.ScalarHandler("/openapi.json"))

    http.ListenAndServe(":8080", mux)
}
```

---

## Config

```go
spec := kopenapi.NewSpec(kopenapi.Config{
    Title:       "Todo API",
    Version:     "1.0.0",
    Description: "A simple todo API.",
    Servers: []kopenapi.Server{
        {URL: "http://localhost:8080", Description: "Local"},
    },
})
```

---

## Route registration

`spec.Route(cfg)` returns a `kori.Option`. Pass it as the last argument to any `kori.GET`, `kori.POST`, etc.

```go
type ListParams struct {
    Page  int    `query:"page" validate:"min=0" doc:"Page number"`
    Limit int    `query:"limit" validate:"min=1,max=100"`
    Done  string `query:"done" validate:"omitempty,oneof=true false"`
}

kori.GET(mux, "/todos", listTodos,
    spec.Route(kopenapi.RouteConfig{
        OperationID: "listTodos",        // optional — auto-generated if empty
        Summary:     "List todos",
        Description: "Returns all todos, optionally filtered.",
        Tags:        []string{"todos"},
        Deprecated:  false,
        Params:      ListParams{},       // path/query/header params from struct tags
        Body:        CreateTodoBody{},   // request body schema
        Responses: map[int]any{          // status → response type (nil = no body)
            200: []Todo{},
            400: kori.HTTPError{},
            404: kori.HTTPError{},
        },
    }),
)
```

- `Params` — a struct with `path`, `query`, `header` tags. Path params are automatically `required`.
- `Body` — a struct, documented as JSON. Skipped for GET, HEAD, DELETE, OPTIONS, TRACE. For forms, see [Form bodies](#form-bodies).
- `Responses` — if empty, generates a `default` response with no schema.
- `Security` — per-route security requirements (overrides global `SetGlobalSecurity`).
- `NoSecurity` — set to `true` to mark an endpoint as unauthenticated (empty `security: []`).

### Form bodies

Wrap `Body` in `Form` or `Multipart` when the handler uses `kori.BindForm` or `kori.BindMultipart`. Fields are documented with the names of their `form` tags, and `*multipart.FileHeader` fields as binary files:

```go
type UploadForm struct {
    Title  string                  `form:"title"  validate:"required"`
    Cover  *multipart.FileHeader   `form:"cover"  validate:"required"`
    Photos []*multipart.FileHeader `form:"photos"`
}

kopenapi.RouteConfig{Body: kopenapi.Form(ContactForm{})}      // application/x-www-form-urlencoded
kopenapi.RouteConfig{Body: kopenapi.Multipart(UploadForm{})}  // multipart/form-data
```

---

## Security schemes

```go
spec := kopenapi.NewSpec(kopenapi.Config{Title: "My API", Version: "1.0.0"})

// Register schemes
spec.AddSecurityScheme("bearer", kopenapi.BearerAuth("JWT"))
spec.AddSecurityScheme("apiKey", kopenapi.APIKeyAuth("X-Api-Key", kopenapi.InHeader))

// Global security — applied to all endpoints by default
spec.SetGlobalSecurity(kopenapi.Require("bearer"))
```

### Scheme constructors

| Constructor | HTTP Security | OpenAPI `type` |
|---|---|---|
| `BearerAuth(format...)` | `Authorization: Bearer <token>` | `http` / `bearer` |
| `BasicAuth()` | `Authorization: Basic <base64>` | `http` / `basic` |
| `APIKeyAuth(name, in)` | Header, query, or cookie key | `apiKey` |
| `OAuth2(flows)` | OAuth 2.0 authorization | `oauth2` |
| `OpenIDConnect(discoveryURL)` | OpenID Connect | `openIdConnect` |

### Per-route overrides

```go
// Override global security for a specific endpoint
kori.DELETE(api, "/projects/{id}", deleteProject,
    spec.Route(kopenapi.RouteConfig{
        Security: []kopenapi.SecurityRequirement{kopenapi.Require("apiKey")},
        // ...
    }),
)

// Mark an endpoint as public (no security)
kori.GET(api, "/projects", listProjects,
    spec.Route(kopenapi.RouteConfig{
        NoSecurity: true,
        // ...
    }),
)
```

### Security requirements

```go
kopenapi.Require("bearer")                // bearer with no scopes
kopenapi.Require("bearer", "apiKey")      // ALL of the listed schemes (AND)
kopenapi.RequireScopes("oauth", "read")   // OAuth2 with required scopes
```

To accept any of several schemes, pass one requirement for each:

```go
spec.SetGlobalSecurity(kopenapi.Require("bearer"), kopenapi.Require("apiKey")) // bearer OR apiKey
```

### Group defaults

`kori.With` attaches options to every route registered on a router. Combine it with
`Responses` and `Security` to declare middleware and its documentation once:

```go
authed := kori.With(api,
    kori.Use(authMiddleware),
    doc.Security(kopenapi.Require("bearer")),
    doc.Responses(map[int]any{401: nil}), // nil → error envelope, see below
)

kori.GET(authed, "/me", me, doc.Route(kopenapi.RouteConfig{
    Responses: map[int]any{200: &User{}},
}))
```

Order of precedence: `SetDefaultResponses` (whole spec) < group defaults < `RouteConfig`.
`RouteConfig.Security` / `NoSecurity` override group security. Groups created with
`kori.Group` inside `authed` inherit its options.

### Response envelopes

If every response is wrapped in an envelope, declare it once with the `Data` placeholder:

```go
type SuccessResponse[T any] struct {
    Success bool `json:"success"`
    Data    T    `json:"data"`
}

type ErrorResponse struct {
    Success bool `json:"success"`
    Error   struct {
        Message string `json:"message"`
        Details any    `json:"details,omitempty"`
    } `json:"error"`
}

doc.SetSuccessEnvelope(SuccessResponse[kopenapi.Data]{}) // wraps 2xx bodies
doc.SetErrorEnvelope(ErrorResponse{})                    // used by 4xx/5xx with a nil body
doc.SetDefaultResponses(map[int]any{500: nil})
```

`Responses: map[int]any{200: &Todo{}}` is then documented as `SuccessResponse_Todo`,
the same name as the `SuccessResponse[Todo]` generic. Wrap a body in `kopenapi.Raw(...)`
to skip the envelope, or use `kopenapi.Raw(nil)` for a response without a body, such as a bare `404`.

Bodies are documented as `application/json`. Wrap them in `kopenapi.ContentType` for any other media type,
in an envelope, in shared responses or in a single route:

```go
doc.SetErrorEnvelope(kopenapi.ContentType("application/problem+json", Problem{}))

Responses: map[int]any{
    200: kopenapi.ContentType("text/csv", ""),
    206: kopenapi.ContentType("application/pdf", nil), // no schema
}
```

Envelopes apply only to JSON media types, including the ones that end in `+json`.

The envelope is only documentation. At runtime, write it with a small helper and an error handler:

```go
func OK[T any](w http.ResponseWriter, status int, v T) error {
    return kori.JSON(w, status, SuccessResponse[T]{Success: true, Data: v})
}

kori.SetErrorHandler(func(w http.ResponseWriter, r *http.Request, err error) {
    var he *kori.HTTPError
    if !errors.As(err, &he) {
        he = kori.InternalServerError("internal server error")
    }
    var body ErrorResponse
    body.Error.Message, body.Error.Details = he.Message, he.Details
    _ = kori.JSON(w, he.Status, body)
})
```

### Full example

See [`examples/security/main.go`](./examples/security/main.go) — a Projects API with:

- Global bearer auth with a public endpoint (`NoSecurity`)
- Per-route security override (API key for DELETE)
- A `kori.With` group sharing bearer auth and its 401 response
- Bearer and API key scheme definitions
- Auto-generated security fields in the spec

```bash
cd openapi/examples/security && go run .

curl http://localhost:8080/openapi.json  # see securitySchemes + security in each operation
```

---

## Checking the documentation in tests

`RouteConfig` repeats what the handler already does, so the two can drift apart. The `openapitest` package makes your tests fail when they do. Wrap the router with `openapitest.Check` and send the same requests as before:

```go
func TestCreateTodo(t *testing.T) {
    mux, doc := newAPI() // your function that registers the routes
    api := openapitest.Check(t, doc, mux)

    req := httptest.NewRequest("POST", "/todos", strings.NewReader(`{"title":"Buy milk"}`))
    rec := httptest.NewRecorder()
    api.ServeHTTP(rec, req)
}
```

```
POST /todos does not match its documentation:
  request body: documented as api.CreateTodo, handler binds api.NewTodo
    priority: read but not documented
  response 409: not documented, only 201, 422
```

It also works with a server: `httptest.NewServer(openapitest.Check(t, doc, mux))`.

| | Compared with `RouteConfig` |
|---|---|
| `Params` | Names, types, and limits of the structs passed to `kori.Bind`, `BindPath`, `BindQuery`, and `BindHeader` |
| `Body` | Fields, types, and limits of the struct passed to `kori.BindJSON`, `BindForm`, or `BindMultipart` |
| `Responses` | The status, the media type, and the fields and types of the JSON sent, including errors and envelopes |

Types may have different names, as long as they describe the same thing. Responses are compared as sent, so `kori.RawJSON` and direct writes to `w` count too.

What it can't see:

- Routes that receive no request in your tests, and routes without `doc.Route`.
- Values read directly from the request, such as `r.PathValue` or `r.URL.Query()`. If a handler binds only part of its query and reads the rest directly, the rest is reported as not read.
- Items of a list that was empty in the response.

A nil slice is sent as `null`, which does not match a documented array, so it is reported.

---

## Schema generation

Structs passed to `Body` and `Responses` are automatically converted to OpenAPI schemas and registered under `#/components/schemas/`.

A schema is named after its type. If two packages have a type with the same name, the first one documented keeps the short name and the others are qualified by package: `User` and `admin_User`.

Maps document the type of their values, and `int` is documented as `int64`. `[]byte` and types with a `MarshalText` method are documented as strings. Types with a `MarshalJSON` method accept any value, unless they are structs with exported fields, which are documented as usual.

### Struct tags

```go
type Todo struct {
    ID        int       `json:"id"         doc:"Unique identifier"    example:"1"`
    Title     string    `json:"title"      doc:"Title of the task"   example:"Buy milk"`
    Done      bool      `json:"done"       doc:"Whether completed"   example:"false"`
    Priority  string    `json:"priority"   validate:"oneof=low medium high"`
    CreatedAt time.Time `json:"created_at"`
}
```

| Tag | Effect |
|-----|--------|
| `json` | Field name in the schema |
| `validate` | Enriches schema with `minLength`, `maxLength`, `minItems`, `maxItems`, `minimum`, `maximum`, `format`, `enum` |
| `doc` | Sets `description` on the schema property |
| `example` | Sets `example`, converted to the type of the field |

Separate the values of a list with commas: `example:"student,teacher"`. Use JSON when a value has a comma, and for maps and lists of structs: `example:"[{\"id\":1}]"`.

### Validation → schema mapping

| validate tag | Schema output |
|---|---|
| `required` | Added to `required` array in requests (unless field is a pointer) |
| `min=3`, `gte=3` (string) | `minLength: 3` |
| `max=100`, `lte=100` (string) | `maxLength: 100` |
| `min=1`, `gte=1` (numeric) | `minimum: 1` |
| `max=100`, `lte=100` (numeric) | `maximum: 100` |
| `min=1`, `max=10` (slice) | `minItems: 1`, `maxItems: 10` |
| `gt=0` (numeric) | `exclusiveMinimum: 0` |
| `lt=100` (numeric) | `exclusiveMaximum: 100` |
| `len=10` (string) | `minLength: 10, maxLength: 10` |
| `email` | `format: email` |
| `uuid`, `uuid3`, `uuid4`, `uuid5` | `format: uuid` |
| `url`, `uri`, `http_url` | `format: uri` |
| `ipv4`, `ipv6` | `format: ipv4`, `format: ipv6` |
| `datetime=2006-01-02` | `format: date` |
| `datetime=2006-01-02T15:04:05Z07:00` | `format: date-time` |
| `oneof=a b c` | `enum: ["a","b","c"]` |
| `unique` (slice) | `uniqueItems: true` |
| `dive,max=30` | The rules after `dive` apply to `items` |

Pointer fields are nullable and, in requests, excluded from `required`: their type becomes `["type", "null"]`,
or `anyOf` with the reference and `null` for a pointer to a struct. The items of `[]*T` and `map[string]*T`
are documented as `T` when it is a struct.

Embedded (anonymous) structs are inlined, unless their `json` tag has a name.

### Required fields

- In a struct used in any request, `required` lists the fields with `validate:"required"`.
- In a struct used only in responses, it lists the fields that are always sent: those without `omitempty` or `omitzero`.

To document exactly what a response sends, give it a struct of its own.

---

## Serving the spec

```go
// JSON endpoint
r.Get("/openapi.json", spec.JSONHandler())

// YAML endpoint
r.Get("/openapi.yaml", spec.YAMLHandler())
```

---

## Scalar UI

[Scalar](https://scalar.com) is an API reference UI — like Swagger UI, but faster and cleaner.

By default it ships with the **kori theme**: the same blue-navy palette, Geist typography and dark code windows as the kori docs, in both light and dark mode. Set `Theme` to any built-in Scalar theme (`"default"`, `"moon"`, `"purple"`, …) to opt out. `CustomCSS` is applied after the theme, so you can override any `--scalar-*` variable.

```go
r.Get("/docs", spec.ScalarHandler("/openapi.json"))

// With options
r.Get("/docs", spec.ScalarHandler("/openapi.json", kopenapi.ScalarOptions{
    Theme:              "purple",
    DarkMode:           true,
    HideModels:         false,
    HideDownloadButton: false,
    DefaultOpenAllTags: true,
    CustomCSS:          "body { background: #111; }",
}))
```

---

## Auto operation IDs

If `OperationID` is empty, it is generated from the method and path pattern:

| Pattern | Method | Operation ID |
|---|---|---|
| `/todos` | GET | `list-todos` |
| `/todos/{id}` | GET | `get-todo` |
| `/todos` | POST | `create-todo` |
| `/todos/{id}` | PUT | `replace-todo` |
| `/todos/{id}` | PATCH | `update-todo` |
| `/todos/{id}` | DELETE | `delete-todo` |
| `/todos` | HEAD | `head-todos` |
| `/todos` | OPTIONS | `options-todos` |

Version segments (e.g. `v1`, `v2`) are stripped. The last noun is singularized.

Chi patterns are converted to OpenAPI paths: `/users/{id:[0-9]+}` becomes `/users/{id}`, and `/files/*` becomes `/files/{*}`, documented by a `path:"*"` field. The regex of a string parameter becomes its `pattern`.

---

## Undocumented routes

`kori/openapi` works with any `kori.Router`: `http.ServeMux`, Chi, or a group. Routes without `spec.Route(...)` are simply not documented:

```go
mux.HandleFunc("GET /health", healthHandler)          // undocumented
kori.GET(mux, "/todos", listTodos, spec.Route(cfg))    // documented
```

---

## Full examples

### TODOs API — [`examples/openapi/main.go`](./examples/openapi/main.go)

- Spec config with title, version, servers
- `RouteConfig` with params, body, and responses for each endpoint
- Struct tags: `doc`, `example`, `validate`
- JSON and YAML spec endpoints
- Scalar API reference UI
- Auto-generated operation IDs

```bash
cd openapi/examples/openapi && go run .

curl http://localhost:8080/openapi.json
curl http://localhost:8080/openapi.yaml
open http://localhost:8080/docs
```

### Security schemes — [`examples/security/main.go`](./examples/security/main.go)

- Global bearer auth with per-route overrides
- Public endpoints via `NoSecurity`
- API key auth scoped to a single endpoint
- Bearer, API Key, and OAuth2 scheme definitions

```bash
cd openapi/examples/security && go run .

curl http://localhost:8080/openapi.json
open http://localhost:8080/docs
```

---

## License

MIT
