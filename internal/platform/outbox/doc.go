// Package outbox persists domain events in the PostgreSQL transactional
// outbox. Events must be enqueued through a database transaction so business
// state and its resulting events commit or roll back together.
package outbox
