"use client";

import { Card, CardBody, CardHeader } from "@heroui/react";

export default function OnboardingLandingPage() {
	return (
		<main className="flex min-h-screen items-center justify-center bg-zinc-50">
			<Card className="max-w-xl w-full mx-4">
				<CardHeader className="flex flex-col items-start gap-1">
					<h1 className="text-2xl font-semibold tracking-tight">
						Business Onboarding
					</h1>
					<p className="text-sm text-zinc-600">
						Start by claiming your registered business, then complete your profile
						step by step.
					</p>
				</CardHeader>
				<CardBody>
					<p className="text-sm text-zinc-700">
						This page is a placeholder for the onboarding wizard entry point.
						Follow the tasks in
						{" "}
						<code>specs/002-business-onboarding/tasks.md</code>
						{" "}
						to flesh out the full flow.
					</p>
				</CardBody>
			</Card>
		</main>
	);
}

