import { PageLink } from "../layout/PageLink";
import { useSite } from "../layout/SiteContext";
import { button } from "../ui/Button";
import { ArrowIcon } from "../ui/icons";

export function SkyportBand() {
  const { t } = useSite();
  return (
    <section className="wrap pb-20 sm:pb-28">
      <div className="grid gap-x-10 gap-y-5 rounded-xl bg-mist p-6 sm:p-10 lg:grid-cols-12 lg:items-center">
        <h2 className="text-3xl leading-tight font-semibold sm:text-4xl lg:col-span-4">{t.home.skyport.title}</h2>
        <p className="leading-relaxed text-ink-soft lg:col-span-5">{t.home.skyport.text}</p>
        <div className="lg:col-span-3 lg:text-right">
          <PageLink page="/skyport" className={button("quiet")}>
            {t.home.skyport.more}
            <ArrowIcon className="size-[1.125rem]" />
          </PageLink>
        </div>
      </div>
    </section>
  );
}
