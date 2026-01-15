"use client";

import { Card, CardBody, CardHeader } from "@heroui/react";

export default function OnboardingDashboardPage() {
	return (
		<main className="flex min-h-screen items-center justify-center bg-zinc-50">
			<Card className="max-w-3xl w-full mx-4">
				<CardHeader className="flex flex-col items-start gap-1">
					<h1 className="text-2xl font-semibold tracking-tight">
						Onboarding Dashboard
					</h1>
					<p className="text-sm text-zinc-600">
						This dashboard will summarize your claims, profile completion, and
						publish status.
					</p>
				</CardHeader>
				<CardBody>
					<p className="text-sm text-zinc-700">
						Placeholder layout for the onboarding dashboard. Implement widgets
						for claims, profile steps, and publish state as described in the
						tasks.
					</p>
				</CardBody>
			</Card>
		</main>
	);
}

