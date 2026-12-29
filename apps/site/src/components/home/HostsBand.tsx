import { useSite } from "../layout/SiteContext";

export function HostsBand() {
  const { t } = useSite();
  return (
    <section className="wrap py-20 sm:py-28">
      <div className="grid gap-x-10 gap-y-5 lg:grid-cols-12 lg:items-end">
        <h2 className="text-4xl leading-[1.06] font-semibold sm:text-6xl lg:col-span-7">{t.home.hosts.title}</h2>
        <p className="text-lg leading-relaxed text-ink-soft lg:col-span-5">{t.home.hosts.text}</p>
      </div>
      <dl className="mt-12 border-b border-line">
        {t.home.hosts.items.map((item) => (
          <div key={item.title} className="grid gap-x-10 gap-y-1 border-t border-line py-5 lg:grid-cols-12">
            <dt className="text-xl font-semibold lg:col-span-4">{item.title}</dt>
            <dd className="leading-relaxed text-ink-soft lg:col-span-8">{item.text}</dd>
          </div>
        ))}
      </dl>
    </section>
  );
}
