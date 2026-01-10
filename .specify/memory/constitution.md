# Hubel Constitution

<!--
Sync Impact Report (Version 1.0.0)
─────────────────────────────────────────────────────────────────────
Version Change: [INITIAL] → 1.0.0
Type: MAJOR (Initial constitution creation)
Date: 2026-01-10

Core Principles Established:
✓ I. Clean Code First
✓ II. Performance by Design
✓ III. Rapid Development Flow
✓ IV. Simplicity Over Complexity

Sections Added:
✓ Core Principles (4 principles)
✓ Repository Structure
✓ Development Standards
✓ Governance

Templates Status:
✓ plan-template.md - Verification required
✓ spec-template.md - Verification required
✓ tasks-template.md - Verification required

Follow-up TODOs:
- Review dependent templates for alignment
- Consider adding security principle if needed
- Evaluate observability requirements as project grows
─────────────────────────────────────────────────────────────────────
-->

## Core Principles

### I. Clean Code First

Code MUST be readable, maintainable, and self-documenting. Every file, function, and module follows these rules:

- **Clarity over cleverness**: Explicit code beats implicit optimization
- **Single Responsibility Principle**: Each module does one thing well
- **Meaningful naming**: Variables, functions, and files have descriptive names
- **No dead code**: Remove unused imports, functions, and commented-out code
- **Consistent style**: Follow project conventions without exception
- **Small Units**: Functions under 20 lines, classes under 200 lines; if larger, refactor into smaller cohesive units
- **Comment Why, Not What**: Code explains what it does; comments explain why decisions were made
**Rationale**: Clean code reduces cognitive load, accelerates onboarding, and prevents bugs. Technical debt from unclear code compounds exponentially.

### II. Performance by Design

Performance is a feature, not an afterthought. All code MUST consider performance implications:

- **Efficient data structures**: Choose appropriate structures for access patterns
- **Minimize I/O**: Batch operations, cache strategically, avoid N+1 queries
- **Async by default**: Use non-blocking operations for I/O-bound tasks
- **Resource cleanup**: Always release connections, file handles, and memory

**Rationale**: High-performance applications provide better user experience and scale cost-effectively. Performance issues caught late are expensive to fix.

### III. Rapid Development Flow

Development velocity MUST NOT be sacrificed for over-engineering:

- **Ship iteratively**: Working software beats perfect plans
- **YAGNI strictly enforced**: Build features when needed, not "just in case"
- **Tight feedback loops**: Fast tests, quick deploys, immediate validation
- **Tooling automation**: Automate repetitive tasks (linting, testing, deploys)
- **Clear documentation**: README, API docs, and setup guides maintained

**Rationale**: Speed to market drives competitive advantage. Fast iteration enables learning and course correction.

### IV. Simplicity Over Complexity

The simplest solution that works MUST be preferred:

- **No premature abstraction**: Duplicate code is better than wrong abstraction
- **Minimize dependencies**: Each external library adds maintenance burden
- **Standard patterns**: Use well-known patterns over custom frameworks
- **Delete > Add**: Removing code is progress; reducing complexity is success
- **Question complexity**: Every layer of indirection must justify its existence

**Rationale**: Simple systems are easier to understand, debug, and evolve. Complexity is the enemy of reliability and velocity.

## Repository Structure

The repository is organized into two primary workspaces:

- **`/server`**: Backend services, APIs, and business logic
- **`/web`**: Frontend application, UI components, and client code

Each workspace MUST:
- Contain its own dependency manifest (package.json, requirements.txt, etc.)
- Include workspace-specific README with setup instructions
- Maintain independent testing and deployment pipelines
- Follow cross-workspace communication contracts explicitly

## Development Standards

### Code Review Requirements

All changes MUST pass review before merge:
- At least one approval from team member
- All automated tests passing
- Constitution compliance verified
- Performance implications considered
- No unresolved comments

### Testing Standards

- **Unit tests**: Cover business logic and edge cases
- **Integration tests**: Verify API contracts and data flows
- **Performance tests**: Benchmark critical paths
- **Test coverage**: Aim for 80%+, prioritize quality over quantity

### Quality Gates

Code merges MUST meet these gates:
1. Linter passes (zero warnings)
2. All tests green
3. No security vulnerabilities in dependencies
4. Build succeeds for target environment
5. Constitution principles not violated

## Governance

This constitution represents the non-negotiable foundation of the Hubel project. All architectural decisions, code reviews, and feature development MUST align with these principles.

### Amendment Process

1. Propose amendment with clear rationale and impact analysis
2. Discuss with team; achieve consensus
3. Update constitution version following semantic versioning:
   - **MAJOR**: Principle removal or backward-incompatible change
   - **MINOR**: New principle or section added
   - **PATCH**: Clarifications, wording improvements, typos
4. Update dependent templates and documentation
5. Communicate changes to all contributors

### Compliance Review

- All pull requests MUST verify constitution compliance
- Violations MUST be addressed before merge
- Complexity MUST be justified against Principle IV
- Performance regressions MUST be explained and approved

### Version History

Changes to this constitution are tracked through versioning:
- Initial ratification establishes baseline principles
- Minor amendments expand guidance without breaking existing practices
- Major amendments require migration plans for affected code

**Version**: 1.0.0 | **Ratified**: 2026-01-10 | **Last Amended**: 2026-01-10
