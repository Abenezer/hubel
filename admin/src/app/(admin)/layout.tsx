import { Nav } from "@/components/nav";
import { getAdminIdentity } from "@/lib/auth";

export const dynamic = "force-dynamic";

export default async function AdminLayout({
  children,
}: Readonly<{ children: React.ReactNode }>) {
  const identity = await getAdminIdentity();
  return (
    <div className="min-h-screen">
      <Nav email={identity.email} />
      <main className="mx-auto max-w-7xl px-6 py-6">{children}</main>
    </div>
  );
}
