// Package academy owns learning, cohorts, enrollment, and student workflows.
//
// Its domain models are persistence-neutral. Cross-module relationships use
// stable identifiers rather than importing Identity or Billing entities, and
// financial provider state never becomes Academy's source of truth.
package academy
