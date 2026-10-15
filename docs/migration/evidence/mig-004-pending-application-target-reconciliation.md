# MIG-004 increment evidence: pending-application target reconciliation

## Per-source-table coverage refinement

The aggregate report now separately counts `cohort_applications` and
`waitlist` source decisions, with imported and held counts for each. The
partition is checked to ensure every decision belongs to exactly one source
table and disposition bucket. A real compiled-CLI PostgreSQL journey asserts
the mixed case (one imported and one held application, one imported waitlist
row), while confirming the report remains read-only and does not set full
reconciliation flags. This supports side-by-side comparison with financial
source coverage; it does not assert that the separate signed reports share one
atomic source snapshot.

Added `reconcile-pending-applications REVIEW.json SIGNATURE.base64`, a
read-only audit for one signed pending-application run. It re-reads and verifies
the pinned V1 snapshot, requires the exact completed `academy_pending_applications`
journal and reviewer permission, validates the run's imported-versus-held
counts, and checks every imported application's and profile's exact legacy-ID
mapping and stored target graph. It also rejects additional application/profile
mappings written by that run. Held decisions are counted but are not treated as
missing target imports. Output is aggregate-only; source and target remain
unchanged. The report does not claim financial reconciliation or completion.

Test coverage includes a compiled CLI run against the real PostgreSQL test
database, a mixed imported/held review with exact target graphs, verification
that the reconciliation command is non-mutating, and fail-closed behavior when
a live application profile has drifted from the imported source projection or
the run contains an extra application mapping. Unit tests and command package
tests also pass.

This is one target-coverage increment only. External provider/manual evidence
authenticity, other financial entities, overall migration completion, and
cutover remain unverified; MIG-004 stays In Progress.
