# Billing Domain Models

## Status

Accepted BIL-001 implementation baseline.

## Boundary

Billing is Kybern's sole financial source of truth. Academy may hold a bounded
seat reservation and derive access from a verified Billing outcome, but it does
not store provider transactions, charged amounts, fees, receipt numbers, or
allocation balances.

The core model is provider-neutral:

```text
Payment (business obligation)
   |
   +-- Transaction (one collection attempt)
   |       `-- Receipt (immutable proof after success)
   |
   `-- Allocation (settled transaction money applied to the obligation)
```

This separation replaces the V1 pattern where one payment-history row acted as
gateway record, ledger entry, receipt source, and student balance update.

## Money

`Money` stores a signed 64-bit count of minor units plus a currency. Financial
models require positive amounts; zero remains representable for fees and
calculated balances. Floating-point values and major-unit API inputs are not
accepted in the domain.

Only `NGN` is currently supported and one minor unit is one kobo. Supporting
another currency requires an explicit domain, pricing, persistence, and
provider-adapter change. A syntactically valid ISO code alone does not imply
that Kybern can price, collect, refund, reconcile, or report that currency.

Paystack also requires transaction amounts in the currency's subunit. That
transport rule is consistent with, but does not define, the Billing value
object: [Paystack API currency and subunit rules](https://paystack.com/docs/api/).

## Payment

A `Payment` is the amount owed by one stable Identity user for one business
subject. BIL-001 supports the `academy_enrollment` purpose, whose subject is the
stable Academy application ID. Billing defines its own ID types and does not
import Academy entities.

The payment lifecycle is:

```text
pending -> partially_paid -> paid
   |
   `-> cancelled
```

The amount due and allocated amount always share a currency. A pending or
cancelled payment has no allocation. A partially paid amount is greater than
zero and below the amount due. A paid amount equals the amount due and records
its terminal timestamp. Cancellation is allowed only before money is allocated;
later refund/reversal policy must use explicit ledger records rather than erase
financial history.

## Transaction

A `Transaction` is one attempt to collect some or all of a payment's remaining
amount. Multiple attempts can belong to one payment, which keeps retries and
installments distinct from the business obligation.

```text
pending -> succeeded
   |
   `-> failed
```

Transactions record:

- the owning payment;
- provider and provider reference;
- expected gross amount and currency;
- terminal provider transaction ID and normalized channel on success;
- provider fee and derived net amount; and
- a bounded machine-readable failure code on failure.

Success requires the verified settled amount to exactly match the expected
amount and currency. Provider responses and free-form failure messages are not
domain state and must not leak into logs or public errors.

Provider transaction IDs are stored as opaque text. Paystack currently directs
integrations that use its numeric transaction ID to support an unsigned 64-bit
value; PostgreSQL has no unsigned `BIGINT`, and future providers may use
non-numeric IDs. Decimal text preserves Paystack's complete range without
making the core model provider-specific. See the
[Paystack Transaction API](https://paystack.com/docs/api/transaction/).

Paystack-specific reference characters, channels, checkout URLs, and response
mapping belong to BIL-003. The core accepts a bounded visible-ASCII provider
reference and canonical internal channel code. The adapter must apply the
provider's stricter contract.

## Receipt

A `Receipt` is immutable proof of one successful transaction. It contains a
Kybern-owned human-safe receipt number, payment and transaction IDs, gross
amount, currency, and issue time. It cannot be created from a pending or failed
transaction or before settlement.

The internal number is deliberately independent of a gateway receipt field;
Paystack transaction responses can return a null `receipt_number`. One receipt
per successful transaction and receipt-number uniqueness are persistence
constraints for BIL-002.

## Allocation

An `Allocation` is an immutable ledger entry applying positive settled funds
from a successful transaction to its payment. Creating an allocation advances
the payment snapshot in the same domain operation. It rejects:

- pending or failed transactions;
- transactions belonging to another payment;
- currency mismatches;
- amounts above the transaction amount;
- amounts above the payment remainder; and
- allocation times before transaction settlement.

BIL-002 must persist the allocation and updated payment atomically, lock the
affected aggregates, and enforce concurrent aggregate sums so webhook retries
or competing workers cannot allocate the same funds twice.

## Persistence enforcement

Migration `000008_billing_models` maps the four financial records to
`billing.payments`, `billing.transactions`, `billing.receipts`, and
`billing.allocations`. Amounts are `BIGINT` minor units and currency is carried
through internal composite foreign keys, preventing a receipt or allocation
from being attached to the wrong payment or currency.

Allocation and payment-snapshot writes must occur in one database transaction.
Deferred constraint triggers lock the owning payment and transaction at commit,
then compare immutable allocation sums with both the transaction amount and the
payment snapshot. This makes the limits concurrency-safe rather than relying on
an earlier application-level balance read. Receipts and allocations reject
updates and deletes, and terminal payments and transactions cannot be rewritten.

`payer_user_id` and the Academy application `subject_id` intentionally have no
cross-schema foreign keys. They are stable references validated through module
ports, preserving exclusive schema ownership and later service extraction.

## Security and operational rules

- Models contain stable user/resource IDs, not applicant email or profile data.
- No raw webhook body, signature, authorization code, checkout URL, card data,
  bank details, IP address, or provider log is part of these models.
- Provider credentials and HMAC verification belong to BIL-003/BIL-004.
- Signed webhook receipts and idempotent processing belong to BIL-004. Paystack
  retries unacknowledged webhook events, so receipt and transaction uniqueness
  must be database-backed: [Paystack webhook rules](https://paystack.com/docs/payments/webhooks/).
- Billing events belong to BIL-005 and must carry stable IDs and bounded
  financial facts without provider secrets or personal data.
- Domain validation produces machine-checkable errors. Structured operation
  logs and metrics belong to the application/adapter layer where outcome,
  latency, provider, and correlation IDs can be recorded safely.

## Deferred work

- BIL-002: completed by reversible `billing` schema migrations and database
  constraints; repository implementations remain part of the consuming Billing
  application work.
- BIL-003: Paystack initialization adapter and provider-specific validation.
- BIL-004: signed, idempotent webhook receipt processing.
- BIL-005: transactional `billing.payment.received.v1` publication.
- ENR-007: public HTTP and OpenAPI contracts.
- Later Academy billing work: installment schedules, overdue access policy,
  refunds, manual-payment authorization, and reconciliation projections.
