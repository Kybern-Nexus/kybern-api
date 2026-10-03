# MIG-004 historical tuition review — verification evidence

This increment continues a prerequisite of MIG-003, not a completed ETL
workflow. Both parent issues remain In Progress.

## Implemented

- Added separately signed `validate-financial-tuition` operator command.
- Bound financial and enrollment source snapshots, exact student coverage,
  reviewer/expiry and isolated target under the pinned V1 schema contract.
- Validated source tuition through Billing, imported Identity provenance,
  cohort/course mappings and current Academy catalogue price.
- Distinguished equal catalogue pricing from explicitly evidenced historical
  price differences; never silently replaced an original student obligation.
- Supported explicit holds without claiming all tuition is validated.
- Preserved installment-lock requirements and rejected financial source
  discrepancies, wrong destinations, target price drift and revoked authority.
- Kept all source/target processing read-only and output aggregate-only.

## Verified locally

- `make check`: formatting, vet, OpenAPI validation, all tests and command builds.
- Full race-enabled `make test-integration` against PostgreSQL 5435/Redis 6380.
- Compiled CLI lifecycle against generic CI and actual pinned V1 SQL at clean
  version 32, extracted read-only from commit
  `8bcdc5248d998eeca681d3adf424e8693ebc5c7b`.
- Real Identity principal import and signed catalogue approval/import precede
  the tuition command; test destinations are not fabricated substitute rows.
- Every CLI invocation uses PostgreSQL-enforced read-only URLs and compares
  selected source/relevant target fingerprints, with privacy checks on stdout
  and stderr.
- Tested replay, catalogue drift, signed historical price preservation, silent
  repricing denial, wrong user/course/cohort, source drift and refreshed source
  mismatch, permission revocation, reviewer suspension, installment requirements,
  all-candidate coverage, partial holds and all-held accounting.
- Unit/contract tests cover missing/negative/zero historical amounts, explicit
  zero current catalogue price, exact currency/basis/evidence, duplicates,
  discrepancies, signature/hash/timing/bounds and ambiguous JSON.

## Explicit remaining scope

No HTTP or schema change, no V1 edits, no enrollment, payment, obligation, role or
notification writes. Raw pricing evidence is reviewed by the authorized human;
this command does not authenticate original invoices/contracts. It does not
combine prior payment-evidence approvals automatically or verify financial
provider authenticity. Waitlist allocation, financial deduplication, historical
obligations/installments/receipts, atomic persistence and per-entity comparison
remain pending. Full financial/migration completion flags remain false.

MIG-003's stale Workforce implementation checkbox was corrected against merged
PR #174. Real-staff rehearsal and the remaining ETL stages stay unchecked.

See [operator contract](../financial-tuition-review.md).
