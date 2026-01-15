# Feature Specification: Business Onboarding

**Feature Branch**: `001-business-onboarding`  
**Created**: 2026-01-14  
**Status**: Draft  
**Input**: User description: "Business Onboarding allows a logged-in user to claim a registered business and set up its public profile step by step. The goal is to turn an existing business record into a trusted, owned, and discoverable business presence on Hubel, without overwhelming the user. Progress is guided, saved gradually, and clearly visible through a profile completion indicator."

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Claim Registered Business (Priority: P1)

As a business owner, I want to claim an existing business record on Hubel so that I can establish ownership and begin customizing its public presence.

**Why this priority**: This is the foundational step that enables all subsequent onboarding activities and establishes trust in the business presence.

**Independent Test**: Can be fully tested by verifying that a logged-in user can successfully claim a business and see it in their owned businesses list, delivering the core value of business ownership establishment.

**Acceptance Scenarios**:

1. **Given** a logged-in user with no claimed businesses, **When** they search for and select a registered business to claim, **Then** the system prompts for verification and upon successful verification, marks the business as claimed by that user. (For now: manual action from admins (just api); later: phone verification.)
2. **Given** a business is already claimed by another user, **When** a different user attempts to claim it, **Then** the system denies the claim and provides appropriate feedback.

---

### User Story 2 - Step-by-Step Profile Setup (Priority: P1)

As a verified  business owner, I want to set up my business's public profile through guided steps so that I can create a complete and accurate representation without feeling overwhelmed.

**Why this priority**: This delivers the core value of profile customization in a user-friendly manner, directly addressing the goal of not overwhelming users.

**Independent Test**: Can be fully tested by completing individual profile sections and verifying data persistence, delivering the value of gradual profile building.

**Acceptance Scenarios**:

1. **Given** a claimed business with incomplete profile, **When** the user accesses the onboarding flow, **Then** they see a step-by-step interface with clear progress indication.
2. **Given** partial profile data entered, **When** the user navigates away and returns, **Then** their progress is saved and they can continue from where they left off.
3. **Given** all required profile sections completed, **When** the user finishes the onboarding, **Then** the business becomes publicly discoverable with a complete profile.

---

### User Story 3 - Profile Completion Tracking (Priority: P2)

As a business owner, I want to see a clear indicator of my profile completion progress so that I understand what remains to be done and feel motivated to complete the setup.

**Why this priority**: This enhances user experience by providing transparency and motivation, supporting the guided onboarding goal.

**Independent Test**: Can be fully tested by updating profile sections and observing the completion indicator changes, delivering the value of progress visibility.

**Acceptance Scenarios**:

1. **Given** a partially completed business profile, **When** the user views their dashboard, **Then** they see a completion percentage and visual indicator showing completed vs. remaining sections.
2. **Given** profile completion reaches 100%, **When** the user views the indicator, **Then** it reflects full completion and may offer additional customization options.

---

### User Story 4 - Publish Business Profile (Priority: P2)

As a verified business owner, I want to publish my profile so my business becomes visible on Hubel, given that the profile is complete 50% or more.

**Why this priority**: This enables the core business value of discoverability while allowing flexibility for businesses to go live with partially complete profiles.

**Independent Test**: Can be fully tested by completing at least 50% of profile and publishing, verifying the business appears in public search results.

**Acceptance Scenarios**:

1. **Given** a business profile is 50% or more complete and verified, **When** the owner chooses to publish, **Then** the business becomes publicly visible on Hubel.
2. **Given** a business profile is less than 50% complete, **When** the owner attempts to publish, **Then** the system prevents publication and shows remaining requirements.
3. **Given** a published business profile, **When** the owner makes changes, **Then** updates are reflected in public view without requiring re-publication.

---

### Edge Cases

- What happens when a user attempts to claim a business they are not authorized to represent?
- How does the system handle concurrent claim attempts on the same business?
- What occurs if a user abandons the onboarding process midway through multiple sessions?
- How does the system validate business ownership during the claim process?

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: System MUST allow logged-in users to search for and claim registered businesses
- **FR-002**: System MUST verify user authorization to claim a business before allowing ownership transfer
- **FR-003**: System MUST provide a step-by-step guided interface for setting up business profile information
- **FR-004**: System MUST save profile progress automatically as users complete each step
- **FR-005**: System MUST display a clear profile completion indicator showing progress percentage and remaining tasks
- **FR-006**: System MUST prevent multiple users from claiming the same business simultaneously
- **FR-007**: System MUST make claimed businesses with complete profiles publicly discoverable
- **FR-008**: System MUST retain partial profile data across user sessions for up to 30 days
- **FR-009**: System MUST allow verified business owners to publish profiles that are at least 50% complete
- **FR-010**: System MUST prevent publication of profiles with less than 50% completion

### Key Entities *(include if feature involves data)*

- **Business**: Represents a registered business entity with basic registration data (name, location, registration details) that can be claimed and enhanced with profile information
- **User**: Represents a logged-in individual who can claim and manage business profiles
- **Business Profile**: Contains public-facing information about a business (description, contact details, services, images) built through the onboarding process
- **Claim**: Links a user to a business with ownership verification status

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: 95% of users who start the business claiming process complete it successfully within one session
- **SC-002**: Average time to complete full business profile setup is under 15 minutes
- **SC-003**: 90% of users report the onboarding process as "not overwhelming" in post-completion surveys
- **SC-004**: Profile completion rate reaches 80% within 7 days of business claim
- **SC-005**: Claimed businesses with complete profiles receive 50% more visibility in search results compared to unclaimed businesses

### Constitution Alignment

Verify this feature aligns with the Hubel Constitution:

- **Clean Code**: Feature promotes readable, self-documenting code patterns through clear user flow separation
- **Performance**: Performance requirements identified with completion time under 15 minutes and session persistence
- **Rapid Development**: Feature scope enables quick iteration with independent testable user stories
- **Simplicity**: Solution chosen is the simplest viable approach with step-by-step guidance avoiding complex workflows
