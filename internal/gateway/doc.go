// Package gateway is the only public backend ingress.
//
// It owns transport-level policy and delegates authenticated requests to the
// owning business module. It contains no product business rules.
package gateway
