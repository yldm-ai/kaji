import { PageHeader } from "../layout/PageHeader";
import { useSite } from "../layout/SiteContext";

export function PrivacyPage() {
  const { t } = useSite();
  const { title, lead, sections, updated } = t.privacy;
  return (
    <>
      <PageHeader title={title}>
        <p className="text-lg leading-relaxed text-ink-soft">{lead}</p>
      </PageHeader>
      <div className="wrap py-16 sm:py-20">
        <div className="max-w-[44rem] space-y-10">
          {sections.map((section) => (
            <section key={section.title}>
              <h2 className="text-2xl font-semibold">{section.title}</h2>
              <p className="mt-3 leading-relaxed text-ink-soft">{section.text}</p>
            </section>
          ))}
          <p className="text-sm text-ink-soft">{updated}</p>
        </div>
      </div>
    </>
  );
}
