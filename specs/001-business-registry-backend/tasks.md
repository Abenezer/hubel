# Tasks: Business Registry & Directory (Backend)

**Input**: Design documents from `/specs/001-business-registry-backend/`
**Prerequisites**: plan.md, spec.md, data-model.md, contracts/openapi.yaml, research.md, quickstart.md

**Tests**: Tests are explicitly required per plan.md (Unit tests, integration tests, contract tests). Performance tests noted as deferred.

**Organization**: Tasks are grouped by user story to enable independent implementation and testing of each story.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependencies)
- **[Story]**: Which user story this task belongs to (e.g., US1, US2, US3)
- Include exact file paths in descriptions

## Path Conventions

As per the Hubel Constitution and plan.md:

- **Backend**: `/server/` workspace
- Project follows standard Go layout: `cmd/`, `internal/`, `tests/`, `pkg/`

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: Project initialization and basic structure

- [x] T001 Create project directory structure per plan.md (server/cmd/api/, server/internal/business/, server/internal/api/, server/internal/database/, server/internal/config/, server/pkg/truauth/, server/tests/)
- [x] T002 Initialize Go module with go.mod in server/ (Go 1.25+)
- [x] T003 [P] Configure Docker Compose file in server/docker-compose.yml (PostgreSQL 16, Typesense 26.0, API service)
- [x] T004 [P] Add Fiber web framework dependency (github.com/gofiber/fiber/v2)
- [x] T005 [P] Add pgx PostgreSQL driver dependency (github.com/jackc/pgx/v5)
- [x] T006 [P] Add sqlc dependency and configuration in server/internal/database/sqlc.yaml
- [x] T007 [P] Add Goose migration tool dependency (github.com/pressly/goose/v3)
- [x] T008 [P] Add Typesense client dependency (github.com/typesense/typesense-go)
- [x] T009 [P] Add zerolog logging dependency (github.com/rs/zerolog)
- [x] T010 [P] Configure golangci-lint in server/.golangci.yml
- [x] T011 [P] Add testcontainers-go dependency for integration tests (github.com/testcontainers/testcontainers-go)
- [x] T012 [P] Create .env.example file in server/ with all required environment variables
- [x] T013 Create Dockerfile in server/ (multi-stage build with distroless base)
- [x] T014 [P] Create .air.toml for hot reload configuration in server/

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: Core infrastructure that MUST be complete before ANY user story can be implemented

**⚠️ CRITICAL**: No user story work can begin until this phase is complete

- [x] T015 Create database migration 001_create_businesses_table.sql in server/internal/database/migrations/ per data-model.md
- [x] T016 Create configuration struct in server/internal/config/config.go (database, Typesense, TruAuth, server settings per research.md)
- [x] T017 Create Business entity model in server/internal/business/models.go with enums (BusinessType, OperationalStatus)
- [x] T018 Create validation functions in server/internal/business/validation.go for all fields per data-model.md
- [x] T019 Define BusinessRepository interface in server/internal/business/repository.go per data-model.md
- [x] T020 Define BusinessSearcher interface in server/internal/business/search.go per data-model.md
- [x] T021 [P] Create sqlc queries for Business CRUD in server/internal/database/queries/businesses.sql
- [x] T022 [P] Create TruAuth client interface in server/pkg/truauth/client.go per research.md
- [x] T023 [P] Implement TruAuth client with caching in server/pkg/truauth/client_impl.go
- [x] T024 [P] Create authentication middleware in server/internal/api/middleware/auth.go using TruAuth client
- [x] T025 [P] Create logging middleware in server/internal/api/middleware/logging.go with zerolog
- [x] T026 [P] Create RFC 7807 error response structs in server/internal/api/errors.go per research.md
- [x] T027 [P] Create error handler utility in server/internal/api/error_handler.go
- [x] T028 Implement PostgreSQL repository in server/internal/business/repository_postgres.go (Create, GetByID, GetByTIN, Update, SoftDelete, List, BulkCreate methods)
- [x] T029 Implement Typesense searcher in server/internal/business/search_typesense.go (SearchByName, Index, BulkIndex, Delete methods)
- [x] T030 [P] Create Typesense collection initialization tool in server/cmd/tools/init-typesense.go
- [x] T031 [P] Create database seed tool in server/cmd/tools/seed.go
- [x] T032 Create Fiber router setup in server/internal/api/routes.go
- [x] T033 Create main application entry point in server/cmd/api/main.go (config loading, dependencies, server startup)
- [x] T034 [P] Create health check handler in server/internal/api/handlers/health.go
- [x] T035 [P] Write unit tests for validation functions in server/internal/business/validation_test.go

**Checkpoint**: Foundation ready - user story implementation can now begin in parallel

---

## Phase 3: User Story 1 - Business Lookup by TIN (Priority: P1) 🎯 MVP

**Goal**: Enable authoritative business verification via Tax Identification Number lookup. Returns complete business information within 100ms for reliable "does this business exist" queries.

**Independent Test**: Provide a known TIN and verify returned business information matches expected official records. Test with valid, invalid, and malformed TINs to verify all acceptance scenarios.

### Tests for User Story 1

> **NOTE: Write these tests FIRST, ensure they FAIL before implementation**

- [x] T036 [P] [US1] Create contract test for GET /businesses/tin/{tin} in server/tests/contract/business_tin_lookup_test.go
- [x] T037 [P] [US1] Create integration test for TIN lookup journey in server/tests/integration/business_lookup_test.go
- [x] T038 [P] [US1] Create unit test for GetByTIN repository method in server/internal/business/repository_postgres_test.go

### Implementation for User Story 1

- [x] T039 [US1] Implement GET /businesses/tin/{tin} handler in server/internal/api/handlers/business.go (GetByTIN method)
- [x] T040 [US1] Add TIN lookup route to router in server/internal/api/routes.go
- [x] T041 [US1] Add TIN format validation in handler with RFC 7807 error responses
- [x] T042 [US1] Add logging for TIN lookup operations (request received, TIN validated, database query, response returned)
- [x] T043 [US1] Test GetByTIN with 100ms latency requirement using integration tests

**Checkpoint**: At this point, User Story 1 should be fully functional and testable independently. TIN lookup should return results within 100ms.

---

## Phase 4: User Story 2 - Business Search by Name (Priority: P2)

**Goal**: Enable human-friendly business discovery through fuzzy name-based search supporting partial matches and typo tolerance. Returns up to 50 ranked results within 200ms.

**Independent Test**: Perform searches with full names, partial names, and typos. Verify results are relevant, ranked appropriately, and returned within 200ms. Test empty result scenarios.

### Tests for User Story 2

- [x] T044 [P] [US2] Create contract test for GET /businesses/search in server/tests/contract/business_search_test.go
- [x] T045 [P] [US2] Create integration test for search journey in server/tests/integration/business_search_test.go
- [x] T046 [P] [US2] Create unit test for SearchByName method in server/internal/business/search_typesense_test.go

### Implementation for User Story 2

- [x] T047 [US2] Implement GET /businesses/search handler in server/internal/api/handlers/business.go (SearchByName method)
- [x] T048 [US2] Add search route to router in server/internal/api/routes.go
- [x] T049 [US2] Add query parameter validation (min length, limit bounds) with RFC 7807 errors
- [x] T050 [US2] Add logging for search operations (query received, Typesense query, results count, latency)
- [x] T051 [US2] Test SearchByName with 200ms latency requirement and relevance scoring

**Checkpoint**: At this point, User Stories 1 AND 2 should both work independently. Search delivers relevant results within 200ms.

---

## Phase 5: User Story 3 - Register New Business (Priority: P3)

**Goal**: Enable authorized administrators to register new businesses with complete official information. Enforces TIN uniqueness and all validation rules.

**Independent Test**: Submit valid business data and verify creation succeeds with assigned UUID. Test duplicate TIN rejection and field validation errors. Verify new business is retrievable via TIN and appears in search.

### Tests for User Story 3

- [x] T052 [P] [US3] Create contract test for POST /businesses in server/tests/contract/business_create_test.go
- [x] T053 [P] [US3] Create integration test for business registration journey in server/tests/integration/business_registration_test.go
- [x] T054 [P] [US3] Create unit test for Create repository method in server/internal/business/repository_postgres_test.go

### Implementation for User Story 3

- [x] T055 [US3] Implement POST /businesses handler in server/internal/api/handlers/business.go (CreateBusiness method)
- [x] T056 [US3] Add business creation route to router with TruAuth middleware in server/internal/api/routes.go
- [x] T057 [US3] Add request body validation (all fields per data-model.md) with RFC 7807 field-level errors
- [x] T058 [US3] Implement TIN uniqueness check with 409 Conflict response
- [x] T059 [US3] Implement async Typesense indexing after successful creation
- [x] T060 [US3] Add logging for create operations (request received, validation passed, database insert, Typesense sync queued)
- [x] T061 [US3] Test end-to-end registration including TIN lookup and search retrieval

**Checkpoint**: User Stories 1, 2, AND 3 should all work independently. New businesses are immediately retrievable and searchable.

---

## Phase 6: User Story 4 - Update Business Information (Priority: P3)

**Goal**: Enable authorized administrators to update business information while enforcing TIN immutability and optimistic locking.

**Independent Test**: Modify existing business fields and verify changes persist. Test TIN immutability enforcement (422 error). Test concurrent modification detection (409 error). Verify updates reflect in TIN lookup and search.

### Tests for User Story 4

- [x] T062 [P] [US4] Create contract test for PUT /businesses/{id} in server/tests/contract/business_update_test.go
- [x] T063 [P] [US4] Create integration test for update journey in server/tests/integration/business_update_test.go
- [x] T064 [P] [US4] Create unit test for Update repository method with optimistic locking in server/internal/business/repository_postgres_test.go

### Implementation for User Story 4

- [x] T065 [P] [US4] Implement GET /businesses/{id} handler in server/internal/api/handlers/business.go (GetByID method)
- [x] T066 [US4] Add GET by ID route to router in server/internal/api/routes.go
- [x] T067 [US4] Implement PUT /businesses/{id} handler in server/internal/api/handlers/business.go (UpdateBusiness method)
- [x] T068 [US4] Add update route to router with TruAuth middleware in server/internal/api/routes.go
- [x] T069 [US4] Add TIN immutability check with 422 Unprocessable Entity response
- [x] T070 [US4] Add optimistic locking via updated_at comparison with 409 Conflict response
- [x] T071 [US4] Implement async Typesense re-indexing after successful update
- [x] T072 [US4] Add logging for update operations (request received, optimistic lock check, database update, Typesense sync queued)
- [x] T073 [US4] Test concurrent update scenarios with optimistic locking

**Checkpoint**: All CRUD operations complete. Updates maintain data integrity and reflect across all lookup methods.

---

## Phase 7: User Story 5 - Bulk Import Business Data (Priority: P2)

**Goal**: Enable efficient import of thousands to millions of business records from official sources with detailed error reporting and progress tracking.

**Independent Test**: Import sample CSV with valid, duplicate, and invalid records. Verify all valid records are processed, duplicates are skipped, errors are reported with row numbers and field details. Confirm 10k+ records/minute throughput.

### Tests for User Story 5

- [x] T074 [P] [US5] Create contract test for POST /businesses/bulk-import in server/tests/contract/business_bulk_import_test.go
- [x] T075 [P] [US5] Create integration test for bulk import journey in server/tests/integration/business_bulk_import_test.go
- [x] T076 [P] [US5] Create benchmark test for throughput in server/tests/benchmark/bulk_import_bench_test.go

### Implementation for User Story 5

- [x] T077 [US5] Create CSV parser utility in server/internal/business/csv_parser.go (streaming, batch processing)
- [x] T078 [US5] Implement POST /businesses/bulk-import handler in server/internal/api/handlers/business.go (BulkImportBusinesses method)
- [x] T079 [US5] Add bulk import route to router with TruAuth middleware in server/internal/api/routes.go
- [x] T080 [US5] Implement CSV header validation matching expected columns
- [x] T081 [US5] Implement batch processing (250 records per transaction per research.md)
- [x] T082 [US5] Implement per-row validation with error aggregation
- [x] T083 [US5] Implement duplicate TIN handling (skip and count)
- [x] T084 [US5] Implement batch Typesense sync after each transaction commit
- [x] T085 [US5] Create detailed error report structure with row numbers and field errors
- [x] T086 [US5] Add comprehensive logging for bulk import (file received, batches processed, success/error counts)
- [x] T087 [US5] Test bulk import with 10k record dataset verifying throughput ≥10k records/minute

**Checkpoint**: All user stories complete. System handles individual operations and bulk data loads efficiently.

---

## Phase 8: Business Listing & Soft Delete

**Purpose**: Complete remaining CRUD operations for full business management capability

- [x] T088 [P] Create contract test for GET /businesses in server/tests/contract/business_list_test.go
- [x] T089 [P] Create contract test for DELETE /businesses/{id} in server/tests/contract/business_delete_test.go
- [x] T090 Implement GET /businesses handler in server/internal/api/handlers/business.go (ListBusinesses method with pagination)
- [x] T091 [P] Add list route to router in server/internal/api/routes.go
- [x] T092 Add pagination parameter validation (offset, limit, operational_status filter)
- [x] T093 Implement DELETE /businesses/{id} handler in server/internal/api/handlers/business.go (soft delete)
- [x] T094 [P] Add delete route to router with TruAuth middleware in server/internal/api/routes.go
- [x] T095 Implement Typesense removal on soft delete
- [x] T096 [P] Create integration tests for list and delete operations in server/tests/integration/business_list_delete_test.go

---

## Phase 9: Polish & Cross-Cutting Concerns

**Purpose**: Improvements that affect multiple user stories, quality assurance, documentation

- [ ] T097 [P] Create server/README.md documenting architecture, setup, and development workflow
- [ ] T098 [P] Add API usage examples to server/README.md from quickstart.md
- [ ] T099 [P] Document environment variables with descriptions in server/.env.example
- [ ] T100 [P] Create Makefile in server/ with common commands (build, test, lint, migrate, seed)
- [ ] T101 Code cleanup per golangci-lint rules ensuring zero warnings
- [ ] T102 Review all error messages for clarity and actionability per success criteria SC-008
- [ ] T103 [P] Add OpenTelemetry tracing instrumentation per research.md
- [ ] T104 [P] Add Prometheus metrics collection for latency, throughput, error rates
- [ ] T105 Security audit: validate input sanitization, HTTPS configuration, API key handling
- [ ] T106 Validate quickstart.md by running through setup steps
- [ ] T107 Constitution compliance check: Clean Code (self-documenting, patterns), Performance (100ms/200ms targets), Rapid Development (MVP viable), Simplicity (no over-engineering)
- [ ] T108 [P] Create performance test suite with Vegeta in server/tests/benchmark/vegeta_tests.sh
- [ ] T109 [P] Create complex scenario tests with k6 in server/tests/benchmark/k6_scenarios.js
- [ ] T110 Run full test suite and verify 100% pass rate
- [ ] T111 Measure and document actual performance metrics (TIN lookup <100ms p95, search <200ms p95, bulk import ≥10k/min)

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (Phase 1)**: No dependencies - can start immediately
- **Foundational (Phase 2)**: Depends on Setup completion - BLOCKS all user stories
- **User Stories (Phase 3-7)**: All depend on Foundational phase completion
  - User stories can then proceed in parallel (if staffed)
  - Or sequentially in priority order (P1 → P2 → P3)
- **Business Listing (Phase 8)**: Depends on Foundational phase, can run parallel with user stories
- **Polish (Phase 9)**: Depends on all desired user stories being complete

### User Story Dependencies

- **User Story 1 (P1)**: Can start after Foundational (Phase 2) - No dependencies on other stories - **MVP TARGET**
- **User Story 2 (P2)**: Can start after Foundational (Phase 2) - Uses same Business entity - Independently testable
- **User Story 3 (P3)**: Can start after Foundational (Phase 2) - Creates businesses for US1/US2 to query - Independently testable
- **User Story 4 (P3)**: Can start after Foundational (Phase 2) - Updates businesses created by US3 - Independently testable
- **User Story 5 (P2)**: Can start after Foundational (Phase 2) - Bulk version of US3 - Independently testable

### Within Each User Story

- Tests MUST be written and FAIL before implementation
- Handler implementation uses repository and search interfaces defined in Foundational
- Routes added after handlers implemented
- Validation and error handling integrated with implementation
- Integration tests verify end-to-end story functionality
- Story complete before moving to next priority

### Parallel Opportunities

- All Setup tasks marked [P] can run in parallel (9 parallelizable out of 14)
- Foundational tasks marked [P] can run in parallel within dependencies (10 parallelizable out of 21)
- Tests within each user story marked [P] can run in parallel
- Once Foundational phase completes, all user stories can start in parallel (if team capacity allows)
- Phase 8 (listing/delete) can run parallel with user story phases
- Polish tasks marked [P] can run in parallel (8 parallelizable out of 15)

---

## Parallel Example: Foundational Phase

```bash
# After T015-T020 complete, launch these in parallel:
Task T021: "Create sqlc queries for Business CRUD in server/internal/database/queries/businesses.sql"
Task T022: "Create TruAuth client interface in server/pkg/truauth/client.go"
Task T023: "Implement TruAuth client with caching in server/pkg/truauth/client_impl.go"
Task T024: "Create authentication middleware in server/internal/api/middleware/auth.go"
Task T025: "Create logging middleware in server/internal/api/middleware/logging.go"
Task T026: "Create RFC 7807 error response structs in server/internal/api/errors.go"
Task T027: "Create error handler utility in server/internal/api/error_handler.go"
# Then T028-T029 after T021 completes
```

## Parallel Example: User Story 1

```bash
# Launch all tests for User Story 1 together:
Task T036: "Create contract test for GET /businesses/tin/{tin} in server/tests/contract/business_tin_lookup_test.go"
Task T037: "Create integration test for TIN lookup journey in server/tests/integration/business_lookup_test.go"
Task T038: "Create unit test for GetByTIN repository method in server/internal/business/repository_postgres_test.go"
```

---

## Implementation Strategy

### MVP First (User Story 1 Only)

1. Complete Phase 1: Setup (T001-T014) - ~4-6 hours
2. Complete Phase 2: Foundational (T015-T035) - ~16-24 hours (CRITICAL - blocks all stories)
3. Complete Phase 3: User Story 1 (T036-T043) - ~4-6 hours
4. **STOP and VALIDATE**: Test User Story 1 independently
   - TIN lookup with valid TIN returns complete business info <100ms
   - Invalid TIN returns 404 Not Found <100ms
   - Malformed TIN returns 400 Bad Request with clear error
5. **MVP READY** - Single core feature fully functional

### Incremental Delivery (Recommended)

1. Complete Setup + Foundational → Foundation ready (~24-30 hours)
2. Add User Story 1 (TIN Lookup) → Test independently → **MVP Deployable** (~4-6 hours)
3. Add User Story 2 (Search) → Test independently → **Discovery Feature** (~6-8 hours)
4. Add User Story 3 (Register) → Test independently → **Write Operations** (~6-8 hours)
5. Add User Story 5 (Bulk Import) → Test independently → **Data Loading** (~8-12 hours)
6. Add User Story 4 (Update) → Test independently → **Full CRUD** (~6-8 hours)
7. Add Phase 8 (List/Delete) → Test independently → **Complete Management** (~4-6 hours)
8. Complete Phase 9 (Polish) → **Production Ready** (~8-12 hours)

**Total Estimated Effort**: 66-98 hours (2-2.5 weeks for solo developer)

### Parallel Team Strategy

With 3 developers:

1. **Week 1**: All work Setup + Foundational together (~30 hours team effort)
2. **Week 2**: Once Foundational done:
   - Developer A: User Story 1 (P1) + Tests → MVP delivery
   - Developer B: User Story 2 (P2) + User Story 5 (P2) → Search & bulk import
   - Developer C: User Story 3 (P3) + User Story 4 (P3) → Write operations
3. **Week 3**: Integration, Phase 8, Phase 9 → Production ready

**Total Parallel Effort**: ~3 weeks with 3 developers

---

## Notes

- [P] tasks = different files, no dependencies within phase
- [Story] label (US1, US2, etc.) maps task to specific user story for traceability
- Each user story should be independently completable and testable
- Tests are REQUIRED for this feature (per plan.md Testing section)
- Verify tests FAIL before implementing features (TDD approach)
- Commit after each task or logical group of parallelizable tasks
- Stop at any checkpoint to validate story independently
- Performance targets: TIN lookup <100ms p95, Search <200ms p95, Bulk import ≥10k records/min
- All write operations require TruAuth authentication
- RFC 7807 Problem Details format for ALL error responses
- Constitution principles apply: Clean Code First, Performance by Design, Rapid Development Flow, Simplicity Over Complexity
