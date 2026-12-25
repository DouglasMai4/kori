# Migrating from v0.7

Kori now registers routes on any router with a `Handle(pattern, handler)` method. `http.ServeMux` is the default, Chi still works, and Kori no longer depends on it. Validation is built in, so the main module has no dependencies. Handlers, binding, responses, and errors are unchanged.

## Staying on Chi

Keep `chi.NewRouter()` and every `kori.GET(r, ...)` call as they are. Only code that used a Kori group as a Chi router changes:

| Before | After |
|---|---|
| `func routes(r *kori.Router)` | `func routes(r kori.Router)` |
| `func routes(r chi.Router)` called with a group | `func routes(r kori.Router)` |
| `api.Use(mw)` | `kori.Group(r, "/api", mw)` or `kori.With(api, kori.Use(mw))` |
| `api.Get("/x", h)` | `api.Handle("GET /x", http.HandlerFunc(h))` |
| `api.Route("/x", func(r chi.Router) {...})` | `x := kori.Group(api, "/x")` |

If your project imports Chi, run `go get github.com/go-chi/chi/v5` so that it is a direct dependency.

## Moving to net/http

| Chi | net/http |
|---|---|
| `chi.NewRouter()` | `http.NewServeMux()` |
| `chi.URLParam(r, "id")` | `r.PathValue("id")` |
| `r.Get("/x", h)` | `mux.HandleFunc("GET /x", h)` |
| `r.Use(a, b)` | `a(b(mux))` when starting the server |
| `/files/*` | `/files/{path...}` |
| `kori.GET(r, "/", home)` | `kori.GET(mux, "/{$}", home)` |

The two routers also behave differently:

- **Regex and partial segments** (`/{id:[0-9]+}`, `/{id}.json`) do not exist in `http.ServeMux`. Validate with `BindPath`, or stay on Chi.
- **Trailing slash**: `/users/` matches everything under it.
- **`HEAD`** is answered by `GET` routes. Chi returns 405.
- **Overlapping patterns** for the same method panic at startup when neither is more specific. `GET /x/logos/{id}` and `GET /x/{id}/members` work on Chi, but both match `/x/logos/members`, so `http.ServeMux` refuses the pair. Move one of them, for example to `GET /logos/{id}`, or stay on Chi.

## Changes on both routers

- **Group middlewares run only on matched routes.** Chi also ran them on 404 and 405 responses and on CORS preflight requests under the prefix. Wrap the router, or use Chi's `r.Use`, for CORS.
- **Group root**: `/` in a `/users` group serves `/users` only. Chi also served `/users/`.
- **Middleware order**: everything attached to a parent, including `kori.With` options, now runs before the middlewares of a nested group. Before, all group middlewares ran first.

## Validation

Kori no longer depends on go-playground/validator. Its own validator reads the same `validate` tags and returns the same 422 response, and its results are tested against go-playground/validator. The [README](./README.md#validation-tags) lists the rules it has.

List the tags your project uses with:

```sh
grep -rhoE 'validate:"[^"]*"' --include='*.go' --exclude-dir=vendor . | sort | uniq -c | sort -rn
```

If you need a rule that Kori does not have, keep go-playground/validator with `kori.SetValidator`, as in [`examples/validator`](./examples/validator/main.go).

What changes:

- **Invalid tags** still panic, but on the first bind of the struct, even if the field is empty or in a nested struct that is nil.
- **Messages** of rules that had no message of their own, such as `alpha`, are now readable instead of the raw validator error.
- **`email`** rejects quoted local parts (`"a b"@example.com`) and domain labels that start or end with a hyphen.
- **`field`** in the error skips a `json:"-"` tag and uses the `path`, `query`, `header`, or `form` name.
- **Not included**: `required` rules that point to nested fields (`Inner.Field`), `unique=Field`, and rules missing from the README.

## Binding and OpenAPI fixes

- **Numbers that overflow their field** now return 400. Before, `?n=300` in an `int8` reached the handler as 44.
- **`BindMultipart`** fills file fields of embedded structs, which it used to ignore.
- **`int`** is documented as `int64`, and maps document the type of their values. Regenerate clients built from the spec.
- **`[]byte` and types with `MarshalText`** are documented as strings, as they are sent. Types with `MarshalJSON` and no exported fields accept any value.
- **Pointers to structs** are documented as nullable, with `anyOf`, and a nullable field with `oneof` includes `null` in its `enum`. Generated clients now see that these fields can be `null`.
- **Fields of a response** are documented as `required` when they are always sent, that is, without `omitempty` or `omitzero`. Generated clients no longer see them as optional. A struct that is also used in a request keeps following `validate:"required"`.
- **Types with the same name in different packages** get separate schemas, such as `User` and `admin_User`. Before, the first one was used for both.
- **`openapi.Raw(nil)`** documents a response without a body. Before, a 4xx or 5xx still got the error envelope.
- **`NoSecurity` routes** are now documented as public when there is global security.
- **Form bodies** need `Body: openapi.Form(x)` or `Body: openapi.Multipart(x)`. Unwrapped bodies are still documented as JSON.
- **Chi regexes and `/*`** no longer appear in OpenAPI paths.

## Responses and SSE

- **`kori.JSON`** encodes the value before writing. If that fails, the client gets a 500 instead of a 200 with a broken body.
- **`SSEWriter.Send`** returns `kori.ErrInvalidSSEEvent` if the `ID` or `Event` has a line break. In `Data`, `\r` now starts a new `data:` line, as `\n` already did.
- **`NewSSEWriter`** works behind middlewares whose writer only has an `Unwrap` method, and no longer sends the `Connection` header, which HTTP/2 forbids. It keeps a `Cache-Control` you set before calling it, and its only error is `kori.ErrStreamingNotSupported`: if the client is already gone, the first `Send` or `Ping` returns the error.
- **404 and 405 responses** of the router can now follow Kori's error format, with [`kori.MuxErrors`](./README.md#custom-error-handler) or [Chi's hooks](./README.md#using-chi).
- **`kori.GetErrorHandler`** is gone. In middlewares, replace `kori.GetErrorHandler()(w, r, err)` with `kori.HandleError(w, r, err)`, which also follows `kori.OnError`.
