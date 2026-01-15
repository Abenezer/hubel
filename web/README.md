## Hubel Business Onboarding Web App

This `web/` workspace contains the Next.js (App Router) frontend for the
**Business Onboarding** feature. It provides:

- A wizard-style onboarding flow under `/onboarding/...`
- A dashboard for tracking claim status, profile completion, and publish state
- BFF-style API routes that proxy to the Go/Fiber backend

The full specification and implementation plan live under
`specs/002-business-onboarding/` in the repository root.

---

## 1. Prerequisites

- Node.js (LTS)
- The Hubel backend API running locally (see `server/README.md` and
  `specs/002-business-onboarding/quickstart.md`)

---

## 2. Environment configuration

Copy the example environment file and adjust values as needed:

```bash
cp .env.example .env.local
```

Key variables defined in [`.env.example`](web/.env.example):

- `NEXT_PUBLIC_HUBEL_API_BASE_URL` – base URL for the backend API
- `AUTH_API_URL` – base URL for the TruAuth `get-session` endpoint

---

## 3. Running the dev server

From the repository root:

```bash
cd web
npm install
npm run dev
```

Then open [http://localhost:3000](http://localhost:3000) in your browser.

---

## 4. Project structure (frontend)

```text
web/
├── src/
│   ├── app/
│   │   ├── (onboarding)/
│   │   │   ├── onboarding/page.tsx      # Onboarding entry page
│   │   │   └── dashboard/page.tsx       # Onboarding dashboard
│   │   ├── layout.tsx                   # Root layout + HeroUI provider
│   │   └── page.tsx                     # Default landing page
│   ├── lib/                             # (planned) shared utilities
│   ├── components/                      # (planned) shared UI components
│   └── services/                        # (planned) API client wrappers
├── eslint.config.mjs                    # Next.js ESLint config
├── .prettierrc                          # Prettier configuration
├── .prettierignore                      # Prettier ignore patterns
└── .env.example                         # Frontend env vars
```

Implementation details and tasks are tracked in
`specs/002-business-onboarding/tasks.md`.
