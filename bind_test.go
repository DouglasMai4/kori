package kori

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func asHTTPError(t *testing.T, err error) *HTTPError {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	var he *HTTPError
	if !errors.As(err, &he) {
		t.Fatalf("error is not *HTTPError: %T (%v)", err, err)
	}
	return he
}

func TestBindQuery_Scalars(t *testing.T) {
	type Params struct {
		Name   string  `query:"name"`
		Age    int     `query:"age"`
		Score  float64 `query:"score"`
		Active bool    `query:"active"`
	}

	req := httptest.NewRequest("GET", "/?name=jane&age=30&score=9.5&active=true", nil)
	var p Params
	if err := BindQuery(req, &p); err != nil {
		t.Fatalf("BindQuery: %v", err)
	}

	if p.Name != "jane" || p.Age != 30 || p.Score != 9.5 || p.Active != true {
		t.Errorf("got %+v", p)
	}
}

func TestBindQuery_MissingLeavesZeroValue(t *testing.T) {
	type Params struct {
		Name string `query:"name"`
		Age  int    `query:"age"`
	}

	req := httptest.NewRequest("GET", "/?name=jane", nil)
	var p Params
	if err := BindQuery(req, &p); err != nil {
		t.Fatalf("BindQuery: %v", err)
	}
	if p.Age != 0 {
		t.Errorf("Age = %d, want 0 (missing param must not error)", p.Age)
	}
}

func TestBindQuery_InvalidIntReturns400(t *testing.T) {
	type Params struct {
		Age int `query:"age"`
	}
	req := httptest.NewRequest("GET", "/?age=notanumber", nil)
	var p Params
	he := asHTTPError(t, BindQuery(req, &p))
	if he.Status != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", he.Status)
	}
	if !strings.Contains(he.Message, "age") {
		t.Errorf("message = %q, want it to mention the field", he.Message)
	}
}

func TestBindQuery_Slice_CommaAndRepeat(t *testing.T) {
	type Params struct {
		Tags []string `query:"tags"`
		Nums []int    `query:"nums"`
	}

	req := httptest.NewRequest("GET", "/?tags=a,b&tags=c,,d&nums=1,2&nums=3", nil)
	var p Params
	if err := BindQuery(req, &p); err != nil {
		t.Fatalf("BindQuery: %v", err)
	}

	wantTags := []string{"a", "b", "c", "d"}
	if strings.Join(p.Tags, ",") != strings.Join(wantTags, ",") {
		t.Errorf("Tags = %v, want %v", p.Tags, wantTags)
	}
	if len(p.Nums) != 3 || p.Nums[0] != 1 || p.Nums[1] != 2 || p.Nums[2] != 3 {
		t.Errorf("Nums = %v, want [1 2 3]", p.Nums)
	}
}

func TestBindQuery_EmptySliceStaysNil(t *testing.T) {
	type Params struct {
		Tags []string `query:"tags"`
	}
	req := httptest.NewRequest("GET", "/", nil)
	var p Params
	if err := BindQuery(req, &p); err != nil {
		t.Fatalf("BindQuery: %v", err)
	}
	if p.Tags != nil {
		t.Errorf("Tags = %v, want nil for absent param", p.Tags)
	}
}

func TestBindQuery_SliceInvalidElementReturns400(t *testing.T) {
	type Params struct {
		Nums []int `query:"nums"`
	}
	req := httptest.NewRequest("GET", "/?nums=1,x,3", nil)
	var p Params
	he := asHTTPError(t, BindQuery(req, &p))
	if he.Status != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", he.Status)
	}
}

func TestBindQuery_Validation422(t *testing.T) {
	type Params struct {
		Page int `query:"page" validate:"min=1"`
	}
	req := httptest.NewRequest("GET", "/?page=0", nil)
	var p Params
	he := asHTTPError(t, BindQuery(req, &p))
	if he.Status != http.StatusUnprocessableEntity {
		t.Errorf("status = %d, want 422", he.Status)
	}
}

func TestBindPath_Scalars(t *testing.T) {
	type Params struct {
		ID   int    `path:"id"`
		Slug string `path:"slug"`
	}

	r := http.NewServeMux()
	var captured Params
	var bindErr error
	GET(r, "/items/{id}/{slug}", func(w http.ResponseWriter, req *http.Request) error {
		bindErr = BindPath(req, &captured)
		return NoContent(w)
	})

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest("GET", "/items/7/hello", nil))

	if bindErr != nil {
		t.Fatalf("BindPath: %v", bindErr)
	}
	if captured.ID != 7 || captured.Slug != "hello" {
		t.Errorf("got %+v", captured)
	}
}

func TestBindPath_InvalidReturns400(t *testing.T) {
	type Params struct {
		ID int `path:"id"`
	}

	r := http.NewServeMux()
	var bindErr error
	GET(r, "/items/{id}", func(w http.ResponseWriter, req *http.Request) error {
		var p Params
		bindErr = BindPath(req, &p)
		return NoContent(w)
	})
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/items/abc", nil))

	he := asHTTPError(t, bindErr)
	if he.Status != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", he.Status)
	}
}

func TestBindHeader(t *testing.T) {
	type Params struct {
		Token   string `header:"Authorization"`
		Version int    `header:"X-Api-Version"`
	}

	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Authorization", "Bearer abc")
	req.Header.Set("X-Api-Version", "2")

	var p Params
	if err := BindHeader(req, &p); err != nil {
		t.Fatalf("BindHeader: %v", err)
	}
	if p.Token != "Bearer abc" || p.Version != 2 {
		t.Errorf("got %+v", p)
	}
}

func TestBindHeader_MissingRequired422(t *testing.T) {
	type Params struct {
		Token string `header:"Authorization" validate:"required"`
	}
	req := httptest.NewRequest("GET", "/", nil)
	var p Params
	he := asHTTPError(t, BindHeader(req, &p))
	if he.Status != http.StatusUnprocessableEntity {
		t.Errorf("status = %d, want 422", he.Status)
	}
}

func TestBindJSON_Valid(t *testing.T) {
	type Body struct {
		Name  string `json:"name" validate:"required"`
		Email string `json:"email" validate:"required,email"`
	}
	req := httptest.NewRequest("POST", "/", strings.NewReader(`{"name":"Jo","email":"jo@x.com"}`))
	var b Body
	if err := BindJSON(req, &b); err != nil {
		t.Fatalf("BindJSON: %v", err)
	}
	if b.Name != "Jo" || b.Email != "jo@x.com" {
		t.Errorf("got %+v", b)
	}
}

func TestBindJSON_InvalidSyntax400(t *testing.T) {
	type Body struct {
		Name string `json:"name"`
	}
	req := httptest.NewRequest("POST", "/", strings.NewReader(`{"name":`))
	var b Body
	he := asHTTPError(t, BindJSON(req, &b))
	if he.Status != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", he.Status)
	}
}

func TestBindJSON_ValidationFailure422(t *testing.T) {
	type Body struct {
		Email string `json:"email" validate:"required,email"`
	}
	req := httptest.NewRequest("POST", "/", strings.NewReader(`{"email":"not-an-email"}`))
	var b Body
	he := asHTTPError(t, BindJSON(req, &b))
	if he.Status != http.StatusUnprocessableEntity {
		t.Errorf("status = %d, want 422", he.Status)
	}
}

func TestBindJSON_NilBodyStillValidates(t *testing.T) {
	type Body struct {
		Name string `json:"name" validate:"required"`
	}
	req := httptest.NewRequest("POST", "/", nil)
	var b Body

	he := asHTTPError(t, BindJSON(req, &b))
	if he.Status != http.StatusUnprocessableEntity {
		t.Errorf("status = %d, want 422", he.Status)
	}
}

func TestBindJSON_EmptyBodyStillValidates(t *testing.T) {
	type Body struct {
		Name string `json:"name" validate:"required"`
	}
	req := httptest.NewRequest("POST", "/", strings.NewReader(""))
	var b Body
	he := asHTTPError(t, BindJSON(req, &b))
	if he.Status != http.StatusUnprocessableEntity {
		t.Errorf("status = %d, want 422", he.Status)
	}
}

func TestBindJSON_BodyTooLarge413(t *testing.T) {
	t.Cleanup(func() { SetMaxBodyBytes(4 << 20) })
	SetMaxBodyBytes(10)

	type Body struct {
		Name string `json:"name"`
	}
	req := httptest.NewRequest("POST", "/", strings.NewReader(`{"name":"way too long to fit"}`))
	var b Body
	he := asHTTPError(t, BindJSON(req, &b))
	if he.Status != http.StatusRequestEntityTooLarge {
		t.Errorf("status = %d, want 413", he.Status)
	}
}

func TestBindJSON_ExactLimitAccepted(t *testing.T) {
	t.Cleanup(func() { SetMaxBodyBytes(4 << 20) })

	body := `{"n":1}`
	SetMaxBodyBytes(int64(len(body)))

	type Body struct {
		N int `json:"n"`
	}
	req := httptest.NewRequest("POST", "/", strings.NewReader(body))
	var b Body
	if err := BindJSON(req, &b); err != nil {
		t.Fatalf("body at exact limit should be accepted, got %v", err)
	}
	if b.N != 1 {
		t.Errorf("N = %d, want 1", b.N)
	}
}

func TestBind_CombinesPathQueryHeader(t *testing.T) {
	type Params struct {
		ID    int    `path:"id"`
		Q     string `query:"q"`
		Trace string `header:"X-Trace"`
	}

	r := http.NewServeMux()
	var captured Params
	var bindErr error
	GET(r, "/x/{id}", func(w http.ResponseWriter, req *http.Request) error {
		bindErr = Bind(req, &captured)
		return NoContent(w)
	})

	req := httptest.NewRequest("GET", "/x/9?q=search", nil)
	req.Header.Set("X-Trace", "t-123")
	r.ServeHTTP(httptest.NewRecorder(), req)

	if bindErr != nil {
		t.Fatalf("Bind: %v", bindErr)
	}
	if captured.ID != 9 || captured.Q != "search" || captured.Trace != "t-123" {
		t.Errorf("got %+v", captured)
	}
}

func TestBind_InvalidTargetReturnsError(t *testing.T) {
	type Params struct {
		Name string `query:"name" json:"name"`
	}

	var nilPtr *Params
	targets := map[string]any{
		"struct value": Params{},
		"nil pointer":  nilPtr,
		"non-struct":   new(string),
		"nil":          nil,
	}

	binders := map[string]func(*http.Request, any) error{
		"Bind":      Bind,
		"BindQuery": BindQuery,
		"BindPath":  BindPath,
		"BindJSON":  BindJSON,
		"BindForm":  BindForm,
	}

	for bName, bind := range binders {
		for tName, dst := range targets {
			t.Run(bName+"/"+tName, func(t *testing.T) {
				req := httptest.NewRequest("POST", "/?name=x", strings.NewReader(`{"name":"x"}`))
				if err := bind(req, dst); !errors.Is(err, ErrInvalidBindTarget) {
					t.Errorf("err = %v, want ErrInvalidBindTarget", err)
				}
			})
		}
	}
}

type upperText string

func (u *upperText) UnmarshalText(b []byte) error {
	if len(b) == 0 {
		return errors.New("empty")
	}
	*u = upperText(strings.ToUpper(string(b)))
	return nil
}

func TestBindQuery_TextUnmarshaler(t *testing.T) {
	type Params struct {
		Since time.Time   `query:"since" validate:"required"`
		Until *time.Time  `query:"until"`
		IP    netip.Addr  `query:"ip"`
		Code  upperText   `query:"code"`
		Days  []time.Time `query:"days"`
	}

	req := httptest.NewRequest("GET", "/?since=2026-01-02T03:04:05Z&until=2026-02-01T00:00:00Z&ip=10.0.0.1&code=abc&days=2026-03-01T00:00:00Z,2026-03-02T00:00:00Z", nil)
	var p Params
	if err := BindQuery(req, &p); err != nil {
		t.Fatalf("BindQuery: %v", err)
	}

	if want := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC); !p.Since.Equal(want) {
		t.Errorf("Since = %v, want %v", p.Since, want)
	}
	if p.Until == nil || !p.Until.Equal(time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("Until = %v", p.Until)
	}
	if p.IP != netip.MustParseAddr("10.0.0.1") {
		t.Errorf("IP = %v", p.IP)
	}
	if p.Code != "ABC" {
		t.Errorf("Code = %q, want ABC", p.Code)
	}
	if len(p.Days) != 2 || p.Days[1].Day() != 2 {
		t.Errorf("Days = %v", p.Days)
	}
}

func TestBindQuery_TextUnmarshalerSliceKind(t *testing.T) {
	type Params struct {
		IP net.IP `query:"ip"`
	}

	req := httptest.NewRequest("GET", "/?ip=192.168.0.1", nil)
	var p Params
	if err := BindQuery(req, &p); err != nil {
		t.Fatalf("BindQuery: %v", err)
	}
	if !p.IP.Equal(net.ParseIP("192.168.0.1")) {
		t.Errorf("IP = %v", p.IP)
	}
}

func TestBindQuery_TextUnmarshalerInvalidReturns400(t *testing.T) {
	type Params struct {
		Since time.Time `query:"since"`
	}

	req := httptest.NewRequest("GET", "/?since=yesterday", nil)
	var p Params
	he := asHTTPError(t, BindQuery(req, &p))
	if he.Status != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", he.Status)
	}
	if !strings.Contains(he.Message, "since") {
		t.Errorf("message = %q, want it to mention the field", he.Message)
	}
}

func TestBindQuery_MissingTextUnmarshalerRequired422(t *testing.T) {
	type Params struct {
		Since time.Time `query:"since" validate:"required"`
	}

	req := httptest.NewRequest("GET", "/", nil)
	var p Params
	he := asHTTPError(t, BindQuery(req, &p))
	if he.Status != http.StatusUnprocessableEntity {
		t.Errorf("status = %d, want 422", he.Status)
	}
}

type pagination struct {
	Page  int `query:"page"`
	Limit int `query:"limit" validate:"omitempty,max=100"`
}

type Tracing struct {
	Trace string `header:"X-Trace-Id"`
}

func TestBind_EmbeddedStructs(t *testing.T) {
	type Params struct {
		pagination
		*Tracing
		ID int    `path:"id"`
		Q  string `query:"q"`
	}

	r := http.NewServeMux()
	var captured Params
	var bindErr error
	GET(r, "/items/{id}", func(w http.ResponseWriter, req *http.Request) error {
		bindErr = Bind(req, &captured)
		return NoContent(w)
	})

	req := httptest.NewRequest("GET", "/items/3?q=x&page=2&limit=50", nil)
	req.Header.Set("X-Trace-Id", "t-1")
	r.ServeHTTP(httptest.NewRecorder(), req)

	if bindErr != nil {
		t.Fatalf("Bind: %v", bindErr)
	}
	if captured.ID != 3 || captured.Q != "x" || captured.Page != 2 || captured.Limit != 50 {
		t.Errorf("got %+v", captured)
	}
	if captured.Tracing == nil || captured.Trace != "t-1" {
		t.Errorf("Tracing = %+v", captured.Tracing)
	}
}

func TestBindQuery_EmbeddedStructValidated(t *testing.T) {
	type Params struct {
		pagination
	}

	req := httptest.NewRequest("GET", "/?limit=500", nil)
	var p Params
	he := asHTTPError(t, BindQuery(req, &p))
	if he.Status != http.StatusUnprocessableEntity {
		t.Errorf("status = %d, want 422", he.Status)
	}
}

func TestBindQuery_EmbeddedTextUnmarshalerWithoutTagIgnored(t *testing.T) {
	type Params struct {
		time.Time
		Name string `query:"name"`
	}

	req := httptest.NewRequest("GET", "/?name=x", nil)
	var p Params
	if err := BindQuery(req, &p); err != nil {
		t.Fatalf("BindQuery: %v", err)
	}
	if p.Name != "x" || !p.Time.IsZero() {
		t.Errorf("got %+v", p)
	}
}

func TestDecode_UnsupportedTagsAndUnexported(t *testing.T) {
	type Params struct {
		Skip     string `query:"-"`
		NoTag    string
		exported string `query:"secret"`
		Name     string `query:"name"`
	}
	req := httptest.NewRequest("GET", "/?name=ok&secret=nope", nil)
	var p Params
	if err := BindQuery(req, &p); err != nil {
		t.Fatalf("BindQuery: %v", err)
	}
	if p.Name != "ok" {
		t.Errorf("Name = %q, want ok", p.Name)
	}
	if p.Skip != "" || p.NoTag != "" || p.exported != "" {
		t.Errorf("fields without a usable tag were populated: %+v", p)
	}
}

func TestSetScalar_PointerFields(t *testing.T) {
	type Params struct {
		Age *int `query:"age"`
	}
	req := httptest.NewRequest("GET", "/?age=5", nil)
	var p Params
	if err := BindQuery(req, &p); err != nil {
		t.Fatalf("BindQuery: %v", err)
	}
	if p.Age == nil || *p.Age != 5 {
		t.Errorf("Age = %v, want pointer to 5", p.Age)
	}
}

func TestSetScalar_UintAndFloatVariants(t *testing.T) {
	type Params struct {
		U8  uint8   `query:"u8"`
		I64 int64   `query:"i64"`
		F32 float32 `query:"f32"`
	}
	req := httptest.NewRequest("GET", "/?u8=200&i64=-9000000000&f32=1.5", nil)
	var p Params
	if err := BindQuery(req, &p); err != nil {
		t.Fatalf("BindQuery: %v", err)
	}
	if p.U8 != 200 || p.I64 != -9000000000 || p.F32 != 1.5 {
		t.Errorf("got %+v", p)
	}
}

func TestBind_NumberOverflowReturns400(t *testing.T) {
	type query struct {
		I8   int8    `query:"i8"`
		I16  int16   `query:"i16"`
		I32  int32   `query:"i32"`
		U8   uint8   `query:"u8"`
		U16  uint16  `query:"u16"`
		U32  uint32  `query:"u32"`
		F32  float32 `query:"f32"`
		Ptr  *int8   `query:"ptr"`
		List []int8  `query:"list"`
	}

	bindQuery := func(raw string) error {
		var dst query
		return BindQuery(httptest.NewRequest(http.MethodGet, "/?"+raw, nil), &dst)
	}

	for _, raw := range []string{
		"i8=127", "i8=-128", "i16=32767", "i32=2147483647",
		"u8=255", "u16=65535", "u32=4294967295", "f32=3.4e38",
		"ptr=127", "list=1,127",
	} {
		if err := bindQuery(raw); err != nil {
			t.Errorf("%s: unexpected error %v", raw, err)
		}
	}

	errs := map[string]error{}
	for _, raw := range []string{
		"i8=300", "i8=-129", "i16=32768", "i32=2147483648",
		"u8=256", "u16=65536", "u32=4294967296", "f32=1e39",
		"ptr=128", "list=1,128",
	} {
		errs["query "+raw] = bindQuery(raw)
	}

	pathReq := httptest.NewRequest(http.MethodGet, "/", nil)
	pathReq.SetPathValue("n", "300")
	errs["path"] = BindPath(pathReq, &struct {
		N int8 `path:"n"`
	}{})

	headerReq := httptest.NewRequest(http.MethodGet, "/", nil)
	headerReq.Header.Set("X-N", "300")
	errs["header"] = BindHeader(headerReq, &struct {
		N int8 `header:"X-N"`
	}{})

	for name, body := range map[string]string{"form": "n=300", "form slice": "list=1&list=300"} {
		formReq := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		formReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		errs[name] = BindForm(formReq, &struct {
			N    int8   `form:"n"`
			List []int8 `form:"list"`
		}{})
	}

	for name, err := range errs {
		var he *HTTPError
		if !errors.As(err, &he) || he.Status != http.StatusBadRequest {
			t.Errorf("%s: error = %v, want a 400 HTTPError", name, err)
		}
	}
}
