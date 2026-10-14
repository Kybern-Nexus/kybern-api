# MIG-004 increment evidence: exact financial-run mapping coverage

The read-only financial target report now derives the expected legacy-ID
mapping cardinality from every signed Academy/Billing projection and compares
it with all mappings carrying the completed financial import run ID. Existing
per-entity mapping checks still require the exact source identity, target
identity, mapping method, and owning run. Additional mappings from an
unreviewed source row cause a nonzero exit; the command does not modify either
database. The report includes aggregate expected/observed mapping counts and
keeps all completion flags false.

The compiled CLI PostgreSQL integration journey passed with a valid imported
graph and with a deliberately inserted extra same-run mapping. The extra row
was reported as a failed reconciliation without changing the source or target
during the report. Existing target graph drift, source snapshot, journal,
amount, obligation, application, and waitlist checks remain covered.

This increment does not independently authenticate external evidence or
establish full financial reconciliation/cutover. MIG-004 stays In Progress.
