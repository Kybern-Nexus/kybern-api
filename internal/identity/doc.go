// Package identity owns users, credentials, sessions, roles, and permissions.
//
// Its models are persistence-neutral domain contracts. Application use cases
// expose authentication operations through narrow ports, while PostgreSQL
// repositories map the models to the auth schema without exposing database
// types to callers. Sensitive credential and session values use guarded value
// types that redact formatted output and reject JSON serialization.
package identity
