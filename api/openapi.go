// Package api exposes Kybern's authoritative HTTP API contract.
package api

import _ "embed"

// OpenAPI contains the complete OpenAPI contract served by the API Gateway.
//
//go:embed openapi.yaml
var OpenAPI []byte
