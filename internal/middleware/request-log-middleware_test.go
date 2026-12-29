package middleware

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"prime-erp-core/internal/requestcontext"

	"github.com/gin-gonic/gin"
)

func TestRequestLogIDsWithoutStorage(t *testing.T) {
	t.Setenv("API_LOG_ENABLED", "false")
	router := gin.New()
	RegisterMiddlewares(router)
	router.GET("/trace", func(c *gin.Context) {
		trace, _ := requestcontext.GetTraceID(c.Request.Context())
		c.String(200, trace)
	})
	previous := ""
	for _, input := range []string{"parent", ""} {
		req := httptest.NewRequest("GET", "/trace", nil)
		req.Header.Set("X-Trace-ID", input)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		id := rec.Header().Get("X-Request-ID")
		trace := rec.Body.String()
		if rec.Code != 200 || id == "" || id == previous || trace == "" || (input != "" && trace != input) {
			t.Fatalf("status=%d request=%q trace=%q", rec.Code, id, trace)
		}
		previous = id
	}
}

func TestRequestLogBodyProtection(t *testing.T) {
	data := []byte(`[{"api_key":"hidden","accessToken":"hidden","id":9007199254740993}]`)
	got, err := json.Marshal(safeLogBody(data))
	if err != nil || string(got) != `[{"accessToken":"[REDACTED]","api_key":"[REDACTED]","id":9007199254740993}]` {
		t.Fatalf("%s %v", got, err)
	}
	if safeLogBody([]byte(strings.Repeat("1", logBodyLimit+1))) != "[body omitted: exceeds 64 KiB]" || safeLogBody([]byte("raw")) != "[body omitted: non-JSON]" {
		t.Fatal("expected body omission")
	}
}
