import type { Metadata } from "next";
import "./globals.css";

export const metadata: Metadata = {
  title: "Hubel Admin",
  description: "Internal operations for Hubel.",
  robots: { index: false, follow: false, nocache: true },
};

export default function RootLayout({
  children,
}: Readonly<{ children: React.ReactNode }>) {
  return (
    <html lang="en">
      <body className="min-h-screen antialiased">{children}</body>
    </html>
  );
}
