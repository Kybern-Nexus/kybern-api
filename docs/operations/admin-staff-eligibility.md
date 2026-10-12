# Administrator staff eligibility

Administrative Workforce reads and writes require an active employee or contractor relationship as well as the relevant Identity permissions. A platform.admin role alone does not create employment records. Additional instructor roles and existing passwords remain independent.

Administrator and instructor invitations now create a pending Workforce record automatically, using the employee/contractor relationship selected by the inviter (employee is the compatibility default). Acceptance activates the staff record in the same transaction as the Identity role grant. Existing staff keep their recorded relationship; suspended or offboarded staff cannot be reactivated through an invitation. Course assignments remain separate. Older accounts missing staff history need an explicitly approved repair; do not bypass staff eligibility checks.

## Staging repair

The guarded `cmd/repair-staging-admin-workforce` command repairs only an active platform administrator without any existing staff history. It requires APP_ENV=staging, the dedicated kybern_v2_staging database, an explicit email, employee/contractor relationship and --confirm-staging. It uses the Workforce create/activate domain operations in one transaction and records their events. It does not modify passwords, assign roles, or reactivate suspended/offboarded staff. Existing history must use the normal lifecycle controls.

## Staff directory

Authorized Workforce list and detail reads include an Identity-owned projection of names, email and current role names/keys. The Gateway first enforces Workforce authorization and only then resolves the returned staff identities. Lookup is bounded to 100 identities and is not exposed as an arbitrary public directory endpoint. Credentials and sessions are never included; response caching remains disabled. Profiles without names use the email to identify the person.

`cmd/repair-staging-staff` also supports existing instructors and pending privileged invitations. It preserves pending employment until the invitation is accepted and only activates relationships for already active identities.
