export default function ForbiddenPage() {
  return (
    <main className="mx-auto flex min-h-screen max-w-xl flex-col justify-center gap-3 p-8">
      <h1 className="text-2xl font-semibold">Not allowed</h1>
      <p className="text-sm text-slate-600">
        Your session is valid, but this account does not have the <code>owner</code> or <code>admin</code> role.
      </p>
      <p className="text-sm text-slate-600">
        Ask a TruAuth administrator to grant the role, then reload this page.
      </p>
    </main>
  );
}
