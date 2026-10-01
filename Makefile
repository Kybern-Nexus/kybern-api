.PHONY: build test test-race test-migrations test-mapping test-mapping-postgres test-legacy-id test-outbox test-worker test-redis test-integration test-identity-e2e test-enrollment-e2e test-academy-admin test-academy-workflows test-academy-sessions test-academy-attendance test-academy-assignments test-academy-labs test-academy-discussions test-academy-notifications test-academy-billing test-academy-discipline test-academy-reporting test-content test-content-blog test-consulting test-workforce vet fmt-check openapi-validate openapi-compat check dev-gateway dev-worker migrate-up migrate-down migrate-version local-up local-down

MIGRATION_TEST_DATABASE_URL ?= postgres://kybern:kybern_local@localhost:5435/kybern_v2?sslmode=disable
OUTBOX_TEST_DATABASE_URL ?= $(MIGRATION_TEST_DATABASE_URL)
WORKER_TEST_DATABASE_URL ?= $(MIGRATION_TEST_DATABASE_URL)
REDIS_TEST_URL ?= redis://localhost:6380/0
IDENTITY_E2E_TEST_DATABASE_URL ?= $(MIGRATION_TEST_DATABASE_URL)
ENROLLMENT_E2E_TEST_DATABASE_URL ?= $(MIGRATION_TEST_DATABASE_URL)
OPENAPI_FORMAT ?= text
V1_MAPPING_TEST_DATABASE_URL ?=

.PHONY: test-import-v1

test-import-v1:
	TEST_DATABASE_URL='$(MIGRATION_TEST_DATABASE_URL)' go test -race -count=1 -run 'AgainstPostgreSQL$$' -v ./internal/orchestration/v1import

build:
	go build ./cmd/...

test:
	go test ./...

test-race:
	go test -race ./...

test-migrations:
	TEST_DATABASE_URL='$(MIGRATION_TEST_DATABASE_URL)' go test -count=1 -run '^TestMigrationsAgainstPostgreSQL$$' ./internal/platform/migration

test-mapping:
	go test -count=1 -run '^TestV1FieldMappingCoversPinnedSchema$$' ./internal/platform/migration

test-mapping-postgres:
	@test -n '$(V1_MAPPING_TEST_DATABASE_URL)' || (echo 'V1_MAPPING_TEST_DATABASE_URL must name a disposable V1 database' && exit 1)
	KYBERN_V1_DATABASE_URL='$(V1_MAPPING_TEST_DATABASE_URL)' go test -count=1 -run '^TestV1SchemaManifestAgainstPostgreSQL$$' ./internal/platform/migration

test-legacy-id:
	TEST_DATABASE_URL='$(MIGRATION_TEST_DATABASE_URL)' go test -race -count=1 -run '^TestLegacyIDRepositoryAgainstPostgreSQL$$' -v ./internal/platform/migration

test-outbox:
	TEST_DATABASE_URL='$(OUTBOX_TEST_DATABASE_URL)' go test -count=1 -run 'AgainstPostgreSQL$$' ./internal/platform/outbox

test-worker:
	TEST_DATABASE_URL='$(WORKER_TEST_DATABASE_URL)' go test -count=1 -run 'AgainstPostgreSQL$$' ./internal/platform/worker

test-redis:
	TEST_REDIS_URL='$(REDIS_TEST_URL)' go test -count=1 -run 'AgainstRedis$$' ./internal/platform/redis ./internal/gateway/ratelimit ./internal/gateway/publiccache ./internal/gateway/httpapi

test-integration:
	TEST_DATABASE_URL='$(MIGRATION_TEST_DATABASE_URL)' TEST_REDIS_URL='$(REDIS_TEST_URL)' go test -race -count=1 -run 'Against(PostgreSQL|Redis)$$' ./...

test-identity-e2e:
	TEST_DATABASE_URL='$(IDENTITY_E2E_TEST_DATABASE_URL)' go test -race -count=1 -run '^TestIdentityAPIEndToEndAgainstPostgreSQL$$' -v ./internal/gateway/httpapi

test-enrollment-e2e:
	TEST_DATABASE_URL='$(ENROLLMENT_E2E_TEST_DATABASE_URL)' go test -race -count=1 -run '^TestPaidEnrollmentEndToEndAgainstPostgreSQL$$' -v ./internal/gateway/httpapi

test-academy-admin:
	TEST_DATABASE_URL='$(MIGRATION_TEST_DATABASE_URL)' go test -race -count=1 -run '^TestAcademyAdministrationAgainstPostgreSQL$$' -v ./internal/testsupport/integration

test-academy-workflows:
	TEST_DATABASE_URL='$(MIGRATION_TEST_DATABASE_URL)' go test -race -count=1 -run '^TestAcademySelfServicePaidEnrollmentAgainstPostgreSQL$$' -v ./internal/testsupport/integration

test-academy-sessions:
	TEST_DATABASE_URL='$(MIGRATION_TEST_DATABASE_URL)' go test -race -count=1 -run '^TestAcademyClassSessionsAgainstPostgreSQL$$' -v ./internal/testsupport/integration

test-academy-attendance:
	TEST_DATABASE_URL='$(MIGRATION_TEST_DATABASE_URL)' go test -race -count=1 -run '^TestAcademyAttendanceAgainstPostgreSQL$$' -v ./internal/testsupport/integration

test-academy-assignments:
	TEST_DATABASE_URL='$(MIGRATION_TEST_DATABASE_URL)' go test -race -count=1 -run '^TestAcademyAssignmentsAgainstPostgreSQL$$' -v ./internal/testsupport/integration

test-academy-labs:
	TEST_DATABASE_URL='$(MIGRATION_TEST_DATABASE_URL)' go test -race -count=1 -run '^TestAcademyLabsAgainstPostgreSQL$$' -v ./internal/testsupport/integration

test-academy-discussions:
	TEST_DATABASE_URL='$(MIGRATION_TEST_DATABASE_URL)' go test -race -count=1 -run '^TestAcademyDiscussionsAgainstPostgreSQL$$' -v ./internal/testsupport/integration

test-academy-notifications:
	TEST_DATABASE_URL='$(MIGRATION_TEST_DATABASE_URL)' go test -race -count=1 -run '^TestAcademyNotificationsAgainstPostgreSQL$$' -v ./internal/testsupport/integration

test-academy-billing:
	TEST_DATABASE_URL='$(MIGRATION_TEST_DATABASE_URL)' go test -race -count=1 -run '^TestInstallmentBillingAccessLifecycleAgainstPostgreSQL$$' -v ./internal/testsupport/integration

test-academy-discipline:
	TEST_DATABASE_URL='$(MIGRATION_TEST_DATABASE_URL)' go test -race -count=1 -run '^TestAcademyDisciplineAgainstPostgreSQL$$' -v ./internal/testsupport/integration
	TEST_DATABASE_URL='$(MIGRATION_TEST_DATABASE_URL)' go test -race -count=1 -run '^TestAcademyVerticalSliceHTTPAgainstPostgreSQL$$' -v ./internal/gateway/httpapi

test-academy-reporting:
	TEST_DATABASE_URL='$(MIGRATION_TEST_DATABASE_URL)' go test -race -count=1 -run '^TestAcademyReportingAgainstPostgreSQL$$' -v ./internal/testsupport/integration
	TEST_DATABASE_URL='$(MIGRATION_TEST_DATABASE_URL)' go test -race -count=1 -run '^TestAcademyVerticalSliceHTTPAgainstPostgreSQL$$' -v ./internal/gateway/httpapi

test-content:
	TEST_DATABASE_URL='$(MIGRATION_TEST_DATABASE_URL)' go test -race -count=1 -run '^TestContentProfileAndProjectsAgainstPostgreSQL$$' -v ./internal/testsupport/integration
	TEST_DATABASE_URL='$(MIGRATION_TEST_DATABASE_URL)' go test -race -count=1 -run '^TestContentHTTPAgainstPostgreSQL$$' -v ./internal/gateway/httpapi
	TEST_DATABASE_URL='$(MIGRATION_TEST_DATABASE_URL)' TEST_REDIS_URL='$(REDIS_TEST_URL)' go test -race -count=1 -run '^TestContentCacheMutationFreshnessAgainstRedis$$' -v ./internal/gateway/httpapi

test-content-blog:
	TEST_DATABASE_URL='$(MIGRATION_TEST_DATABASE_URL)' go test -race -count=1 -run '^TestContentBlogLifecycleAgainstPostgreSQL$$' -v ./internal/testsupport/integration
	TEST_DATABASE_URL='$(MIGRATION_TEST_DATABASE_URL)' go test -race -count=1 -run '^TestContentBlogHTTPAgainstPostgreSQL$$' -v ./internal/gateway/httpapi

test-consulting:
	TEST_DATABASE_URL='$(MIGRATION_TEST_DATABASE_URL)' go test -race -count=1 -run '^TestConsulting.*AgainstPostgreSQL$$' -v ./internal/testsupport/integration
	TEST_DATABASE_URL='$(MIGRATION_TEST_DATABASE_URL)' go test -race -count=1 -run '^TestConsulting.*AgainstPostgreSQL$$' -v ./internal/gateway/httpapi

test-workforce:
	TEST_DATABASE_URL='$(MIGRATION_TEST_DATABASE_URL)' go test -race -count=1 -run '^TestWorkforce.*AgainstPostgreSQL$$' -v ./internal/workforce ./internal/orchestration/workforceaccess
	TEST_DATABASE_URL='$(MIGRATION_TEST_DATABASE_URL)' go test -race -count=1 -run '^TestWorkforce.*AgainstPostgreSQL$$' -v ./internal/gateway/httpapi

vet:
	go vet ./...

fmt-check:
	@test -z "$$(gofmt -l .)" || (gofmt -l . && exit 1)

openapi-validate:
	go tool oasdiff validate --allow-external-refs=false --fail-on ERR --format '$(OPENAPI_FORMAT)' api/openapi.yaml

openapi-compat:
	OPENAPI_FORMAT='$(OPENAPI_FORMAT)' ./scripts/check-openapi-compatibility.sh

check: fmt-check vet openapi-validate test build

dev-gateway:
	@set -a; [ -f .env ] && . .env; set +a; go run ./cmd/api-gateway

dev-worker:
	@set -a; [ -f .env ] && . .env; set +a; go run ./cmd/worker

migrate-up:
	go run ./cmd/migrate up

migrate-down:
	go run ./cmd/migrate down 1

migrate-version:
	go run ./cmd/migrate version

local-up:
	docker compose up -d

local-down:
	docker compose down
