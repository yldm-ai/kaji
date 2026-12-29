import type { ReactNode } from "react";

export function PageHeader({ title, children }: { title: string; children: ReactNode }) {
  return (
    <header className="border-b border-line">
      <div className="wrap grid gap-x-10 gap-y-5 py-12 sm:py-20 lg:grid-cols-12 lg:items-end">
        <h1 className="page-title font-semibold lg:col-span-7">{title}</h1>
        <div className="lg:col-span-5">{children}</div>
      </div>
    </header>
  );
}
