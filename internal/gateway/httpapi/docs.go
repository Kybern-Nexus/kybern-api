package httpapi

import (
	_ "embed"
	"net/http"

	apiContract "github.com/Kybern-Nexus/kybern-api/api"
)

//go:embed swagger.html
var swaggerUI []byte

func openAPI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/yaml")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(apiContract.OpenAPI)
}

func swagger(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(swaggerUI)
}
