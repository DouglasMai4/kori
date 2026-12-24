package kori_test

import (
	"bytes"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/douglasmai4/kori"
)

func errorText(prefix string) kori.ErrorHandler {
	return func(w http.ResponseWriter, r *http.Request, err error) {
		http.Error(w, prefix+": "+err.Error(), http.StatusTeapot)
	}
}

func fail(w http.ResponseWriter, r *http.Request) error { return kori.NotFound("gone") }

func get(h http.Handler, target string) string {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", target, nil))
	return strings.TrimSpace(rec.Body.String())
}

func TestOnError_Precedence(t *testing.T) {
	mux := http.NewServeMux()
	api := kori.With(mux, kori.OnError(errorText("api")))
	admin := kori.With(kori.Group(api, "/admin"), kori.OnError(errorText("admin")))

	kori.GET(mux, "/default", fail)
	kori.GET(api, "/api", fail)
	kori.GET(kori.Group(api, "/nested"), "/", fail)
	kori.GET(admin, "/", fail)
	kori.GET(admin, "/route", fail, kori.OnError(errorText("route")))

	for target, want := range map[string]string{
		"/default":     `{"message":"gone"}`,
		"/api":         "api: gone",
		"/nested":      "api: gone",
		"/admin":       "admin: gone",
		"/admin/route": "route: gone",
	} {
		if got := get(mux, target); got != want {
			t.Errorf("GET %s = %q, want %q", target, got, want)
		}
	}
}

func TestSettings_TwoRoutersInOneProcess(t *testing.T) {
	newAPI := func(name string, limit int64) http.Handler {
		mux := http.NewServeMux()
		r := kori.With(mux, kori.OnError(errorText(name)), kori.MaxBodyBytes(limit))
		kori.POST(r, "/", bindJSON)
		return mux
	}
	small, large := newAPI("small", 5), newAPI("large", 100)

	if rec := post(small, "/", "application/json", `{"name":"ada"}`); rec.Body.String() != "small: request body too large\n" {
		t.Errorf("small = %q", rec.Body)
	}
	if rec := post(large, "/", "application/json", `{"name":"ada"}`); rec.Code != http.StatusNoContent {
		t.Errorf("large = %d, want 204", rec.Code)
	}
}

func TestSettings_MountedRouterInheritsUnsetValues(t *testing.T) {
	inner := http.NewServeMux()
	kori.POST(inner, "/in/json", bindJSON, kori.MaxBodyBytes(5))

	outer := http.NewServeMux()
	kori.With(outer, kori.OnError(errorText("outer")), kori.MaxBodyBytes(100)).Handle("/in/", inner)

	rec := post(outer, "/in/json", "application/json", `{"name":"ada"}`)
	if got := rec.Body.String(); got != "outer: request body too large\n" {
		t.Errorf("body = %q", got)
	}
}

func TestHandleError_InMiddleware(t *testing.T) {
	deny := func(http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			kori.HandleError(w, r, kori.Unauthorized("no token"))
		})
	}
	mux := http.NewServeMux()
	kori.GET(kori.Group(mux, "/plain", deny), "/", fail)
	kori.GET(kori.Group(mux, "/api", deny), "/", fail, kori.OnError(errorText("api")))

	if got := get(mux, "/plain"); got != `{"message":"no token"}` {
		t.Errorf("default = %q", got)
	}
	if got := get(mux, "/api"); got != "api: no token" {
		t.Errorf("OnError = %q", got)
	}
}

type settingsBody struct {
	Name string                `json:"name" form:"name" validate:"required"`
	File *multipart.FileHeader `json:"-" form:"file"`
}

func bindWith(bind func(*http.Request, any) error) kori.Handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		var b settingsBody
		if err := bind(r, &b); err != nil {
			return err
		}
		return kori.NoContent(w)
	}
}

var bindJSON = bindWith(kori.BindJSON)

func post(h http.Handler, target, contentType, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", target, strings.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func multipartBody(t *testing.T, fileSize int) (contentType, body string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("name", "ada")
	fw, err := mw.CreateFormFile("file", "a.bin")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write(make([]byte, fileSize))
	_ = mw.Close()
	return mw.FormDataContentType(), buf.String()
}

func TestMaxBodyBytes_AllBodyKinds(t *testing.T) {
	const form = "application/x-www-form-urlencoded"
	multipartType, upload := multipartBody(t, 1000)
	jsonBody := `{"name":"` + strings.Repeat("a", 5<<20) + `"}`
	formBody := "name=" + strings.Repeat("a", 11<<20)

	for _, tc := range []struct {
		name, contentType, body string
		handler                 kori.Handler
	}{
		{"json", "application/json", jsonBody, bindJSON},
		{"form", form, formBody, bindWith(kori.BindForm)},
		{"multipart", multipartType, upload, bindWith(kori.BindMultipart)},
	} {
		size := int64(len(tc.body))
		for limit, want := range map[int64]int{
			size - 1:      http.StatusRequestEntityTooLarge,
			size:          http.StatusNoContent,
			math.MaxInt64: http.StatusNoContent,
		} {
			mux := http.NewServeMux()
			group := kori.With(mux, kori.MaxBodyBytes(1))
			kori.POST(group, "/", tc.handler, kori.MaxBodyBytes(limit))
			if rec := post(mux, "/", tc.contentType, tc.body); rec.Code != want {
				t.Errorf("%s of %d bytes, limit %d = %d, want %d", tc.name, size, limit, rec.Code, want)
			}
		}
	}
}

func TestMaxMultipartMemory_TempFilesAreRemoved(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	t.Setenv("TMP", dir)

	var onDisk int
	mux := http.NewServeMux()
	kori.POST(mux, "/", func(w http.ResponseWriter, r *http.Request) error {
		var b settingsBody
		if err := kori.BindMultipart(r, &b); err != nil {
			return err
		}
		files, _ := os.ReadDir(dir)
		onDisk = len(files)
		return kori.NoContent(w)
	}, kori.MaxMultipartMemory(1))

	srv := httptest.NewServer(mux)
	contentType, body := multipartBody(t, 1<<20)
	res, err := http.Post(srv.URL, contentType, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, res.Body)
	res.Body.Close()
	srv.Close()

	if res.StatusCode != http.StatusNoContent || onDisk != 1 {
		t.Fatalf("status = %d, files on disk = %d, want 204 and 1", res.StatusCode, onDisk)
	}
	if files, _ := os.ReadDir(dir); len(files) != 0 {
		t.Errorf("%d temporary files left behind", len(files))
	}
}
