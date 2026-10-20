# MIG-004: linked paid Academy and Billing target comparison

The read-only financial target command now uses Academy's domain-owned
inspectors to compare the imported application, profile, enrollment and
immutable settlement proof for each selected student. It supports full-payment
and installment imports, including initial installment locks. Reissued receipt
proof is reconstructed using the original immutable run time.

The report includes aggregate Academy graph counts and requires Academy and
Billing matches before setting `target_compared`. A profile change produces
`academy_target_discrepancies` while Billing amount controls can still pass.
This preserves the distinction between matching money and matching the learner
records that money funded. No data is repaired or overwritten.

Verification uses the real compiled CLI after actual Identity/catalogue and
paid-enrollment imports against PostgreSQL. The full-payment, installment and
receipt-reissue journeys check successful cross-domain comparison, then edit
the imported profile and verify the command reports Academy drift without
changing either database. Existing Billing drift and mapping checks remain.

Local verification on 2026-10-20 passed `make check`, the complete race-enabled
`make test-integration` suite on PostgreSQL 5435 / Redis 6380, and the three
focused compiled-command journeys (`TestAcademyApplyCommandAgainstPostgreSQL`,
`TestAcademyFullPaymentApplyCommandAgainstPostgreSQL`, and
`TestAcademyReceiptReissueApplyCommandAgainstPostgreSQL`). The V1-import package
passed the full integration run in 121.373 seconds. Isolated targets use schema
55; the main local database remains clean schema 50.

This increment does not authenticate provider/manual evidence or complete the
migration. MIG-003 and MIG-004 remain In Progress.
