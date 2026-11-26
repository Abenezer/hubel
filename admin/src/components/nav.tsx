import Link from "next/link";

const links = [
  { href: "/", label: "Overview" },
  { href: "/companies", label: "Companies" },
  { href: "/claims", label: "Claims" },
  { href: "/conflicts", label: "Conflicts" },
  { href: "/crawlers", label: "Crawlers" },
  { href: "/audit", label: "Audit" },
];

export function Nav({ email }: { email?: string }) {
  return (
    <header className="border-b border-slate-200 bg-white">
      <div className="mx-auto flex max-w-7xl flex-wrap items-center gap-x-6 gap-y-2 px-6 py-3">
        <Link href="/" className="text-sm font-semibold tracking-tight">
          Hubel Admin
        </Link>
        <nav className="flex flex-wrap gap-4 text-sm">
          {links.map((link) => (
            <Link
              key={link.href}
              href={link.href}
              className="text-slate-600 hover:text-slate-950"
            >
              {link.label}
            </Link>
          ))}
        </nav>
        <span className="ml-auto text-xs text-slate-500">{email ?? "signed in"}</span>
      </div>
    </header>
  );
}
