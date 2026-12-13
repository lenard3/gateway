package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

type requestFailure struct {
	Error requestFailureInner `json:"error"`
}
type requestFailureInner struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type requestNormal struct {
	Message string `json:"message"`
}

func TestSurvivePanic(t *testing.T) {
	var r requestFailure

	// Init gin in testing mode and register the func gin gets to use
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(Recovery())

	// blow up the route on purpose
	router.GET("/fail", func(c *gin.Context) {
		panic("fail")
	})

	// request the panic route
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/fail", nil)
	router.ServeHTTP(w, req)

	// unpack body into structs
	body := []byte(w.Body.String())
	if err := json.Unmarshal(body, &r); err != nil {
		t.Errorf("unmarshal error: %s", err)
	}

	assert.Equal(t, failureCode, r.Error.Code)
	assert.Equal(t, failureMessage, r.Error.Message)
}

func TestPassesNormalTraffic(t *testing.T) {
	var r requestNormal
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(Recovery())

	router.GET("/ok", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"message": "ok"})
	})

	// request the panic route
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/ok", nil)
	router.ServeHTTP(w, req)

	// unpack body into structs
	body := []byte(w.Body.String())
	if err := json.Unmarshal(body, &r); err != nil {
		t.Errorf("unmarshal error: %s", err)
	}

	assert.Equal(t, "ok", r.Message)
	assert.Equal(t, http.StatusOK, w.Code)
}
