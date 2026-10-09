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
mapping are owned by the BIL-003 adapter. The core accepts a bounded
visible-ASCII provider reference and canonical internal channel code. The
adapter applies the provider's stricter contract.

## Payment initialization and resumable checkout

BIL-003 introduces an application service around the provider-neutral models
and a Paystack adapter. The service accepts the authenticated payer ID, Academy
application ID, verified customer email, and server-derived amount due. It
finds or creates the stable payment obligation, initializes a transaction only
for the remaining amount, and stores the successful provider response
atomically with the pending transaction.

ENR-007 closes the trust boundary at the HTTP edge. Each course stores its NGN
tuition in minor units; the checkout orchestrator loads the owned
payment-pending application, unexpired held reservation, Identity email, and
course price before calling Billing. The request contract accepts neither an
email nor an amount, so a browser cannot lower the price or charge another
identity. Zero-priced legacy or maintenance rows are excluded from the public
catalog and cannot initialize checkout.

`billing.checkout_sessions` is adapter persistence, not financial ledger
state. It contains the Paystack authorization URL and access code required to
resume an active checkout. It deliberately does not contain the customer
email, secret key, request authorization header, provider error message, or
card/bank data. Identity and Academy remain the owners of customer and
application data.

An active checkout is reused for repeated initialization requests. This avoids
asking an applicant to re-enter the application or creating duplicate local
payment attempts when they return at the payment step. The database permits
only one active checkout per payment and the repository serializes competing
writes with a transaction-scoped advisory lock. The external Paystack call is
kept outside the database transaction so a slow network request never holds
database locks. Two truly concurrent first requests can therefore create two
provider-side access codes; only the first persisted session is returned and
reused, while the losing response is never exposed. Provider reconciliation
and stale-session invalidation can close that rare orphan-attempt gap without
trading it for long-held database transactions.

The adapter:

- sends amounts as base-10 minor-unit strings and generates a Kybern-owned,
  Paystack-safe reference from the transaction UUID;
- keeps the backend secret exclusively in the Authorization header;
- sends only stable Kybern IDs in stringified provider metadata;
- enforces bounded timeouts, disables redirects, caps response bodies, and
  requires HTTPS outside loopback tests;
- validates the returned reference, access code, and Paystack-hosted checkout
  URL before persistence; and
- maps provider failures to stable internal error categories without exposing
  response messages that may contain personal or operational data.

The HTTP transport is OpenTelemetry-instrumented so provider latency and
request outcomes can be observed without logging request bodies or secrets.
The consuming HTTP/application edge should add correlation IDs and bounded
outcome metrics when ENR-007 exposes the public vertical-slice contract.

## Signed webhook settlement

BIL-004 exposes `POST /v1/billing/webhooks/paystack` as a provider callback,
not a browser endpoint. It is excluded from session, CSRF, CORS-credential, and
public Redis rate-limit requirements. Every request is bounded to 256 KiB and
must carry Paystack's `X-Paystack-Signature`. The adapter computes HMAC-SHA512
over the exact raw bytes and compares the decoded digest in constant time
before any JSON parsing or database access.

Only `charge.success` changes financial state. Other correctly signed events
receive `200 OK` without being parsed into provider-specific customer data.
For a successful charge, Billing requires an existing Paystack reference and
an exact match for expected amount, NGN currency, successful status, channel,
and provider transaction ID. A mismatch cannot grant access and receives a
non-success response for operational investigation.

The following changes commit in one PostgreSQL transaction:

1. the pending transaction becomes succeeded with its opaque provider ID,
   normalized channel, fee, and provider settlement time;
2. the active checkout becomes consumed;
3. one immutable allocation applies the collected amount to the payment;
4. the payment snapshot advances to partially paid or paid;
5. one immutable Kybern receipt is issued; and
6. one immutable `billing.webhook_receipts` row records the provider event key
   and SHA-256 digest; and
7. one `billing.payment.received.v1` record enters the shared transactional
   outbox.

The unique `(provider, event_type, provider_transaction_id)` key and locked
transaction row make sequential and concurrent retries idempotent. Replays
return `200 OK` without duplicating allocations or receipts. Unknown local
references and transient database failures return `503`, allowing Paystack's
delivery retries to recover from initialization races or outages. Valid signed
events that contradict existing financial state return `422` and emit bounded
error telemetry rather than silently accepting value.

Raw webhook bodies and signatures are never stored or logged. Customer email,
authorization details, card/bank fields, IP address, gateway response text,
and other provider payload fields are intentionally not modeled. Metrics use
only bounded outcome and reason labels; logs contain stable local IDs after a
successful lookup.

## Payment-received event

BIL-005 publishes `billing.payment.received.v1` only after a verified Paystack
payment has produced a valid transaction, allocation, receipt, and payment
snapshot. Its envelope uses the payment ID as `subject`, source
`kybern-api/billing`, version `1`, and the provider settlement time as
`occurred_at`.

The versioned payload contains only stable local facts:

- `paymentId`, `transactionId`, `receiptId`, and `allocationId`;
- `payerUserId`, payment `purpose`, and the Academy application `subjectId`;
- `amountReceivedMinor`, `amountDueMinor`, and cumulative `allocatedMinor`;
- `currency`, resulting `paymentStatus`, and `receivedAt`.

Provider transaction IDs, references, checkout access codes, customer email,
signatures, authorization data, raw webhook content, and provider fees are not
part of this cross-module contract. Academy therefore receives enough evidence
to identify and verify the paid application without coupling itself to
Paystack or receiving applicant profile data.

The event insert uses the same PostgreSQL transaction as all six settlement
writes. An outbox failure rolls the complete settlement back and returns a
retryable webhook failure; the provider can retry without partial financial
state. The durable webhook-receipt check returns before event creation on a
replay, so sequential and concurrent retries cannot enqueue duplicate payment
events. Delivery attempts, bounded retries, terminal failures, and worker
telemetry remain owned by the Platform outbox worker.

## Installment schedules and manual settlements

ACY-008 keeps one immutable payment obligation for the full course tuition and
models installments as a collection schedule against that obligation. An
administrator configures bounded terms on each course: a positive initial
amount below tuition, two to twelve total installments, a 7-to-90-day interval,
and a 0-to-30-day grace period. The learner may select full payment or those
server-owned terms while the application is still a draft; the selection is
immutable after submission.

The first provider collection attempt uses the configured initial amount. The
worker activates the plan only when cumulative verified allocations reach that
threshold, so several smaller off-platform contributions remain valid without
granting access prematurely. Activation anchors later due dates at the later of
the threshold-crossing receipt time or cohort start. Minor-unit splitting
preserves the exact tuition total, including remainders. Later checkout requests
derive the next amount from the first uncovered cumulative installment; neither
the browser nor an administrator supplies that amount.

Each verified collection continues to publish `billing.payment.received.v1`.
Only the plan's recorded activation event may provision the enrollment; later
and final installment events reconcile the schedule without duplicating the
student role or enrollment. The hourly overdue pass claims a bounded batch with
`FOR UPDATE SKIP LOCKED`, marks uncovered due installments overdue, creates one
current Academy payment lock, and publishes `billing.installment.overdue.v1`.
Reconciliation releases the lock when no overdue cumulative amount remains,
while retaining lock history.

Permission `billing.payment.record` gates manual bank-transfer, cash, POS, and
other verified settlements. Migration `000022` installs the stable permission
catalogue entry but deliberately grants it to no role; role grants remain an
audited Identity administration/bootstrap decision. A manual settlement locks the payment, rejects an
overpayment, uses its external reference as a durable idempotency key, and
atomically writes the transaction, allocation, payment snapshot, immutable
receipt, immutable recorder audit row, and outbox event. It also invalidates any
active provider checkout because its amount was calculated before the manual
settlement changed the remainder. PostgreSQL remains authoritative; Redis is
not used for financial balances, schedules, locks, or idempotency. Separation of
duties prevents a recorder from settling their own payment. Replaying an exact
reference, subject, amount, source, and receipt time returns the original result
even after that settlement fully paid the obligation; reusing a reference with
different evidence is a conflict.

The authenticated learner billing projection exposes only obligation totals,
the installment schedule, receipts, and current payment-lock state. Provider
references, access codes, secrets, and raw responses are excluded.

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
- No raw webhook body, signature, card data, bank details, IP address, or
  provider log is part of the financial models. The resumable authorization URL
  and access code are isolated in adapter-owned checkout persistence.
- Provider credentials are backend-only adapter configuration. HMAC webhook
  verification belongs to BIL-004.
- Signed webhook receipts and idempotent processing are implemented by
  BIL-004. Paystack retries unacknowledged webhook events, so receipt and
  transaction uniqueness are database-backed: [Paystack webhook rules](https://paystack.com/docs/payments/webhooks/).
- `billing.payment.received.v1` carries stable IDs and bounded financial facts
  without provider secrets or personal data.
- Domain validation produces machine-checkable errors. Structured operation
  logs and metrics belong to the application/adapter layer where outcome,
  latency, provider, and correlation IDs can be recorded safely.

## Deferred work

- BIL-002: completed by reversible `billing` schema migrations and database
  constraints; repository implementations remain part of the consuming Billing
  application work.
- BIL-003: implemented Paystack initialization adapter, durable resumable
  checkout state, and provider-specific validation.
- BIL-004: implemented signed, idempotent Paystack webhook settlement and
  digest-only delivery receipts.
- BIL-005: implemented transactional, privacy-bounded
  `billing.payment.received.v1` publication.
- ENR-007: public HTTP and OpenAPI contracts.
- ACY-008: implemented installment schedules, overdue access policy,
  permissioned manual settlements, and learner reconciliation projections.
- Later Billing work: refunds, reversals, disputes, and accounting exports.

## Historical installment persistence (MIG-003 building block)

Migration 42 separates historical activation causation from a real live payment
event. Billing owns immutable `legacy_installment_receipts`, with exact plan/payment
binding, original activation instant, snapshot time and initial graph digest. There
are no cross-domain foreign keys or queries. Live activated plans still require
their real event unless exact historical activation proof exists; imports never
substitute a journal/transaction UUID as an event.

A pending imported plan can later activate from a genuine live event, retaining
its pending initial receipt. A historically activated plan cannot replace its
original activation with an invented event or different instant. Later collections
and completion remain possible. Internal domain adapters preserve explicit uneven
schedule amounts, dates and ledger-derived state rather than applying today's
equal-split constructor. Signed authority, Academy locks, mappings/journal and
financial reconciliation remain orchestration work, not capabilities of this
adapter. Empty down/up is supported; populated downgrade requires restoring the
pre-import target snapshot. See [the contract](../migration/billing-installment-persistence.md).
