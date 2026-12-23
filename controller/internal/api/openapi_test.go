package api

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/gorillamux"
)

var (
	spec   *openapi3.T
	router routers.Router
	// client validates every response the API tests receive against openapi.yaml.
	client = &http.Client{Transport: validating{http.DefaultTransport}}
)

func TestMain(m *testing.M) {
	var err error
	spec, err = openapi3.NewLoader().LoadFromData(OpenAPI)
	if err == nil {
		err = spec.Validate(context.Background())
	}
	if err == nil {
		router, err = gorillamux.NewRouter(spec)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "openapi.yaml:", err)
		os.Exit(1)
	}
	code := m.Run()
	if code == 0 && !testing.Short() && flagRunAll() {
		// Every documented operation must have returned a validated 200 somewhere.
		var untested []string
		for path, item := range spec.Paths.Map() {
			for method := range item.Operations() {
				op := method + " " + path
				if _, ok := succeeded.Load(op); !ok && op != "GET /api/stream" { // stream: TestStream
					untested = append(untested, op)
				}
			}
		}
		if len(untested) > 0 {
			sort.Strings(untested)
			fmt.Fprintf(os.Stderr, "operations without a tested 200 response:\n  %s\n", strings.Join(untested, "\n  "))
			code = 1
		}
	}
	os.Exit(code)
}

// flagRunAll is true when no -run filter limits the tests.
func flagRunAll() bool {
	f := flag.Lookup("test.run")
	return f == nil || f.Value.String() == ""
}

var succeeded sync.Map // "METHOD /path/{template}" -> true

type validating struct{ next http.RoundTripper }

func (v validating) RoundTrip(req *http.Request) (*http.Response, error) {
	res, err := v.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	res.Body = io.NopCloser(bytes.NewReader(body))

	// Route lookup works on the path relative to the spec's server ("/").
	probe := req.Clone(req.Context())
	probe.URL.Scheme, probe.URL.Host, probe.Host = "", "", ""
	route, params, err := router.FindRoute(probe)
	if err != nil {
		if res.StatusCode == http.StatusNotFound {
			return res, nil // an unknown route answering 404 is correct
		}
		return nil, fmt.Errorf("%s %s answered %d but is not in openapi.yaml: %v", req.Method, req.URL.Path, res.StatusCode, err)
	}
	in := &openapi3filter.ResponseValidationInput{
		RequestValidationInput: &openapi3filter.RequestValidationInput{Request: probe, PathParams: params, Route: route},
		Status:                 res.StatusCode,
		Header:                 res.Header,
		Body:                   io.NopCloser(bytes.NewReader(body)),
		Options:                &openapi3filter.Options{IncludeResponseStatus: true},
	}
	if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		in.Options.ExcludeResponseBody = true // binary export, YAML, event stream
	}
	if err := openapi3filter.ValidateResponse(req.Context(), in); err != nil {
		return nil, fmt.Errorf("%s %s: response %d does not match openapi.yaml: %v\n%s", req.Method, req.URL.Path,
			res.StatusCode, err, body)
	}
	if res.StatusCode == http.StatusOK {
		succeeded.Store(route.Method+" "+route.Path, true)
	}
	return res, nil
}

func TestSpecCoversEveryRoute(t *testing.T) {
	ts, _ := server(t)
	_ = ts
	srv := New(nil, nil)
	served := map[string]bool{}
	for _, r := range srv.Routes() {
		served[r] = true
	}
	documented := map[string]bool{}
	for path, item := range spec.Paths.Map() {
		for method := range item.Operations() {
			documented[method+" "+path] = true
		}
	}
	var missing, extra []string
	for r := range served {
		if !documented[r] {
			missing = append(missing, r)
		}
	}
	for r := range documented {
		if !served[r] {
			extra = append(extra, r)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing)+len(extra) > 0 {
		t.Fatalf("served but undocumented: %v\ndocumented but not served: %v", missing, extra)
	}
}

func TestSpecServedAndResponsesValidated(t *testing.T) {
	ts, _ := server(t)
	raw := callRaw(t, ts, "GET", "/api/openapi.yaml", "", 200)
	if !bytes.Equal(raw, OpenAPI) {
		t.Fatal("served spec differs")
	}
	// The validator itself must catch a mismatch.
	bad := validating{roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(`{"enabled":"yes"}`))}, nil
	})}
	req, _ := http.NewRequest("GET", "http://x/api/control/enabled", nil)
	if _, err := bad.RoundTrip(req); err == nil {
		t.Fatal("validator accepted a wrong body")
	}
	req, _ = http.NewRequest("GET", "http://x/api/control/enabled", nil)
	teapot := validating{roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 418, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(`{"error":"x"}`))}, nil
	})}
	if _, err := teapot.RoundTrip(req); err == nil {
		t.Fatal("validator accepted an undocumented status")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
